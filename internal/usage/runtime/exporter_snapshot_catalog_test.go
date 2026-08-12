package runtime

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
)

func TestExporterSnapshotCatalogCreateLoadPreservesSecrets(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	snapshot := catalogTestSnapshot(t)
	id, err := catalog.Create(context.Background(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otel.ParseExporterSnapshotID(string(id)); err != nil {
		t.Fatalf("created ID is invalid: %v", err)
	}
	loaded, err := catalog.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := otel.MarshalOriginalExporterSnapshot(snapshot)
	got, _ := otel.MarshalOriginalExporterSnapshot(loaded)
	if !bytes.Equal(got, want) {
		t.Fatalf("loaded snapshot changed\n got: %s\nwant: %s", got, want)
	}
	path, _ := appdata.UsageExporterSnapshotCatalogEntryPath(string(id))
	assertSnapshotCatalogModes(t, path)
}

func TestExporterSnapshotCatalogLoadClassifiesMissingCorruptAndPermission(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	missing, _ := otel.NewExporterSnapshotID()
	if _, err := catalog.Load(context.Background(), missing); !errors.Is(err, ErrExporterSnapshotMissing) {
		t.Fatalf("missing error = %v", err)
	}
	id, err := catalog.Create(context.Background(), catalogTestSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	path, _ := appdata.UsageExporterSnapshotCatalogEntryPath(string(id))
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	payload = bytes.Replace(payload, []byte("collector.example"), []byte("collect0r.example"), 1)
	if err := os.WriteFile(path, payload, appdata.UsageFileMode()); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Load(context.Background(), id); !errors.Is(err, ErrExporterSnapshotCorrupt) {
		t.Fatalf("corrupt error = %v", err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Load(context.Background(), id); !errors.Is(err, ErrExporterSnapshotPermission) {
		t.Fatalf("permission error = %v", err)
	}
}

func TestExporterSnapshotCatalogReusesEquivalentSnapshotBeforePressure(t *testing.T) {
	const restartCount = 100

	setSnapshotCatalogHome(t)
	catalog, err := openExporterSnapshotCatalog(exporterSnapshotCatalogConfig{MaxEntries: 1})
	if err != nil {
		t.Fatal(err)
	}
	firstID, err := catalog.Create(context.Background(), catalogTestSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	for restart := 0; restart < restartCount; restart++ {
		if err := catalog.Close(); err != nil {
			t.Fatal(err)
		}
		catalog, err = openExporterSnapshotCatalog(exporterSnapshotCatalogConfig{MaxEntries: 1})
		if err != nil {
			t.Fatalf("reopen catalog after restart %d: %v", restart, err)
		}
		reusedID, err := catalog.Create(context.Background(), catalogTestSnapshot(t))
		if err != nil {
			t.Fatalf("reuse equivalent snapshot after restart %d: %v", restart, err)
		}
		if reusedID != firstID {
			t.Fatalf("reused ID = %q, want %q", reusedID, firstID)
		}
	}
	distinct := catalogTestSnapshotWithEndpoint(t, "https://other.example/v1/logs")
	if _, err := catalog.Create(context.Background(), distinct); !errors.Is(err, ErrExporterSnapshotCatalogPressure) {
		t.Fatalf("pressure error = %v", err)
	}
	if err := catalog.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExporterSnapshotCatalogSkipsCorruptEntryAndReusesValidEquivalent(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	snapshot := catalogTestSnapshot(t)
	corruptID, err := catalog.Create(context.Background(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := appdata.UsageExporterSnapshotCatalogEntryPath(string(corruptID))
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	payload = bytes.Replace(payload, []byte("collector.example"), []byte("collect0r.example"), 1)
	if err := os.WriteFile(path, payload, appdata.UsageFileMode()); err != nil {
		t.Fatal(err)
	}
	validID, err := catalog.Create(context.Background(), snapshot)
	if err != nil {
		t.Fatalf("create beside corrupt entry: %v", err)
	}
	reusedID, err := catalog.Create(context.Background(), snapshot)
	if err != nil {
		t.Fatalf("reuse valid entry beside corrupt entry: %v", err)
	}
	if reusedID != validID || validID == corruptID {
		t.Fatalf("valid/reused/corrupt IDs = %q/%q/%q", validID, reusedID, corruptID)
	}
}

func TestExporterSnapshotCatalogRejectsCreateAfterClose(t *testing.T) {
	setSnapshotCatalogHome(t)
	catalog, err := OpenExporterSnapshotCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(context.Background(), catalogTestSnapshot(t)); !errors.Is(err, ErrExporterSnapshotCatalogClosed) {
		t.Fatalf("closed create error = %v", err)
	}
}

func catalogTestSnapshot(t *testing.T) otel.OriginalExporterSnapshot {
	t.Helper()
	return catalogTestSnapshotWithEndpoint(t, "https://collector.example/v1/logs")
}

func catalogTestSnapshotWithEndpoint(t *testing.T, endpoint string) otel.OriginalExporterSnapshot {
	t.Helper()
	destination, err := otel.NewDestination(otel.DestinationConfig{
		Protocol: "http", Endpoint: endpoint,
		Headers: http.Header{"Authorization": []string{"Bearer ORIGINAL_SECRET"}},
		TLS: realtime.TLSSnapshot{ServerName: "collector.example", CABundle: []byte("ORIGINAL_CA"),
			ClientCert: []byte("ORIGINAL_CERT"), ClientKey: []byte("ORIGINAL_KEY")},
	})
	if err != nil {
		t.Fatal(err)
	}
	claude, err := otel.NewOriginalExporterSnapshot(otel.Destination{}, map[otel.Signal]otel.Destination{otel.SignalLogs: destination})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := otel.NewOriginalExporterSnapshot(otel.Destination{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := otel.NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]otel.OriginalExporterSnapshot{
		overlay.Claude: claude, overlay.Codex: empty,
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func setSnapshotCatalogHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func assertSnapshotCatalogModes(t *testing.T, entryPath string) {
	t.Helper()
	if os.PathSeparator == '\\' {
		return
	}
	entry, err := os.Stat(entryPath)
	if err != nil || entry.Mode().Perm() != 0o600 {
		t.Fatalf("entry mode = %v, error %v", entry.Mode().Perm(), err)
	}
	dir, err := os.Stat(appdata.UsageExporterSnapshotCatalogRootPath())
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %v, error %v", dir.Mode().Perm(), err)
	}
}
