// local_codex.go 收敛本机 Codex 账号渠道(ChatGPT 订阅私有端点)的请求整形逻辑。
// 该端点无任何官方兼容性承诺(设计 spec §3),端点常量与参数白名单全部集中在
// 本文件,上游变化时只改这里。
package modeladapter

import "strings"

const (
	// LocalCodexCredentialSource 与 serverconfig.CredentialSourceLocalCodex 同值;
	// modeladapter 不引入 config 包依赖,以镜像常量解耦(改一处必须同步另一处)。
	LocalCodexCredentialSource = "local-codex"
	// LocalCodexResponsesURL 是私有推理端点,注意无 /v1 前缀(设计 spec §3.1 实测);
	// OpenAIEndpointURL 的兜底推导会拼出 .../codex/v1/responses(404),必须绕过。
	LocalCodexResponsesURL = "https://chatgpt.com/backend-api/codex/responses"
)

// codexResponsesForbiddenKeys 是实测会被私有端点 400 拒绝的参数(设计 spec §3.2)。
// prompt_cache_key 未经实测验证是否被接受,按白名单原则一并剥除。
var codexResponsesForbiddenKeys = []string{
	"temperature", "top_p", "max_output_tokens", "metadata", "previous_response_id",
	"prompt_cache_key",
}

// isLocalCodexRequest 判断流请求是否走本机 Codex 账号渠道。
func isLocalCodexRequest(req StreamRequest) bool {
	return strings.TrimSpace(req.CredentialSource) == LocalCodexCredentialSource
}

// SanitizeCodexResponsesBody 按私有端点白名单裁剪请求体。调用时机必须在
// ApplyOpenAIExtraParams 之后:用户 extra params 里的违禁参数同样会被剥掉。
func SanitizeCodexResponsesBody(body map[string]any) {
	if body == nil {
		return
	}
	for _, key := range codexResponsesForbiddenKeys {
		delete(body, key)
	}
	// RequestBodyOverride 直连透传路径完全跳过原生构造块,store/stream 会保持
	// 来路原值(传反即 400),必须在汇合点无条件覆写。
	body["store"] = false
	body["stream"] = true
	input, ok := body["input"].([]any)
	if !ok {
		return
	}
	for _, item := range input {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := message["role"].(string); strings.EqualFold(strings.TrimSpace(role), "system") {
			// 私有端点拒绝 system 角色,实测 developer 等效可用(设计 spec §3.2)。
			message["role"] = "developer"
		}
	}
}

// resolveResponsesRequestURL 决定 responses 请求最终 URL:
// 本机账号渠道恒用固定私有端点,普通渠道走既有端点推导。
func resolveResponsesRequestURL(req StreamRequest, baseURL string) string {
	if isLocalCodexRequest(req) {
		return LocalCodexResponsesURL
	}
	return OpenAIEndpointURL(baseURL, req.OpenAIEndpoint)
}
