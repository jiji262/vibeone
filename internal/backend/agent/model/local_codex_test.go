package modeladapter

import "testing"

func TestSanitizeCodexResponsesBodyStripsForbiddenParams(t *testing.T) {
	body := map[string]any{
		"model":                "codex-auto-review",
		"temperature":          0.7,
		"top_p":                0.9,
		"max_output_tokens":    1024,
		"metadata":             map[string]any{"a": "b"},
		"previous_response_id": "resp_1",
		"prompt_cache_key":     "cursor:c1",
		"store":                true,
		"stream":               false,
		"input": []any{
			map[string]any{"role": "system", "content": "系统指令"},
			map[string]any{"role": "user", "content": "你好"},
		},
	}
	SanitizeCodexResponsesBody(body)
	for _, key := range []string{"temperature", "top_p", "max_output_tokens", "metadata", "previous_response_id", "prompt_cache_key"} {
		if _, exists := body[key]; exists {
			t.Fatalf("违禁参数 %s 应被剥除", key)
		}
	}
	if body["store"] != false {
		t.Fatalf("store 必须强制 false,得到 %v", body["store"])
	}
	if body["stream"] != true {
		t.Fatalf("stream 必须强制 true,得到 %v", body["stream"])
	}
	input := body["input"].([]any)
	if role := input[0].(map[string]any)["role"]; role != "developer" {
		t.Fatalf("system 应改写为 developer,得到 %v", role)
	}
	if role := input[1].(map[string]any)["role"]; role != "user" {
		t.Fatalf("user 不应被改写,得到 %v", role)
	}
}

func TestSanitizeCodexResponsesBodyToleratesMissingFields(t *testing.T) {
	body := map[string]any{"model": "gpt-5.5"}
	SanitizeCodexResponsesBody(body)
	if body["store"] != false || body["stream"] != true {
		t.Fatalf("空体也要覆写 store/stream: %#v", body)
	}
	SanitizeCodexResponsesBody(nil) // 不 panic
}

func TestResolveResponsesRequestURLOverridesLocalCodex(t *testing.T) {
	local := StreamRequest{CredentialSource: LocalCodexCredentialSource, OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(local, "https://chatgpt.com/backend-api/codex"); got != LocalCodexResponsesURL {
		t.Fatalf("本机账号渠道应恒用固定端点,得到 %q", got)
	}
	regular := StreamRequest{OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(regular, "https://api.example.com/v1"); got != "https://api.example.com/v1/responses" {
		t.Fatalf("普通渠道应走既有推导,得到 %q", got)
	}
}
