package config

import (
	"strings"
	"testing"
)

func providerWithEndpoint(endpoint string) []ProviderConfig {
	return []ProviderConfig{{
		DisplayName: "P", Type: "openai", BaseURL: "https://api.example.test/v1", APIKey: "k",
		Models: []ProviderModelConfig{{ModelID: "m", Enabled: true, ReasoningEffort: "medium", OpenAIEndpoint: endpoint}},
	}}
}

// 钉子测试:openAIEndpoint 只认三个值(空值归一成 responses)。旧版读到未知值会报错,
// 进而把整份配置当损坏重置,所以端点「自动」只能是配置时的一次判定,不能作为新枚举写进配置。
func TestNormalizeRejectsUnknownOpenAIEndpoint(t *testing.T) {
	for _, endpoint := range []string{"auto", "/v1/messages", "/V1/responses"} {
		_, err := NormalizeProviderConfigs(providerWithEndpoint(endpoint))
		if err == nil || !strings.Contains(err.Error(), "openAIEndpoint 仅支持") {
			t.Fatalf("endpoint %q: err = %v, want 拒绝未知端点", endpoint, err)
		}
	}
	want := map[string]string{"": "/v1/responses", "/v1/responses": "/v1/responses",
		"/v1/chat/completions": "/v1/chat/completions", "/custom": "/custom"}
	for endpoint, normalized := range want {
		providers, err := NormalizeProviderConfigs(providerWithEndpoint(endpoint))
		if err != nil {
			t.Fatalf("endpoint %q: %v", endpoint, err)
		}
		if got := providers[0].Models[0].OpenAIEndpoint; got != normalized {
			t.Fatalf("endpoint %q normalized to %q, want %q", endpoint, got, normalized)
		}
	}
}
