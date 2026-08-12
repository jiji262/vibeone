package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/otel"
)

func TestExporterSnapshotCatalogRejectsNonCanonicalDuplicateAndOversizeJSON(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	tests := []struct {
		name     string
		mutate   func([]byte) []byte
		oversize bool
	}{
		{name: "trailing whitespace", mutate: func(data []byte) []byte { return append(data, '\n') }},
		{name: "duplicate field", mutate: func(data []byte) []byte {
			return append([]byte(`{"schema":"duplicate",`), data[1:]...)
		}},
		{name: "unknown field", mutate: func(data []byte) []byte {
			return append(data[:len(data)-1], []byte(`,"unknown":true}`)...)
		}},
		{name: "oversize", oversize: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			id, err := catalog.Create(context.Background(), catalogTestSnapshot(t))
			if err != nil {
				t.Fatal(err)
			}
			path, _ := appdata.UsageExporterSnapshotCatalogEntryPath(string(id))
			payload, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if test.oversize {
				payload = bytes.Repeat([]byte{'x'}, maxExporterSnapshotCatalogEntryBytes+1)
			} else {
				payload = test.mutate(payload)
			}
			if err := os.WriteFile(path, payload, appdata.UsageFileMode()); err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.Load(context.Background(), id); !errors.Is(err, ErrExporterSnapshotCorrupt) {
				t.Fatalf("Load error = %v", err)
			}
		})
	}
}

func TestExporterSnapshotCatalogRejectsInvalidIDBeforeFilesystem(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	if _, err := catalog.Load(context.Background(), otel.ExporterSnapshotID("snap1_bad")); !errors.Is(err, ErrExporterSnapshotCorrupt) {
		t.Fatalf("invalid ID error = %v", err)
	}
}
