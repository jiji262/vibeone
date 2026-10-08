package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"cursor/internal/logger"
)

// droppedToolsLogMarker 是剔除日志的 grep 关键字(conventions.md §6)。
const droppedToolsLogMarker = "chat 渠道不支持的工具"

// slogMessages 收下经 logger.Infof 写出的 message 原文(app.log 的 tint 处理器同样原样写 message)。
type slogMessages struct {
	mu       sync.Mutex
	messages []string
}

func (capture *slogMessages) Enabled(context.Context, slog.Level) bool { return true }

func (capture *slogMessages) Handle(_ context.Context, record slog.Record) error {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.messages = append(capture.messages, record.Message)
	return nil
}

func (capture *slogMessages) WithAttrs([]slog.Attr) slog.Handler { return capture }
func (capture *slogMessages) WithGroup(string) slog.Handler      { return capture }

// matching 返回含 marker 的 message。
func (capture *slogMessages) matching(marker string) []string {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	var lines []string
	for _, message := range capture.messages {
		if strings.Contains(message, marker) {
			lines = append(lines, message)
		}
	}
	return lines
}

// captureSlog 在 logger 初始化之后换掉默认 slog 处理器,测试结束还原。
func captureSlog(t *testing.T) *slogMessages {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	capture := &slogMessages{}
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return capture
}

// postDroppedTools 经转换路径发一个只带一个非 function 工具的 responses 请求。
func postDroppedTools(t *testing.T, host *Host, toolType string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"model": "vibeone-main", "input": "hi", "stream": true,
		"tools": []any{map[string]any{"type": toolType}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(string(body))))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

// 工具 type 由客户端任意构造:日志里不能出现原样的换行(伪造 app.log 行),也不能随 type 长度无限变长。
func TestDroppedToolsLogCannotForgeLines(t *testing.T) {
	upstream := newChatStreamUpstream(t)
	defer upstream.Close()
	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	logs := captureSlog(t)
	postDroppedTools(t, host, "forge-a\n2026-10-08T00:00:00Z ERR 伪造的行\r")
	postDroppedTools(t, host, "forge-b"+strings.Repeat("x", 1<<20))
	lines := logs.matching(droppedToolsLogMarker)
	if len(lines) != 2 {
		t.Fatalf("两组工具各记一行: %q", lines)
	}
	if strings.ContainsAny(lines[0], "\r\n") || !strings.Contains(lines[0], `forge-a\n2026`) {
		t.Fatalf("工具 type 必须转义后再写日志: %q", lines[0])
	}
	if len(lines[1]) > 4096 {
		t.Fatalf("日志行不能随工具 type 长度增长: %d 字节", len(lines[1]))
	}
}

// 去重集合有上限:到上限后新组合不再记录也不再常驻内存,只记一行提示(同入口观察与清单外路径)。
func TestDroppedToolsLogIsBounded(t *testing.T) {
	const limit = maxDroppedToolObservations
	upstream := newChatStreamUpstream(t)
	defer upstream.Close()
	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	logs := captureSlog(t)
	for index := 0; index < limit+10; index++ {
		postDroppedTools(t, host, fmt.Sprintf("bounded_tool_%03d", index))
	}
	lines := logs.matching(droppedToolsLogMarker)
	if len(lines) != limit+1 || !strings.Contains(lines[len(lines)-1], "上限") {
		t.Fatalf("组合数到上限后只再记一行提示: got %d lines, last=%q", len(lines), lines[len(lines)-1])
	}
}
