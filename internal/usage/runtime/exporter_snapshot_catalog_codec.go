package runtime

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"cursor/internal/usage/otel"
)

const exporterSnapshotCatalogSchema = "cursorhub.usage.otel-exporter-snapshot/v1"

type exporterSnapshotCatalogEntry struct {
	Schema     string          `json:"schema"`
	SnapshotID string          `json:"snapshot_id"`
	CreatedAt  string          `json:"created_at"`
	Snapshot   json.RawMessage `json:"snapshot"`
	Checksum   string          `json:"checksum"`
}

type exporterSnapshotCatalogUnsigned struct {
	Schema     string          `json:"schema"`
	SnapshotID string          `json:"snapshot_id"`
	CreatedAt  string          `json:"created_at"`
	Snapshot   json.RawMessage `json:"snapshot"`
}

func encodeExporterSnapshotCatalogEntry(
	id otel.ExporterSnapshotID,
	createdAt time.Time,
	snapshot otel.OriginalExporterSnapshot,
) ([]byte, error) {
	if _, err := otel.ParseExporterSnapshotID(string(id)); err != nil {
		return nil, err
	}
	inner, err := otel.MarshalOriginalExporterSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	entry := exporterSnapshotCatalogEntry{
		Schema: exporterSnapshotCatalogSchema, SnapshotID: string(id),
		CreatedAt: createdAt.UTC().Format(time.RFC3339Nano), Snapshot: inner,
	}
	unsigned, err := marshalUnsignedExporterSnapshotEntry(entry)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(unsigned)
	entry.Checksum = "sha256:" + hex.EncodeToString(digest[:])
	return json.Marshal(entry)
}

func decodeExporterSnapshotCatalogEntry(
	data []byte,
	requested otel.ExporterSnapshotID,
) (otel.OriginalExporterSnapshot, time.Time, error) {
	if err := rejectDuplicateExporterSnapshotJSON(data); err != nil {
		return otel.OriginalExporterSnapshot{}, time.Time{}, err
	}
	var entry exporterSnapshotCatalogEntry
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entry); err != nil {
		return otel.OriginalExporterSnapshot{}, time.Time{}, err
	}
	if err := requireExporterSnapshotJSONEOF(decoder); err != nil {
		return otel.OriginalExporterSnapshot{}, time.Time{}, err
	}
	createdAt, err := validateExporterSnapshotCatalogEntry(entry, requested)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, time.Time{}, err
	}
	canonical, err := json.Marshal(entry)
	if err != nil || !bytes.Equal(canonical, data) {
		return otel.OriginalExporterSnapshot{}, time.Time{}, errors.New("exporter snapshot catalog entry is not canonical")
	}
	snapshot, err := otel.UnmarshalOriginalExporterSnapshot(entry.Snapshot)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, time.Time{}, err
	}
	inner, err := otel.MarshalOriginalExporterSnapshot(snapshot)
	if err != nil || !bytes.Equal(inner, entry.Snapshot) {
		return otel.OriginalExporterSnapshot{}, time.Time{}, errors.New("exporter snapshot payload is not canonical")
	}
	return snapshot, createdAt, nil
}

func validateExporterSnapshotCatalogEntry(
	entry exporterSnapshotCatalogEntry,
	requested otel.ExporterSnapshotID,
) (time.Time, error) {
	parsed, err := otel.ParseExporterSnapshotID(entry.SnapshotID)
	if err != nil || parsed != requested || entry.Schema != exporterSnapshotCatalogSchema {
		return time.Time{}, errors.New("exporter snapshot catalog identity is invalid")
	}
	createdAt, err := time.Parse(time.RFC3339Nano, entry.CreatedAt)
	if err != nil || createdAt.IsZero() || createdAt.Location() != time.UTC || createdAt.Format(time.RFC3339Nano) != entry.CreatedAt {
		return time.Time{}, errors.New("exporter snapshot catalog timestamp is invalid")
	}
	want, err := decodeExporterSnapshotChecksum(entry.Checksum)
	if err != nil {
		return time.Time{}, err
	}
	unsigned, err := marshalUnsignedExporterSnapshotEntry(entry)
	if err != nil {
		return time.Time{}, err
	}
	digest := sha256.Sum256(unsigned)
	if subtle.ConstantTimeCompare(want, digest[:]) != 1 {
		return time.Time{}, errors.New("exporter snapshot catalog checksum mismatch")
	}
	return createdAt, nil
}

func marshalUnsignedExporterSnapshotEntry(entry exporterSnapshotCatalogEntry) ([]byte, error) {
	return json.Marshal(exporterSnapshotCatalogUnsigned{
		Schema: entry.Schema, SnapshotID: entry.SnapshotID,
		CreatedAt: entry.CreatedAt, Snapshot: entry.Snapshot,
	})
}

func decodeExporterSnapshotChecksum(value string) ([]byte, error) {
	if !strings.HasPrefix(value, "sha256:") || len(value) != len("sha256:")+sha256.Size*2 {
		return nil, errors.New("exporter snapshot catalog checksum is invalid")
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	if err != nil {
		return nil, errors.New("exporter snapshot catalog checksum is invalid")
	}
	return decoded, nil
}

func requireExporterSnapshotJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("exporter snapshot catalog entry has trailing JSON")
	}
	return nil
}
