//go:build windows

package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecureUsageWindowsHandleRelativeLifecycle(t *testing.T) {
	setUsageTestHome(t)
	if err := os.MkdirAll(UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"tmp", "blobs"} {
		if err := EnsureUsageSubdir(dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SecureOpenFile(filepath.Join("tmp", "missing"), os.O_RDONLY, UsageFileMode()); !os.IsNotExist(err) {
		t.Fatalf("missing secure file error = %v", err)
	}
	file, temporary, err := SecureCreateTemp("tmp", "blob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	file.Close()
	file, err = SecureOpenFile(temporary, os.O_WRONLY|os.O_APPEND, UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}
	file.Close()
	final := filepath.Join("blobs", "final")
	if err := FinalizeUsageAtomic(temporary, final); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(UsageDataRootPath(), final))
	if err != nil || string(content) != "firstsecond" {
		t.Fatalf("final content = %q, error %v", content, err)
	}
	if err := SecureRemove(final); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(UsageDataRootPath(), final)); !os.IsNotExist(err) {
		t.Fatalf("removed file still exists: %v", err)
	}
}

func TestSecureUsageWindowsRejectsIntermediateReparsePoint(t *testing.T) {
	setUsageTestHome(t)
	if err := os.MkdirAll(filepath.Join(UsageDataRootPath(), "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	link := filepath.Join(UsageDataRootPath(), "tmp", "outside")
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	_, err := SecureOpenFile(filepath.Join("tmp", "outside", "escaped"), os.O_CREATE|os.O_WRONLY, UsageFileMode())
	if err == nil {
		t.Fatal("SecureOpenFile followed an intermediate reparse point")
	}
	if _, statErr := os.Stat(filepath.Join(external, "escaped")); !os.IsNotExist(statErr) {
		t.Fatalf("outside file was created: %v", statErr)
	}
}
