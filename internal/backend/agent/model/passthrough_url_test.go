package modeladapter

import (
	"testing"

	"cursor/internal/modelchannel"
)

// passthroughCase 是透传地址样本:rest 是中继去掉 /claude、/codex 前缀后的请求路径。
type passthroughCase struct {
	name, base, rest, want string
}

// base 以 /vN 结尾、rest 以 /vM/ 开头时去掉 rest 的版本段,与 OpenAIEndpointURL 规则 2 同口径。
func TestProviderPassthroughURLDedupesVersion(t *testing.T) {
	cases := []passthroughCase{
		{"/v1 去重", "https://aihubmix.com/v1", "/v1/models", "https://aihubmix.com/v1/models"},
		{"/v1/ 尾斜杠", "https://aihubmix.com/v1/", "/v1/models", "https://aihubmix.com/v1/models"},
		{"/v4 换成 base 的版本", "https://open.bigmodel.cn/api/paas/v4", "/v1/models", "https://open.bigmodel.cn/api/paas/v4/models"},
		{"根地址不动", "https://api.openai.com", "/v1/models", "https://api.openai.com/v1/models"},
		{"大写 /V1 与规则 2 一致不去重", "https://proxy.test/V1", "/v1/models", "https://proxy.test/V1/v1/models"},
		{"非版本子路径不动", "https://aihubmix.com/v1", "/api/usage", "https://aihubmix.com/v1/api/usage"},
		{"只有版本段不动", "https://aihubmix.com/v1", "/v1", "https://aihubmix.com/v1/v1"},
		{"空路径", "https://aihubmix.com/v1", "", "https://aihubmix.com/v1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OpenAIPassthroughURL(tc.base, tc.rest); got != tc.want {
				t.Fatalf("OpenAIPassthroughURL(%q, %q) = %q, want %q", tc.base, tc.rest, got, tc.want)
			}
		})
	}
}

// Claude 侧的版本判定与 AnthropicEndpointURL 同源:解析后路径末段、大小写不敏感,解析不出 host 不判。
func TestAnthropicPassthroughURLDedupesVersion(t *testing.T) {
	cases := []passthroughCase{
		{"/v1 去重", "https://aihubmix.com/v1", "/v1/models", "https://aihubmix.com/v1/models"},
		{"/v1/ 尾斜杠", "https://aihubmix.com/v1/", "/v1/models", "https://aihubmix.com/v1/models"},
		{"大写 /V1 也去重", "https://proxy.test/V1", "/v1/models", "https://proxy.test/V1/models"},
		{"/v2 换成 base 的版本", "https://proxy.test/api/v2", "/v1/files", "https://proxy.test/api/v2/files"},
		{"官方根地址不动", "https://api.anthropic.com", "/v1/models", "https://api.anthropic.com/v1/models"},
		{"非版本子路径不动", "https://aihubmix.com/v1", "/api/event_logging/batch", "https://aihubmix.com/v1/api/event_logging/batch"},
		{"无协议头不判版本", "proxy.test/v1", "/v1/models", "proxy.test/v1/v1/models"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AnthropicPassthroughURL(tc.base, tc.rest); got != tc.want {
				t.Fatalf("AnthropicPassthroughURL(%q, %q) = %q, want %q", tc.base, tc.rest, got, tc.want)
			}
		})
	}
}

// 同一 base 上,透传规则对补全路径给出的地址必须与补全端点规则一致,证明两边版本判定同源。
func TestPassthroughVersionRuleMatchesEndpointRule(t *testing.T) {
	bases := []string{
		"https://api.openai.com", "https://aihubmix.com/v1", "https://aihubmix.com/v1/",
		"https://open.bigmodel.cn/api/paas/v4", "https://proxy.test/V1", "https://proxy.test/v1beta",
		"https://proxy.test/api/v2", "https://open.bigmodel.cn/api/anthropic", "proxy.test/v1",
	}
	for _, base := range bases {
		for _, endpoint := range []string{modelchannel.OpenAIEndpointResponses, modelchannel.OpenAIEndpointChatCompletions} {
			if got, want := OpenAIPassthroughURL(base, endpoint), OpenAIEndpointURL(base, endpoint); got != want {
				t.Fatalf("OpenAI base %q endpoint %q: passthrough %q != endpoint %q", base, endpoint, got, want)
			}
		}
		if got, want := AnthropicPassthroughURL(base, "/v1/messages"), AnthropicEndpointURL(base); got != want {
			t.Fatalf("Anthropic base %q: passthrough %q != endpoint %q", base, got, want)
		}
	}
}
