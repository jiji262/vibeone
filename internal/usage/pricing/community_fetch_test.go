package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestCommunityFetcher(t *testing.T, server *httptest.Server, now func() time.Time) *CommunityFetcher {
	t.Helper()
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{Client: server.Client(), Now: now,
		endpoint: server.URL + "/model_prices_and_context_window.json", allowTestHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	return fetcher
}

// communityFixtureWith 生成 count 条可用的 OpenAI chat 条目,外加 sample_spec 与 extra。
func communityFixtureWith(t *testing.T, count int, salt string, extra map[string]any) []byte {
	t.Helper()
	entries := map[string]any{"sample_spec": map[string]any{"litellm_provider": "openai", "mode": "chat"}}
	for index := range count {
		entries[fmt.Sprintf("gpt-fixture-%s-%03d", salt, index)] = map[string]any{
			"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06,
		}
	}
	for name, value := range extra {
		entries[name] = value
	}
	payload, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func communityFixture(t *testing.T, count int, salt string) []byte {
	return communityFixtureWith(t, count, salt, nil)
}

// 请求只带通用 UA、gzip 协商与 If-None-Match:不带应用名、版本、设备信息,也不带查询参数。
func TestCommunityDownloadSendsOnlyGenericHeaders(t *testing.T) {
	payload := communityFixture(t, MinCommunityEntries, "headers")
	seen := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen <- request.Clone(context.Background())
		writer.Header().Set("ETag", `"v1"`)
		_, _ = writer.Write(payload)
	}))
	t.Cleanup(server.Close)
	response, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), `"v0"`)
	if err != nil || response.etag != `"v1"` || response.notModified {
		t.Fatalf("download = %#v, %v", response, err)
	}
	request := <-seen
	if request.Method != http.MethodGet || request.URL.RawQuery != "" {
		t.Fatalf("request = %s %s", request.Method, request.URL)
	}
	if got := request.Header.Get("User-Agent"); got != communityUserAgent {
		t.Fatalf("User-Agent = %q, want %q", got, communityUserAgent)
	}
	if got := request.Header.Get("If-None-Match"); got != `"v0"` {
		t.Fatalf("If-None-Match = %q", got)
	}
	allowed := map[string]bool{"User-Agent": true, "Accept-Encoding": true, "If-None-Match": true}
	for name := range request.Header {
		if !allowed[name] {
			t.Errorf("unexpected identifying request header %q", name)
		}
	}
}

func TestCommunityDownloadHandlesNotModifiedOnlyWithETag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotModified)
	}))
	t.Cleanup(server.Close)
	fetcher := newTestCommunityFetcher(t, server, time.Now)
	response, err := fetcher.download(context.Background(), `"v1"`)
	if err != nil || !response.notModified || response.etag != `"v1"` {
		t.Fatalf("conditional 304 = %#v, %v", response, err)
	}
	if _, err := fetcher.download(context.Background(), ""); !errors.Is(err, ErrCommunityFetchFailed) {
		t.Fatalf("unconditional 304 err = %v, want ErrCommunityFetchFailed", err)
	}
}

func TestCommunityDownloadRejectsOversizeBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write(bytes.Repeat([]byte(" "), MaxCommunityTableBytes+1))
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityTableRejected) || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("oversize body error = %v", err)
	}
}

func TestCommunityDownloadClassifiesHTTPStatusAsFetchFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("503 error = %v", err)
	}
}

func TestCommunityDownloadRejectsUntrustedRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "https://evil.example/prices.json", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("redirect error = %v", err)
	}
}

func TestCommunityEndpointAllowsOnlyHTTPSGitHubUserContent(t *testing.T) {
	for raw, trusted := range map[string]bool{
		CommunityTableURL: true,
		"https://objects.githubusercontent.com/x.json":       true,
		"http://raw.githubusercontent.com/x.json":            false,
		"https://raw.githubusercontent.com:8443/x.json":      false,
		"https://githubusercontent.com.evil.example/x.json":  false,
		"https://user:pass@raw.githubusercontent.com/x.json": false,
		"https://evil.example/x.json":                        false,
	} {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateCommunityEndpoint(parsed, false); (err == nil) != trusted {
			t.Errorf("%s trusted=%v err=%v", raw, trusted, err)
		}
	}
}

// 测试进程默认不访问真实地址:整包跑 app 测试时,定价维护 hook 不会真的联网。
func TestProductionCommunityFetcherRefusesNetworkInTests(t *testing.T) {
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fetcher.download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "测试进程拒绝") {
		t.Fatalf("production download in test = %v", err)
	}
}
