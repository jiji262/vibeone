package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

const (
	rawBodyCursorKeyPrefix = "raw_body_cursor:"
	rawBodyCursorMaxSize   = int64(64 << 20)
)

// RawBodyCursorRecord is the path-free durable raw-body replay marker.
type RawBodyCursorRecord struct {
	PathHash  string `json:"path_hash"`
	Identity  string `json:"identity"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Sequence  uint64 `json:"sequence"`
	Committed bool   `json:"committed"`
}

// LoadRawBodyCursor reads one path-hashed cursor from the settings table.
func (store *Store) LoadRawBodyCursor(ctx context.Context, pathHash string) (RawBodyCursorRecord, bool, error) {
	if err := validateStoreContext(ctx); err != nil {
		return RawBodyCursorRecord{}, false, err
	}
	if err := validateRawDigest("path hash", pathHash); err != nil {
		return RawBodyCursorRecord{}, false, err
	}
	var encoded string
	err := store.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key=?`,
		rawBodyCursorKey(pathHash)).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return RawBodyCursorRecord{}, false, nil
	}
	if err != nil {
		return RawBodyCursorRecord{}, false, fmt.Errorf("load raw body cursor: %w", err)
	}
	record, err := decodeRawBodyCursor(encoded)
	if err != nil {
		return RawBodyCursorRecord{}, false, err
	}
	if record.PathHash != pathHash {
		return RawBodyCursorRecord{}, false, errors.New("raw body cursor path hash mismatch")
	}
	return record, true, nil
}

func decodeRawBodyCursor(encoded string) (RawBodyCursorRecord, error) {
	fields, err := validateRawBodyCursorShape(encoded)
	if err != nil {
		return RawBodyCursorRecord{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var record RawBodyCursorRecord
	if err := decoder.Decode(&record); err != nil {
		return RawBodyCursorRecord{}, fmt.Errorf("decode raw body cursor: %w", err)
	}
	if err := requireJSONEOF(decoder); err != nil {
		return RawBodyCursorRecord{}, err
	}
	if !fields["committed"] {
		record.Committed = true
	}
	if err := validateRawBodyCursorRecord(record); err != nil {
		return RawBodyCursorRecord{}, err
	}
	return record, nil
}

func validateRawBodyCursorShape(encoded string) (map[string]bool, error) {
	decoder := json.NewDecoder(strings.NewReader(encoded))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("decode raw body cursor: %w", err)
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
		return nil, errors.New("decode raw body cursor: expected JSON object")
	}
	allowed := map[string]bool{
		"path_hash": true, "identity": true, "size": true, "sha256": true,
		"sequence": true, "committed": true,
	}
	seen := make(map[string]bool, len(allowed))
	for decoder.More() {
		name, err := rawBodyCursorFieldName(decoder)
		if err != nil || !allowed[name] || seen[name] {
			return nil, errors.New("decode raw body cursor: unknown or duplicate field")
		}
		seen[name] = true
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("decode raw body cursor: %w", err)
		}
	}
	if token, err = decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("decode raw body cursor: invalid JSON object")
	}
	if err := requireJSONEOF(decoder); err != nil {
		return nil, err
	}
	return seen, nil
}

func rawBodyCursorFieldName(decoder *json.Decoder) (string, error) {
	token, err := decoder.Token()
	if err != nil {
		return "", err
	}
	name, ok := token.(string)
	if !ok {
		return "", errors.New("raw body cursor field name is not a string")
	}
	return name, nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("decode raw body cursor: trailing JSON value")
		}
		return fmt.Errorf("decode raw body cursor: %w", err)
	}
	return nil
}

func validateRawBodyCursorRecord(record RawBodyCursorRecord) error {
	if err := validateRawDigest("path hash", record.PathHash); err != nil {
		return err
	}
	if !strings.HasPrefix(record.Identity, "sha256:") ||
		validateRawDigest("identity", strings.TrimPrefix(record.Identity, "sha256:")) != nil {
		return errors.New("raw body cursor identity must be canonical SHA-256")
	}
	if record.Size < 0 || record.Size > rawBodyCursorMaxSize {
		return fmt.Errorf("raw body cursor size must be between 0 and %d", rawBodyCursorMaxSize)
	}
	if record.Sequence > math.MaxInt64 {
		return errors.New("raw body cursor sequence exceeds SQLite range")
	}
	return validateRawDigest("content SHA-256", record.SHA256)
}

func rawBodyCursorCore(record RawBodyCursorRecord) RawBodyCursorRecord {
	record.Sequence, record.Committed = 0, false
	return record
}

func sameRawBodyCursor(left, right RawBodyCursorRecord) bool {
	return rawBodyCursorCore(left) == rawBodyCursorCore(right)
}

func validateRawDigest(name, value string) error {
	if len(value) != 64 || value != strings.ToLower(value) {
		return fmt.Errorf("raw body cursor %s must be lowercase SHA-256", name)
	}
	digest, err := hex.DecodeString(value)
	if err != nil || len(digest) != 32 {
		return fmt.Errorf("raw body cursor %s must be lowercase SHA-256", name)
	}
	return nil
}

func validateStoreContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("raw body cursor context is required")
	}
	return ctx.Err()
}

func rawBodyCursorKey(pathHash string) string { return rawBodyCursorKeyPrefix + pathHash }
