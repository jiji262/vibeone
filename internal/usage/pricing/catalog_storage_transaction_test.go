package pricing

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const catalogStorageHelperEnv = "CURSORHUB_CATALOG_STORAGE_HELPER"

func TestUpdatersCrossProcessRejectStaleWriter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	gate := filepath.Join(t.TempDir(), "start")
	older := catalogCandidateForTest(t, "2026-08-10")
	newer := catalogCandidateForTest(t, "2026-08-11")
	olderServer, _ := updateFixtureServer(t, signedFixture(older.payload))
	defer olderServer.Close()
	newerServer, _ := updateFixtureServer(t, signedFixture(newer.payload))
	defer newerServer.Close()
	commands := []*exec.Cmd{
		catalogStorageHelperCommand(home, gate, olderServer.URL),
		catalogStorageHelperCommand(home, gate, newerServer.URL),
	}
	outputs := make([]bytes.Buffer, len(commands))
	for index, command := range commands {
		command.Stdout, command.Stderr = &outputs[index], &outputs[index]
		if err := command.Start(); err != nil {
			t.Fatalf("start catalog helper: %v", err)
		}
		t.Cleanup(func() { _ = command.Process.Kill() })
	}
	if err := os.WriteFile(gate, []byte("start"), 0o600); err != nil {
		t.Fatal(err)
	}
	for index, command := range commands {
		if err := command.Wait(); err != nil {
			t.Fatalf("catalog helper %d: %v\n%s", index, err, outputs[index].String())
		}
	}
	assertInstalledCatalogVersion(t, "2026-08-11")
}

func TestCatalogStorageCancellationWhileWaitingForLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("."); err != nil {
		t.Fatal(err)
	}
	file, err := appdata.SecureOpenFile(catalogLockRelative(t), os.O_CREATE|os.O_RDWR, appdata.UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	held, err := filelock.AcquireFile(file)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("hold catalog lock: %v / %v", err, closeErr)
	}
	storage := mustSecureCatalogStorage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = storage.Install(ctx, catalogCandidateForTest(t, "2026-08-10"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked catalog transaction error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("catalog cancellation took %s", elapsed)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	followup, followupCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer followupCancel()
	if _, err := storage.Install(followup, catalogCandidateForTest(t, "2026-08-11")); err != nil {
		t.Fatalf("catalog lock leaked after cancellation: %v", err)
	}
}

func TestCatalogStorageCrossProcessHelper(t *testing.T) {
	if os.Getenv(catalogStorageHelperEnv) != "1" {
		return
	}
	t.Setenv("HOME", os.Getenv("CURSORHUB_CATALOG_STORAGE_HOME"))
	t.Setenv("USERPROFILE", os.Getenv("CURSORHUB_CATALOG_STORAGE_HOME"))
	waitForCatalogStorageGate(t, os.Getenv("CURSORHUB_CATALOG_STORAGE_GATE"))
	updater, err := newUpdater(UpdateConfig{
		Client:        http.DefaultClient,
		ManifestURL:   os.Getenv("CURSORHUB_CATALOG_STORAGE_ENDPOINT") + "/release",
		CatalogPath:   appdata.UsagePriceCatalogPath(),
		AllowTestHTTP: true,
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = updater.Check(context.Background(), CheckInput{At: testCatalogDate})
	if err != nil && !strings.Contains(err.Error(), "rollback") {
		t.Fatal(err)
	}
}

func catalogStorageHelperCommand(home, gate, endpoint string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^TestCatalogStorageCrossProcessHelper$")
	command.Env = append(os.Environ(),
		catalogStorageHelperEnv+"=1",
		"CURSORHUB_CATALOG_STORAGE_HOME="+home,
		"CURSORHUB_CATALOG_STORAGE_GATE="+gate,
		"CURSORHUB_CATALOG_STORAGE_ENDPOINT="+endpoint,
	)
	return command
}

func catalogCandidateForTest(t *testing.T, version string) catalogCandidate {
	t.Helper()
	catalog := mustEmbeddedCatalog(t)
	catalog.Version = version
	return catalogCandidate{payload: mustCatalogJSON(t, catalog), catalog: catalog}
}

func mustSecureCatalogStorage(t *testing.T) catalogStorage {
	t.Helper()
	storage, err := newCatalogStorage(appdata.UsagePriceCatalogPath(), false)
	if err != nil {
		t.Fatal(err)
	}
	return storage
}

func catalogLockRelative(t *testing.T) string {
	t.Helper()
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), appdata.UsagePriceCatalogLockPath())
	if err != nil {
		t.Fatal(err)
	}
	return relative
}

func waitForCatalogStorageGate(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("catalog storage helper did not receive start signal")
}

func assertInstalledCatalogVersion(t *testing.T, want string) {
	t.Helper()
	payload, err := os.ReadFile(appdata.UsagePriceCatalogPath())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ParseCatalog(payload)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Version != want {
		t.Fatalf("installed catalog version = %s, want %s", catalog.Version, want)
	}
}
