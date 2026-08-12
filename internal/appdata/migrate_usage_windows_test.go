//go:build windows

package appdata

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRenameLegacyDirectoryTreatsTargetCollisionAsNoop(t *testing.T) {
	home := t.TempDir()
	source, target := "legacy", "current"
	seedLegacyHome(t, filepath.Join(home, source))
	if err := os.Mkdir(filepath.Join(home, target), 0o755); err != nil {
		t.Fatal(err)
	}
	homeHandle, err := openUsageBootstrapHome(home)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(homeHandle)

	moved, err := renameLegacyDirectory(homeHandle, source, target, home)
	if err != nil {
		t.Fatal(err)
	}
	if moved {
		t.Fatal("migration replaced an existing Windows target")
	}
	if _, err := os.Stat(filepath.Join(home, source)); err != nil {
		t.Fatalf("legacy source changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, target)); err != nil {
		t.Fatalf("target changed: %v", err)
	}
}
