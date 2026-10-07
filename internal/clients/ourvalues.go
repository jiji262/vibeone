package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// claudeRelayPathSuffix 是接管写进 ANTHROPIC_BASE_URL 的中继路径后缀。
const claudeRelayPathSuffix = "/claude"

// claudeAPIKeyEnv 是接管时删除(而非写入)的受管键:它在 live 里缺席才是「我们的」状态。
const claudeAPIKeyEnv = "ANTHROPIC_API_KEY"

// codexProviderName 是 Codex 模板里 [model_providers.custom] 的 name,也是识别模板的标记之一。
const codexProviderName = "VibeOne"

// codexRelayPathSuffix 是接管写进 Codex base_url 的中继路径后缀。
const codexRelayPathSuffix = "/codex/v1"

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

// claudeObjectHasOurValues 扫描顶层与 env 的字符串值,任一是我方值即为真。
func claudeObjectHasOurValues(object map[string]any) bool {
	env, _ := object[claudeEnvKey].(map[string]any)
	for _, values := range []map[string]any{object, env} {
		for _, value := range values {
			if claudeValueIsOurs(value) {
				return true
			}
		}
	}
	return false
}

// codexConfigHasOurValues 判定 config.toml 是否含本应用模板的任一标记:
// 回环 /codex/v1 的 base_url、name = "VibeOne"、vibeone-* 模型(任意表)。
func codexConfigHasOurValues(configText string) bool {
	for _, baseURL := range scanTOMLStrings(configText, "base_url") {
		trimmed := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
		if isLocalhost(trimmed) && strings.HasSuffix(trimmed, codexRelayPathSuffix) {
			return true
		}
	}
	for _, name := range scanTOMLStrings(configText, "name") {
		if name == codexProviderName {
			return true
		}
	}
	for _, model := range scanTOMLStrings(configText, "model") {
		if isOurAliasValue(model) {
			return true
		}
	}
	return false
}

// LiveFreeOfTakeover 是「live 已确认没有任何接管痕迹」的强判据:全部受管文件
// 都能严格解析(不存在也算)且不含我方任何值。无法确认(读失败、解析失败)一律为假,
// 调用方据此保守处理(保留旧快照、不走 no-op)。
func LiveFreeOfTakeover(clientID string) bool {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		data, ok := readOptionalBytes(claudeSettingsPath)
		if !ok {
			return false
		}
		object, parsed := parseClaudeObject(data, true)
		return parsed && !claudeObjectHasOurValues(object)
	case serverconfig.ClientCodex:
		return codexLiveFreeOfTakeover()
	default:
		return false
	}
}

func codexLiveFreeOfTakeover() bool {
	authData, ok := readOptionalBytes(codexAuthPath)
	if !ok {
		return false
	}
	auth, parsed := parseJSONObjectAllowEmpty(authData)
	if !parsed {
		return false
	}
	for _, value := range auth {
		if text, isText := value.(string); isText && isOurAliasValue(text) {
			return false
		}
	}
	configData, ok := readOptionalBytes(codexConfigPath)
	return ok && !codexConfigHasOurValues(string(configData))
}

// readOptionalBytes 读取受管文件;不存在视为空内容,读失败返回 false。
func readOptionalBytes(path func() (string, error)) ([]byte, bool) {
	resolved, err := path()
	if err != nil {
		return nil, false
	}
	data, err := readFileNoFollow(resolved)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	return data, err == nil
}

func parseJSONObjectAllowEmpty(data []byte) (map[string]any, bool) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		return nil, false
	}
	return object, true
}
