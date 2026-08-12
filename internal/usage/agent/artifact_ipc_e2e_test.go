package agent_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/runtime"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

func TestArtifactPagesRoundTripRealBlobOverIPC(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	payload := bytes.Repeat([]byte("cursorhub-page\x00"), (1<<20)/15+19)
	blobs := store.NewBlobStore()
	artifact, err := blobs.Put(context.Background(), bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := runtime.NewArtifactReader(artifactMetadata{artifact}, blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := usageService.New(usageService.Config{
		Repository: artifactRepository{}, ArtifactReader: reader, SettingsStore: artifactSettings{},
		ScanController: artifactScans{}, PricingUpdater: artifactPricing{}, AgentControl: artifactControl{}, OTelControl: artifactControl{},
		ArtifactReadLimit: 128 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	client := newArtifactClient(t, service)
	joined := readAllPages(t, client, artifact.ID, int64(len(payload)))
	if !bytes.Equal(joined, payload) {
		t.Fatalf("joined payload mismatch: got %d want %d", len(joined), len(payload))
	}
	eof, err := client.GetArtifact(context.Background(), usage.ArtifactQuery{ID: artifact.ID, Offset: int64(len(payload)), Limit: 1})
	if err != nil || len(eof.Content) != 0 || eof.Truncated || eof.TotalBytes != int64(len(payload)) {
		t.Fatalf("EOF page = %#v err=%v", eof, err)
	}
}

func readAllPages(t *testing.T, client *agent.Client, id string, total int64) []byte {
	t.Helper()
	var joined []byte
	for offset := int64(0); ; {
		page, err := client.GetArtifact(context.Background(), usage.ArtifactQuery{ID: id, Offset: offset, Limit: 128 << 10})
		if err != nil || page.Offset != offset || page.TotalBytes != total {
			t.Fatalf("page offset=%d got=%#v err=%v", offset, page, err)
		}
		joined = append(joined, page.Content...)
		if !page.Truncated {
			return joined
		}
		if len(page.Content) == 0 {
			t.Fatal("truncated page must advance")
		}
		offset += int64(len(page.Content))
	}
}

func newArtifactClient(t *testing.T, service agent.Service) *agent.Client {
	t.Helper()
	token := strings.Repeat("j", 43)
	server, err := agent.NewServer(agent.ServerConfig{Service: service, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	client, err := agent.NewClient(agent.ClientConfig{Paths: agent.IPCPaths{Endpoint: "injected"}, Token: token, HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL)})
	if err != nil {
		t.Fatal(err)
	}
	return client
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

type artifactMetadata struct{ artifact usage.Artifact }

func (metadata artifactMetadata) GetArtifactMetadata(context.Context, string) (usage.Artifact, error) {
	return metadata.artifact, nil
}

type artifactRepository struct{ usageService.Repository }
type artifactSettings struct{ usageService.SettingsStore }
type artifactScans struct{ usageService.ScanController }
type artifactPricing struct{ usageService.PricingUpdater }
type artifactControl struct{ usageService.AgentControl }
