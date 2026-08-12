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

	if err := ensureAssistantHome(); err == nil {
		t.Fatal("assistant root symlink must be rejected")
	}
	if _, err := os.Stat(filepath.Join(external, "data")); !os.IsNotExist(err) {
		t.Fatalf("usage bootstrap wrote through root symlink: %v", err)
	}
}

func TestEnsureAssistantHomeRejectsLegacyLinkWithoutMovingIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	external := filepath.Join(home, "legacy-external")
	if err := os.Mkdir(external, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, legacyV2AppDirName)
	if err := os.Symlink(external, legacy); err != nil {
		t.Fatal(err)
	}

	if err := ensureAssistantHome(); err == nil {
		t.Fatal("legacy root symlink must be rejected")
	}
	if info, err := os.Lstat(legacy); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("legacy link was moved or replaced: %v", err)
	}
	if _, err := os.Lstat(RootDir()); !os.IsNotExist(err) {
		t.Fatalf("new root was created from a legacy link: %v", err)
	}
}
