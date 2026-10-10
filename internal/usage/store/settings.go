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
	// usage 行与各独立行在同一个读事务里取,看到的是同一次写入的结果。
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SettingsSnapshot{}, fmt.Errorf("load usage settings: %w", err)
	}
	defer tx.Rollback()
	row, err := loadSettingsRowTx(ctx, tx)
	if err != nil {
		return SettingsSnapshot{}, err
	}
	if !row.exists {
		return SettingsSnapshot{Settings: usage.DefaultSettings()}, nil
	}
	return SettingsSnapshot{Settings: row.settings, Revision: row.revision, Exists: true}, nil
}

// storedSettingsRow 是 key="usage" 那一行的原文与解码结果(已并入独立行)。
type storedSettingsRow struct {
	encoded  string
	revision uint64
	exists   bool
	settings usage.Settings
}

func loadSettingsRowTx(ctx context.Context, tx *sql.Tx) (storedSettingsRow, error) {
	var row storedSettingsRow
	err := tx.QueryRowContext(ctx, `SELECT value_json,revision FROM settings WHERE key=?`,
		usageSettingsKey).Scan(&row.encoded, &row.revision)
	if errors.Is(err, sql.ErrNoRows) {
		return row, nil
	}
	if err != nil {
		return row, fmt.Errorf("load usage settings: %w", err)
	}
	if err := json.Unmarshal([]byte(row.encoded), &row.settings); err != nil {
		return row, fmt.Errorf("decode usage settings: %w", err)
	}
	if err := loadCommunityAutoUpdateTx(ctx, tx, &row.settings); err != nil {
		return row, err
	}
	if err := loadMainRejectedAliasesTx(ctx, tx, &row.settings); err != nil {
		return row, err
	}
	row.exists = true
	return row, nil
}

func (store *Store) CompareAndSwapSettings(ctx context.Context, revision uint64, settings usage.Settings) error {
	write, err := newSettingsWrite(revision, settings)
	if err != nil {
		return err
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
	if err := writeSettingsTx(ctx, tx, write); err != nil {
		return err
	}
	if _, err := AppendEventTx(ctx, tx, "usage:updated", map[string]string{"reason": "settings"}); err != nil {
		return err
	}
	return tx.Commit()
}

// writeSettingsTx 以 usage 行的 revision 做 CAS,成功后同事务写各独立行;冲突时什么都不写。
func writeSettingsTx(ctx context.Context, tx *sql.Tx, write settingsWrite) error {
	changed, err := compareAndSwapSettingsTx(ctx, tx, write)
	if err != nil {
		return err
	}
	if !changed {
		return ErrSettingsConflict
	}
	if err := writeCommunityAutoUpdateTx(ctx, tx, write.settings); err != nil {
		return err
	}
	return writeMainRejectedAliasesTx(ctx, tx, write)
}

func compareAndSwapSettingsTx(ctx context.Context, tx *sql.Tx, write settingsWrite) (bool, error) {
	updatedAt := timestamp(write.settings.UpdatedAt)
	if write.revision == 0 {
		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings
			(key,value_json,revision,updated_at) VALUES (?,?,1,?)`, usageSettingsKey, write.usageRow, updatedAt)
		if err != nil {
			return false, fmt.Errorf("create usage settings: %w", err)
		}
		count, _ := result.RowsAffected()
		return count == 1, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE settings SET value_json=?,revision=revision+1,updated_at=?
		WHERE key=? AND revision=?`, write.usageRow, updatedAt, usageSettingsKey, write.revision)
	if err != nil {
		return false, fmt.Errorf("update usage settings: %w", err)
	}
	count, _ := result.RowsAffected()
	return count == 1, nil
}
