package pricing

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// specCommunityFetchTimeout 是 spec 写明的单次拉取超时;按字面值钉住,改常量也会变红。
const specCommunityFetchTimeout = 30 * time.Second

// loopbackOnlyTransport 只把请求交给本机 httptest 服务器;其余主机记账后直接报错,绝不真的拨号。
type loopbackOnlyTransport struct {
	base      http.RoundTripper
	mu        sync.Mutex
	outbound  []string
	deadlines []time.Time
	undated   int
}

func (transport *loopbackOnlyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.mu.Lock()
	if deadline, ok := request.Context().Deadline(); ok {
		transport.deadlines = append(transport.deadlines, deadline)
	} else {
		transport.undated++
	}
	loopback := isLoopbackHost(request.URL.Hostname())
	if !loopback {
		transport.outbound = append(transport.outbound, request.URL.Host)
	}
	transport.mu.Unlock()
	if !loopback {
		return nil, errors.New("test transport refuses non-loopback host")
	}
	return transport.base.RoundTrip(request)
}

func newGuardedCommunityFetcher(t *testing.T, server *httptest.Server) (*CommunityFetcher, *loopbackOnlyTransport) {
	t.Helper()
	transport := &loopbackOnlyTransport{base: server.Client().Transport}
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{Client: &http.Client{Transport: transport},
		endpoint: server.URL + "/model_prices_and_context_window.json", allowTestHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	return fetcher, transport
}

// 不可信的重定向目标在发出请求之前就被拦下:去掉 CheckRedirect 的白名单,请求会先到达传输层。
func TestCommunityDownloadNeverDialsUntrustedRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "https://evil.example/prices.json", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	fetcher, transport := newGuardedCommunityFetcher(t, server)
	_, err := fetcher.download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("redirect error = %v", err)
	}
	if len(transport.outbound) != 0 {
		t.Fatalf("redirect reached %q before the whitelist check", transport.outbound)
	}
}

// 可信域内的重定向也有次数上限;服务器在多给几次之后改回 200,去掉上限时下载会成功。
func TestCommunityDownloadStopsRedirectLoop(t *testing.T) {
	const giveUpAfter = communityMaxRedirects * 2
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if hits.Add(1) > giveUpAfter {
			_, _ = writer.Write([]byte("{}"))
			return
		}
		http.Redirect(writer, request, "/again", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	fetcher, _ := newGuardedCommunityFetcher(t, server)
	_, err := fetcher.download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "redirects") {
		t.Fatalf("redirect loop error = %v", err)
	}
	if got := hits.Load(); got != communityMaxRedirects {
		t.Fatalf("server hits = %d, want %d", got, communityMaxRedirects)
	}
}

// 响应的最终地址再核一次:即使 CheckRedirect 被绕过,也不接受白名单外的来源。
func TestCommunityResponseRejectsUntrustedFinalURL(t *testing.T) {
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{
		endpoint: "http://127.0.0.1/model_prices_and_context_window.json", allowTestHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	final, err := url.Parse("https://evil.example/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
		Request: &http.Request{URL: final}, Body: io.NopCloser(strings.NewReader("{}"))}
	if _, err := fetcher.readResponse(response, ""); !errors.Is(err, ErrCommunityFetchFailed) ||
		!strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("untrusted final URL error = %v", err)
	}
}

// countingReader 产出 remaining 个字节并记下被读走多少。
type countingReader struct {
	remaining int64
	consumed  int64
}

func (reader *countingReader) Read(buffer []byte) (int, error) {
	if reader.remaining <= 0 {
		return 0, io.EOF
	}
	count := min(int64(len(buffer)), reader.remaining)
	reader.remaining -= count
	reader.consumed += count
	return int(count), nil
}

// 恰好等于上限的正文照收;超过上限时最多读上限加一个字节就停,不把整个响应读进内存。
func TestReadCommunityBodyAcceptsExactLimitAndStopsReadingPastIt(t *testing.T) {
	exact := &countingReader{remaining: MaxCommunityTableBytes}
	if payload, err := readCommunityBody(exact); err != nil || len(payload) != MaxCommunityTableBytes {
		t.Fatalf("exact-limit body = %d bytes, %v", len(payload), err)
	}
	oversize := &countingReader{remaining: 2 * MaxCommunityTableBytes}
	if _, err := readCommunityBody(oversize); !errors.Is(err, ErrCommunityTableRejected) {
		t.Fatalf("oversize body error = %v, want ErrCommunityTableRejected", err)
	}
	if limit := int64(MaxCommunityTableBytes) + 1; oversize.consumed > limit {
		t.Fatalf("read %d bytes from an oversize body, want at most %d", oversize.consumed, limit)
	}
}

// 每次拉取都带 30 秒的截止时间,与调用方 ctx 是否有截止无关。
func TestCommunityDownloadBoundsRequestByFetchTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)
	fetcher, transport := newGuardedCommunityFetcher(t, server)
	started := time.Now()
	if _, err := fetcher.download(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	finished := time.Now()
	if transport.undated != 0 || len(transport.deadlines) != 1 {
		t.Fatalf("requests without deadline = %d, with deadline = %d", transport.undated, len(transport.deadlines))
	}
	deadline := transport.deadlines[0]
	if deadline.Before(started.Add(specCommunityFetchTimeout)) || deadline.After(finished.Add(specCommunityFetchTimeout)) {
		t.Fatalf("request deadline = %s after start, want %s", deadline.Sub(started), specCommunityFetchTimeout)
	}
}

// 生产客户端(netproxy)自身也带同一个超时,读正文阶段同样受限。
func TestProductionCommunityClientUsesFetchTimeout(t *testing.T) {
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if fetcher.client.Timeout != specCommunityFetchTimeout {
		t.Fatalf("production client timeout = %s, want %s", fetcher.client.Timeout, specCommunityFetchTimeout)
	}
}
