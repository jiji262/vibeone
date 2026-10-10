package pricing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/netproxy"
)

const (
	communityFetchTimeout = 30 * time.Second
	communityMaxRedirects = 3
	// communityUserAgent 与 Go 默认值相同:不带应用名、版本与设备信息。
	communityUserAgent = "Go-http-client/1.1"
	// communityTrustedSuffix:重定向只允许落在 githubusercontent 域。
	communityTrustedSuffix = ".githubusercontent.com"
)

var (
	// ErrCommunityFetchFailed:没拿到社区价格表(网络、HTTP 状态、重定向不可信)。
	ErrCommunityFetchFailed = errors.New("community price fetch failed")
	// ErrCommunityTableRejected:拿到了,但内容没通过校验;现有副本保留不动。
	ErrCommunityTableRejected = errors.New("community price table rejected")
)

// productionCommunityFetchAllowed 只由代理测试临时置位;其余测试进程一律不访问真实地址。
var productionCommunityFetchAllowed atomic.Bool

// CommunityFetcherConfig 配置社区价格表的拉取;生产只传零值,地址写死为 CommunityTableURL。
type CommunityFetcherConfig struct {
	Client        *http.Client // nil = 按应用内出站代理设置选路的客户端
	Now           func() time.Time
	endpoint      string
	allowTestHTTP bool
}

// CommunityFetcher 拉取、校验并存放 LiteLLM 社区价格表,缓存当前生效的一份。
type CommunityFetcher struct {
	client        *http.Client
	endpoint      string
	allowTestHTTP bool
	now           func() time.Time
	storage       communityStorage
	mu            sync.Mutex
	cached        *CommunityTable
	failedSHA     string // 读失败的副本;failedAt 之后 communityReloadInterval 内不重读
	failedAt      time.Time
}

type communityResponse struct {
	payload     []byte
	etag        string
	notModified bool
}

// NewCommunityFetcher 只校验配置,不做任何 I/O。
func NewCommunityFetcher(config CommunityFetcherConfig) (*CommunityFetcher, error) {
	endpoint := config.endpoint
	if endpoint == "" {
		endpoint = CommunityTableURL
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || !parsed.IsAbs() {
		return nil, fmt.Errorf("invalid community price endpoint %q", endpoint)
	}
	if err := validateCommunityEndpoint(parsed, config.allowTestHTTP); err != nil {
		return nil, err
	}
	client := config.Client
	if client == nil {
		client = netproxy.NewHTTPClient(communityFetchTimeout)
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &CommunityFetcher{client: communityHTTPClient(client, config.allowTestHTTP), endpoint: endpoint,
		allowTestHTTP: config.allowTestHTTP, now: now}, nil
}

func (fetcher *CommunityFetcher) download(ctx context.Context, etag string) (communityResponse, error) {
	if err := fetcher.refuseInTests(); err != nil {
		return communityResponse{}, fetchFailed(err)
	}
	ctx, cancel := context.WithTimeout(ctx, communityFetchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fetcher.endpoint, nil)
	if err != nil {
		return communityResponse{}, fmt.Errorf("create community price request: %w", err)
	}
	request.Header.Set("User-Agent", communityUserAgent)
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := fetcher.client.Do(request)
	if err != nil {
		return communityResponse{}, fetchFailed(fmt.Errorf("fetch community prices: %w", err))
	}
	defer response.Body.Close()
	return fetcher.readResponse(response, etag)
}

func (fetcher *CommunityFetcher) readResponse(response *http.Response, etag string) (communityResponse, error) {
	if response.Request == nil || response.Request.URL == nil {
		return communityResponse{}, fetchFailed(fmt.Errorf("community price response is missing final URL"))
	}
	if err := validateCommunityEndpoint(response.Request.URL, fetcher.allowTestHTTP); err != nil {
		return communityResponse{}, fetchFailed(err)
	}
	switch response.StatusCode {
	case http.StatusNotModified:
		if etag == "" {
			return communityResponse{}, fetchFailed(fmt.Errorf("community prices returned 304 without a conditional request"))
		}
		return communityResponse{notModified: true, etag: etag}, nil
	case http.StatusOK:
		payload, err := readCommunityBody(response.Body)
		if err != nil {
			return communityResponse{}, err
		}
		received := response.Header.Get("ETag")
		if !validCommunityETag(received) {
			received = ""
		}
		return communityResponse{payload: payload, etag: received}, nil
	default:
		return communityResponse{}, fetchFailed(&HTTPStatusError{StatusCode: response.StatusCode})
	}
}

// readCommunityBody:读一半断开算没拿到;超过体积上限算内容不合格。
func readCommunityBody(body io.Reader) ([]byte, error) {
	payload, err := io.ReadAll(io.LimitReader(body, MaxCommunityTableBytes+1))
	if err != nil {
		return nil, fetchFailed(fmt.Errorf("read community prices: %w", err))
	}
	if len(payload) > MaxCommunityTableBytes {
		return nil, tableRejected(fmt.Errorf("community prices exceed %d bytes", MaxCommunityTableBytes))
	}
	return payload, nil
}

func fetchFailed(err error) error { return fmt.Errorf("%w: %w", ErrCommunityFetchFailed, err) }

func tableRejected(err error) error { return fmt.Errorf("%w: %w", ErrCommunityTableRejected, err) }

func (fetcher *CommunityFetcher) refuseInTests() error {
	if !testing.Testing() || fetcher.allowTestHTTP || productionCommunityFetchAllowed.Load() {
		return nil
	}
	return fmt.Errorf("测试进程拒绝访问 %s", CommunityTableURL)
}

func communityHTTPClient(base *http.Client, allowTestHTTP bool) *http.Client {
	client := *base
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= communityMaxRedirects {
			return fmt.Errorf("community prices: stopped after %d redirects", communityMaxRedirects)
		}
		return validateCommunityEndpoint(request.URL, allowTestHTTP)
	}
	return &client
}

// validateCommunityEndpoint 只放行 https 的 githubusercontent 域;测试另放行本机回环。
func validateCommunityEndpoint(target *url.URL, allowTestHTTP bool) error {
	if allowedTestEndpoint(target, allowTestHTTP) {
		return nil
	}
	host := strings.ToLower(target.Hostname())
	trusted := host == strings.TrimPrefix(communityTrustedSuffix, ".") || strings.HasSuffix(host, communityTrustedSuffix)
	if target.Scheme != "https" || target.User != nil || target.Port() != "" || !trusted {
		return fmt.Errorf("community price URL is not trusted: %q", target.Redacted())
	}
	return nil
}
