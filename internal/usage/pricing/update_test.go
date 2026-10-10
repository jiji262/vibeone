package pricing

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
)

const testKeyID = "test-current"

var testPrivateKey = ed25519.NewKeyFromSeed([]byte("0123456789abcdef0123456789abcdef"))
var testCatalogDate = time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)

func TestUpdateConfigOnlyAcceptsConcreteHTTPClient(t *testing.T) {
	field, found := reflect.TypeOf(UpdateConfig{}).FieldByName("Client")
	if !found || field.Type != reflect.TypeOf((*http.Client)(nil)) {
		t.Fatalf("UpdateConfig.Client type = %v, want *http.Client", field.Type)
	}
}

func TestUpdaterUsesExplicitCheckAndProductionTrustConstants(t *testing.T) {
	if DefaultManifestURL != "https://api.github.com/repos/jiji262/vibeone/releases/latest" {
		t.Fatalf("manifest URL = %q", DefaultManifestURL)
	}
	if CatalogAssetName != "vibeone-usage-price-catalog.json" || SignatureAssetName != CatalogAssetName+".sig" {
		t.Fatalf("asset names = %q / %q", CatalogAssetName, SignatureAssetName)
	}
	calls := 0
	updater, err := NewUpdater(UpdateConfig{
		Client:      &http.Client{Transport: countingRoundTripper{calls: &calls}},
		CatalogPath: appdata.UsagePriceCatalogPath(),
	})
	if err != nil || updater == nil {
		t.Fatalf("construct updater: %v", err)
	}
	if calls != 0 {
		t.Fatalf("constructor performed %d network calls", calls)
	}
}

func TestUpdaterVerifiesDigestsSignatureAndAtomicallyInstalls(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	server, hits := updateFixtureServer(t, signedFixture(payload))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "nested", "price-catalog.json")
	updater := testUpdater(t, testUpdaterInput{server: server, path: path})
	result, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate})
	if err != nil {
		t.Fatalf("check price update: %v", err)
	}
	installed, _ := os.ReadFile(path)
	if string(installed) != string(payload) || result.CatalogVersion != "2026-10-09" {
		t.Fatalf("installed result = %#v", result)
	}
	if !result.Updated {
		t.Fatalf("successful install did not report Updated: %#v", result)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 || *hits != 3 {
		t.Fatalf("mode=%o network hits=%d", info.Mode().Perm(), *hits)
	}
}

func TestUpdaterTreatsLatestRelease404AsNoAvailableUpdate(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		hits++
		http.Error(response, "not found", http.StatusNotFound)
	}))
	defer server.Close()
	path := oldCatalogPath(t)
	result, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err != nil || result.Updated || result.Message == "" {
		t.Fatalf("404 result = %#v, err=%v", result, err)
	}
	if hits != 1 {
		t.Fatalf("404 check made %d requests", hits)
	}
	assertOldCatalog(t, path)
}

func TestUpdaterRejectsMissingAssetWrongKeySignatureAndDigest(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	wrongKey := signedFixture(payload)
	wrongKey.signature = signedEnvelopeBytes(payload, "not-trusted", testPrivateKey)
	wrongSignature := signedFixture(payload)
	wrongSignature.signature = signedEnvelopeBytes([]byte("other"), testKeyID, testPrivateKey)
	digestMismatch := signedFixture(payload)
	digestMismatch.catalogDigest = "sha256:" + strings.Repeat("0", 64)
	missingSignature := signedFixture(payload)
	missingSignature.signatureAssets = 0
	duplicateSignatureKey := signedFixture(payload)
	duplicateSignatureKey.signature = []byte(`{"key_id":"a","key_id":"b","signature_base64":"AA=="}`)
	duplicateSignatureKey.sigDigest = sha256Digest(duplicateSignatureKey.signature)
	tests := []struct {
		name    string
		fixture updateFixture
	}{
		{"missing signature asset", missingSignature},
		{"wrong key", wrongKey},
		{"wrong signature", wrongSignature},
		{"wrong digest", digestMismatch},
		{"duplicate signature key", duplicateSignatureKey},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server, _ := updateFixtureServer(t, test.fixture)
			defer server.Close()
			path := oldCatalogPath(t)
			if _, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
				t.Fatal("untrusted update succeeded")
			}
			assertOldCatalog(t, path)
		})
	}
}

func TestUpdaterEnforcesTimeoutAndPayloadLimits(t *testing.T) {
	payload := mustCatalogJSON(t, mustEmbeddedCatalog(t))
	t.Run("derived timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			<-request.Context().Done()
		}))
		defer server.Close()
		updater := testUpdater(t, testUpdaterInput{server: server, path: oldCatalogPath(t), timeout: 20 * time.Millisecond})
		if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
			t.Fatal("request without client timeout did not time out")
		}
	})
	tests := []struct {
		name    string
		fixture updateFixture
	}{
		{"catalog over 2MiB", signedFixture(make([]byte, maxCatalogBytes+1))},
		{"signature over 8KiB", oversizedSignatureFixture(payload)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server, _ := updateFixtureServer(t, test.fixture)
			defer server.Close()
			if _, err := testUpdater(t, testUpdaterInput{server: server, path: oldCatalogPath(t)}).Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
				t.Fatal("oversized update succeeded")
			}
		})
	}
}

