package modeladapter

import (
	"context"
	"testing"
	"time"

	"cursor/internal/codexauth"
	"cursor/internal/testhome"
)

// TestLocalCodexRealResponsesSmoke 用真实凭据验证 responses 私有端点全链路:
// 裁剪(故意携带违禁参数)、URL 覆写、SSE 解析。消耗少量真实订阅配额,
// 须用户明确同意后设置环境变量执行。
func TestLocalCodexRealResponsesSmoke(t *testing.T) {
	testhome.RealHome(t, "VIBEONE_LOCAL_CODEX_SMOKE_RESPONSES", "真实推理 smoke:消耗订阅配额,须用户同意并设置 VIBEONE_LOCAL_CODEX_SMOKE_RESPONSES=1")
	state := codexauth.Load()
	if state.Status != codexauth.StatusOK {
		t.Skipf("本机 Codex 登录态不可用: %s", state.Status)
	}
	adapter := NewOpenAIAdapter()
	req := StreamRequest{
		Provider:                  "openai",
		BaseURL:                   "https://chatgpt.com/backend-api/codex",
		APIKey:                    codexauth.Token(),
		ModelID:                   "gpt-5.5",
		ProviderModelID:           "gpt-5.5",
		OpenAIEndpoint:            "/v1/responses",
		CredentialSource:          LocalCodexCredentialSource,
		ProviderStreamIdleTimeout: 2 * time.Minute,
		RequestBodyOverride: map[string]any{
			"model": "gpt-5.5",
			"input": []any{map[string]any{
				"role":    "user",
				"content": []any{map[string]any{"type": "input_text", "text": "仅回复 pong"}},
			}},
			// 故意携带违禁参数与错误的 store/stream:验证裁剪与覆写后仍 200。
			"temperature": 0.7,
			"store":       true,
			"stream":      false,
		},
	}
	var eventCount int
	err := adapter.Stream(context.Background(), req, func(ModelEvent) error {
		eventCount++
		return nil
	})
	if err != nil {
		t.Fatalf("真实推理请求失败: %v", err)
	}
	if eventCount == 0 {
		t.Fatal("未收到任何模型事件")
	}
	t.Logf("smoke 通过,收到 %d 个模型事件", eventCount)
}
