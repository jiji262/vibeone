package clients

import (
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// claudeRelayPathSuffix 是接管写进 ANTHROPIC_BASE_URL 的中继路径后缀。
const claudeRelayPathSuffix = "/claude"

// claudeAPIKeyEnv 是接管时删除(而非写入)的受管键:它在 live 里缺席才是「我们的」状态。
const claudeAPIKeyEnv = "ANTHROPIC_API_KEY"

// isOurAliasValue 判定是否本应用写入的别名或占位值(vibeone- 前缀,大小写不敏感)。
// 占位 key vibeone-relay 同样命中;前缀永久兼容(兼容红线)。
func isOurAliasValue(value string) bool {
	lowered := strings.ToLower(strings.TrimSpace(value))
	return strings.HasPrefix(lowered, strings.ToLower(serverconfig.TierAliasPrefix))
}

// isOurClaudeBaseURL 判定是否本应用写入的 Claude 中继地址:回环地址且以 /claude 结尾。
// 只看回环不看后缀会误伤用户自己的本机代理(例如 claude-code-router)。
func isOurClaudeBaseURL(value string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(value), "/")
	return isLocalhost(trimmed) && strings.HasSuffix(strings.ToLower(trimmed), claudeRelayPathSuffix)
}

// claudeValueIsOurs 是 settings.json 里单个值是否由本应用写入的判据(只认字符串)。
func claudeValueIsOurs(value any) bool {
	text, ok := value.(string)
	return ok && (isOurAliasValue(text) || isOurClaudeBaseURL(text))
}

// claudeManagedKeyIsOurs 判定 live env 里某个受管键是否仍是本应用写入的状态。
// ANTHROPIC_API_KEY 接管时被删除,缺席即我方状态;其余受管键缺席说明被别人删了。
func claudeManagedKeyIsOurs(env map[string]any, key string) bool {
	value, present := env[key]
	if !present {
		return key == claudeAPIKeyEnv
	}
	return claudeValueIsOurs(value)
}
