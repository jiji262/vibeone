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
	if strings.Contains(data, `RMDir /r "$AppData\.cursorhub\data\usage"`) {
		t.Fatal("NSIS must preserve usage facts")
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
	for _, expected := range []string{"usage.db", "blobs"} {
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
