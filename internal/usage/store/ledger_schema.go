package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
)

//go:embed ledger/*.sql
var ledgerFiles embed.FS

// ledgerApplicationID 是写进库文件头的 "VBUL",用来把账本和旧布局的用量库分开。
const ledgerApplicationID = 0x5642554C

var (
	// ErrNewerUsageDatabase 表示库由更新的版本写出,本版本不认识它的结构。
	ErrNewerUsageDatabase = errors.New("usage database was written by a newer version")
	// ErrLegacyUsageDatabase 表示库还是旧布局,要先转换成账本。
	ErrLegacyUsageDatabase = errors.New("usage database still uses the legacy layout")
)

var embeddedLedgerSchema = ledgerSchema{ledgerFiles}

// ledgerSchema 是按文件名排序的建表脚本;user_version 记录已执行到第几个。
// 账本是调用记录的唯一副本,升级只补缺的脚本,不重放已执行过的。
type ledgerSchema struct{ files fs.FS }

type ledgerHeader struct{ applicationID, version, objects int }

// readLedgerHeader 用一条语句读完:分开读时,别的进程正好在中间建好库,就会拼出一个不存在的状态。
func readLedgerHeader(ctx context.Context, db sqlQueryer) (ledgerHeader, error) {
	var header ledgerHeader
	err := db.QueryRowContext(ctx, `SELECT (SELECT application_id FROM pragma_application_id),
		(SELECT user_version FROM pragma_user_version), (SELECT COUNT(*) FROM sqlite_schema)`).
		Scan(&header.applicationID, &header.version, &header.objects)
	if err != nil {
		return header, fmt.Errorf("read usage database header: %w", err)
	}
	return header, nil
}

func (schema ledgerSchema) names() ([]string, error) {
	names, err := fs.Glob(schema.files, "ledger/*.sql")
	if err != nil {
		return nil, fmt.Errorf("list usage schema files: %w", err)
	}
	return names, nil
}

// pending 返回还没执行的脚本;不认识的库一律拒绝,由调用方决定怎么办。
func (schema ledgerSchema) pending(ctx context.Context, db sqlQueryer) ([]string, error) {
	header, err := readLedgerHeader(ctx, db)
	if err != nil {
		return nil, err
	}
	names, err := schema.names()
	if err != nil || header == (ledgerHeader{}) {
		return names, err
	}
	if header.applicationID != ledgerApplicationID {
		return nil, ErrLegacyUsageDatabase
	}
	if header.version < 0 || header.version > len(names) {
		return nil, fmt.Errorf("%w: version %d, supported %d", ErrNewerUsageDatabase, header.version, len(names))
	}
	return names[header.version:], nil
}

func (schema ledgerSchema) apply(ctx context.Context, db *sql.DB) error {
	if pending, err := schema.pending(ctx, db); err != nil || len(pending) == 0 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage schema upgrade: %w", err)
	}
	defer tx.Rollback()
	// 拿到写锁后再认一次:等锁期间,另一个进程可能已经把库建好了。
	pending, err := schema.pending(ctx, tx)
	if err != nil || len(pending) == 0 {
		return err
	}
	for _, name := range pending {
		if err := schema.run(ctx, tx, name); err != nil {
			return err
		}
	}
	if err := schema.stamp(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage schema upgrade: %w", err)
	}
	return nil
}

func (schema ledgerSchema) run(ctx context.Context, tx *sql.Tx, name string) error {
	statements, err := fs.ReadFile(schema.files, name)
	if err != nil {
		return fmt.Errorf("read usage schema %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, string(statements)); err != nil {
		return fmt.Errorf("apply usage schema %s: %w", name, err)
	}
	return nil
}

// stamp 记下脚本已全部执行。两个标识都在文件头里,随事务一起生效或回滚;PRAGMA 不接受绑定参数。
func (schema ledgerSchema) stamp(ctx context.Context, tx *sql.Tx) error {
	names, err := schema.names()
	if err != nil {
		return err
	}
	statement := fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=%d", ledgerApplicationID, len(names))
	if _, err := tx.ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("stamp usage schema: %w", err)
	}
	return nil
}
