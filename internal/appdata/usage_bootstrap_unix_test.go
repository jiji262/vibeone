//go:build !windows

package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureAssistantHomeRejectsRootLinkWithoutOutsideWrites(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	external := filepath.Join(home, "external")
	if err := os.Mkdir(external, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, RootDir()); err != nil {
		t.Fatal(err)
	}

	if err := ensureAssistantLayout(); err == nil {
		t.Fatal("assistant root symlink must be rejected")
	}
	if _, err := os.Stat(filepath.Join(external, "data")); !os.IsNotExist(err) {
		t.Fatalf("usage bootstrap wrote through root symlink: %v", err)
	}
}
