package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

// RemoveLegacyDatabase 删除账本的转换来源,只在用户确认后调用。只删转换时对过账的那个文件:
// 指纹变了说明旧版本又写过它,拒绝并原样保留。
func (store *Store) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	size, _, err := legacyDatabaseState(ctx, store.db, store.path)
	if err != nil {
		return usage.LegacyDatabaseRemoval{}, err
	}
	// 旧库一删,账本就是唯一的一份,先确认它自己没有损坏。
	if err := verifyLedgerStructure(ctx, store.db); err != nil {
		return usage.LegacyDatabaseRemoval{}, fmt.Errorf("keep the old usage database: %w", err)
	}
	// 上面的核对要花时间,指纹留到动手前最后一刻再比。
	verified, err := legacyDatabaseVerified(ctx, store.db)
	if err != nil || !verified {
		return usage.LegacyDatabaseRemoval{Changed: !verified}, err
	}
	name := filepath.Base(appdata.UsageLegacyDatabasePath())
	if err := removeUsageFiles(name, name+"-wal", name+"-shm"); err != nil {
		return usage.LegacyDatabaseRemoval{}, fmt.Errorf("remove legacy usage database: %w", err)
	}
	return usage.LegacyDatabaseRemoval{FreedBytes: size}, nil
}

// legacyDatabaseVerified 报告磁盘上的旧库是否还是转换时对过账的那个文件;文件已经不在也算。
func legacyDatabaseVerified(ctx context.Context, db sqlQueryer) (bool, error) {
	current, err := currentLegacySource()
	if err != nil || current == (legacySource{}) {
		return err == nil, err
	}
	converted, found, err := convertedLegacySource(ctx, db)
	return found && converted.covers(current), err
}

// convertedLegacySource 读出账本由哪个文件转换而来;不是转换来的账本没有这一条。
func convertedLegacySource(ctx context.Context, db sqlQueryer) (legacySource, bool, error) {
	var encoded string
	err := db.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key=?", legacySourceKey).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return legacySource{}, false, nil
	}
	if err != nil {
		return legacySource{}, false, fmt.Errorf("read usage conversion source: %w", err)
	}
	var source legacySource
	if err := json.Unmarshal([]byte(encoded), &source); err != nil {
		return legacySource{}, false, fmt.Errorf("decode usage conversion source: %w", err)
	}
	return source, true, nil
}

// legacyDatabaseState 给出转换后留在原处、等用户确认删除的旧库占用多少、之后有没有再被写过;
// 没有这样的文件时都是零值。
func legacyDatabaseState(ctx context.Context, db sqlQueryer, path string) (int64, bool, error) {
	if !isProductionSQLitePath(path) {
		return 0, false, nil
	}
	if _, found, err := convertedLegacySource(ctx, db); err != nil || !found {
		return 0, false, err
	}
	size, err := databasePhysicalBytes(ctx, appdata.UsageLegacyDatabasePath())
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	verified, err := legacyDatabaseVerified(ctx, db)
	return size, !verified, err
}
