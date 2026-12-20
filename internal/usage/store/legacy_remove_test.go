package store

import (
	"context"
	"database/sql/driver"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func storageHealthForTest(t *testing.T, db *Store) usage.StorageHealth {
	t.Helper()
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return health.Storage
}

func legacyDatabaseFiles() []string {
	path := appdata.UsageLegacyDatabasePath()
	return []string{path, path + "-wal", path + "-shm"}
}

func legacyBytesOnDisk() int64 {
	var total int64
	for _, path := range legacyDatabaseFiles() {
		if info, err := os.Lstat(path); err == nil {
			total += info.Size()
		}
	}
	return total
}

func TestRemoveLegacyDatabaseFreesItsFilesAndKeepsTheLedger(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	onDisk := legacyBytesOnDisk()
	if storage := storageHealthForTest(t, db); storage.LegacyDatabaseBytes != onDisk || onDisk == 0 || storage.LegacyDatabaseChanged {
		t.Fatalf("storage health = %#v, files take %d", storage, onDisk)
	}
	removal, err := db.RemoveLegacyDatabase(context.Background())
	if err != nil || removal.FreedBytes != onDisk {
		t.Fatalf("removal = %#v, %v; want %d bytes", removal, err, onDisk)
	}
	requireMissing(t, legacyDatabaseFiles()...)
	if storage := storageHealthForTest(t, db); storage.LegacyDatabaseBytes != 0 || storage.LegacyDatabaseChanged {
		t.Fatalf("storage health after the removal = %#v", storage)
	}
	if requests := rowCount(t, db, "logical_requests"); requests != 3 {
		t.Fatalf("ledger holds %d requests after the removal, want 3", requests)
	}
}

// 重复点击不报错,也不谎报释放了空间。
func TestRemoveLegacyDatabaseTwiceReportsNothingFreed(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	if _, err := db.RemoveLegacyDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || removal.FreedBytes != 0 {
		t.Fatalf("second removal = %#v, %v", removal, err)
	}
}

// 转换之后旧版本又写过旧库,里面可能有账本没有的记录:健康状态要先说明,删除要拒绝,一个文件都不碰。
func TestRemoveLegacyDatabaseRefusesOnceAnOlderVersionWroteToIt(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	older := openLegacyForTest(t)
	if _, err := older.Exec("INSERT INTO settings(key,value_json,revision,updated_at) VALUES ('later','{}',1,1)"); err != nil {
		t.Fatal(err)
	}
	if err := older.Close(); err != nil {
		t.Fatal(err)
	}
	if storage := storageHealthForTest(t, db); storage.LegacyDatabaseBytes == 0 || !storage.LegacyDatabaseChanged {
		t.Fatalf("storage health after an older version wrote = %#v", storage)
	}
	requireLegacyRemovalRefused(t, db)
}

// 账本不是由这个文件转换来的,就没有资格说它多余:不提示,也不删。
func TestLegacyDatabaseIsLeftAloneWhenTheLedgerDidNotComeFromIt(t *testing.T) {
	seedLegacyDatabase(t)
	db := openPathForTest(t, appdata.UsageDatabasePath())
	defer db.Close()
	if storage := storageHealthForTest(t, db); storage.LegacyDatabaseBytes != 0 || storage.LegacyDatabaseChanged {
		t.Fatalf("health mentions an unconverted database: %#v", storage)
	}
	requireLegacyRemovalRefused(t, db)
}

// 指纹的每一项都要起作用:大小不变时只有修改时间能看出内容变过;空日志没有内容,只读看过旧库就会留下,不算变过。
func TestRemoveLegacyDatabaseComparesModificationTimes(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	path := appdata.UsageLegacyDatabasePath()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	setModifiedAt(t, path, info.ModTime().Add(time.Second))
	requireLegacyRemovalRefused(t, db)
	setModifiedAt(t, path, info.ModTime())
	if err := os.WriteFile(path+"-wal", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	setModifiedAt(t, path+"-wal", info.ModTime().Add(time.Hour))
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || removal.FreedBytes == 0 {
		t.Fatalf("removal with an empty log = %#v, %v", removal, err)
	}
}

// registerOlderVersionWrites 注册一个读取时顺带改动旧库的函数;注册是进程级的,重复注册会报错。
var registerOlderVersionWrites = sync.OnceValue(func() error {
	return sqlite.RegisterScalarFunction("older_version_writes", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			return args[0], os.Chtimes(appdata.UsageLegacyDatabasePath(), time.Time{}, time.Unix(1, 0))
		})
})

// 核对账本要花时间,旧库的指纹必须在动手删除前的最后一刻再比:核对期间写进旧库的内容不能跟着被删。
func TestRemoveLegacyDatabaseRefusesAWriteDuringTheLedgerCheck(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	if err := registerOlderVersionWrites(); err != nil {
		t.Fatal(err)
	}
	// 核对会读到每个会话的时间区间;让这次读取顺带改动旧库。新连接才认得刚注册的函数。
	for _, statement := range []string{"ALTER TABLE session_rows RENAME TO checked_rows",
		"CREATE VIEW session_rows AS SELECT n,uid,calls,older_version_writes(calls_from) calls_from,calls_to FROM checked_rows"} {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	db.db.SetMaxIdleConns(0)
	requireLegacyRemovalRefused(t, db)
}

// 上次删到一半时主文件已经没了:剩下的日志对得上转换时的那份才清掉,来历不明的不动。
func TestRemoveLegacyDatabaseFinishesAnInterruptedRemoval(t *testing.T) {
	seedLegacyDatabase(t)
	leaveLegacyWrite(t, "INSERT INTO settings(key,value_json,revision,updated_at) VALUES ('last_write','1',1,1)")
	db := convertForTest(t)
	path := appdata.UsageLegacyDatabasePath()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	setModifiedAt(t, path+"-wal", info.ModTime().Add(time.Second))
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || !removal.Changed {
		t.Fatalf("removal of an unknown log = %#v, %v", removal, err)
	}
	if _, err := os.Lstat(path + "-wal"); err != nil {
		t.Fatalf("unknown log was deleted: %v", err)
	}
	setModifiedAt(t, path+"-wal", info.ModTime())
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || removal.Changed {
		t.Fatalf("second attempt = %#v, %v", removal, err)
	}
	requireMissing(t, legacyDatabaseFiles()...)
}

// 主文件删不掉时不能接着删它的日志:日志里有还没合并回主文件的内容。
func TestRemovingUsageFilesStopsAtTheFirstFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	blocked := filepath.Join(appdata.UsageDataRootPath(), "blocked")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked+"-wal", []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeUsageFiles("blocked", "blocked-wal"); err == nil {
		t.Fatal("removing a directory as a file succeeded")
	}
	if _, err := os.Lstat(blocked + "-wal"); err != nil {
		t.Fatalf("log was deleted while its database stayed: %v", err)
	}
}

func setModifiedAt(t *testing.T, path string, modified time.Time) {
	t.Helper()
	if err := os.Chtimes(path, time.Time{}, modified); err != nil {
		t.Fatal(err)
	}
}

func requireLegacyRemovalRefused(t *testing.T, db *Store) {
	t.Helper()
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || !removal.Changed || removal.FreedBytes != 0 {
		t.Fatalf("removal of a database that is not the converted one = %#v, %v", removal, err)
	}
	requireLegacyDatabaseKept(t)
}

func requireLegacyDatabaseKept(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(appdata.UsageLegacyDatabasePath()); err != nil {
		t.Fatalf("refused removal still deleted the database: %v", err)
	}
}

// 旧库一删,账本就是唯一的一份:账本自己有损坏时不能删。
func TestRemoveLegacyDatabaseRefusesWhileTheLedgerIsDamaged(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	damage := func(statement string) {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	damage("UPDATE session_rows SET calls=calls+1")
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err == nil {
		t.Fatalf("removed the only good copy: %#v", removal)
	}
	requireLegacyDatabaseKept(t)
	damage("UPDATE session_rows SET calls=calls-1")
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || removal.FreedBytes == 0 {
		t.Fatalf("removal with a healthy ledger = %#v, %v", removal, err)
	}
}

// 旧版本被强制退出时,最后的写入还留在 WAL 里:转换要带上它;删除前也要核对它没变过,
// WAL 会原地复用,大小不变不代表内容没变。
func TestRemoveLegacyDatabaseChecksTheLogLeftByAKilledVersion(t *testing.T) {
	seedLegacyDatabase(t)
	leaveLegacyWrite(t, "INSERT INTO settings(key,value_json,revision,updated_at) VALUES ('last_write','1',1,1)")
	log := appdata.UsageLegacyDatabasePath() + "-wal"
	db := convertForTest(t)
	var copied int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM settings WHERE key='last_write'").Scan(&copied); err != nil || copied != 1 {
		t.Fatalf("last write of the killed version: %d rows, %v", copied, err)
	}
	info, err := os.Lstat(log)
	if err != nil || info.Size() == 0 {
		t.Fatalf("conversion changed the old write-ahead log: %v, %v", info, err)
	}
	setModifiedAt(t, log, info.ModTime().Add(time.Second))
	requireLegacyRemovalRefused(t, db)
	setModifiedAt(t, log, info.ModTime())
	if removal, err := db.RemoveLegacyDatabase(context.Background()); err != nil || removal.Changed || removal.FreedBytes == 0 {
		t.Fatalf("removal with the converted log = %#v, %v", removal, err)
	}
}

// leaveLegacyWrite 执行一次写入,并把文件恢复到进程被杀那一刻的样子:内容在 WAL 里,没有合并回主文件。
func leaveLegacyWrite(t *testing.T, statement string) {
	t.Helper()
	path := appdata.UsageLegacyDatabasePath()
	db := openLegacyForTest(t)
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
	killed := map[string][]byte{path: nil, path + "-wal": nil}
	for name := range killed {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		killed[name] = content
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for name, content := range killed {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
