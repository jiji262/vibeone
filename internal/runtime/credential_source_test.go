package runtime

import (
	"context"
	"testing"
)

func localCodexAdapterFixture() ModelAdapterConfig {
	return ModelAdapterConfig{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: "local-codex",
		TooltipData:      "gpt-5.6-luna",
		ModelID:          "gpt-5.6-luna",
		ReasoningEffort:  "medium",
		OpenAIEndpoint:   "/v1/responses",
	}
}

func regularAdapterFixture() ModelAdapterConfig {
	return ModelAdapterConfig{
		DisplayName:     "普通渠道",
		Type:            "openai",
		BaseURL:         "https://api.example.com/v1",
		APIKey:          "sk-static",
		TooltipData:     "gpt-x",
		ModelID:         "gpt-x",
		ReasoningEffort: "medium",
		OpenAIEndpoint:  "/v1/responses",
	}
}

// 混合列表必须整体通过:第三道 apiKey 门禁若漏改,本机账号渠道会连坐
// 拖垮所有渠道(请求路径逐次全量归一化)。
func TestRuntimeNormalizeAllowsLocalCodexEmptyKey(t *testing.T) {
	normalized, err := NormalizeModelAdapterConfigs([]ModelAdapterConfig{
		localCodexAdapterFixture(),
		regularAdapterFixture(),
	})
	if err != nil {
		t.Fatalf("混合列表归一化失败: %v", err)
	}
	if normalized[0].CredentialSource != "local-codex" || normalized[0].APIKey != "" {
		t.Fatalf("runtime 重建丢字段: %#v", normalized[0])
	}
	if normalized[1].CredentialSource != "" {
		t.Fatalf("普通渠道不应携带 credentialSource: %#v", normalized[1])
	}
}

func TestRuntimeResolvedChannelCarriesCredentialSource(t *testing.T) {
	service := NewConfigurableChannelService(func(context.Context) (RuntimeConfigSnapshot, error) {
		return RuntimeConfigSnapshot{
			ModelAdapters: []ModelAdapterConfig{localCodexAdapterFixture()},
		}, nil
	}, "")
	resolved, err := service.SelectChannelForModel(context.Background(), "gpt-5.6-luna")
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if resolved.CredentialSource != "local-codex" {
		t.Fatalf("ResolvedChannel 未携带 credentialSource: %#v", resolved)
	}
}
