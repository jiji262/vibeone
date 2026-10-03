package cursor

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// seedCursorAuthState 建一个只带指定 cursorAuth 键的状态库，模拟用户真实的登录缓存。
func seedCursorAuthState(t *testing.T, values map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.vscdb")
	db, err := openCursorStateDB(path)
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	defer db.Close()
	for key, value := range values {
		if _, err := db.Exec("INSERT OR REPLACE INTO ItemTable(key, value) VALUES(?, ?)", key, value); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	return path
}

func readAuthValue(t *testing.T, dbPath, key string) (string, bool) {
	t.Helper()
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	defer db.Close()
	var value sql.NullString
	err = db.QueryRow("SELECT value FROM ItemTable WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return value.String, value.Valid
}

// 覆盖登录缓存必须可还原：没有备份就把 accessToken 换成本地假 token，
// 用户点「移除证书」或停止服务后，Cursor 拿着官方必拒的 token 直连，
// 只能重新登录一次——而界面承诺的是「自动回到直连官方」。
func TestCursorAuthBackupRestoresOriginalLoginCache(t *testing.T) {
	original := map[string]string{
		"cursorAuth/accessToken":  "real-access-token",
		"cursorAuth/refreshToken": "real-refresh-token",
		"cursorAuth/cachedEmail":  "user@example.com",
	}
	dbPath := seedCursorAuthState(t, original)
	backupPath := filepath.Join(t.TempDir(), "cursor-auth-backup.json")

	if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := syncCursorAuthStateDB(dbPath, buildCursorAuthStateValues("cursor@ai.com", "forged-token")); err != nil {
		t.Fatalf("inject: %v", err)
	}
	if value, _ := readAuthValue(t, dbPath, "cursorAuth/accessToken"); value != "forged-token" {
		t.Fatalf("测试前提不成立：注入未生效，accessToken=%q", value)
	}

	if err := restoreCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("restore: %v", err)
	}
	for key, want := range original {
		if value, ok := readAuthValue(t, dbPath, key); !ok || value != want {
			t.Fatalf("%s 未还原：期望 %q 得到 %q(存在=%t)", key, want, value, ok)
		}
	}
	// 原本不存在的键必须删掉，而不是留着我们注入的值。
	if value, ok := readAuthValue(t, dbPath, "cursorAuth/stripeMembershipType"); ok {
		t.Fatalf("原本不存在的键必须删除，实际残留 %q", value)
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("还原后备份必须删除，stat=%v", err)
	}
}

// 备份只认第一次：第二次读到的多半已经是我们注入的假 token，
// 覆盖备份等于把还原路径彻底毁掉。
func TestCursorAuthBackupNeverOverwritesFirstSnapshot(t *testing.T) {
	dbPath := seedCursorAuthState(t, map[string]string{"cursorAuth/accessToken": "real-access-token"})
	backupPath := filepath.Join(t.TempDir(), "cursor-auth-backup.json")

	if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("first backup: %v", err)
	}
	if err := syncCursorAuthStateDB(dbPath, buildCursorAuthStateValues("cursor@ai.com", "forged-token")); err != nil {
		t.Fatalf("inject: %v", err)
	}
	if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("second backup: %v", err)
	}
	if err := restoreCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if value, _ := readAuthValue(t, dbPath, "cursorAuth/accessToken"); value != "real-access-token" {
		t.Fatalf("第二次备份覆盖了首次快照，还原得到 %q", value)
	}
}

// 备份里存的是用户真实的 access / refresh token，权限必须是 0600。
func TestCursorAuthBackupFileIsOwnerOnly(t *testing.T) {
	dbPath := seedCursorAuthState(t, map[string]string{"cursorAuth/accessToken": "real-access-token"})
	backupPath := filepath.Join(t.TempDir(), "nested", "cursor-auth-backup.json")

	if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("backup: %v", err)
	}
	info, err := os.Stat(backupPath)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("备份权限必须是 0600，实际 %o", perm)
	}
}

// 没有备份 = 我们从没覆盖过，还原必须是 no-op，绝不能反过来去动用户的登录缓存。
func TestCursorAuthRestoreWithoutBackupIsNoop(t *testing.T) {
	dbPath := seedCursorAuthState(t, map[string]string{"cursorAuth/accessToken": "real-access-token"})
	missing := filepath.Join(t.TempDir(), "absent.json")

	if err := restoreCursorAuthStateAt(dbPath, missing); err != nil {
		t.Fatalf("restore without backup: %v", err)
	}
	if value, _ := readAuthValue(t, dbPath, "cursorAuth/accessToken"); value != "real-access-token" {
		t.Fatalf("无备份时不得改动登录缓存，得到 %q", value)
	}
}
