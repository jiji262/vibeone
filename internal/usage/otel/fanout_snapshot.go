package otel

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"cursor/internal/usage/overlay"
)

const (
	exporterSnapshotIDPrefix = "snap1_"
	exporterSnapshotIDBytes  = 32
)

// ExporterSnapshotID is an opaque catalog identity. It never fingerprints
// endpoints, headers, credentials, or TLS material.
type ExporterSnapshotID string

// NewExporterSnapshotID creates a cryptographically random opaque identity.
func NewExporterSnapshotID() (ExporterSnapshotID, error) {
	raw := make([]byte, exporterSnapshotIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate exporter snapshot identity: %w", err)
	}
	return ExporterSnapshotIDFromBytes(raw)
}

// ExporterSnapshotIDFromBytes encodes exactly 256 bits supplied by the catalog.
func ExporterSnapshotIDFromBytes(raw []byte) (ExporterSnapshotID, error) {
	if len(raw) != exporterSnapshotIDBytes {
		return "", errors.New("exporter snapshot identity requires 32 bytes")
	}
	return ExporterSnapshotID(exporterSnapshotIDPrefix + base64.RawURLEncoding.EncodeToString(raw)), nil
}

// ParseExporterSnapshotID strictly validates the versioned opaque format.
func ParseExporterSnapshotID(value string) (ExporterSnapshotID, error) {
	if !strings.HasPrefix(value, exporterSnapshotIDPrefix) {
		return "", errors.New("exporter snapshot identity is invalid")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, exporterSnapshotIDPrefix))
	if err != nil || len(raw) != exporterSnapshotIDBytes {
		return "", errors.New("exporter snapshot identity is invalid")
	}
	canonical, _ := ExporterSnapshotIDFromBytes(raw)
	if string(canonical) != value {
		return "", errors.New("exporter snapshot identity is invalid")
	}
	return canonical, nil
}

// SnapshotID preserves the string boundary used by CaptureEnvelope attributes.
func (planner *FanoutPlanner) SnapshotID() string {
	return string(planner.ExporterSnapshotID())
}

func (planner *FanoutPlanner) ExporterSnapshotID() ExporterSnapshotID {
	if planner == nil {
		return ""
	}
	return planner.snapshotID
}

func (planner *FanoutPlanner) validateSourceTokens(tokens map[overlay.Source]string) error {
	sources := planner.snapshot.configuredSources()
	if len(sources) <= 1 {
		return nil
	}
	for _, source := range sources {
		if tokens[source] == "" {
			return fmt.Errorf("OTLP multi-source fanout requires every source token")
		}
	}
	return nil
}

func (snapshot OriginalExporterSnapshot) configuredSources() []overlay.Source {
	seen := make(map[overlay.Source]struct{}, 2)
	for key := range snapshot.sourceDestinations {
		seen[key.source] = struct{}{}
	}
	result := make([]overlay.Source, 0, len(seen))
	for _, source := range []overlay.Source{overlay.Claude, overlay.Codex} {
		if _, configured := seen[source]; configured {
			result = append(result, source)
		}
	}
	return result
}
