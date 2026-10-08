package client

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

const (
	// reloadEventDeadline 是等热重载广播的上限:热重载有 500ms 节流,上限放宽到全量并行测试也够用。
	reloadEventDeadline = 10 * time.Second
	reloadPollInterval  = 20 * time.Millisecond
	// reloadQuietWindow 长于热重载节流(500ms),用来确认文件没再变时不会重复广播。
	reloadQuietWindow = 700 * time.Millisecond
)

// configEventRecorder 记下 user-config:changed 的每次广播。
type configEventRecorder struct {
	mu     sync.Mutex
	events []UserConfig
}

func (recorder *configEventRecorder) record(cfg UserConfig) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.events = append(recorder.events, cfg)
}

func (recorder *configEventRecorder) count() int {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return len(recorder.events)
}

func (recorder *configEventRecorder) lastProviderNames() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.events) == 0 {
		return nil
	}
	names := []string{}
	for _, provider := range recorder.events[len(recorder.events)-1].Providers {
		names = append(names, provider.DisplayName)
	}
	return names
}

// newReloadTestService 经 ensureBackendHost 挂上真实 backend host(与生产同一条挂载路径),
// 把 user-config:changed 广播记进返回的 recorder。
func newReloadTestService(t *testing.T) (*ProxyService, string, *configEventRecorder) {
	t.Helper()
	configPath, dir, store := newTestClientStore(t)
	events := &configEventRecorder{}
	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		configChangedSink:   events.record,
	}
	if err := service.ensureBackendHost(); err != nil {
		t.Fatalf("ensure backend host: %v", err)
	}
	stopBackendHostAtCleanup(t, service.backendHost)
	return service, configPath, events
}

// writeConfigOutsideApp 模拟用户在应用外改 config.yaml:用另一个 Store 写入完整归一化内容,
// 并把 mtime 推到未来,保证热重载按 (size, mtime) 认出变化。
func writeConfigOutsideApp(t *testing.T, configPath string, providerName string) {
	t.Helper()
	outside := serverconfig.NewStore(configPath, t.TempDir())
	cfg, err := outside.Load(context.Background())
	if err != nil {
		t.Fatalf("load outside: %v", err)
	}
	cfg.Providers = restoreTestProviders(t, providerName)
	cfg.ModelAdapters = nil
	if _, err := outside.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save outside: %v", err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(configPath, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

// pollConfigReads 在 window 内反复读配置(触发惰性热重载),广播数达到 want 即返回。
func pollConfigReads(t *testing.T, service *ProxyService, events *configEventRecorder, want int, window time.Duration) {
	t.Helper()
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if _, err := service.LoadUserConfig(); err != nil {
			t.Fatalf("load: %v", err)
		}
		if events.count() >= want {
			return
		}
		time.Sleep(reloadPollInterval)
	}
}

// TestExplicitSaveEmitsUserConfigChangedOnlyOnce 钉住:显式保存照旧只广播一次;
// 越过热重载节流后再读配置,自己的写入不被当成外部改动再广播。
func TestExplicitSaveEmitsUserConfigChangedOnlyOnce(t *testing.T) {
	service, _, events := newReloadTestService(t)
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) {
		cfg.Providers = restoreTestProviders(t, "Saved")
		cfg.ModelAdapters = nil
	})
	if got := events.count(); got != 1 {
		t.Fatalf("显式保存应广播恰好一次,实际 %d", got)
	}
	pollConfigReads(t, service, events, 2, reloadQuietWindow)
	if got := events.count(); got != 1 {
		t.Fatalf("自己的写入不应再被热重载广播,实际 %d", got)
	}
	if names := events.lastProviderNames(); !slices.Equal(names, []string{"Saved"}) {
		t.Fatalf("广播内容应是保存后的配置,实际 %v", names)
	}
}

// TestHotReloadEmitsUserConfigChangedOnce 钉住:应用外改了 config.yaml,热重载成功后广播一次手改后的配置;
// 文件没再变时不重复广播。
func TestHotReloadEmitsUserConfigChangedOnce(t *testing.T) {
	service, configPath, events := newReloadTestService(t)
	writeConfigOutsideApp(t, configPath, "HandEdited")
	pollConfigReads(t, service, events, 1, reloadEventDeadline)
	if got := events.count(); got != 1 {
		t.Fatalf("热重载成功应广播一次,实际 %d", got)
	}
	if names := events.lastProviderNames(); !slices.Equal(names, []string{"HandEdited"}) {
		t.Fatalf("广播内容应是手改后的配置,实际 %v", names)
	}
	pollConfigReads(t, service, events, 2, reloadQuietWindow)
	if got := events.count(); got != 1 {
		t.Fatalf("文件没再变不应重复广播,实际 %d", got)
	}
}
