package appdata

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSecureUsageRejectsEscapingPaths(t *testing.T) {
	if err := EnsureUsageSubdir("../escape"); err == nil {
		t.Fatal("EnsureUsageSubdir accepted an escaping path")
	}
	if _, err := SecureOpenFile("../escape", os.O_RDONLY, 0); err == nil {
		t.Fatal("SecureOpenFile accepted an escaping path")
	}
	if err := FinalizeUsageAtomic("../tmp", "target"); err == nil {
		t.Fatal("FinalizeUsageAtomic accepted an escaping path")
	}
}

func TestEnsureUsageSubdirBootstrapsUsageRoot(t *testing.T) {
	setUsageTestHome(t)
	if err := EnsureUsageSubdir("."); err != nil {
		t.Fatalf("EnsureUsageSubdir(.) error = %v", err)
	}
	if info, err := os.Stat(UsageDataRootPath()); err != nil || !info.IsDir() {
		t.Fatalf("usage root missing after bootstrap: %v", err)
	}
}

func TestSecureWalkHonorsSkipControls(t *testing.T) {
	setUsageTestHome(t)
	if err := os.MkdirAll(UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := EnsureUsageSubdir(filepath.Join("walk", "files")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "two"} {
		file, err := SecureOpenFile(filepath.Join("walk", "files", name), os.O_CREATE|os.O_WRONLY, UsageFileMode())
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	visited := 0
	if err := SecureWalk("walk", func(_ string, entry fs.DirEntry, _ error) error {
		if entry != nil && !entry.IsDir() {
			visited++
			return fs.SkipDir
		}
		return nil
	}); err != nil || visited != 1 {
		t.Fatalf("file SkipDir visited %d files, error %v", visited, err)
	}
	callbacks := 0
	if err := SecureWalk("walk", func(string, fs.DirEntry, error) error {
		callbacks++
		return fs.SkipAll
	}); err != nil || callbacks != 1 {
		t.Fatalf("SkipAll callbacks = %d, error %v", callbacks, err)
	}
}

func TestPublishUsageAtomicNoReplace(t *testing.T) {
	setUsageTestHome(t)
	if err := os.MkdirAll(UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join("tmp", "pending")
	final := filepath.Join("tmp", "token")
	writeSecureUsageFixture(t, temporary, "new")
	writeSecureUsageFixture(t, final, "existing")
	if err := PublishUsageAtomicNoReplace(temporary, final); err == nil {
		t.Fatal("publish replaced an existing file")
	}
	if err := SecureRemove(final); err != nil {
		t.Fatal(err)
	}
	if err := PublishUsageAtomicNoReplace(temporary, final); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(UsageDataRootPath(), final))
	if err != nil || string(content) != "new" {
		t.Fatalf("published content = %q, error %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(UsageDataRootPath(), temporary)); !os.IsNotExist(err) {
		t.Fatalf("temporary path still exists: %v", err)
	}
}

func writeSecureUsageFixture(t *testing.T, relativePath, content string) {
	t.Helper()
	file, err := SecureOpenFile(relativePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func setUsageTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
}
