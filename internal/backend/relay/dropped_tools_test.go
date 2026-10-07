package relay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestConvertResponsesRequestKeepsEmptyToolsWithoutDrops 钉住旧行为:没有剔除任何工具时,
// 空 tools 数组与 tool_choice 原样保留,剔除收尾逻辑不能顺手删掉它们。
func TestConvertResponsesRequestKeepsEmptyToolsWithoutDrops(t *testing.T) {
	input := map[string]any{"input": "hi", "tools": []any{}, "tool_choice": "auto"}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(dropped) != 0 {
		t.Fatalf("没有非 function 工具时 dropped 应为空: %v", dropped)
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"tools":[]`, `"tool_choice":"auto"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("未剔除工具时应原样保留 %s: %s", want, encoded)
		}
	}
}

// allowedToolsChoice 是 responses 形态的 allowed_tools 对象;每次新建,避免与被测输出共享同一个 map。
func allowedToolsChoice() map[string]any {
	return map[string]any{
		"type": "allowed_tools", "mode": "required",
		"tools": []any{map[string]any{"type": "function", "name": "run"}},
	}
}

// TestConvertResponsesRequestPassesObjectChoiceWithoutDrops 钉住旧行为:只有 function 工具时,
// 非 function 形态的对象 tool_choice 原样透传;只有确实剔除了工具才可能删除它。
func TestConvertResponsesRequestPassesObjectChoiceWithoutDrops(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{map[string]any{
			"type": "function", "name": "run", "parameters": map[string]any{"type": "object"},
		}},
		"tool_choice": allowedToolsChoice(),
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(dropped) != 0 {
		t.Fatalf("只有 function 工具时 dropped 应为空: %v", dropped)
	}
	if !reflect.DeepEqual(output["tool_choice"], allowedToolsChoice()) {
		t.Fatalf("未剔除工具时 tool_choice 应原样透传: %#v", output["tool_choice"])
	}
}

// TestConvertResponsesRequestDropsFunctionChoiceWhenAllToolsDropped 钉住:剔除收尾必须排在
// convertResponsesScalarsToChat 之后。后者会把 function 形态的 tool_choice 重新写成 chat 形态,
// 顺序颠倒就会留下「有 tool_choice 无 tools」,部分 chat 厂商据此回 400。
func TestConvertResponsesRequestDropsFunctionChoiceWhenAllToolsDropped(t *testing.T) {
	input := map[string]any{
		"input":       "hi",
		"tools":       []any{map[string]any{"type": "web_search"}},
		"tool_choice": map[string]any{"type": "function", "name": "x"},
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "web_search" {
		t.Fatalf("dropped = %v, want [web_search]", dropped)
	}
	if _, ok := output["tool_choice"]; ok {
		t.Fatalf("tools 被全部剔除后不应保留 tool_choice: %#v", output["tool_choice"])
	}
}

// TestCodexConvertStreamingWarnsDroppedTools 钉住:流式请求同样带上剔除警告头。
// 用 Result().Header 取 WriteHeader 时的快照,头部写出之后才设置的警告不算数。
func TestCodexConvertStreamingWarnsDroppedTools(t *testing.T) {
	upstream := newChatStreamUpstream(t)
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(
		`{"model":"vibeone-main","input":"hi","stream":true,"tools":[{"type":"web_search"}]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	result := recorder.Result()
	if result.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", result.StatusCode, recorder.Body.String())
	}
	if warning := result.Header.Get(relayWarningHeader); warning != "dropped-tools=web_search" {
		t.Fatalf("%s = %q", relayWarningHeader, warning)
	}
	if !strings.Contains(recorder.Body.String(), "event: response.completed") {
		t.Fatalf("流式响应应正常收口: %s", recorder.Body.String())
	}
}
