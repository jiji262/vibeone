package client

import (
	"context"
	"testing"
	"time"

	backend "cursor/internal/backend"
	serverconfig "cursor/internal/backend/server/config"
)

// testBackendStopTimeout 是收尾 Stop 的预算;Stop 只在等后台工作超时时才会用满。
const testBackendStopTimeout = 5 * time.Second

// newTestBackendHost 建一个真实 backend.Host,测试结束时一定 Stop。
func newTestBackendHost(t *testing.T, store *serverconfig.Store) *backend.Host {
	t.Helper()
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	stopBackendHostAtCleanup(t, host)
	return host
}

// stopBackendHostAtCleanup 在测试结束时 Stop host。NewHost 与之后每次 Start/rebuild 都会在后台跑
// history 维护,写的是当时 $HOME 下的 ~/.vibeone/history;只有 Stop 会取消并等它退出。
// Cleanup 后进先出,所以必须在 t.TempDir()/t.Setenv("HOME") 之后注册,Stop 才排在删临时目录之前,
// 否则 TempDir 清理与维护赛跑,报 directory not empty。
func stopBackendHostAtCleanup(t *testing.T, host *backend.Host) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testBackendStopTimeout)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Errorf("stop backend host: %v", err)
		}
	})
}
