package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestClientReportsTypedUnavailable(t *testing.T) {
	client, err := NewClient(ClientConfig{Paths: IPCPaths{
		Endpoint: filepath.Join(t.TempDir(), "missing.sock"),
		Token:    filepath.Join(t.TempDir(), "missing.token"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetSettings(context.Background())
	if err == nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("GetSettings error = %v, want typed unavailable", err)
	}
	health, err := client.GetHealth(context.Background())
	if err != nil || health.Agent.IPCConnected || health.Agent.Running {
		t.Fatalf("disconnected health = %#v error=%v", health, err)
	}
}

type rewriteTransport struct {
	base   http.RoundTripper
	target *url.URL
}

func (transport rewriteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.URL.Scheme, clone.URL.Host = transport.target.Scheme, transport.target.Host
	return transport.base.RoundTrip(clone)
}

func rewriteClient(client *http.Client, target string) *http.Client {
	parsed, _ := url.Parse(target)
	return &http.Client{Transport: rewriteTransport{base: client.Transport, target: parsed}}
}

func TestClientCallsAuthenticatedServer(t *testing.T) {
	token := strings.Repeat("e", 43)
	server, err := NewServer(ServerConfig{Service: &serviceStub{}, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	client, err := NewClient(ClientConfig{
		Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	if client.http.Timeout != clientTimeout {
		t.Fatalf("injected client timeout = %s", client.http.Timeout)
	}
	health, err := client.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !health.Agent.Running || !health.Agent.IPCConnected {
		t.Fatalf("authenticated health = %#v", health.Agent)
	}
}

func TestClientDeleteOmitsEmptyPresentationFilterAcrossRPC(t *testing.T) {
	stub, client := newIdentityDeleteTestClient(t)

	if _, err := client.Delete(context.Background(), usage.DeleteScope{Identities: []string{"request:r1"}}); err != nil {
		t.Fatal(err)
	}
	if len(stub.scope.Identities) != 1 || stub.scope.Identities[0] != "request:r1" {
		t.Fatalf("server scope = %#v", stub.scope)
	}
	if !stub.scope.Filter.FromUTC.IsZero() || !stub.scope.Filter.ToUTC.IsZero() || stub.scope.Filter.Timezone != "" {
		t.Fatalf("empty filter changed to %#v", stub.scope.Filter)
	}
}

func TestClientDeletePreservesNonEmptyPresentationFilterAcrossRPC(t *testing.T) {
	stub, client := newIdentityDeleteTestClient(t)
	filter := usage.DashboardFilter{
		FromUTC:  time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		ToUTC:    time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC),
		Timezone: "UTC", PricingMode: usage.PricingModeSnapshot,
		Models: []string{"model-a"},
	}

	if _, err := client.Delete(context.Background(), usage.DeleteScope{Identities: []string{"session:s1"}, Filter: filter}); err != nil {
		t.Fatal(err)
	}
	if stub.scope.Filter.Timezone != "UTC" || stub.scope.Filter.Models[0] != "model-a" {
		t.Fatalf("server filter = %#v", stub.scope.Filter)
	}
}

func TestClientForwardsTypedArtifactQueryAcrossRPC(t *testing.T) {
	stub, client := newDeleteTestClient(t)
	query := usage.ArtifactQuery{ID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Offset: 17, Limit: 4096}
	if _, err := client.GetArtifact(context.Background(), query); err != nil {
		t.Fatal(err)
	}
	if stub.artifactQuery != query {
		t.Fatalf("server artifact query = %#v, want %#v", stub.artifactQuery, query)
	}
}

func TestClientReadsAnnualSummaryAcrossRPC(t *testing.T) {
	_, client := newDeleteTestClient(t)
	summary, err := client.GetAnnualSummary(context.Background(), usage.AnnualSummaryQuery{Year: 2026, Timezone: "Asia/Shanghai"})
	if err != nil || summary.Year != 2026 || summary.Timezone != "Asia/Shanghai" {
		t.Fatalf("summary = %#v, %v", summary, err)
	}
	want := usage.AnnualTokens{Input: 1, CacheRead: 2, CacheWrite: 3, Output: 4}
	if len(summary.Days) != 1 || summary.Days[0].Tokens != want {
		t.Fatalf("days = %#v", summary.Days)
	}
}

func newDeleteTestClient(t *testing.T) (*serviceStub, *Client) {
	t.Helper()
	token := strings.Repeat("f", 43)
	stub := &serviceStub{}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	client, err := NewClient(ClientConfig{
		Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	return stub, client
}

type identityDeleteService struct {
	Service
	scope usage.DeleteScope
}

func (service *identityDeleteService) Delete(_ context.Context, scope usage.DeleteScope) (usage.DeleteResult, error) {
	service.scope = scope
	return usage.DeleteResult{}, nil
}

func newIdentityDeleteTestClient(t *testing.T) (*identityDeleteService, *Client) {
	t.Helper()
	token := strings.Repeat("k", 43)
	service := &identityDeleteService{}
	server, err := NewServer(ServerConfig{Service: service, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	client, err := NewClient(ClientConfig{
		Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, client
}

func TestClientRemovesLegacyDatabaseAcrossRPC(t *testing.T) {
	token := strings.Repeat("g", 43)
	stub := &serviceStub{removal: usage.LegacyDatabaseRemoval{FreedBytes: 5189615616}}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	client, err := NewClient(ClientConfig{Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if removal, err := client.RemoveLegacyDatabase(context.Background()); err != nil || removal != stub.removal {
		t.Fatalf("removal across RPC = %#v, %v", removal, err)
	}
}

func TestClientUpdatesCommunityPricesAcrossRPC(t *testing.T) {
	token := strings.Repeat("f", 43)
	stub := &serviceStub{community: usage.CommunityPriceUpdateResult{Updated: true, Entries: 321}}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	client, err := NewClient(ClientConfig{Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != 321 {
		t.Fatalf("community update = %#v, %v", result, err)
	}
}
