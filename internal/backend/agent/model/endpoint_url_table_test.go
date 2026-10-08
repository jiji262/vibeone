package modeladapter

import (
	"testing"

	"cursor/internal/modelchannel"
)

// endpointURLCase 是「脏 base_url 样本表」的一行:同一张表钉住补全端点拼接的现有结果。
type endpointURLCase struct {
	name     string
	base     string
	endpoint string
	want     string
}

// 钉子测试:OpenAIEndpointURL 对各种写法的 base 的现有结果,透传路径去重不得改动其中任何一条。
func TestOpenAIEndpointURLDirtyBaseTable(t *testing.T) {
	responses, chat := modelchannel.OpenAIEndpointResponses, modelchannel.OpenAIEndpointChatCompletions
	cases := []endpointURLCase{
		{"根地址补 /v1", "https://api.openai.com", responses, "https://api.openai.com/v1/responses"},
		{"/v1 不重复", "https://api.openai.com/v1", responses, "https://api.openai.com/v1/responses"},
		{"/v1/ 尾斜杠", "https://api.openai.com/v1/", chat, "https://api.openai.com/v1/chat/completions"},
		{"首尾空白", "  https://api.openai.com/v1/  ", responses, "https://api.openai.com/v1/responses"},
		{"/v4 替换版本段", "https://open.bigmodel.cn/api/paas/v4", chat, "https://open.bigmodel.cn/api/paas/v4/chat/completions"},
		{"/api/v3", "https://ark.cn-beijing.volces.com/api/v3", chat, "https://ark.cn-beijing.volces.com/api/v3/chat/completions"},
		{"带前缀无版本", "https://proxy.test/openai", responses, "https://proxy.test/openai/v1/responses"},
		{"完整 chat 端点", "https://proxy.test/v1/chat/completions", responses, "https://proxy.test/v1/chat/completions"},
		{"完整端点大小写", "https://proxy.test/V1/Chat/Completions", responses, "https://proxy.test/V1/Chat/Completions"},
		{"完整 responses 端点", "https://proxy.test/v1/responses/", chat, "https://proxy.test/v1/responses"},
		{"大写 /V1 不当版本段(现状)", "https://proxy.test/V1", responses, "https://proxy.test/V1/v1/responses"},
		{"v1beta 不是版本段", "https://proxy.test/v1beta", responses, "https://proxy.test/v1beta/v1/responses"},
		{"空端点按 responses", "https://api.openai.com/v1", "", "https://api.openai.com/v1/responses"},
		{"自定义端点补 chat", "https://open.bigmodel.cn/api/paas/v4", modelchannel.OpenAIEndpointCustom, "https://open.bigmodel.cn/api/paas/v4/chat/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OpenAIEndpointURL(tc.base, tc.endpoint); got != tc.want {
				t.Fatalf("OpenAIEndpointURL(%q, %q) = %q, want %q", tc.base, tc.endpoint, got, tc.want)
			}
		})
	}
}

// 钉子测试:AnthropicEndpointURL 的版本判定是解析后路径的末段、大小写不敏感;解析不出 host 时不判版本。
func TestAnthropicEndpointURLDirtyBaseTable(t *testing.T) {
	cases := []endpointURLCase{
		{name: "官方根地址", base: "https://api.anthropic.com", want: "https://api.anthropic.com/v1/messages"},
		{name: "/v1 不重复", base: "https://aihubmix.com/v1", want: "https://aihubmix.com/v1/messages"},
		{name: "/v1/ 尾斜杠", base: "https://aihubmix.com/v1/", want: "https://aihubmix.com/v1/messages"},
		{name: "首尾空白", base: "  https://aihubmix.com/v1  ", want: "https://aihubmix.com/v1/messages"},
		{name: "大写 /V1 也是版本段", base: "https://proxy.test/V1", want: "https://proxy.test/V1/messages"},
		{name: "/v2 保留原版本", base: "https://proxy.test/api/v2", want: "https://proxy.test/api/v2/messages"},
		{name: "带前缀无版本", base: "https://open.bigmodel.cn/api/anthropic", want: "https://open.bigmodel.cn/api/anthropic/v1/messages"},
		{name: "v1beta 不是版本段", base: "https://proxy.test/v1beta", want: "https://proxy.test/v1beta/v1/messages"},
		{name: "完整端点", base: "https://proxy.test/v1/messages", want: "https://proxy.test/v1/messages"},
		{name: "无协议头不判版本(现状)", base: "proxy.test/v1", want: "proxy.test/v1/v1/messages"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AnthropicEndpointURL(tc.base); got != tc.want {
				t.Fatalf("AnthropicEndpointURL(%q) = %q, want %q", tc.base, got, tc.want)
			}
		})
	}
}
