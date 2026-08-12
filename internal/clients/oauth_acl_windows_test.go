//go:build windows

package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"golang.org/x/sys/windows"
)

func TestCodexOAuthSnapshotsAndBackupsUseCurrentUserOnlyDACL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	authPath := filepath.Join(home, ".codex", "auth.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	writeWindowsClientFixture(t, authPath, `{"tokens":{"access_token":"oauth-secret"}}`)
	writeWindowsClientFixture(t, configPath, "model = \"user\"\n")
	if err := Apply(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{Enabled: true}, "http://127.0.0.1:18081"); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(originalDirPath(), "codex-auth.json")}
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "codex-auth-") {
			paths = append(paths, filepath.Join(backupsDirPath(), entry.Name()))
		}
	}
	if len(paths) < 2 {
		t.Fatalf("OAuth snapshot/backup paths = %v", paths)
	}
	sid := currentWindowsTestSID(t)
	for _, path := range paths {
		descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatalf("read DACL %s: %v", path, err)
		}
		sddl := descriptor.String()
		if !strings.Contains(sddl, "D:P") || strings.Count(sddl, sid) != 1 ||
			strings.Contains(sddl, ";;;WD") || strings.Contains(sddl, ";;;BU") ||
			strings.Contains(sddl, ";;;BA") || strings.Contains(sddl, ";;;SY") {
			t.Fatalf("%s DACL is not current-user only: %s", path, sddl)
		}
	}
}

func writeWindowsClientFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func currentWindowsTestSID(t *testing.T) string {
	t.Helper()
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid.String()
}
