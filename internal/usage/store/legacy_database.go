package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"cursor/internal/appdata"
)

// legacySource 是旧库主文件与 WAL 的指纹。WAL 会原地复用,大小不变也可能换了内容,所以同样记修改时间;
// 空的 WAL 没有内容,只读打开旧库也会建出一个,不记。
type legacySource struct {
	SizeBytes     int64     `json:"sizeBytes"`
	ModifiedAt    time.Time `json:"modifiedAt"`
	WALBytes      int64     `json:"walBytes"`
	WALModifiedAt time.Time `json:"walModifiedAt"`
	ConvertedAt   time.Time `json:"convertedAt"`
}

// covers 报告磁盘上剩下的文件是否都是转换时对过账的那些。主文件已经不在说明上次删到一半,只看剩下的日志。
func (source legacySource) covers(current legacySource) bool {
	sameLog := source.WALBytes == current.WALBytes && source.WALModifiedAt.Equal(current.WALModifiedAt)
	if current.SizeBytes == 0 {
		return sameLog || current.WALBytes == 0
	}
	return sameLog && source.SizeBytes == current.SizeBytes && source.ModifiedAt.Equal(current.ModifiedAt)
}

// currentLegacySource 读出旧库此刻的指纹;不存在的文件记为零值。
func currentLegacySource() (legacySource, error) {
	var source legacySource
	for _, file := range []struct {
		suffix   string
		bytes    *int64
		modified *time.Time
	}{{"", &source.SizeBytes, &source.ModifiedAt}, {"-wal", &source.WALBytes, &source.WALModifiedAt}} {
		info, err := os.Lstat(appdata.UsageLegacyDatabasePath() + file.suffix)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return legacySource{}, fmt.Errorf("inspect legacy usage database%s: %w", file.suffix, err)
		}
		if err == nil && info.Size() > 0 {
			*file.bytes, *file.modified = info.Size(), info.ModTime().UTC()
		}
	}
	return source, nil
}

// LegacyConversionPending 报告是否只有旧布局的库、还没有账本。空文件是建库时被杀留下的,里面没有记录,
// 等同于没有。
func LegacyConversionPending() (bool, error) {
	if ledger, err := usageFileBytes(appdata.UsageDatabasePath()); err != nil || ledger > 0 {
		return false, err
	}
	legacy, err := usageFileBytes(appdata.UsageLegacyDatabasePath())
	return legacy > 0, err
}

// usageFileBytes 返回文件大小,不存在时为 0。只看目录项、不打开文件:同一进程里关掉数据库文件的
// 任何一个句柄,都会让 SQLite 持有的文件锁失效。
func usageFileBytes(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("inspect usage database file: %w", err)
	}
	return info.Size(), nil
}

// legacyDatabaseEmpty 报告旧库是否连表都没有:旧版本第一次建库时被杀,就会留下这样的文件。
func legacyDatabaseEmpty(ctx context.Context) (bool, error) {
	db, err := sql.Open("sqlite", sqliteDSN(canonicalDatabasePath(appdata.UsageLegacyDatabasePath()))+"&mode=ro")
	if err != nil {
		return false, fmt.Errorf("open legacy usage database: %w", err)
	}
	defer db.Close()
	var created bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='sessions')").Scan(&created); err != nil {
		return false, fmt.Errorf("inspect legacy usage database: %w", err)
	}
	return !created, nil
}

// exposeLegacyAttempts 给旧库的 attempt 表套一层临时视图。2026-10 之前的库没有 cost_source 列,补成空来源,
// 读取方把它当精选价;旧库自身一个字节都不改。
func exposeLegacyAttempts(ctx context.Context, db *sql.DB) error {
	var present bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('network_attempts','legacy')
		WHERE name='cost_source')`).Scan(&present); err != nil {
		return fmt.Errorf("inspect legacy attempts: %w", err)
	}
	columns := "*"
	if !present {
		columns = "*,'' AS cost_source"
	}
	if _, err := db.ExecContext(ctx, "CREATE TEMP VIEW legacy_attempts AS SELECT "+columns+
		" FROM legacy.network_attempts"); err != nil {
		return fmt.Errorf("expose legacy attempts: %w", err)
	}
	return nil
}
