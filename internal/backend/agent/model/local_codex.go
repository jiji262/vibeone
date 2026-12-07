// local_codex.go 收敛本机 Codex 账号渠道(ChatGPT 订阅私有端点)的请求整形逻辑。
// 该端点无任何官方兼容性承诺(设计 spec §3),端点常量与参数白名单全部集中在
// 本文件,上游变化时只改这里。
package modeladapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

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

// ErrLocalCodexLoginUnavailable is a local preflight failure, not an upstream response.
var ErrLocalCodexLoginUnavailable = errors.New("本机 Codex 登录态不可用，请先运行 codex login")

// ResolveStreamAPIKey resolves runtime credentials without modifying channel config.
// Both routed requests and direct model benchmarks must call it before API key validation.
func ResolveStreamAPIKey(req StreamRequest) (string, error) {
	if !isLocalCodexRequest(req) {
		return strings.TrimSpace(req.APIKey), nil
	}
	token := codexauth.Token()
	if token == "" {
		return "", ErrLocalCodexLoginUnavailable
	}
	return token, nil
}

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

// annotateLocalCodexHTTPError 对私有端点错误做三类处理:
// 401 → 标记本机凭据失效(命中 token_invalidated 时置状态;不重试、不刷新,
// 设计 spec §3.3)并引导重新登录;429 → 解析配额重置提示并给出中文额度耗尽
// 文案(设计 spec §8);400 且无字段级错误特征 → 标注可能为偶发限流(spec §3.4
// 要求区分两类 400)。其余原样返回。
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
	if statusCode == http.StatusTooManyRequests {
		return fmt.Errorf("%s: %w", localCodexQuotaExhaustedMessage(err.Error()), err)
	}
	if statusCode == http.StatusBadRequest && !looksLikeFieldLevelBadRequest(err.Error()) {
		return fmt.Errorf("本机 Codex 渠道偶发 400（快速连发所致），可稍后重试: %w", err)
	}
	return err
}

// BuildLocalCodexUpstreamError 供 relay 转发路径复用:把读到的原始上游响应体
// 包装成与 buildHTTPStatusError 同构的错误文本,再套用同一套 annotate 逻辑,
// 确保 401/429/400 的中文提示在直连与 relay 两条转发路径完全一致(C2 对等性要求)。
func BuildLocalCodexUpstreamError(statusCode int, body []byte) error {
	bodyText := strings.TrimSpace(string(body))
	raw := fmt.Errorf("local codex upstream status=%d", statusCode)
	if bodyText != "" {
		raw = fmt.Errorf("local codex upstream status=%d body=%s", statusCode, bodyText)
	}
	return annotateLocalCodexHTTPError(statusCode, raw)
}

// localCodexQuotaExhaustedMessage 为 429 生成中文额度耗尽提示:字段名未经实测
// 验证,按宽松策略在响应体任意深度尝试常见命名;解析不到任何提示时退化为通用
// 文案,原始错误始终经调用方 %w 保留,绝不因解析失败丢失信息(B6 要求)。
// 不做自动降级到其他 Provider(需要产品决策的行为变更),仅在文案里提示用户
// 可自行切换渠道。
func localCodexQuotaExhaustedMessage(rawErr string) string {
	if hint := findQuotaResetHint(parseErrorBodyJSON(rawErr)); hint != "" {
		return fmt.Sprintf("本机 Codex 账号额度已用尽，预计%s；也可切换其他 Provider 渠道", hint)
	}
	return "本机 Codex 账号额度已用尽，请稍后重试；也可切换其他 Provider 渠道"
}

// parseErrorBodyJSON 从 buildHTTPStatusError / BuildLocalCodexUpstreamError 生成的
// 错误文案中提取 "body=" 后的 JSON 片段并解析;body 缺失或非 JSON 时返回 nil,
// 调用方按未命中处理,不影响错误主体的透传。
func parseErrorBodyJSON(rawErr string) any {
	const marker = "body="
	idx := strings.Index(rawErr, marker)
	if idx < 0 {
		return nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(rawErr[idx+len(marker):]), &parsed); err != nil {
		return nil
	}
	return parsed
}

// codexQuotaResetDurationKeys 命中即视为「距恢复的相对时长」字段(约定单位为秒);
// codexQuotaResetTimeKeys 命中即视为「恢复的绝对时间点」字段(RFC3339 或 Unix 秒)。
// 均为未经实测验证的候选字段名,按 key 去下划线小写归一化后比对。
var codexQuotaResetDurationKeys = []string{"retryafter", "resetafter", "resetinseconds", "resetsinseconds"}
var codexQuotaResetTimeKeys = []string{"resetsat", "resetat", "ratelimitreset"}

// findQuotaResetHint 在任意深度的 JSON 结构中查找配额重置提示字段,命中即返回
// 已格式化的中文分句;全部未命中返回空串。
func findQuotaResetHint(node any) string {
	switch typed := node.(type) {
	case map[string]any:
		for key, value := range typed {
			normalized := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			if containsString(codexQuotaResetDurationKeys, normalized) {
				if text := formatQuotaResetDuration(value); text != "" {
					return text
				}
			}
			if containsString(codexQuotaResetTimeKeys, normalized) {
				if text := formatQuotaResetTime(value); text != "" {
					return text
				}
			}
		}
		for _, value := range typed {
			if hint := findQuotaResetHint(value); hint != "" {
				return hint
			}
		}
	case []any:
		for _, item := range typed {
			if hint := findQuotaResetHint(item); hint != "" {
				return hint
			}
		}
	}
	return ""
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

// formatQuotaResetDuration 把「距恢复的秒数」格式化为中文分句,解析失败返回空串。
func formatQuotaResetDuration(value any) string {
	seconds, ok := toFloat(value)
	if !ok || seconds <= 0 {
		return ""
	}
	duration := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	return duration.String() + "后恢复"
}

// formatQuotaResetTime 尝试把「恢复的绝对时间点」解析为 RFC3339 字符串或 Unix 秒
// 时间戳,统一格式化为本地时间中文分句;两种解析都失败时返回空串。
func formatQuotaResetTime(value any) string {
	switch typed := value.(type) {
	case string:
		parsed, err := time.Parse(time.RFC3339, typed)
		if err != nil {
			return ""
		}
		return "于" + parsed.Local().Format("2006-01-02 15:04") + "恢复"
	case float64:
		if typed <= 0 {
			return ""
		}
		return "于" + time.Unix(int64(typed), 0).Local().Format("2006-01-02 15:04") + "恢复"
	default:
		return ""
	}
}

func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		parsed, err := strconv.ParseFloat(typed, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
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
