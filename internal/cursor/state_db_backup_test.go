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
	if err := writeInjectedCursorState(dbPath, buildInjectedCursorValues(InjectedCursorState{Email: "cursor@ai.com", Token: "forged-token"})); err != nil {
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
	if err := writeInjectedCursorState(dbPath, buildInjectedCursorValues(InjectedCursorState{Email: "cursor@ai.com", Token: "forged-token"})); err != nil {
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

func TestCursorAuthBackupPreservesRawBlobsAndSafeStoragePrefix(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.vscdb")
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	// 模拟新版 Cursor 将 token 存成 UTF-16LE / 非 UTF-8 二进制 BLOB 以及 safeStorage 前缀串。
	rawBlob := []byte{0xff, 0xfe, 'e', 0x00, 'y', 0x00, 'J', 0x00, 0x80, 0x00}
	safeStorageText := "cursor-safe-storage:v1:Z3dvcmxk"
	if _, err := db.Exec("INSERT INTO ItemTable(key, value) VALUES(?, ?)", "cursorAuth/accessToken", rawBlob); err != nil {
		t.Fatalf("seed blob: %v", err)
	}
	if _, err := db.Exec("INSERT INTO ItemTable(key, value) VALUES(?, ?)", "cursorAuth/refreshToken", safeStorageText); err != nil {
		t.Fatalf("seed safeStorage text: %v", err)
	}
	_ = db.Close()

	backupPath := filepath.Join(t.TempDir(), "cursor-auth-backup.json")
	if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := writeInjectedCursorState(dbPath, buildInjectedCursorValues(InjectedCursorState{Email: "cursor@ai.com", Token: "forged-token"})); err != nil {
		t.Fatalf("inject: %v", err)
	}
	if err := restoreCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("restore: %v", err)
	}

	reopened, err := openCursorStateDB(dbPath)
	if err != nil {
		t.Fatalf("reopen state db: %v", err)
	}
	defer reopened.Close()
	var gotType string
	var gotBlob []byte
	if err := reopened.QueryRow("SELECT typeof(value), value FROM ItemTable WHERE key = 'cursorAuth/accessToken'").Scan(&gotType, &gotBlob); err != nil {
		t.Fatalf("query restored blob: %v", err)
	}
	if gotType != "blob" || string(gotBlob) != string(rawBlob) {
		t.Fatalf("restored blob = (%s, %x), want (blob, %x)", gotType, gotBlob, rawBlob)
	}
	if gotRefresh, ok := readAuthValue(t, dbPath, "cursorAuth/refreshToken"); !ok || gotRefresh != safeStorageText {
		t.Fatalf("restored safeStorage text = %q (ok=%t), want %q", gotRefresh, ok, safeStorageText)
	}
}

// 备份读不懂就什么都不做:那是用户登录态的唯一副本,接着注入就再也还原不了;按残缺内容还原则会把登录态当成
// 「原本没有」删掉。
func TestCursorAuthBackupRejectsUnreadableBackup(t *testing.T) {
	for name, content := range map[string]string{
		"语法损坏": "{broken", "空对象": "{}", "缺少取值": `{"values":null,"keys":["cursorAuth/accessToken"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dbPath := seedCursorAuthState(t, map[string]string{"cursorAuth/accessToken": "real-access-token"})
			backupPath := filepath.Join(t.TempDir(), "cursor-auth-backup.json")
			if err := os.WriteFile(backupPath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			for step, run := range map[string]func(dbPath, backupPath string) error{
				"备份": backupCursorAuthStateAt, "还原": restoreCursorAuthStateAt,
			} {
				if err := run(dbPath, backupPath); err == nil {
					t.Fatalf("%s必须报错", step)
				}
				if data, err := os.ReadFile(backupPath); err != nil || string(data) != content {
					t.Fatalf("%s改动了读不懂的备份: %q %v", step, data, err)
				}
				if token, ok := readAuthValue(t, dbPath, "cursorAuth/accessToken"); !ok || token != "real-access-token" {
					t.Fatalf("%s改动了登录态: %q (ok=%t)", step, token, ok)
				}
			}
		})
	}
}
