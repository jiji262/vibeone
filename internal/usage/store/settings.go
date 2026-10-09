package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"cursor/internal/usage"
)

const usageSettingsKey = "usage"

var ErrSettingsConflict = errors.New("usage settings revision conflict")

type SettingsSnapshot struct {
	Settings usage.Settings
	Revision uint64
	Exists   bool
}

func (store *Store) LoadSettings(ctx context.Context) (SettingsSnapshot, error) {
	// 两行在同一个读事务里取,看到的是同一次写入的结果。
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SettingsSnapshot{}, fmt.Errorf("load usage settings: %w", err)
	}
	defer tx.Rollback()
	var encoded string
	var revision uint64
	err = tx.QueryRowContext(ctx, `SELECT value_json,revision FROM settings WHERE key=?`,
		usageSettingsKey).Scan(&encoded, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return SettingsSnapshot{Settings: usage.DefaultSettings()}, nil
	}
	if err != nil {
		return SettingsSnapshot{}, fmt.Errorf("load usage settings: %w", err)
	}
	var settings usage.Settings
	if err := json.Unmarshal([]byte(encoded), &settings); err != nil {
		return SettingsSnapshot{}, fmt.Errorf("decode usage settings: %w", err)
	}
	if err := loadCommunityAutoUpdateTx(ctx, tx, &settings); err != nil {
		return SettingsSnapshot{}, err
	}
	return SettingsSnapshot{Settings: settings, Revision: revision, Exists: true}, nil
}

func (store *Store) CompareAndSwapSettings(ctx context.Context, revision uint64, settings usage.Settings) error {
	if err := usage.NormalizeSettings(&settings); err != nil {
		return err
	}
	encoded, err := encodePersistedSettings(settings)
	if err != nil {
		return fmt.Errorf("encode usage settings: %w", err)
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changed, err := compareAndSwapSettingsTx(ctx, tx, revision, string(encoded), settings)
	if err != nil {
		return err
	}
	if !changed {
		return ErrSettingsConflict
	}
	if err := writeCommunityAutoUpdateTx(ctx, tx, settings); err != nil {
		return err
	}
	if _, err := AppendEventTx(ctx, tx, "usage:updated", map[string]string{"reason": "settings"}); err != nil {
		return err
	}
	return tx.Commit()
}

func compareAndSwapSettingsTx(ctx context.Context, tx *sql.Tx, revision uint64,
	encoded string, settings usage.Settings) (bool, error) {
	if revision == 0 {
		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings
			(key,value_json,revision,updated_at) VALUES (?,?,1,?)`, usageSettingsKey, encoded, timestamp(settings.UpdatedAt))
		if err != nil {
			return false, fmt.Errorf("create usage settings: %w", err)
		}
		count, _ := result.RowsAffected()
		return count == 1, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE settings SET value_json=?,revision=revision+1,updated_at=?
		WHERE key=? AND revision=?`, encoded, timestamp(settings.UpdatedAt), usageSettingsKey, revision)
	if err != nil {
		return false, fmt.Errorf("update usage settings: %w", err)
	}
	count, _ := result.RowsAffected()
	return count == 1, nil
}
