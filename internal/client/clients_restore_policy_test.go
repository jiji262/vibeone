package client

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// infoLogRecorder 收集全部级别的日志消息。
type infoLogRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (recorder *infoLogRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *infoLogRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *infoLogRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *infoLogRecorder) Handle(_ context.Context, record slog.Record) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.messages = append(recorder.messages, record.Message)
	return nil
}

func (recorder *infoLogRecorder) lines(substring string) []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	var matched []string
	for _, message := range recorder.messages {
		if strings.Contains(message, substring) {
			matched = append(matched, message)
		}
	}
	return matched
}

func captureInfoLogs(t *testing.T) *infoLogRecorder {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	recorder := &infoLogRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return recorder
}

// takeoverWithExternalBaseURL 接管 Claude Code 后模拟外部工具改掉受管的 BASE_URL。
func takeoverWithExternalBaseURL(t *testing.T) (*ProxyService, string, *serverconfig.Store) {
	t.Helper()
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	var live map[string]any
	if err := json.Unmarshal([]byte(readFileT(t, settings)), &live); err != nil {
		t.Fatal(err)
	}
	live["env"].(map[string]any)["ANTHROPIC_BASE_URL"] = "https://gateway.example"
	encoded, _ := json.Marshal(live)
	writeLiveFile(t, settings, string(encoded))
	return service, settings, store
}

func readFileT(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestRestoreClientTakeoverLegacySignatureUnchanged 钉住旧行为:旧方法签名不变,仍按默认策略保留外部修改;
// 返回状态新增的 lastRestore 如实带回摘要。
func TestRestoreClientTakeoverLegacySignatureUnchanged(t *testing.T) {
	var legacy func(*ProxyService, string) (ClientTakeoverState, error) = (*ProxyService).RestoreClientTakeover
	service, settings, store := takeoverWithExternalBaseURL(t)
	state, err := legacy(service, serverconfig.ClientClaudeCode)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFileT(t, settings), "https://gateway.example") {
		t.Fatalf("默认策略必须保留外部修改: %s", readFileT(t, settings))
	}
	if state.LastRestore == nil || !slices.Equal(state.LastRestore.KeptExternalKeys, []string{"env.ANTHROPIC_BASE_URL"}) {
		t.Fatalf("应带回恢复摘要: %+v", state.LastRestore)
	}
	cfg, err := store.Load(t.Context())
	if err != nil || cfg.Clients[serverconfig.ClientClaudeCode].Enabled {
		t.Fatalf("停用接管必须落盘 Enabled=false: err=%v", err)
	}
}

// TestRestoreClientTakeoverWithPolicySnapshotRevertsExternalEdit:选择「恢复接管前的值」时换回原值,摘要没有保留项。
func TestRestoreClientTakeoverWithPolicySnapshotRevertsExternalEdit(t *testing.T) {
	service, settings, _ := takeoverWithExternalBaseURL(t)
	state, err := service.RestoreClientTakeoverWithPolicy(serverconfig.ClientClaudeCode, "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFileT(t, settings); strings.Contains(got, "gateway.example") || !strings.Contains(got, "FOO") {
		t.Fatalf("应换回接管前的值并保留用户 env: %s", got)
	}
	if state.LastRestore == nil || len(state.LastRestore.KeptExternalKeys) != 0 {
		t.Fatalf("摘要不应再有保留项: %+v", state.LastRestore)
	}
}

// TestRestoreClientTakeoverWithPolicyRejectsUnknownPolicy:未知策略在改动任何东西之前拒绝(开关不落盘、live 不动)。
func TestRestoreClientTakeoverWithPolicyRejectsUnknownPolicy(t *testing.T) {
	service, settings, store := takeoverWithExternalBaseURL(t)
	before := readFileT(t, settings)
	if _, err := service.RestoreClientTakeoverWithPolicy(serverconfig.ClientClaudeCode, "whole-file"); err == nil {
		t.Fatal("未知策略应报错")
	}
	cfg, err := store.Load(t.Context())
	if err != nil || !cfg.Clients[serverconfig.ClientClaudeCode].Enabled || readFileT(t, settings) != before {
		t.Fatalf("拒绝时不得改动开关或 live: err=%v", err)
	}
}

// TestRestoreClientTakeoverNoEntryHasNoSummary:停服后快照已丢弃,再停用没有东西可恢复,不带摘要(前端沿用旧提示)。
func TestRestoreClientTakeoverNoEntryHasNoSummary(t *testing.T) {
	service, _, _ := newSessionTestService(t, passthroughClientOverlay{})
	state, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode)
	if err != nil || state.LastRestore != nil {
		t.Fatalf("无快照时不应带摘要: %+v err=%v", state.LastRestore, err)
	}
}

// TestPreviewClientRestoreListsKeptExternalKeys:预演只读,列出默认策略下会保留的外部修改。
func TestPreviewClientRestoreListsKeptExternalKeys(t *testing.T) {
	service, settings, _ := takeoverWithExternalBaseURL(t)
	before := readFileT(t, settings)
	kept, err := service.PreviewClientRestore(serverconfig.ClientClaudeCode)
	if err != nil || !slices.Equal(kept, []string{"env.ANTHROPIC_BASE_URL"}) {
		t.Fatalf("预演结果 = %q err=%v", kept, err)
	}
	if readFileT(t, settings) != before {
		t.Fatal("预演不得改动 live")
	}
}

// TestStopProxyLogsRestoreSummaryWithCause:停服、退出时恢复只写一行带原因的摘要日志(不弹窗);
// 用户停用接管同样记一行,原因不同。
func TestStopProxyLogsRestoreSummaryWithCause(t *testing.T) {
	for _, run := range []struct {
		cause string
		act   func(*ProxyService) error
	}{
		{"stop", func(service *ProxyService) error { _, err := service.StopProxy(); return err }},
		{"quit", func(service *ProxyService) error { service.ShutdownForQuit(); return nil }},
		{"disable", func(service *ProxyService) error {
			_, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode)
			return err
		}},
	} {
		t.Run(run.cause, func(t *testing.T) {
			service, _, _ := takeoverWithExternalBaseURL(t)
			recorder := captureInfoLogs(t)
			if err := run.act(service); err != nil {
				t.Fatal(err)
			}
			lines := recorder.lines("客户端接管已恢复")
			want := []string{"client=claude-code", "cause=" + run.cause, "mode=field", "kept=env.ANTHROPIC_BASE_URL"}
			if len(lines) != 1 || !containsAll(lines[0], want) {
				t.Fatalf("应只有一行带原因的摘要 %q,得到 %q", want, lines)
			}
		})
	}
}

func containsAll(text string, parts []string) bool {
	for _, part := range parts {
		if !strings.Contains(text, part) {
			return false
		}
	}
	return true
}
