package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
)

const (
	conversionTempName = "ledger.db.tmp"
	// conversionCacheKiB 给旧库和新库各 128 MB 页缓存,只活到转换结束。
	conversionCacheKiB = 128 * 1024
	// legacySourceKey 记下账本由哪个文件转换而来,删除旧库前要核对它没再变过。
	legacySourceKey = "legacy_usage_database"
)

// ConvertLegacyUsage 把旧布局的 usage.db 转成账本:在临时文件里建好、关闭后重新打开逐行对账、
// 账本不存在时才落到正式路径。旧库只读、原样保留;已有账本或没有旧库时什么都不做。
// 耗时随历史数据增长,只能在可取消的后台启动里调用;中途失败或取消不留半成品,下次从头再来。
func ConvertLegacyUsage(ctx context.Context) error {
	if pending, err := LegacyConversionPending(); err != nil || !pending {
		return err
	}
	if empty, err := legacyDatabaseEmpty(ctx); err != nil || empty {
		return err
	}
	err := buildConvertedLedger(ctx)
	if err == nil {
		err = publishConvertedLedger()
	}
	if err != nil {
		return fmt.Errorf("convert usage database: %w", errors.Join(err, removeConversionFiles()))
	}
	return nil
}

// publishConvertedLedger 把对过账的账本落到正式路径。先清掉空的账本文件和上一个账本留下的日志:SQLite 只认
// 文件名,会把那份日志重放进新文件;在空库旁边它自己也会丢弃这种日志。
func publishConvertedLedger() error {
	if ledger, err := usageFileBytes(appdata.UsageDatabasePath()); err != nil || ledger > 0 {
		return errors.Join(err, fs.ErrExist)
	}
	name := filepath.Base(appdata.UsageDatabasePath())
	if err := removeUsageFiles(name, name+"-wal", name+"-shm", name+"-journal"); err != nil {
		return err
	}
	return appdata.PublishUsageAtomicNoReplace(conversionTempName, name)
}

func removeConversionFiles() error {
	return removeUsageFiles(conversionTempName, conversionTempName+"-journal")
}

// removeUsageFiles 依次删除用量目录下的文件,本来就不在的不算失败。有一个删不掉就停下:
// 不能留着数据库却删了它的日志。
func removeUsageFiles(names ...string) error {
	for _, name := range names {
		if err := appdata.SecureRemove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", name, err)
		}
	}
	return nil
}

func buildConvertedLedger(ctx context.Context) error {
	if err := removeConversionFiles(); err != nil {
		return err
	}
	file, err := appdata.SecureOpenFile(conversionTempName, os.O_RDWR|os.O_CREATE|os.O_EXCL, appdata.UsageFileMode())
	if err != nil {
		return fmt.Errorf("create converted usage database: %w", err)
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := writeConvertedLedger(ctx); err != nil {
		return err
	}
	return inspectConvertedLedger(ctx)
}

func writeConvertedLedger(ctx context.Context) error {
	source, err := currentLegacySource()
	if err != nil {
		return err
	}
	db, err := openConversion(ctx, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := embeddedLedgerSchema.apply(ctx, db); err != nil {
		return err
	}
	if err := copyLegacyRows(ctx, db, source); err != nil {
		return err
	}
	// 事实按旧库的写入顺序落盘,重排一遍才是紧凑的体积。
	for _, statement := range []string{"DETACH DATABASE legacy", "VACUUM"} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("compact converted usage database: %w", err)
		}
	}
	return db.Close()
}

func copyLegacyRows(ctx context.Context, db *sql.DB, source legacySource) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage conversion: %w", err)
	}
	defer tx.Rollback()
	for _, step := range append(legacyFactSteps(), legacyStateSteps()...) {
		if _, err := tx.ExecContext(ctx, step.statement); err != nil {
			return fmt.Errorf("copy %s: %w", step.name, err)
		}
	}
	if err := convertLegacyCursors(ctx, tx); err != nil {
		return err
	}
	source.ConvertedAt = nowUTC()
	encoded, err := json.Marshal(source)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json,revision,updated_at) VALUES (?,?,1,?)`,
		legacySourceKey, string(encoded), timestamp(source.ConvertedAt)); err != nil {
		return fmt.Errorf("record usage conversion source: %w", err)
	}
	return tx.Commit()
}

func inspectConvertedLedger(ctx context.Context) error {
	db, err := openConversion(ctx, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := verifyConvertedFacts(ctx, db); err != nil {
		return err
	}
	return db.Close()
}

// openConversion 打开临时账本并挂上只读的旧库。挂载是连接级的,所以只留一个连接。
func openConversion(ctx context.Context, mode string) (*sql.DB, error) {
	if err := registerConversionFunctions(); err != nil {
		return nil, err
	}
	temporary := filepath.Join(appdata.UsageDataRootPath(), conversionTempName)
	db, err := sql.Open("sqlite", sqliteDSN(canonicalDatabasePath(temporary))+"&mode="+mode)
	if err != nil {
		return nil, fmt.Errorf("open converted usage database: %w", err)
	}
	db.SetMaxOpenConns(1)
	legacy := canonicalDatabasePath(appdata.UsageLegacyDatabasePath())
	cache := fmt.Sprintf("PRAGMA cache_size=-%d; PRAGMA legacy.cache_size=-%d", conversionCacheKiB, conversionCacheKiB)
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS legacy; "+cache, sqliteFileURI(legacy)+"?mode=ro"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("attach legacy usage database: %w", err)
	}
	if err := exposeLegacyAttempts(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
