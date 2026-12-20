package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNSISUsesSharedUsageUninstallEntryBeforeDeletingBinary(t *testing.T) {
	data := readRepositoryFile(t, "build", "windows", "nsis", "project.nsi")
	entryAt := strings.Index(data, "--usage-agent-uninstall")
	deleteAt := strings.Index(data, "RMDir /r $INSTDIR")
	if entryAt < 0 || deleteAt < 0 || entryAt >= deleteAt {
		t.Fatalf("NSIS cleanup ordering entry=%d delete=%d", entryAt, deleteAt)
	}
	// 用量事实的数据根必须保住，卸载删掉它会丢数据。数据根是
	// os.UserHomeDir()/.vibeone，在 NSIS 里是 $PROFILE 而不是 $AppData——
	// 所以判据不能钉死某个变量名，凡是删到 .vibeone 的 RMDir 一律拒绝。
	for _, line := range strings.Split(data, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "RMDir") {
			continue
		}
		if strings.Contains(trimmed, ".vibeone") {
			t.Fatalf("NSIS must never delete the usage data root: %s", trimmed)
		}
	}
}

func TestWindowsSmokeHasOptInCleanupEvidence(t *testing.T) {
	data := readRepositoryFile(t, "scripts", "usage-windows-smoke.ps1")
	cleanupAt := strings.Index(data, "if ($Cleanup) {")
	if cleanupAt < 0 || !strings.Contains(data, "[switch]$Cleanup") {
		t.Fatal("Windows cleanup smoke must declare and gate cleanup")
	}
	for _, expected := range []string{"--usage-agent-install", "--usage-agent-uninstall", "Remove-Item"} {
		at := strings.Index(data, expected)
		if at < cleanupAt {
			t.Fatalf("Windows cleanup action %q is not opt-in", expected)
		}
	}
	for _, expected := range []string{"ledger.db", "blobs"} {
		if !strings.Contains(data, expected) {
			t.Fatalf("Windows cleanup smoke missing persistence evidence %q", expected)
		}
	}
}

func readRepositoryFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
