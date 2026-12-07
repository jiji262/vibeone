package cursor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// legacyCursorBackupJSON 是旧版 VibeOne 写的备份:没有 keys 字段,只采集过 6 个登录键。
const legacyCursorBackupJSON = `{"values":{"cursorAuth/accessToken":"real-access-token","cursorAuth/stripeMembershipType":"free"}}`

func writeLegacyCursorBackup(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cursor-auth-backup.json")
	if err := os.WriteFile(path, []byte(legacyCursorBackupJSON), 0o600); err != nil {
		t.Fatalf("write legacy backup: %v", err)
	}
	return path
}

type takeoverStateCase struct {
	name              string
	authID, bootstrap any
	// 还原后的期望;空串表示这一行应当不存在。
	wantAuthID, wantBootstrap string
}

// 用户自己的会员身份与功能开关缓存必须原样还回去;接管期间由我们或客户端写下的占位值则不能当成原值。
var takeoverStateCases = []takeoverStateCase{
	{name: "用户真实值", authID: "auth0|user_real", bootstrap: testOfficialBootstrap,
		wantAuthID: "auth0|user_real", wantBootstrap: testOfficialBootstrap},
	{name: "原本没有"},
	{name: "接管残留", authID: testPlaceholderSub, bootstrap: testLocalBootstrap},
	{name: "旧版改写成 BLOB 的缓存", authID: "auth0|user_real", bootstrap: []byte(testLocalBootstrap),
		wantAuthID: "auth0|user_real"},
}

func (test takeoverStateCase) seed(t *testing.T) string {
	t.Helper()
	path := seedCursorAuthState(t, map[string]string{"cursorAuth/accessToken": "real-access-token"})
	if test.authID != nil {
		putCursorStateValue(t, path, cursorStateMembershipAuthIDKey, test.authID)
	}
	if test.bootstrap != nil {
		putCursorStateValue(t, path, cursorStateStatsigBootstrapKey, test.bootstrap)
	}
	return path
}

func (test takeoverStateCase) assertRestored(t *testing.T, dbPath string) {
	t.Helper()
	for key, want := range map[string]string{
		"cursorAuth/accessToken":       "real-access-token",
		cursorStateMembershipAuthIDKey: test.wantAuthID,
		cursorStateStatsigBootstrapKey: test.wantBootstrap,
	} {
		wantType := "text"
		if want == "" {
			wantType = ""
		}
		if gotType, got := readCursorStateValue(t, dbPath, key); gotType != wantType || got != want {
			t.Errorf("%s = (%s, %s), want (%s, %s)", key, gotType, got, wantType, want)
		}
	}
}

func TestCursorTakeoverStateRoundTrip(t *testing.T) {
	for _, test := range takeoverStateCases {
		t.Run(test.name, func(t *testing.T) {
			dbPath := test.seed(t)
			takeOverAndRestore(t, dbPath, filepath.Join(t.TempDir(), "cursor-auth-backup.json"))
			test.assertRestored(t, dbPath)
		})
	}
}

// 旧版已接管、磁盘上留有 6 键备份时升级:新增的键没采集过,覆盖之前必须先补采,
// 不能把「没采集过」当成「原本不存在」删掉用户的值。
func TestCursorTakeoverStateRoundTripWithLegacyBackup(t *testing.T) {
	for _, test := range takeoverStateCases {
		t.Run(test.name, func(t *testing.T) {
			dbPath, backupPath := test.seed(t), writeLegacyCursorBackup(t)
			putCursorStateValue(t, dbPath, "cursorAuth/accessToken", "forged-token")
			takeOverAndRestore(t, dbPath, backupPath)
			test.assertRestored(t, dbPath)
			if _, got := readCursorStateValue(t, dbPath, "cursorAuth/stripeMembershipType"); got != "free" {
				t.Errorf("stripeMembershipType = %q, want free", got)
			}
		})
	}
}

// 升级后没再接管就直接还原(例如证书已不受信任):没采集过的键只清无歧义的占位值。
func TestCursorLegacyBackupRestoresWithoutReinjection(t *testing.T) {
	for _, test := range takeoverStateCases {
		t.Run(test.name, func(t *testing.T) {
			dbPath, backupPath := test.seed(t), writeLegacyCursorBackup(t)
			putCursorStateValue(t, dbPath, "cursorAuth/accessToken", "forged-token")
			if err := restoreCursorAuthStateAt(dbPath, backupPath); err != nil {
				t.Fatalf("restore: %v", err)
			}
			test.assertRestored(t, dbPath)
		})
	}
}

// takeOverAndRestore 走一遍完整生命周期;重复启动服务会重复备份与注入,不得毁掉首次快照。
func takeOverAndRestore(t *testing.T, dbPath, backupPath string) {
	t.Helper()
	for range 2 {
		if err := backupCursorAuthStateAt(dbPath, backupPath); err != nil {
			t.Fatalf("backup: %v", err)
		}
		if err := writeInjectedCursorState(dbPath, buildInjectedCursorValues(testInjectedState())); err != nil {
			t.Fatalf("inject: %v", err)
		}
	}
	for key, want := range buildInjectedCursorValues(testInjectedState()) {
		if gotType, got := readCursorStateValue(t, dbPath, key); gotType != "text" || got != want {
			t.Fatalf("注入后 %s = (%s, %s), want text %s", key, gotType, got, want)
		}
	}
	if err := restoreCursorAuthStateAt(dbPath, backupPath); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(backupPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("还原后备份必须删除, stat=%v", err)
	}
}
