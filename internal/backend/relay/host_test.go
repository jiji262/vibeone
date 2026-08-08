package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// newTestManager 构造落在临时目录的配置管理器,避免测试污染 ~/.cursorhub。
func newTestManager(t *testing.T, mutate func(*serverconfig.Config)) *serverconfig.Manager {
	t.Helper()
	dir := t.TempDir()
	store := serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir)
	manager, err := serverconfig.NewManager(context.Background(), store)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if mutate != nil {
		cfg := manager.Current()
		mutate(&cfg)
		if _, err := manager.Save(context.Background(), cfg); err != nil {
			t.Fatalf("save config: %v", err)
		}
	}
	return manager
}

func TestHostHealthz(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("healthz = %d %q", recorder.Code, recorder.Body.String())
	}
	if err := host.InProcessHealthCheck(); err != nil {
		t.Fatalf("in-process health: %v", err)
	}
}

func TestHostStartStop(t *testing.T) {
	// 用 127.0.0.1:0 让内核分配端口,避免测试端口冲突。
	// 注意: normalizeListenAddr 拒绝 port 0,所以用 startAddrOverride 测试钩子而非 Save。
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	host.startAddrOverride = "127.0.0.1:0"
	if err := host.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !host.IsRunning() {
		t.Fatal("start 后应为 running")
	}
	response, err := http.Get(host.BaseURL() + "/healthz")
	if err != nil {
		t.Fatalf("loopback healthz: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", response.StatusCode)
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if host.IsRunning() {
		t.Fatal("stop 后不应 running")
	}
}
