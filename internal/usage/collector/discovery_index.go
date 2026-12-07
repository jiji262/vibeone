package collector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const MaxDiscoveryIndexPayloadBytes = 1 << 20

// ScanPlanner performs candidate inspection only after filtering and preflight.
type ScanPlanner interface {
	PrepareScan(context.Context, Candidate) (Candidate, error)
}

type scanRunPlanner interface {
	PrepareScanRun(context.Context, []Candidate) error
}

// PrepareProgress reports incremental progress during PrepareScanRun.
// Staged > 0 indicates at least one candidate missed discovery cache and
// required real inspection work (i.e. not a pure-skip run).
type PrepareProgress struct {
	Prepared int
	Total    int
	Staged   int
}

type prepareProgressContextKey struct{}

// WithPrepareProgress attaches an optional progress reporter to ctx for PrepareScanRun.
func WithPrepareProgress(ctx context.Context, callback func(PrepareProgress)) context.Context {
	if ctx == nil || callback == nil {
		return ctx
	}
	return context.WithValue(ctx, prepareProgressContextKey{}, callback)
}

// ReportPrepareProgress forwards one pre-scan progress update when an observer is attached.
func ReportPrepareProgress(ctx context.Context, progress PrepareProgress) {
	if ctx == nil {
		return
	}
	if callback, ok := ctx.Value(prepareProgressContextKey{}).(func(PrepareProgress)); ok && callback != nil {
		callback(progress)
	}
}

// DiscoveryIndexBulkLister 可选:一次取回整个 scope 的 discovery_index 缓存条目,
// 避免冷启动 PrepareScanRun 对数千个未变化文件逐个点查 SQLite。
type DiscoveryIndexBulkLister interface {
	ListScope(context.Context, DiscoveryIndexScope) (map[string]DiscoveryIndexEntry, error)
}

// ActiveRecordGenerationBulkLister 可选:一次取回整个 scope 的活跃代际元数据,
// 供预检阶段在内存中判定可复用性,取代逐文件 HasActiveRecordGeneration JOIN。
type ActiveRecordGenerationBulkLister interface {
	ListActiveGenerations(context.Context, DiscoveryIndexScope) (map[string]DiscoveryIndexMetadata, error)
}

// DiscoveryIndexScope selects one collector-owned index format.
type DiscoveryIndexScope struct {
	SourceID      string
	IndexVersion  string
	ParserVersion string
}

// DiscoveryIndexKey selects one path within an index format.
type DiscoveryIndexKey struct {
	DiscoveryIndexScope
	Path string
}

// DiscoveryIndexMetadata is the metadata-only cache validation probe.
type DiscoveryIndexMetadata struct {
	SourceID      string
	IndexVersion  string
	ParserVersion string
	Path          string
	FileID        string
	Size          int64
	ModifiedAt    time.Time
	ChangeToken   string
}

// DiscoveryIndexEntry holds one bounded collector-specific JSON payload.
type DiscoveryIndexEntry struct {
	Metadata        DiscoveryIndexMetadata
	Payload         []byte
	PayloadChecksum string
}

// DiscoveryIndexRepository persists collector discovery results across restarts.
type DiscoveryIndexRepository interface {
	Load(context.Context, DiscoveryIndexMetadata) (DiscoveryIndexEntry, bool, error)
	Upsert(context.Context, []DiscoveryIndexEntry) error
	Prune(context.Context, DiscoveryIndexScope, []string) error
	Invalidate(context.Context, []DiscoveryIndexKey) error
}

func (metadata DiscoveryIndexMetadata) Scope() DiscoveryIndexScope {
	return DiscoveryIndexScope{SourceID: metadata.SourceID, IndexVersion: metadata.IndexVersion,
		ParserVersion: metadata.ParserVersion}
}

func (metadata DiscoveryIndexMetadata) Key() DiscoveryIndexKey {
	return DiscoveryIndexKey{DiscoveryIndexScope: metadata.Scope(), Path: metadata.Path}
}

// DiscoveryPayloadChecksum returns the canonical checksum for one payload.
func DiscoveryPayloadChecksum(payload []byte) string {
	digest := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func ValidateDiscoveryIndexMetadata(metadata DiscoveryIndexMetadata) error {
	if err := ValidateDiscoveryIndexScope(metadata.Scope()); err != nil {
		return err
	}
	if strings.TrimSpace(metadata.Path) == "" || strings.TrimSpace(metadata.FileID) == "" {
		return errors.New("discovery index path and file ID are required")
	}
	if metadata.Size < 0 || metadata.ModifiedAt.IsZero() || strings.TrimSpace(metadata.ChangeToken) == "" {
		return errors.New("discovery index size, mtime, and change token are required")
	}
	return nil
}

func ValidateDiscoveryIndexEntry(entry DiscoveryIndexEntry) error {
	if err := ValidateDiscoveryIndexMetadata(entry.Metadata); err != nil {
		return err
	}
	if err := validateCompactPayload(entry.Payload); err != nil {
		return err
	}
	checksum := DiscoveryPayloadChecksum(entry.Payload)
	if entry.PayloadChecksum == "" || entry.PayloadChecksum != checksum {
		return errors.New("discovery index payload checksum mismatch")
	}
	return nil
}

func ValidateDiscoveryIndexScope(scope DiscoveryIndexScope) error {
	if strings.TrimSpace(scope.SourceID) == "" || strings.TrimSpace(scope.IndexVersion) == "" ||
		strings.TrimSpace(scope.ParserVersion) == "" {
		return errors.New("discovery index source, index version, and parser version are required")
	}
	return nil
}

func validateCompactPayload(payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxDiscoveryIndexPayloadBytes {
		return fmt.Errorf("discovery index payload size must be within 1..%d bytes", MaxDiscoveryIndexPayloadBytes)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(payload, &object) != nil || object == nil {
		return errors.New("discovery index payload must be a JSON object")
	}
	var compact bytes.Buffer
	if json.Compact(&compact, payload) != nil || !bytes.Equal(compact.Bytes(), payload) {
		return errors.New("discovery index payload must use compact JSON encoding")
	}
	return nil
}

func ValidateDiscoveryIndexKey(key DiscoveryIndexKey) error {
	if err := ValidateDiscoveryIndexScope(key.DiscoveryIndexScope); err != nil {
		return err
	}
	if strings.TrimSpace(key.Path) == "" {
		return errors.New("discovery index path is required")
	}
	return nil
}
