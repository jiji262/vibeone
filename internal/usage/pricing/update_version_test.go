package pricing

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdaterRejectsSignedCatalogRollback(t *testing.T) {
	current := mustEmbeddedCatalog(t)
	currentPayload := mustCatalogJSON(t, current)
	older := current
	older.Version = "2026-08-08"
	server, _ := updateFixtureServer(t, signedFixture(mustCatalogJSON(t, older)))
	defer server.Close()
	path := writeInstalledCatalog(t, currentPayload)
	_, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("signed rollback result = %v", err)
	}
	assertCatalogPayload(t, path, currentPayload)
}

func TestUpdaterTreatsIdenticalCatalogAsAlreadyCurrent(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	server, _ := updateFixtureServer(t, signedFixture(payload))
	defer server.Close()
	path := writeInstalledCatalog(t, payload)
	result, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err != nil || result.Updated || result.Message == "" {
		t.Fatalf("identical catalog result = %#v, %v", result, err)
	}
	assertCatalogPayload(t, path, payload)
}

func TestUpdaterRejectsChangedCatalogWithReusedVersion(t *testing.T) {
	current := mustEmbeddedCatalog(t)
	currentPayload := mustCatalogJSON(t, current)
	changed := mustEmbeddedCatalog(t)
	rate := "11"
	changed.Entries[0].Rates.Input = &rate
	server, _ := updateFixtureServer(t, signedFixture(mustCatalogJSON(t, changed)))
	defer server.Close()
	path := writeInstalledCatalog(t, currentPayload)
	_, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("reused catalog version result = %v", err)
	}
	assertCatalogPayload(t, path, currentPayload)
}

func writeInstalledCatalog(t *testing.T, payload []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertCatalogPayload(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(want) {
		t.Fatalf("installed catalog changed: %v", err)
	}
}
