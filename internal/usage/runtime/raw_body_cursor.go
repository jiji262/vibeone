package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/store"
)

// RawBodyCursorRepository is the path-free persistence boundary for the adapter.
type RawBodyCursorRepository interface {
	LoadRawBodyCursor(context.Context, string) (store.RawBodyCursorRecord, bool, error)
	SaveRawBodyCursor(context.Context, store.RawBodyCursorRecord) error
	ReserveRawBodyCursorSequence(context.Context, store.RawBodyCursorRecord, uint64) (uint64, error)
}

// RawBodyCursorAdapter persists OTel watcher cursors without absolute paths.
type RawBodyCursorAdapter struct{ repository RawBodyCursorRepository }

func NewRawBodyCursorStore(repository RawBodyCursorRepository) (*RawBodyCursorAdapter, error) {
	if repository == nil {
		return nil, errors.New("raw body cursor repository is required")
	}
	return &RawBodyCursorAdapter{repository: repository}, nil
}

func (adapter *RawBodyCursorAdapter) Contains(ctx context.Context, cursor otel.RawBodyCursor) (bool, error) {
	if err := contextError(ctx); err != nil {
		return false, err
	}
	record, err := rawBodyCursorRecord(cursor)
	if err != nil {
		return false, err
	}
	persisted, found, err := adapter.repository.LoadRawBodyCursor(ctx, record.PathHash)
	if err != nil || !found {
		return false, err
	}
	return persisted.Committed && sameRuntimeRawBodyCursor(persisted, record), nil
}

func (adapter *RawBodyCursorAdapter) Save(ctx context.Context, cursor otel.RawBodyCursor) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	record, err := rawBodyCursorRecord(cursor)
	if err != nil {
		return err
	}
	return adapter.repository.SaveRawBodyCursor(ctx, record)
}

func (adapter *RawBodyCursorAdapter) LoadSequence(ctx context.Context, cursor otel.RawBodyCursor) (uint64, bool, error) {
	if err := contextError(ctx); err != nil {
		return 0, false, err
	}
	record, err := rawBodyCursorRecord(cursor)
	if err != nil {
		return 0, false, err
	}
	persisted, found, err := adapter.repository.LoadRawBodyCursor(ctx, record.PathHash)
	if err != nil || !found || !sameRuntimeRawBodyCursor(persisted, record) || persisted.Sequence == 0 {
		return 0, false, err
	}
	if _, err := usage.CheckedSequence(persisted.Sequence); err != nil {
		return 0, false, err
	}
	return persisted.Sequence, true, nil
}

func (adapter *RawBodyCursorAdapter) ReserveSequence(ctx context.Context, cursor otel.RawBodyCursor,
	candidate uint64) (uint64, error) {
	if err := contextError(ctx); err != nil {
		return 0, err
	}
	if candidate == 0 {
		return 0, errors.New("raw body cursor sequence must be positive")
	}
	if _, err := usage.CheckedSequence(candidate); err != nil {
		return 0, err
	}
	record, err := rawBodyCursorRecord(cursor)
	if err != nil {
		return 0, err
	}
	sequence, err := adapter.repository.ReserveRawBodyCursorSequence(ctx, record, candidate)
	if err != nil {
		return 0, err
	}
	if sequence == 0 {
		return 0, errors.New("raw body cursor repository returned zero sequence")
	}
	if _, err := usage.CheckedSequence(sequence); err != nil {
		return 0, err
	}
	return sequence, nil
}

func rawBodyCursorRecord(cursor otel.RawBodyCursor) (store.RawBodyCursorRecord, error) {
	clean := filepath.Clean(cursor.Path)
	if cursor.Path == "" || !filepath.IsAbs(cursor.Path) || cursor.Path != clean {
		return store.RawBodyCursorRecord{}, errors.New("raw body cursor path must be clean and absolute")
	}
	if !canonicalPrefixedSHA256(cursor.Identity) {
		return store.RawBodyCursorRecord{}, errors.New("raw body cursor identity must be canonical SHA-256")
	}
	if cursor.Size < 0 || cursor.Size > otel.DefaultRawBodyMaxFileSize {
		return store.RawBodyCursorRecord{}, fmt.Errorf("raw body cursor size must be between 0 and %d", otel.DefaultRawBodyMaxFileSize)
	}
	if !canonicalSHA256(cursor.SHA256) {
		return store.RawBodyCursorRecord{}, errors.New("raw body cursor content SHA-256 is invalid")
	}
	digest := sha256.Sum256([]byte(clean))
	return store.RawBodyCursorRecord{
		PathHash: hex.EncodeToString(digest[:]), Identity: cursor.Identity,
		Size: cursor.Size, SHA256: cursor.SHA256,
	}, nil
}

func canonicalPrefixedSHA256(value string) bool {
	return strings.HasPrefix(value, "sha256:") && canonicalSHA256(strings.TrimPrefix(value, "sha256:"))
}

func canonicalSHA256(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	digest, err := hex.DecodeString(value)
	return err == nil && len(digest) == sha256.Size
}

func sameRuntimeRawBodyCursor(left, right store.RawBodyCursorRecord) bool {
	return left.PathHash == right.PathHash && left.Identity == right.Identity &&
		left.Size == right.Size && left.SHA256 == right.SHA256
}

var _ RawBodyCursorRepository = (*store.Store)(nil)
var _ otel.RawBodyCursorStore = (*RawBodyCursorAdapter)(nil)
