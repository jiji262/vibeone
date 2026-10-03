package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/realtime"
)

const (
	probeBodyMarker   = "VIBEONE_PROBE_MARKER_" // 21 字节,3 的倍数,base64 后按固定 28 字符周期出现
	probeUpstreamKey  = "sk-probe-FAKE-UPSTREAM"
	probeClientKey    = "sk-probe-FAKE-CLIENT"
	probeKeyPrefix    = "sk-probe-FAKE"
	probeModelID      = "claude-sonnet-4-6"
	probeSSEDeltas    = 20
	probeShutdownWait = 2 * time.Minute
)

const probeJSONResponse = `{"id":"msg_probe_json","type":"message","role":"assistant","model":"claude-sonnet-4-6",` +
	`"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1000,"output_tokens":2}}`

// probeRelay 是一条生产装配的 relay:NewDesktopUsage 的默认依赖图 + relay.NewHost + SetUsageObserver,
// 与 client/service.go ensureRelayHost 同构。唯一的测试替身是 newObserver 外层的透传 spy。
type probeRelay struct {
	host     *relay.Host
	baseURL  string
	client   *http.Client
	desktop  *DesktopUsage
	queue    *realtime.RelayQueue
	observer *relay.UsageObserver
}

func startProbeRelay(tb testing.TB, ctx context.Context, upstreamURL string, withObserver bool) *probeRelay {
	tb.Helper()
	probe := &probeRelay{}
	if withObserver {
		probe.attachProductionCapture(tb, ctx)
	}
	manager := newProbeConfigManager(tb, upstreamURL)
	host, err := relay.NewHost(manager)
	if err != nil {
		tb.Fatalf("relay.NewHost: %v", err)
	}
	host.SetUsageObserver(probe.observer)
	if err := host.Start(); err != nil {
		tb.Fatalf("relay host start: %v", err)
	}
	probe.host, probe.baseURL = host, host.BaseURL()
	probe.client = &http.Client{Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 4}}
	tb.Cleanup(func() {
		probe.client.CloseIdleConnections()
		_ = host.Stop(context.Background())
	})
	return probe
}

func (probe *probeRelay) attachProductionCapture(tb testing.TB, ctx context.Context) {
	tb.Helper()
	deps := defaultDesktopUsageDependencies()
	production := deps.newObserver
	deps.newObserver = func(queue *realtime.RelayQueue, lease relay.UsageSequenceLease) (*relay.UsageObserver, error) {
		observer, err := production(queue, lease)
		probe.queue, probe.observer = queue, observer
		return observer, err
	}
	desktop, err := newDesktopUsage(DesktopUsageConfig{}, deps)
	if err != nil || probe.observer == nil {
		tb.Fatalf("newDesktopUsage(production deps): err=%v observer=%v", err, probe.observer != nil)
	}
	if err := desktop.Start(ctx); err != nil {
		tb.Fatalf("DesktopUsage.Start(relay worker): %v", err)
	}
	probe.desktop = desktop
	tb.Cleanup(func() { probe.shutdownDesktop(tb) })
}

// shutdownDesktop 先有界等待 worker 排空;超时则取消,再等 worker 真正退出,
// 否则 TempDir 清理会与仍在写盘的 worker 竞争。
func (probe *probeRelay) shutdownDesktop(tb testing.TB) {
	if probe.desktop == nil {
		return
	}
	first, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := probe.desktop.Shutdown(first)
	cancel()
	if err == nil {
		return
	}
	tb.Logf("PROBE desktop shutdown first pass: %v (retrying)", err)
	second, cancelSecond := context.WithTimeout(context.Background(), probeShutdownWait)
	defer cancelSecond()
	if err := probe.desktop.Shutdown(second); err != nil {
		tb.Logf("PROBE desktop shutdown second pass: %v", err)
	}
}

