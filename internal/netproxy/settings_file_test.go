package netproxy

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cursor/internal/logger"
)

// logRecorder 收集默认 logger 的全部记录,用来断言「记了日志」与「日志里没有凭据」。
type logRecorder struct {
	mu      sync.Mutex
	records []string
}

func (recorder *logRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *logRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *logRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *logRecorder) Handle(_ context.Context, record slog.Record) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.records = append(recorder.records, record.Level.String()+" "+record.Message)
	return nil
}

func (recorder *logRecorder) joined() string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return strings.Join(recorder.records, "\n")
}

func captureLogs(t *testing.T) *logRecorder {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	recorder := &logRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return recorder
}

func writeSettingsFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "network.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func TestSettingsFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "network.json")
	want := Settings{Mode: ModeManual, URL: "socks5h://127.0.0.1:7891"}
	if err := SaveSettingsFile(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, found, err := LoadSettingsFile(path)
	if err != nil || !found || got != want {
		t.Fatalf("load: got %+v found %v err %v", got, found, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("network.json 应为 0600: %v %v", info, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"version": 1`) {
		t.Fatalf("文件应带 version 1: %s", raw)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("原子写不应留下临时文件: %v", entries)
	}
}

func TestMissingSettingsFileChangesNothing(t *testing.T) {
	clearProxyEnv(t)
	calls := 0
	previous := systemProxyLoader
	systemProxyLoader = func() systemProxyConfig { calls++; return systemProxyConfig{Source: "macos"} }
	t.Cleanup(func() { systemProxyLoader = previous })
	recorder := captureLogs(t)

	path := filepath.Join(t.TempDir(), "network.json")
	if settings, found, err := LoadSettingsFile(path); err != nil || found || settings != (Settings{Mode: ModeSystem}) {
		t.Fatalf("缺失文件应视为跟随系统: %+v %v %v", settings, found, err)
	}
	ApplySettingsFile(path)
	if calls != 0 || CurrentSettings() != (Settings{Mode: ModeSystem}) {
		t.Fatalf("缺失文件时启动不应改动代理状态: calls=%d settings=%+v", calls, CurrentSettings())
	}
	if text := recorder.joined(); text != "" {
		t.Fatalf("缺失文件是默认情况,不应记日志: %s", text)
	}
}

func TestBrokenSettingsFileFallsBackToSystemAndLogs(t *testing.T) {
	cases := map[string]string{
		"不是 JSON": "{mode: manual",
		"版本未知":    `{"version":2,"mode":"manual","url":"http://10.0.0.9:7890"}`,
		"模式未知":    `{"version":1,"mode":"pac"}`,
		"带凭据":     `{"version":1,"mode":"manual","url":"http://user:secret@10.0.0.9:7890"}`,
		"指向自己":    `{"version":1,"mode":"manual","url":"http://127.0.0.1:18080"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			clearProxyEnv(t)
			stubSystemProxy(t, systemProxyConfig{Source: "macos"})
			recorder := captureLogs(t)
			path := writeSettingsFixture(t, body)

			settings, _, err := LoadSettingsFile(path)
			if err == nil || settings != (Settings{Mode: ModeSystem}) {
				t.Fatalf("损坏文件应报错并视为跟随系统: %+v %v", settings, err)
			}
			ApplySettingsFile(path)
			if got := CurrentSettings(); got != (Settings{Mode: ModeSystem}) {
				t.Fatalf("损坏文件不应生效: %+v", got)
			}
			text := recorder.joined()
			if !strings.Contains(text, "ERROR") || !strings.Contains(text, "跟随系统") {
				t.Fatalf("损坏文件应记一条错误日志: %q", text)
			}
			if strings.Contains(text, "secret") {
				t.Fatalf("日志带出了凭据: %q", text)
			}
		})
	}
}

func TestApplySettingsFileInstallsManualProxy(t *testing.T) {
	clearProxyEnv(t)
	stubSystemProxy(t, systemProxyConfig{Source: "macos"})
	path := writeSettingsFixture(t, `{"version":1,"mode":"manual","url":"127.0.0.1:7890"}`)
	t.Cleanup(func() { _ = SetManualProxy(Settings{Mode: ModeSystem}) })

	ApplySettingsFile(path)
	if got := CurrentSettings(); got != (Settings{Mode: ModeManual, URL: "http://127.0.0.1:7890"}) {
		t.Fatalf("启动时应装入手动代理: %+v", got)
	}
	if status := CurrentStatus(); status.Source != "manual" || !status.Active {
		t.Fatalf("状态应为手动代理: %+v", status)
	}
}
