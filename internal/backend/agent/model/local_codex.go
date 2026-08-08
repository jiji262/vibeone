// local_codex.go 收敛本机 Codex 账号渠道(ChatGPT 订阅私有端点)的请求整形逻辑。
// 该端点无任何官方兼容性承诺(设计 spec §3),端点常量与参数白名单全部集中在
// 本文件,上游变化时只改这里。
package modeladapter

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"cursor/internal/codexauth"
)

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

// localCodexMaxConcurrentRequests 限制该渠道并发:实测快速连发会偶发 400
// (设计 spec §3.4)。容量 2 兼顾 Cursor 常见的双流并行。
const localCodexMaxConcurrentRequests = 2

var localCodexSlots = make(chan struct{}, localCodexMaxConcurrentRequests)

// AcquireLocalCodexSlot 获取本机账号渠道的并发槽位,持有期覆盖整个上游请求
// (含流式响应),relay 与 agent 两条路径共用同一限制。返回幂等的释放函数。
func AcquireLocalCodexSlot(ctx context.Context) (func(), error) {
	select {
	case localCodexSlots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-localCodexSlots }) }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("等待本机 Codex 渠道并发槽位被中断: %w", ctx.Err())
	}
}

// annotateLocalCodexHTTPError 对私有端点错误做两类处理:
// 401 → 标记本机凭据失效(命中 token_invalidated 时置状态;不重试、不刷新,
// 设计 spec §3.3)并引导重新登录;400 且无字段级错误特征 → 标注可能为偶发
// 限流(spec §3.4 要求区分两类 400)。其余原样返回。
func annotateLocalCodexHTTPError(statusCode int, err error) error {
	if err == nil {
		return nil
	}
	if statusCode == http.StatusUnauthorized {
		if strings.Contains(strings.ToLower(err.Error()), "token_invalidated") {
			codexauth.MarkInvalid()
		}
		return fmt.Errorf("本机 Codex 登录态已失效，请重新运行 codex login 后重新检测: %w", err)
	}
	if statusCode == http.StatusBadRequest && !looksLikeFieldLevelBadRequest(err.Error()) {
		return fmt.Errorf("本机 Codex 渠道偶发 400（快速连发所致），可稍后重试: %w", err)
	}
	return err
}

// looksLikeFieldLevelBadRequest 依实测特征判断 400 是否为字段级参数错误:
// 该类响应体含明确的字段信息(如 Field required / unsupported parameter)。
func looksLikeFieldLevelBadRequest(message string) bool {
	lowered := strings.ToLower(message)
	for _, marker := range []string{"field", "param", "invalid type", "unsupported"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}
