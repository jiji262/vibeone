package appdata

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsureAssistantHomeRejectsUsageRootAncestorSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix O_NOFOLLOW semantics")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := filepath.Join(home, "outside")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, RootDir()); err != nil {
		t.Fatal(err)
	}
	if err := ensureAssistantLayout(); err == nil {
		t.Fatal("usage ancestor symlink must be rejected")
	}
}
