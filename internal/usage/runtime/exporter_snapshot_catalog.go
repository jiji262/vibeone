package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/otel"
)

const (
	exporterSnapshotCatalogDir                 = "otel-exporter-snapshots"
	maxExporterSnapshotCatalogEntries          = 64
	maxExporterSnapshotCatalogBytes      int64 = 512 << 20
	maxExporterSnapshotCatalogEntryBytes       = 32 << 20
)

var (
	ErrExporterSnapshotUnavailable     = errors.New("exporter snapshot unavailable")
	ErrExporterSnapshotMissing         = errors.New("exporter snapshot missing")
	ErrExporterSnapshotCorrupt         = errors.New("exporter snapshot corrupt")
	ErrExporterSnapshotPermission      = errors.New("exporter snapshot permission invalid")
	ErrExporterSnapshotCatalogPressure = errors.New("exporter snapshot catalog pressure")
	ErrExporterSnapshotCatalogClosed   = errors.New("exporter snapshot catalog closed")
)

type exporterSnapshotCatalogConfig struct {
	Now           func() time.Time
	NewID         func() (otel.ExporterSnapshotID, error)
	Publish       func(string, string) error
	MaxEntries    int
	MaxBytes      int64
	MaxEntryBytes int64
}

// ExporterSnapshotCatalog is the owner-only durable source of historical planners.
type ExporterSnapshotCatalog struct {
	mu     sync.Mutex
	closed bool
	config exporterSnapshotCatalogConfig
}

// OpenExporterSnapshotCatalog opens the production owner-only catalog.
func OpenExporterSnapshotCatalog() (*ExporterSnapshotCatalog, error) {
	return openExporterSnapshotCatalog(exporterSnapshotCatalogConfig{})
}

func openExporterSnapshotCatalog(config exporterSnapshotCatalogConfig) (*ExporterSnapshotCatalog, error) {
	applyExporterSnapshotCatalogDefaults(&config)
	if err := ensureExporterSnapshotCatalogDirectory(); err != nil {
		return nil, exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, "")
	}
	return &ExporterSnapshotCatalog{config: config}, nil
}

func applyExporterSnapshotCatalogDefaults(config *exporterSnapshotCatalogConfig) {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.NewID == nil {
		config.NewID = otel.NewExporterSnapshotID
	}
	if config.Publish == nil {
		config.Publish = appdata.PublishUsageAtomicNoReplace
	}
	if config.MaxEntries <= 0 {
		config.MaxEntries = maxExporterSnapshotCatalogEntries
	}
	if config.MaxBytes <= 0 {
		config.MaxBytes = maxExporterSnapshotCatalogBytes
	}
	if config.MaxEntryBytes <= 0 {
		config.MaxEntryBytes = maxExporterSnapshotCatalogEntryBytes
	}
}

func ensureExporterSnapshotCatalogDirectory() error {
	err := appdata.ValidateUsageDirectoryOwnerOnly(exporterSnapshotCatalogDir)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := appdata.EnsureUsageSubdir(exporterSnapshotCatalogDir); err != nil {
		return err
	}
	return appdata.ValidateUsageDirectoryOwnerOnly(exporterSnapshotCatalogDir)
}

// Create reuses an equivalent durable snapshot or publishes a new random-ID entry.
func (catalog *ExporterSnapshotCatalog) Create(
	ctx context.Context,
	snapshot otel.OriginalExporterSnapshot,
) (otel.ExporterSnapshotID, error) {
	if err := validateExporterSnapshotContext(ctx); err != nil {
		return "", err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if catalog.closed {
		return "", ErrExporterSnapshotCatalogClosed
	}
	if id, found, err := catalog.findReusableSnapshotLocked(ctx, snapshot); err != nil || found {
		return id, err
	}
	for range 4 {
		id, err := catalog.config.NewID()
		if err != nil {
			return "", exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, "")
		}
		payload, err := encodeExporterSnapshotCatalogEntry(id, catalog.config.Now(), snapshot)
		if err != nil || int64(len(payload)) > catalog.config.MaxEntryBytes {
			return "", exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
		}
		if err := catalog.checkCreatePressureLocked(int64(len(payload))); err != nil {
			return "", err
		}
		err = catalog.publishLocked(ctx, id, payload)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return id, err
	}
	return "", exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, "")
}

// Load resolves exactly one historical snapshot and never falls back to current state.
func (catalog *ExporterSnapshotCatalog) Load(
	ctx context.Context,
	id otel.ExporterSnapshotID,
) (otel.OriginalExporterSnapshot, error) {
	if err := validateExporterSnapshotContext(ctx); err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if catalog.closed {
		return otel.OriginalExporterSnapshot{}, ErrExporterSnapshotCatalogClosed
	}
	return catalog.loadLocked(ctx, id)
}

// Close prevents new catalog operations. Entries remain durable on disk.
func (catalog *ExporterSnapshotCatalog) Close() error {
	if catalog == nil {
		return nil
	}
	catalog.mu.Lock()
	catalog.closed = true
	catalog.mu.Unlock()
	return nil
}

func validateExporterSnapshotContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("exporter snapshot context is required")
	}
	return ctx.Err()
}

func exporterSnapshotRelativePath(id otel.ExporterSnapshotID) string {
	return filepath.Join(exporterSnapshotCatalogDir, string(id)+".json")
}

func exporterSnapshotIDFromEntryName(name string) (otel.ExporterSnapshotID, error) {
	if filepath.Ext(name) != ".json" {
		return "", errors.New("not a catalog entry")
	}
	return otel.ParseExporterSnapshotID(strings.TrimSuffix(name, ".json"))
}

type exporterSnapshotCatalogError struct {
	kind       error
	snapshotID string
}

func (failure *exporterSnapshotCatalogError) Error() string {
	if failure.snapshotID == "" {
		return failure.kind.Error()
	}
	return fmt.Sprintf("%s: %s", failure.kind, failure.snapshotID)
}

func (failure *exporterSnapshotCatalogError) Unwrap() []error {
	return []error{ErrExporterSnapshotUnavailable, failure.kind}
}

func exporterSnapshotCatalogFailure(kind error, id string) error {
	return &exporterSnapshotCatalogError{kind: kind, snapshotID: id}
}