func newProbeConfigManager(tb testing.TB, upstreamURL string) *serverconfig.Manager {
	tb.Helper()
	dir := tb.TempDir()
	manager, err := serverconfig.NewManager(context.Background(),
		serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir))
	if err != nil {
		tb.Fatalf("config manager: %v", err)
	}
	cfg := manager.Current()
	cfg.RelayListenAddr = freeLoopbackAddr(tb)
	cfg.Providers = []serverconfig.ProviderConfig{{DisplayName: "Probe", Type: "anthropic", BaseURL: upstreamURL,
		APIKey: probeUpstreamKey, Models: []serverconfig.ProviderModelConfig{{ModelID: probeModelID, Enabled: true}}}}
	cfg.Clients = map[string]serverconfig.ClientBindingConfig{}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		tb.Fatalf("save providers: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		tb.Fatalf("save binding: %v", err)
	}
	return manager
}

func freeLoopbackAddr(tb testing.TB) string {
	tb.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("reserve loopback port: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	return addr
}

// newProbeUpstream 读完整请求体后返回小 JSON;?probe=sse 时返回逐帧 Flush 的 Anthropic SSE。
func newProbeUpstream(tb testing.TB) *httptest.Server {
	tb.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Query().Get("probe") != "sse" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, probeJSONResponse)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, event := range probeSSEEvents() {
			_, _ = io.WriteString(w, event)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	tb.Cleanup(server.Close)
	return server
}

func probeSSEEvents() []string {
	frame := func(name, data string) string { return "event: " + name + "\ndata: " + data + "\n\n" }
	events := []string{
		frame("message_start", `{"type":"message_start","message":{"id":"msg_probe_sse","type":"message","role":"assistant",`+
			`"model":"claude-sonnet-4-6","content":[],"usage":{"input_tokens":1000,"output_tokens":1}}}`),
		frame("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
	}
	for index := 0; index < probeSSEDeltas; index++ {
		events = append(events, frame("content_block_delta",
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"delta-`+strconv.Itoa(index)+`"}}`))
	}
	return append(events,
		frame("content_block_stop", `{"type":"content_block_stop","index":0}`),
		frame("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":20}}`),
		frame("message_stop", `{"type":"message_stop"}`))
}

// buildProbeBody 生成总长约 size 字节的 Anthropic 请求体,content 用标记串填满。
func buildProbeBody(size int, stream bool) []byte {
	prefix := `{"model":"` + probeModelID + `","max_tokens":16,"stream":` + strconv.FormatBool(stream) +
		`,"messages":[{"role":"user","content":"`
	suffix := `"}]}`
	repeat := max(1, (size-len(prefix)-len(suffix))/len(probeBodyMarker))
	return []byte(prefix + strings.Repeat(probeBodyMarker, repeat) + suffix)
}

type probeResponse struct {
	status   int
	bytes    int
	duration time.Duration
}

func (probe *probeRelay) post(ctx context.Context, body []byte, sse bool, requestID string) (probeResponse, error) {
	target := probe.baseURL + "/claude/v1/messages"
	if sse {
		target += "?probe=sse"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return probeResponse{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+probeClientKey)
	request.Header.Set("X-Request-Id", requestID)
	started := time.Now()
	response, err := probe.client.Do(request)
	if err != nil {
		return probeResponse{}, err
	}
	defer response.Body.Close()
	read, err := io.Copy(io.Discard, response.Body)
	return probeResponse{status: response.StatusCode, bytes: int(read), duration: time.Since(started)}, err
}

// waitQueueDrained 轮询到 RelayQueue.PendingCount()==0:Complete 只在 SubmitDurable
// 成功或记为 gap 后调用,所以 0 意味着所有已接收 envelope 都已到终态。
func waitQueueDrained(queue *realtime.RelayQueue, limit time.Duration) (time.Duration, bool) {
	started := time.Now()
	for queue.PendingCount() != 0 {
		if time.Since(started) > limit {
			return time.Since(started), false
		}
		time.Sleep(2 * time.Millisecond)
	}
	return time.Since(started), true
}
