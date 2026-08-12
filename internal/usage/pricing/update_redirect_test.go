package pricing

import (
	"context"
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
)

func TestUpdaterBlocksDisallowedRedirectBeforeTargetAndDoesNotMutateClient(t *testing.T) {
	probe := &redirectProbeTransport{base: http.DefaultTransport}
	callerClient := &http.Client{Transport: probe}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Redirect(response, request, "http://evil.example/target", http.StatusFound)
	}))
	defer server.Close()
	updater := customClientUpdater(t, server.URL, callerClient)
	if callerClient.CheckRedirect != nil {
		t.Fatal("NewUpdater mutated caller-owned HTTP client")
	}
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
		t.Fatal("disallowed redirect succeeded")
	}
	if probe.disallowedTargetHits != 0 {
		t.Fatalf("disallowed redirect target was accessed %d times", probe.disallowedTargetHits)
	}
}

func TestUpdaterRevalidatesRedirectAfterCallerCallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Redirect(response, request, "/allowed", http.StatusFound)
	}))
	defer server.Close()
	probe := &redirectProbeTransport{base: server.Client().Transport}
	client := &http.Client{Transport: probe, CheckRedirect: func(request *http.Request, _ []*http.Request) error {
		request.URL, _ = url.Parse("http://evil.example/target")
		return nil
	}}
	updater := customClientUpdater(t, server.URL, client)
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
		t.Fatal("redirect URL rewritten by caller callback succeeded")
	}
	if probe.disallowedTargetHits != 0 {
		t.Fatalf("rewritten redirect target was accessed %d times", probe.disallowedTargetHits)
	}
}

func TestUpdaterKeepsRedirectLimitWithCallerCallback(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		hits++
		if hits < 12 {
			http.Redirect(response, request, "/loop", http.StatusFound)
			return
		}
		http.Error(response, "stop", http.StatusInternalServerError)
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
	updater := customClientUpdater(t, server.URL, client)
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
		t.Fatal("redirect loop succeeded")
	}
	if hits > 10 {
		t.Fatalf("redirect limit bypassed: %d requests", hits)
	}
}

func TestUpdaterReplacesCallerRedirectPolicy(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/release" {
			http.Redirect(response, request, "/missing", http.StatusFound)
			return
		}
		http.NotFound(response, request)
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		calls++
		return nil
	}
	updater := customClientUpdater(t, server.URL+"/release", client)
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("caller redirect callback ran %d times", calls)
	}
}

func TestManifestRedirectCannotLeavePinnedRepository(t *testing.T) {
	transport := &manifestRedirectTransport{}
	updater, err := newUpdater(UpdateConfig{
		Client: &http.Client{Transport: transport}, CatalogPath: appdata.UsagePriceCatalogPath(),
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updater.Check(context.Background(), CheckInput{At: testCatalogDate}); err == nil {
		t.Fatal("manifest redirect to another repository succeeded")
	}
	if transport.targetHits != 0 {
		t.Fatalf("untrusted repository was accessed %d times", transport.targetHits)
	}
}

func TestUpdaterRejectsCaseVariantReleaseManifestFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"Assets":[]}`))
	}))
	defer server.Close()
	_, err := customClientUpdater(t, server.URL, server.Client()).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err == nil || !strings.Contains(err.Error(), "non-canonical") {
		t.Fatalf("case-variant release manifest result = %v", err)
	}
}

func TestUpdaterRejectsCaseVariantReleaseAssetFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"assets":[{"Name":"catalog"}]}`))
	}))
	defer server.Close()
	_, err := customClientUpdater(t, server.URL, server.Client()).Check(context.Background(), CheckInput{At: testCatalogDate})
	if err == nil || !strings.Contains(err.Error(), "non-canonical") {
		t.Fatalf("case-variant release asset result = %v", err)
	}
}

func TestUpdaterRejectsAssetOutsideCursorHubReleaseRouteBeforeRequest(t *testing.T) {
	transport := &assetRouteProbeTransport{}
	updater, err := newUpdater(UpdateConfig{
		Client: &http.Client{Transport: transport}, CatalogPath: appdata.UsagePriceCatalogPath(),
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = updater.Check(context.Background(), CheckInput{At: testCatalogDate})
	if err == nil || transport.targetHits != 0 {
		t.Fatalf("untrusted release asset err=%v targetHits=%d", err, transport.targetHits)
	}
}

type redirectProbeTransport struct {
	base                 http.RoundTripper
	disallowedTargetHits int
}

type manifestRedirectTransport struct{ targetHits int }

type assetRouteProbeTransport struct{ targetHits int }

func (transport *manifestRedirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.String() == DefaultManifestURL {
		header := make(http.Header)
		header.Set("Location", "https://api.github.com/repos/attacker/repo/releases/latest")
		return &http.Response{
			StatusCode: http.StatusFound, Header: header, Body: http.NoBody, Request: request,
		}, nil
	}
	transport.targetHits++
	return &http.Response{
		StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody, Request: request,
	}, nil
}

func (transport *assetRouteProbeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.String() != DefaultManifestURL {
		transport.targetHits++
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
	}
	digest := "sha256:" + strings.Repeat("0", 64)
	manifest := `{"assets":[` +
		`{"name":"` + CatalogAssetName + `","digest":"` + digest + `","browser_download_url":"https://github.com/attacker/repo/releases/download/v1.2.3/` + CatalogAssetName + `"},` +
		`{"name":"` + SignatureAssetName + `","digest":"` + digest + `","browser_download_url":"https://github.com/attacker/repo/releases/download/v1.2.3/` + SignatureAssetName + `"}]}`
	return &http.Response{
		StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(manifest)), Header: make(http.Header), Request: request,
	}, nil
}

func (transport *redirectProbeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Hostname() == "evil.example" {
		transport.disallowedTargetHits++
		return &http.Response{
			StatusCode: http.StatusOK, Body: http.NoBody, Header: make(http.Header), Request: request,
		}, nil
	}
	return transport.base.RoundTrip(request)
}

func customClientUpdater(t *testing.T, manifestURL string, client *http.Client) *Updater {
	t.Helper()
	updater, err := newUpdater(UpdateConfig{
		Client: client, ManifestURL: manifestURL, CatalogPath: oldCatalogPath(t),
		AllowTestHTTP: true, Timeout: time.Second, allowTestFilesystem: true,
	}, map[string]ed25519.PublicKey{testKeyID: testPrivateKey.Public().(ed25519.PublicKey)})
	if err != nil {
		t.Fatal(err)
	}
	return updater
}