func TestUpdaterRejectsAliasTargetsRemovedByCatalog(t *testing.T) {
	catalog := mustEmbeddedCatalog(t)
	filtered := catalog.Entries[:0]
	for _, entry := range catalog.Entries {
		if entry.CanonicalModel != "claude-opus-4-8" {
			filtered = append(filtered, entry)
		}
	}
	catalog.Entries = filtered
	fixture := signedFixture(mustCatalogJSON(t, catalog))
	server, _ := updateFixtureServer(t, fixture)
	defer server.Close()
	path := oldCatalogPath(t)
	updater := testUpdater(t, testUpdaterInput{server: server, path: path, aliases: map[string]string{"my-opus": "claude-opus-4-8"}})
	_, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate})
	var compatibility *AliasCompatibilityError
	if !errors.As(err, &compatibility) || len(compatibility.AffectedAliases) != 1 || compatibility.AffectedAliases[0] != "my-opus" {
		t.Fatalf("alias compatibility error = %#v / %v", compatibility, err)
	}
	assertOldCatalog(t, path)
}

// 新表收录的官方模型名吞掉同名用户别名:设置页投影已经把这类别名去掉,检查价格表必须按同一规则放行。
// 否则用户在设置页看不到挡住更新的别名,新表永远装不上。
func TestUpdaterInstallsCatalogThatSupersedesUserAlias(t *testing.T) {
	server, _ := updateFixtureServer(t, signedFixture(mustCatalogJSON(t, mustEmbeddedCatalog(t))))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "price-catalog.json")
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-5"}
	result, err := testUpdater(t, testUpdaterInput{server: server, path: path}).Check(
		context.Background(), CheckInput{Aliases: aliases, At: testCatalogDate})
	if err != nil || !result.Updated {
		t.Fatalf("superseded alias blocked the catalog update: %#v, %v", result, err)
	}
	if len(aliases) != 1 {
		t.Fatalf("check mutated the caller's aliases: %v", aliases)
	}
}

func TestUpdaterRejectsCatalogWithoutCurrentOfficialEntries(t *testing.T) {
	catalog := mustEmbeddedCatalog(t)
	for index := range catalog.Entries {
		catalog.Entries[index].EffectiveFrom = catalog.Entries[index].EffectiveFrom.AddDate(10, 0, 0)
		if catalog.Entries[index].EffectiveTo != nil {
			value := catalog.Entries[index].EffectiveTo.AddDate(10, 0, 0)
			catalog.Entries[index].EffectiveTo = &value
		}
	}
	server, _ := updateFixtureServer(t, signedFixture(mustCatalogJSON(t, catalog)))
	defer server.Close()
	path := oldCatalogPath(t)
	updater := testUpdater(t, testUpdaterInput{server: server, path: path})
	if _, err := updater.Check(context.Background(), CheckInput{}); err == nil {
		t.Fatal("catalog with no currently effective official entries was installed")
	}
	assertOldCatalog(t, path)
}

func TestProductionEndpointsRequireHTTPSGitHubAllowlist(t *testing.T) {
	path := appdata.UsagePriceCatalogPath()
	for _, endpoint := range []string{"http://api.github.com/releases/latest", "https://evil.example/releases/latest"} {
		if _, err := NewUpdater(UpdateConfig{ManifestURL: endpoint, CatalogPath: path}); err == nil {
			t.Fatalf("production endpoint %q accepted", endpoint)
		}
	}
}

func TestProductionManifestIsPinnedToVibeOneLatestRelease(t *testing.T) {
	path := appdata.UsagePriceCatalogPath()
	endpoint := "https://api.github.com/repos/attacker/repo/releases/latest"
	if _, err := NewUpdater(UpdateConfig{ManifestURL: endpoint, CatalogPath: path}); err == nil {
		t.Fatalf("untrusted GitHub repository manifest %q accepted", endpoint)
	}
}

func TestNewUpdaterRejectsCatalogOutsideSecureUsageRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if _, err := NewUpdater(UpdateConfig{CatalogPath: path}); err == nil {
		t.Fatalf("insecure catalog path %q accepted", path)
	}
}

func TestWriteCatalogReturnsDirectorySyncError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	err := writeCatalogAtomicWithSync(path, []byte("new"), func(string) error { return errors.New("sync failed") })
	if err == nil || !strings.Contains(err.Error(), "sync failed") {
		t.Fatalf("directory sync error = %v", err)
	}
}

func TestWriteCatalogNoReplacePreservesExistingCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte("current"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCatalogAtomicNoReplace(path, []byte("stale")); err == nil {
		t.Fatal("no-replace catalog publish overwrote an existing target")
	}
	payload, err := os.ReadFile(path)
	if err != nil || string(payload) != "current" {
		t.Fatalf("catalog payload = %q, %v", payload, err)
	}
}
