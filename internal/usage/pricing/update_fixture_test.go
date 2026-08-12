package pricing

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type updateFixture struct {
	catalog, signature             []byte
	catalogDigest, sigDigest       string
	catalogAssets, signatureAssets int
}

func signedFixture(payload []byte) updateFixture {
	signature := signedEnvelopeBytes(payload, testKeyID, testPrivateKey)
	return updateFixture{
		catalog: payload, signature: signature,
		catalogDigest: sha256Digest(payload), sigDigest: sha256Digest(signature),
		catalogAssets: 1, signatureAssets: 1,
	}
}

func oversizedSignatureFixture(payload []byte) updateFixture {
	fixture := signedFixture(payload)
	fixture.signature = make([]byte, maxSignatureBytes+1)
	fixture.sigDigest = sha256Digest(fixture.signature)
	return fixture
}

func signedEnvelopeBytes(payload []byte, keyID string, privateKey ed25519.PrivateKey) []byte {
	envelope := map[string]string{
		"key_id": keyID, "signature_base64": base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload)),
	}
	encoded, _ := json.Marshal(envelope)
	return encoded
}

func updateFixtureServer(t *testing.T, fixture updateFixture) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		hits++
		switch request.URL.Path {
		case "/catalog":
			_, _ = response.Write(fixture.catalog)
		case "/signature":
			_, _ = response.Write(fixture.signature)
		default:
			assets := fixtureAssets(server.URL, fixture)
			_ = json.NewEncoder(response).Encode(map[string]any{"assets": assets})
		}
	}))
	return server, &hits
}

func fixtureAssets(baseURL string, fixture updateFixture) []map[string]string {
	assets := make([]map[string]string, 0, fixture.catalogAssets+fixture.signatureAssets)
	for range fixture.catalogAssets {
		assets = append(assets, asset(CatalogAssetName, fixture.catalogDigest, baseURL+"/catalog"))
	}
	for range fixture.signatureAssets {
		assets = append(assets, asset(SignatureAssetName, fixture.sigDigest, baseURL+"/signature"))
	}
	return assets
}

func asset(name, digest, downloadURL string) map[string]string {
	return map[string]string{"name": name, "digest": digest, "browser_download_url": downloadURL}
}

type testUpdaterInput struct {
	server  *httptest.Server
	path    string
	aliases map[string]string
	timeout time.Duration
}

func testUpdater(t *testing.T, input testUpdaterInput) *Updater {
	t.Helper()
	updater, err := newUpdater(UpdateConfig{
		Client: input.server.Client(), ManifestURL: input.server.URL + "/release",
		CatalogPath: input.path, Aliases: input.aliases, Timeout: input.timeout, AllowTestHTTP: true,
		allowTestFilesystem: true,
		Now:                 func() time.Time { return testCatalogDate },
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatalf("new updater: %v", err)
	}
	return updater
}

func mustEmbeddedCatalog(t *testing.T) Catalog {
	t.Helper()
	catalog, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func mustCatalogJSON(t *testing.T, catalog Catalog) []byte {
	t.Helper()
	payload, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func oldCatalogPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte("old-catalog"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertOldCatalog(t *testing.T, path string) {
	t.Helper()
	payload, _ := os.ReadFile(path)
	if string(payload) != "old-catalog" {
		t.Fatalf("old catalog overwritten with %q", payload)
	}
}

func sha256Digest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type countingRoundTripper struct{ calls *int }

func (transport countingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	*transport.calls++
	return nil, fmt.Errorf("unexpected request")
}
