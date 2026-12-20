package app

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/store"
)

// createLegacyUsageDatabase 在当前主目录里建一份旧布局的库,表结构取自 store 包冻结的夹具。
func createLegacyUsageDatabase(t *testing.T) {
	t.Helper()
	if err := errors.Join(appdata.EnsureAssistantHome(), appdata.EnsureUsageSubdir(".")); err != nil {
		t.Fatal(err)
	}
	layout, err := os.ReadFile(filepath.Join("..", "usage", "store", "testdata", "legacy_usage.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", appdata.UsageLegacyDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(string(layout))
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
}

func requireNoLedger(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(appdata.UsageDatabasePath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ledger should not exist: %v", err)
	}
}

func TestOpenUsageLedgerConvertsLegacyDatabaseFirst(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	createLegacyUsageDatabase(t)
	database, err := openUsageLedger(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if pending, err := store.LegacyConversionPending(); err != nil || pending {
		t.Fatalf("conversion still pending = %v, %v", pending, err)
	}
	// 只有从旧库转换来的账本才会报出它的占用;直接新建的空账本报 0。
	if health, err := database.GetHealth(context.Background()); err != nil || health.Storage.LegacyDatabaseBytes == 0 {
		t.Fatalf("ledger was not converted from the old database: %#v, %v", health.Storage, err)
	}
	// 锁只护住转换;运行时启动时还要再取一次。
	leader, err := agent.AcquireLeader()
	if err != nil {
		t.Fatalf("conversion kept the leader lock: %v", err)
	}
	if err := leader.Release(); err != nil {
		t.Fatal(err)
	}
}

// 转换期间用户多半就停在用量页上等,汇总也要先建好:留给第一次查询去建,页面会空着等上好几秒。
func TestOpenUsageLedgerBuildsTheBucketCacheAfterConversion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const zone = "Asia/Tokyo"
	t.Setenv("TZ", zone)
	createLegacyUsageDatabase(t)
	database, err := openUsageLedger(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	reader, err := sql.Open("sqlite", appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var built bool
	if err := reader.QueryRow("SELECT EXISTS(SELECT 1 FROM bucket_cache_timezones WHERE timezone=?)", zone).Scan(&built); err != nil || !built {
		t.Fatalf("bucket cache built = %v, %v", built, err)
	}
}

// 旧版本的进程还在写旧库时不转换,否则它之后写进去的记录账本里没有。
func TestOpenUsageLedgerWaitsForTheRunningWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	createLegacyUsageDatabase(t)
	leader, err := agent.AcquireLeader()
	if err != nil {
		t.Fatal(err)
	}
	defer leader.Release()
	if _, err := openUsageLedger(context.Background(), appdata.UsageDatabasePath()); !errors.Is(err, agent.ErrLeaderAlreadyRunning) {
		t.Fatalf("open with a running writer = %v", err)
	}
	requireNoLedger(t)
}

// 转换失败时不能退回去建一个空账本:那会让历史看起来全没了,下次启动也不再转换。
func TestOpenUsageLedgerNeverStartsEmptyAfterFailedConversion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := errors.Join(appdata.EnsureAssistantHome(), appdata.EnsureUsageSubdir(".")); err != nil {
		t.Fatal(err)
	}
	damaged := []byte("this is not a database, but it may still hold the user's history")
	if err := os.WriteFile(appdata.UsageLegacyDatabasePath(), damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if database, err := openUsageLedger(context.Background(), appdata.UsageDatabasePath()); err == nil {
		_ = database.Close()
		t.Fatal("opened a ledger although the conversion failed")
	}
	requireNoLedger(t)
	if pending, err := store.LegacyConversionPending(); err != nil || !pending {
		t.Fatalf("conversion pending = %v, %v; want a retry on the next start", pending, err)
	}
}

// 转换比一次调用的预算长:期间立即说明在转换,而不是让界面干等到超时。账本发布之后还要建汇总,那几秒也算在内。
func TestUsageCallsReportConversionWithoutWaiting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	createLegacyUsageDatabase(t)
	convert, converted, release := make(chan struct{}), make(chan error, 1), make(chan struct{})
	holder := newInProcessUsageRuntime(func(ctx context.Context) (*agent.InProcess, error) {
		select {
		case <-convert:
			converted <- store.ConvertLegacyUsage(ctx)
			<-release
		case <-ctx.Done():
		}
		return nil, errors.New("stopped")
	})
	holder.Start(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(func() { close(release); _ = holder.Shutdown(ctx) })
	requireConverting := func(stage string) {
		_, err := newInProcessUsageClient(holder).GetHealth(ctx)
		var unavailable *agent.UnavailableError
		if !errors.As(err, &unavailable) || !errors.Is(unavailable.Cause, agent.ErrConverting) {
			t.Fatalf("health %s = %v", stage, err)
		}
	}
	requireConverting("during conversion")
	close(convert)
	if err := <-converted; err != nil {
		t.Fatal(err)
	}
	requireConverting("while the summaries are built")
}
