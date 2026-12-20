// Package store persists local usage facts in an owner-only SQLite database.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

const sqliteBusyTimeoutMS = 5000

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store owns the local usage database connection pool.
type Store struct {
	db        *sql.DB
	path      string
	publisher artifactPublisher
	reconcile func(context.Context, *sql.DB) (ReconcileReport, error)
	// lifetime 在关停一开始(CancelBackgroundWork)取消,Close 开头再兜底一次。
	// 后台启动维护与首次建桶缓存都从它派生:一个扫盘、一个 O(全库),
	// 应用关停都不能等它们自己跑完。
	lifetime       context.Context
	cancelLifetime context.CancelFunc
	// 后台启动维护：blob CAS 对账扫 2.6GB+ 盘,每次启动都会打满 30s 预算。
	// 同步挡在 Open 里会让首个查询超时(进程内运行时下用户直接看到报错),
	// 因此改为后台执行;Close 先取消再等待,避免关库竞争。
	maintenanceDone chan struct{}
	discoveryWake   chan struct{}
	discoveryDone   chan struct{}
}

// Open prepares a private SQLite WAL database and applies all migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("usage database path is empty")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve usage database path: %w", err)
	}
	absolute = canonicalDatabasePath(absolute)
	if err := prepareSQLitePath(absolute); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteDSN(absolute))
	if err != nil {
		return nil, fmt.Errorf("open usage database: %w", err)
	}
	blobs := NewBlobStore()
	store := &Store{db: db, path: absolute, publisher: blobs, reconcile: blobs.Reconcile}
	if err := store.initialize(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.loadShreddedArtifactRegistry(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	store.startBackgroundMaintenance()
	return store, nil
}

func (store *Store) startBackgroundMaintenance() {
	store.lifetime, store.cancelLifetime = context.WithCancel(context.Background())
	done := make(chan struct{})
	store.maintenanceDone = done
	store.startDiscoveryMaintenance()
	go func() {
		defer close(done)
		store.recoverMaintenanceOnOpen(store.lifetime)
	}()
}

func canonicalDatabasePath(path string) string {
	if runtime.GOOS != "darwin" {
		return path
	}
	for _, root := range []string{"/var", "/tmp", "/etc"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return "/private" + path
		}
	}
	return path
}

func (store *Store) initialize(ctx context.Context) error {
	if err := store.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping usage database: %w", err)
	}
	var mode string
	if err := store.db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return fmt.Errorf("enable usage WAL: %w", err)
	}
	if strings.ToLower(mode) != "wal" {
		return fmt.Errorf("enable usage WAL: got %q", mode)
	}
	if err := store.migrate(ctx); err != nil {
		return err
	}
	if err := store.factsOnlyPruneFinalize(ctx); err != nil {
		return err
	}
	if err := store.vacuumIfBloated(ctx); err != nil {
		return err
	}
	return secureSQLiteFiles(store.path)
}

// factsOnlyPruneFinalize 是 011 迁移的收尾:内容表删除经触发器给 FTS 倒排追加
// 了同体量的墓碑,这里对两张 FTS 整表 'delete-all' 复位并落一次性标记。
// 特殊命令与条件标记没法写进纯 SQL 迁移(迁移每次启动重放),故收尾在 Go 侧。
func (store *Store) factsOnlyPruneFinalize(ctx context.Context) error {
	var done bool
	if err := store.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM facts_only_prune_done)`).Scan(&done); err != nil {
		return fmt.Errorf("read facts-only prune marker: %w", err)
	}
	if done {
		return nil
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin facts-only prune finalize: %w", err)
	}
	for _, statement := range []string{
		`INSERT INTO usage_origin_fts(usage_origin_fts) VALUES('delete-all')`,
		`INSERT INTO usage_fts(usage_fts) VALUES('delete-all')`,
		`INSERT INTO facts_only_prune_done(done) VALUES (1)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("finalize facts-only prune: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit facts-only prune finalize: %w", err)
	}
	return nil
}

