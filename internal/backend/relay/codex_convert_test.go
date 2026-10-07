package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCodexConvertNonStreaming(t *testing.T) {
	var gotBody map[string]any
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","created":123,"model":"gpt-5.3",` +
			`"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(
		`{"model":"vibeone-main","instructions":"be nice","input":[{"role":"user","content":"hi"}],`+
			`"tools":[{"type":"function","name":"run","parameters":{"type":"object"}}],"max_output_tokens":100}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("应打到渠道 chat 端点: %q", gotPath)
	}
	messages, _ := gotBody["messages"].([]any)
	if gotBody["model"] != "gpt-5.3" || len(messages) != 2 {
		t.Fatalf("上游应收到已转换的 chat 请求: %#v", gotBody)
	}
	tools, _ := gotBody["tools"].([]any)
	function, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if function == nil || function["name"] != "run" {
		t.Fatalf("tools 应转嵌套形态: %#v", tools)
	}
	if gotBody["max_tokens"] != float64(100) {
		t.Fatalf("max_output_tokens 应改名: %#v", gotBody)
	}
	if _, exists := gotBody["input"]; exists {
		t.Fatal("input 不应透传给 chat 上游")
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("响应应为 JSON: %v", err)
	}
	if response["object"] != "response" || response["output_text"] != "ok" || response["status"] != "completed" {
		t.Fatalf("响应应转回 responses 形态: %#v", response)
	}
	usage, _ := response["usage"].(map[string]any)
	if usage["input_tokens"] != float64(1) {
		t.Fatalf("usage 应改名: %#v", usage)
	}
}

// TestCodexConvertDropsWebSearchToolAndWarns 钉住:chat-only 渠道上带 web_search 的 Codex 请求
// 不再 400;上游收到的请求体里没有 tools,响应带 X-VibeOne-Warning。
func TestCodexConvertDropsWebSearchToolAndWarns(t *testing.T) {
	var gotBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-2","created":123,"model":"gpt-5.3",` +
			`"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(
		`{"model":"vibeone-main","input":"hi","tools":[{"type":"web_search"}]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if warning := recorder.Header().Get("X-VibeOne-Warning"); warning != "dropped-tools=web_search" {
		t.Fatalf("X-VibeOne-Warning = %q", warning)
	}
	if gotBody == nil {
		t.Fatal("上游没有收到请求")
	}
	if _, exists := gotBody["tools"]; exists {
		t.Fatalf("上游不应收到 tools: %#v", gotBody["tools"])
	}
}

// newChatStreamUpstream 是一个 chat 形态的流式上游:校验收到 stream:true,依次回文本、工具调用与 [DONE]。
func newChatStreamUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		if !isTrue(payload["stream"]) {
			t.Errorf("上游应收到流式请求: %#v", payload)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		frames := []string{
			`data: {"id":"chatcmpl-9","model":"gpt-5.3","created":1,"choices":[{"delta":{"content":"Hi"}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}]}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: [DONE]`,
		}
		for _, frame := range frames {
			_, _ = w.Write([]byte(frame + "\n\n"))
			flusher.Flush()
		}
	}))
}

func TestCodexConvertStreaming(t *testing.T) {
	upstream := newChatStreamUpstream(t)
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"vibeone-main","input":"hi","stream":true}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "text/event-stream" {
		t.Fatalf("Content-Type = %q", contentType)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		"event: response.created", "response.output_text.delta",
		`"call_id":"call_1"`, "event: response.completed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE 输出缺少 %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "[DONE]") {
		t.Fatal("responses SSE 不应透传 [DONE] 哨兵")
	}
}

// TestCodexConvertStreamHeartbeatsResetIdleTimeout 复现 finding #4:转换转发
// 路径此前只在真正产出文本/工具参数时才重置空闲计时,SSE 心跳注释行与空
// delta 帧不会重置,导致仍存活、只是长时间静默思考的上游被误判超时切断。
// 修复后,任意被扫到的行(含心跳)都应重置计时,上游最终仍能正常收口。
func TestCodexConvertStreamHeartbeatsResetIdleTimeout(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		// 心跳注释行 + 空 delta 帧持续发送,总耗时超过空闲超时阈值,
		// 之后才真正产出内容;若心跳不重置计时,连接会在此之前被 watchdog 切断。
		for i := 0; i < 6; i++ {
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
			_, _ = w.Write([]byte(`data: {"choices":[{"delta":{}}]}` + "\n\n"))
			flusher.Flush()
			time.Sleep(60 * time.Millisecond)
		}
		frames := []string{
			`data: {"id":"chatcmpl-hb","model":"gpt-5.3","created":1,"choices":[{"delta":{"content":"Hi"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`,
		}
		for _, frame := range frames {
			_, _ = w.Write([]byte(frame + "\n\n"))
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	host.idleTimeoutOverride = 200 * time.Millisecond
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"vibeone-main","input":"hi","stream":true}`))
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		host.mux.ServeHTTP(recorder, request)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("请求悬挂未结束")
	}

	body := recorder.Body.String()
	if strings.Contains(body, "response.failed") {
		t.Fatalf("心跳保活期间不应被空闲兜底误判超时: %s", body)
	}
	if !strings.Contains(body, "event: response.completed") {
		t.Fatalf("上游最终应正常收口: %s", body)
	}
}

func TestCodexConvertUpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"vibeone-main","input":"hi"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("应透传上游状态码,得到 %d", recorder.Code)
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("错误体应为 JSON: %v", err)
	}
	if payload.Error.Message != "bad key" || payload.Error.Type != "authentication_error" {
		t.Fatalf("错误体应规范化补齐 type: %s", recorder.Body.String())
	}
}

func TestCodexReverseDirectionStays503(t *testing.T) {
	// 渠道 responses 形态 + 客户端 chat 形态:V1 明确不做反向转换。
	host := bindCodexFixture(t, "https://example.invalid", "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/chat/completions",
		strings.NewReader(`{"model":"vibeone-main","messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("反向应保持 503,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "反向转换") {
		t.Fatalf("错误文案应说明反向不支持: %s", recorder.Body.String())
	}
}
