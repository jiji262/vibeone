package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsageExporterSnapshotCatalogPathsStayUnderUsageRoot(t *testing.T) {
	root := UsageExporterSnapshotCatalogRootPath()
	if want := filepath.Join(UsageDataRootPath(), "otel-exporter-snapshots"); root != want {
		t.Fatalf("catalog root = %q, want %q", root, want)
	}
	path, err := UsageExporterSnapshotCatalogEntryPath("snap1_abcdefghijklmnopqrstuvwxyz0123456789ABCDE")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "snap1_abcdefghijklmnopqrstuvwxyz0123456789ABCDE.json"); path != want {
		t.Fatalf("catalog entry = %q, want %q", path, want)
	}
}

func TestUsageExporterSnapshotCatalogEntryPathRejectsUnsafeID(t *testing.T) {
	for _, id := range []string{"", ".", "..", "../escape", "snap1_/escape", "snap1_\\escape"} {
		if _, err := UsageExporterSnapshotCatalogEntryPath(id); err == nil {
			t.Fatalf("entry path accepted unsafe id %q", id)
		}
	}
}