// vacuumIfBloated 在空闲页占比超过 1/5 时整库 VACUUM 回收文件体积。
// 011 迁移清掉证据/搜索层后,存量库有约七成页面进入 freelist——不 VACUUM
// 文件不会缩小。用 WithoutCancel:启动 ctx 可能带短超时,而大库回收要分钟级;
// 中断也安全(VACUUM 事务性,进程被杀只是放弃本次)。
func (store *Store) vacuumIfBloated(ctx context.Context) error {
	var pageCount, freeCount int64
	if err := store.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount); err != nil {
		return fmt.Errorf("read usage page count: %w", err)
	}
	if err := store.db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&freeCount); err != nil {
		return fmt.Errorf("read usage freelist: %w", err)
	}
	if pageCount == 0 || freeCount*5 < pageCount {
		return nil
	}
	if _, err := store.db.ExecContext(context.WithoutCancel(ctx), "VACUUM"); err != nil {
		return fmt.Errorf("vacuum usage database: %w", err)
	}
	return nil
}

func (store *Store) migrate(ctx context.Context) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage migration: %w", err)
	}
	paths, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("list usage migrations: %w", err)
	}
	for _, path := range paths {
		schema, readErr := migrationFiles.ReadFile(path)
		if readErr != nil {
			_ = tx.Rollback()
			return fmt.Errorf("read usage migration %s: %w", path, readErr)
		}
		if _, execErr := tx.ExecContext(ctx, string(schema)); execErr != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply usage migration %s: %w", path, execErr)
		}
		if followUp := migrationFollowUps[path]; followUp != nil {
			if err := followUp(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("apply usage migration %s: %w", path, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage migration: %w", err)
	}
	return nil
}

func sqliteDSN(path string) string {
	dsn := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	query := dsn.Query()
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", sqliteBusyTimeoutMS))
	query.Add("_pragma", "synchronous(NORMAL)")
	// 写事务必须 BEGIN IMMEDIATE。延迟事务先取读快照、之后升级为写时若发现别人已提交,
	// SQLite 立即返回 SQLITE_BUSY_SNAPSHOT(517),busy_timeout 对它完全无效 —— 真机上
	// 整轮扫描就是这样 state=failed 停在 1405/7440 的。开事务即取写锁没有升级窗口,
	// 冲突退化成 busy_timeout 等待。
	// 只影响写:驱动对 opts.ReadOnly 跳过 immediate(modernc tx.go:23),而 dashboard.go
	// 与 query_snapshot.go 的读路径都已显式声明 ReadOnly,仍走 WAL 快照读、不被写者阻塞。
	query.Add("_txlock", "immediate")
	dsn.RawQuery = query.Encode()
	return dsn.String()
}

// Close releases the database connection pool.
func (store *Store) Close() error {
	if store == nil || store.db == nil {
		return nil
	}
	store.CancelBackgroundWork()
	if store.maintenanceDone != nil {
		<-store.maintenanceDone
	}
	if store.discoveryDone != nil {
		<-store.discoveryDone
	}
	return store.db.Close()
}

// CancelBackgroundWork 取消 lifetime,叫停后台启动维护与首次建桶,但不关库:
// 应用关停一开始就调用,后面的关停步骤(写扫描结果等)不必排在 O(全库) 的构建后面。
// Close 也会调用它;重复调用无害。
func (store *Store) CancelBackgroundWork() {
	if store != nil && store.cancelLifetime != nil {
		store.cancelLifetime()
	}
}

// AwaitStartupMaintenance blocks until background startup maintenance finishes.
// Production callers never need it (queries are safe concurrently); tests that
// assert on Open-triggered recovery call it right after Open.
func (store *Store) AwaitStartupMaintenance() {
	if store != nil && store.maintenanceDone != nil {
		<-store.maintenanceDone
	}
}
