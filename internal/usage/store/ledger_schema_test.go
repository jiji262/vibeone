package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestOpenStampsLedgerIdentity(t *testing.T) {
	store := openTestStore(t)
	header := readHeaderForTest(t, store.db)
	if header.applicationID != ledgerApplicationID || header.version != ledgerVersionForTest(t) {
		t.Fatalf("header = %+v, want ledger identity at version %d", header, ledgerVersionForTest(t))
	}
}

// 旧库必须原样留着等转换,不能被当成空库补表,也不能因为「看不懂」就被改写。
func TestOpenRefusesForeignDatabaseWithoutTouchingIt(t *testing.T) {
	cases := map[string]struct {
		setup []string
		want  error
	}{
		"legacy layout": {[]string{`CREATE TABLE sessions (id TEXT PRIMARY KEY)`, `PRAGMA user_version=17`}, ErrLegacyUsageDatabase},
		"newer ledger": {[]string{`CREATE TABLE future (id INTEGER)`,
			fmt.Sprintf(`PRAGMA application_id=%d`, ledgerApplicationID), `PRAGMA user_version=999`}, ErrNewerUsageDatabase},
		"impossible version": {[]string{`CREATE TABLE future (id INTEGER)`,
			fmt.Sprintf(`PRAGMA application_id=%d`, ledgerApplicationID), `PRAGMA user_version=-1`}, ErrNewerUsageDatabase},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "private", "usage.db")
			writeRawDatabase(t, path, item.setup)
			before := fileDigest(t, path)
			if db, err := Open(context.Background(), path); !errors.Is(err, item.want) {
				if err == nil {
					_ = db.Close()
				}
				t.Fatalf("Open error = %v, want %v", err, item.want)
			}
			if fileDigest(t, path) != before {
				t.Fatal("refused database was modified")
			}
			if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused database left a WAL file: %v", err)
			}
		})
	}
}

func TestLedgerSchemaAppliesOnlyMissingFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	writeRawDatabase(t, path, nil)
	db := openRawDatabase(t, path)
	files := fstest.MapFS{"ledger/001_a.sql": {Data: []byte(`CREATE TABLE a (id INTEGER)`)}}
	applySchemaForTest(t, db, files)
	files["ledger/002_b.sql"] = &fstest.MapFile{Data: []byte(`CREATE TABLE b (id INTEGER)`)}
	// 第二次只补 002;001 若被重放会因表已存在而失败。
	applySchemaForTest(t, db, files)
	if header := readHeaderForTest(t, db); header.version != 2 {
		t.Fatalf("version = %d, want 2", header.version)
	}
	if !tableExists(t, db, "a") || !tableExists(t, db, "b") {
		t.Fatal("schema files were not applied")
	}
}

// racingFiles 在第一次列出脚本时先跑一遍 race:那时库头已经读过,写锁还没拿到。
type racingFiles struct {
	fstest.MapFS
	race func()
}

func (files *racingFiles) Glob(pattern string) ([]string, error) {
	if race := files.race; race != nil {
		files.race = nil
		race()
	}
	return files.MapFS.Glob(pattern)
}

// 两个进程同时建库时,后拿到写锁的那个要重新认一遍,不能把建表脚本再跑一次。
func TestLedgerSchemaYieldsToAConcurrentCreator(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	writeRawDatabase(t, path, nil)
	files := fstest.MapFS{"ledger/001_a.sql": {Data: []byte(`CREATE TABLE a (id INTEGER)`)}}
	racing := &racingFiles{MapFS: files, race: func() { applySchemaForTest(t, openRawDatabase(t, path), files) }}
	db := openRawDatabase(t, path)
	if err := (ledgerSchema{racing}).apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if header := readHeaderForTest(t, db); header.version != 1 || racing.race != nil {
		t.Fatalf("header after racing creators = %+v", header)
	}
}

func TestLedgerSchemaFailureLeavesNothingBehind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	writeRawDatabase(t, path, nil)
	db := openRawDatabase(t, path)
	files := fstest.MapFS{"ledger/001_a.sql": {Data: []byte(`CREATE TABLE a (id INTEGER); CREATE TABLE broken (`)}}
	if err := (ledgerSchema{files}).apply(context.Background(), db); err == nil {
		t.Fatal("broken schema file was accepted")
	}
	if header := readHeaderForTest(t, db); header != (ledgerHeader{}) || tableExists(t, db, "a") {
		t.Fatalf("failed schema left partial state: %+v", header)
	}
}

func applySchemaForTest(t *testing.T, db *sql.DB, files fstest.MapFS) {
	t.Helper()
	if err := (ledgerSchema{files}).apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
}

func readHeaderForTest(t *testing.T, db *sql.DB) ledgerHeader {
	t.Helper()
	header, err := readLedgerHeader(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return header
}

func ledgerVersionForTest(t *testing.T) int {
	t.Helper()
	names, err := embeddedLedgerSchema.names()
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

func writeRawDatabase(t *testing.T, path string, statements []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db := openRawDatabase(t, path)
	for _, statement := range append([]string{`PRAGMA journal_mode=DELETE`}, statements...) {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func openRawDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func fileDigest(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(raw)
}
