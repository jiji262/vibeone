//go:build !windows

package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateUsageFileOwnerOnlyRejectsLooseModeAndSymlink(t *testing.T) {
	setUsageTestHome(t)
	if err := EnsureUsageSubdir("otel-exporter-snapshots"); err != nil {
		t.Fatal(err)
	}
	relative := filepath.Join("otel-exporter-snapshots", "entry.json")
	file, err := SecureOpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_RDWR, UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := ValidateUsageFileOwnerOnly(file); err != nil {
		t.Fatalf("owner-only file rejected: %v", err)
	}
	if err := file.Chmod(0o640); err != nil {
		t.Fatal(err)
	}
	if err := ValidateUsageFileOwnerOnly(file); err == nil {
		t.Fatal("group-readable file accepted")
	}
	if _, err := OpenUsageFileOwnerOnly(relative); err == nil {
		t.Fatal("owner-only open accepted group-readable file")
	}
	link := filepath.Join(UsageDataRootPath(), "otel-exporter-snapshots", "link.json")
	if err := os.Symlink(file.Name(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := SecureOpenFile(filepath.Join("otel-exporter-snapshots", "link.json"), os.O_RDONLY, UsageFileMode()); err == nil {
		t.Fatal("secure open followed symlink")
	}
}

func TestValidateUsageDirectoryOwnerOnlyRejectsLooseMode(t *testing.T) {
	setUsageTestHome(t)
	if err := EnsureUsageSubdir("otel-exporter-snapshots"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateUsageDirectoryOwnerOnly("otel-exporter-snapshots"); err != nil {
		t.Fatalf("owner-only directory rejected: %v", err)
	}
	if err := os.Chmod(UsageExporterSnapshotCatalogRootPath(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := ValidateUsageDirectoryOwnerOnly("otel-exporter-snapshots"); err == nil {
		t.Fatal("group-readable directory accepted")
	}
}
