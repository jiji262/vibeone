//go:build !windows

package appdata

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRenameTrustedDirectoryEntryDoesNotReplaceTarget(t *testing.T) {
	home, homeFD := openMigrationTestHome(t)
	source, target := "legacy", "current"
	seedLegacyHome(t, filepath.Join(home, source))
	if err := os.Mkdir(filepath.Join(home, target), 0o755); err != nil {
		t.Fatal(err)
	}

	moved, err := renameTrustedDirectoryEntry(homeFD, source, target)
	if err != nil {
		t.Fatal(err)
	}
	if moved {
		t.Fatal("migration replaced a concurrently-created target")
	}
	assertDirectoryExists(t, filepath.Join(home, source))
	assertDirectoryExists(t, filepath.Join(home, target))
}

func TestRenameTrustedDirectoryEntryRejectsReplacedSource(t *testing.T) {
	home, homeFD := openMigrationTestHome(t)
	source, target := "legacy", "current"
	seedLegacyHome(t, filepath.Join(home, source))
	originalHook := legacyMigrationHook
	legacyMigrationHook = func(stage, name string) {
		if stage != "source-opened" || name != source {
			return
		}
		if err := os.Rename(filepath.Join(home, source), filepath.Join(home, source+".original")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(home, source), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { legacyMigrationHook = originalHook }()

	if _, err := renameTrustedDirectoryEntry(homeFD, source, target); err == nil {
		t.Fatal("migration accepted a replaced source directory")
	}
	assertDirectoryExists(t, filepath.Join(home, source))
	assertDirectoryExists(t, filepath.Join(home, source+".original"))
	assertPathMissing(t, filepath.Join(home, target))
}

func TestRenameTrustedDirectoryEntryRestoresLateReplacement(t *testing.T) {
	home, homeFD := openMigrationTestHome(t)
	source, target := "legacy", "current"
	seedLegacyHome(t, filepath.Join(home, source))
	originalHook := legacyMigrationHook
	legacyMigrationHook = func(stage, name string) {
		if stage != "before-rename" || name != source {
			return
		}
		if err := os.Rename(filepath.Join(home, source), filepath.Join(home, source+".original")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(home, source), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { legacyMigrationHook = originalHook }()

	if _, err := renameTrustedDirectoryEntry(homeFD, source, target); err == nil {
		t.Fatal("migration accepted a source replaced after identity verification")
	}
	assertDirectoryExists(t, filepath.Join(home, source))
	assertDirectoryExists(t, filepath.Join(home, source+".original"))
	assertPathMissing(t, filepath.Join(home, target))
}

func TestMigrateLegacyAssistantHomeRechecksTargetForEachSource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, legacyV1AppDirName)
	seedLegacyHome(t, legacy)
	root := filepath.Join(home, appDirName)
	originalHook := legacyMigrationHook
	legacyMigrationHook = func(stage, source string) {
		if stage != "before-source" || source != legacyV1AppDirName {
			return
		}
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { legacyMigrationHook = originalHook }()

	if err := migrateLegacyAssistantHome(); err != nil {
		t.Fatal(err)
	}
	assertDirectoryExists(t, legacy)
	assertDirectoryExists(t, root)
}

func TestMigrateLegacyAssistantHomeConcurrent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	legacy := filepath.Join(home, legacyV2AppDirName)
	seedLegacyHome(t, legacy)

	const workers = 16
	start := make(chan struct{})
	errors := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			errors <- migrateLegacyAssistantHome()
		}()
	}
	close(start)
	group.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent migration failed: %v", err)
		}
	}
	assertMigrated(t, filepath.Join(home, appDirName))
	assertPathMissing(t, legacy)
}

func openMigrationTestHome(t *testing.T) (string, int) {
	t.Helper()
	home := t.TempDir()
	homeFD, err := openNoFollowDir(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(homeFD) })
	return home, homeFD
}

func assertDirectoryExists(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("directory %s missing: %v", path, err)
	}
}

func assertPathMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("path %s still exists: %v", path, err)
	}
}
