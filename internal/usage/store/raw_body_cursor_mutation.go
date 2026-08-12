package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// SaveRawBodyCursor commits a dedupe cursor while retaining its sequence lease.
func (store *Store) SaveRawBodyCursor(ctx context.Context, record RawBodyCursorRecord) error {
	if err := validateRawBodyMutationInput(ctx, record); err != nil {
		return err
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	return store.commitRawBodyCursorLocked(ctx, record)
}

// ReserveRawBodyCursorSequence atomically returns the first lease for one cursor.
func (store *Store) ReserveRawBodyCursorSequence(ctx context.Context, record RawBodyCursorRecord,
	candidate uint64) (uint64, error) {
	if err := validateRawBodyMutationInput(ctx, record); err != nil {
		return 0, err
	}
	if candidate == 0 || candidate > math.MaxInt64 {
		return 0, errors.New("raw body cursor sequence is outside SQLite range")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return 0, err
	}
	defer usageMutationMu.Unlock()
	return store.reserveRawBodySequenceLocked(ctx, record, candidate)
}

func (store *Store) commitRawBodyCursorLocked(ctx context.Context, record RawBodyCursorRecord) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, revision, exists, err := loadRawBodyCursorTx(ctx, tx, record.PathHash)
	if err != nil {
		return err
	}
	record.Committed = true
	if exists {
		if !sameRawBodyCursor(current, record) {
			return ErrSettingsConflict
		}
		record.Sequence = current.Sequence
	}
	return writeRawBodyCursorTx(ctx, tx, record, revision, exists)
}

func (store *Store) reserveRawBodySequenceLocked(ctx context.Context, record RawBodyCursorRecord,
	candidate uint64) (uint64, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	record.Sequence = candidate
	inserted, err := insertRawBodySequenceLease(ctx, tx, record)
	if err != nil {
		return 0, err
	}
	if inserted {
		return candidate, nil
	}
	current, revision, exists, err := loadRawBodyCursorTx(ctx, tx, record.PathHash)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrSettingsConflict
	}
	if exists && sameRawBodyCursor(current, record) && current.Sequence != 0 {
		return current.Sequence, nil
	}
	if sameRawBodyCursor(current, record) {
		record.Committed = current.Committed
	}
	if err := writeRawBodyCursorTx(ctx, tx, record, revision, true); err != nil {
		return 0, err
	}
	return candidate, nil
}

func insertRawBodySequenceLease(ctx context.Context, tx *sql.Tx, record RawBodyCursorRecord) (bool, error) {
	encoded, err := json.Marshal(record)
	if err != nil {
		return false, fmt.Errorf("encode raw body cursor: %w", err)
	}
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings
		(key,value_json,revision,updated_at) VALUES (?,?,1,?)`, rawBodyCursorKey(record.PathHash),
		string(encoded), timestamp(nowUTC()))
	changed, err := rawBodyCursorResultChanged(result, err)
	if err != nil || !changed {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func loadRawBodyCursorTx(ctx context.Context, tx *sql.Tx, pathHash string) (RawBodyCursorRecord, uint64, bool, error) {
	var encoded string
	var revision uint64
	err := tx.QueryRowContext(ctx, `SELECT value_json,revision FROM settings WHERE key=?`,
		rawBodyCursorKey(pathHash)).Scan(&encoded, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return RawBodyCursorRecord{}, 0, false, nil
	}
	if err != nil {
		return RawBodyCursorRecord{}, 0, false, fmt.Errorf("load raw body cursor revision: %w", err)
	}
	record, err := decodeRawBodyCursor(encoded)
	if err != nil {
		return RawBodyCursorRecord{}, 0, false, err
	}
	if record.PathHash != pathHash {
		return RawBodyCursorRecord{}, 0, false, errors.New("raw body cursor path hash mismatch")
	}
	return record, revision, true, nil
}

func writeRawBodyCursorTx(ctx context.Context, tx *sql.Tx, record RawBodyCursorRecord,
	revision uint64, exists bool) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode raw body cursor: %w", err)
	}
	key, updatedAt := rawBodyCursorKey(record.PathHash), timestamp(nowUTC())
	var result sql.Result
	if !exists {
		result, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings
			(key,value_json,revision,updated_at) VALUES (?,?,1,?)`, key, string(encoded), updatedAt)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE settings SET value_json=?,revision=revision+1,updated_at=?
			WHERE key=? AND revision=?`, string(encoded), updatedAt, key, revision)
	}
	changed, err := rawBodyCursorResultChanged(result, err)
	if err != nil {
		return err
	}
	if !changed {
		return ErrSettingsConflict
	}
	return tx.Commit()
}

func rawBodyCursorResultChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, fmt.Errorf("save raw body cursor: %w", err)
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func validateRawBodyMutationInput(ctx context.Context, record RawBodyCursorRecord) error {
	if err := validateStoreContext(ctx); err != nil {
		return err
	}
	if record.Sequence != 0 || record.Committed {
		return errors.New("raw body cursor mutation input contains persistence state")
	}
	return validateRawBodyCursorRecord(record)
}
