package client

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// errorRecorder 只收 error 级记录:config 包经标准库 log 打的 info 行同样带原因与副本路径,不能算数。
type errorRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (recorder *errorRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *errorRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *errorRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *errorRecorder) Handle(_ context.Context, record slog.Record) error {
	if record.Level < slog.LevelError {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.messages = append(recorder.messages, record.Message)
	return nil
}

func (recorder *errorRecorder) joined() string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return strings.Join(recorder.messages, "\n")
}

// captureErrorLogs 把默认 logger 换成 errorRecorder,测试结束恢复。先 Init,免得 Errorf 首次调用时把它覆盖回去。
func captureErrorLogs(t *testing.T) *errorRecorder {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	recorder := &errorRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return recorder
}

func serviceWithConfig(t *testing.T, body string) *ProxyService {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return &ProxyService{configPath: configPath, logsRoot: dir, store: serverconfig.NewStore(configPath, dir)}
}

// TestEnsureBackendHostLogsUnloadableConfig 钉住:建出 backend host 时 config.yaml 无法加载,
// 以 error 级把失败原因与副本路径写进 app.log——用户能回传的只有 app.log。
func TestEnsureBackendHostLogsUnloadableConfig(t *testing.T) {
	recorder := captureErrorLogs(t)
	service := serviceWithConfig(t, "providers: [oops\n")
	if err := service.ensureBackendHost(); err != nil {
		t.Fatalf("ensure backend host: %v", err)
	}
	stopBackendHostAtCleanup(t, service.backendHost)
	health := service.backendHost.ConfigHealth()
	logged := recorder.joined()
	if health.Error == "" || !strings.Contains(logged, health.Error) || !strings.Contains(logged, health.BackupPath) {
		t.Fatalf("error 级日志应含原因 %q 与副本 %q,实际:\n%s", health.Error, health.BackupPath, logged)
	}
}

// TestEnsureBackendHostQuietWhenConfigLoadable 钉住:配置正常时不打这条 error 日志。
func TestEnsureBackendHostQuietWhenConfigLoadable(t *testing.T) {
	recorder := captureErrorLogs(t)
	service := serviceWithConfig(t, "log: false\n")
	if err := service.ensureBackendHost(); err != nil {
		t.Fatalf("ensure backend host: %v", err)
	}
	stopBackendHostAtCleanup(t, service.backendHost)
	if logged := recorder.joined(); logged != "" {
		t.Fatalf("配置正常时不应有 error 日志:\n%s", logged)
	}
}
