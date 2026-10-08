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

// claudeOwnership 是一次判定所用的「我方值」范围:通用判据(vibeone- 前缀、回环 /claude)之外,
// 再认本会话确实写进过 ANTHROPIC_BASE_URL 的地址——中继监听在 0.0.0.0、局域网 IP 等非回环
// 地址时,通用判据认不出它。零值即只用通用判据。
type claudeOwnership struct {
	writtenBaseURLs []string
}

// owns 是 settings.json 里单个值是否由本应用写入的判据(只认字符串)。
func (owner claudeOwnership) owns(value any) bool {
	text, ok := value.(string)
	if !ok {
		return false
	}
	if isOurAliasValue(text) || isOurClaudeBaseURL(text) {
		return true
	}
	trimmed := strings.TrimRight(strings.TrimSpace(text), "/")
	for _, written := range owner.writtenBaseURLs {
		if written != "" && trimmed == strings.TrimRight(written, "/") {
			return true
		}
	}
	return false
}

// ownsManagedKey 判定 live env 里某个受管键是否仍是本应用写入的状态。
// ANTHROPIC_API_KEY 接管时被删除,缺席即我方状态;其余受管键缺席说明被别人删了。
func (owner claudeOwnership) ownsManagedKey(env map[string]any, key string) bool {
	value, present := env[key]
	if !present {
		return key == claudeAPIKeyEnv
	}
	return owner.owns(value)
}

// ownsAnyIn 扫描顶层与 env 的字符串值,任一是我方值即为真。
func (owner claudeOwnership) ownsAnyIn(object map[string]any) bool {
	env, _ := object[claudeEnvKey].(map[string]any)
	for _, values := range []map[string]any{object, env} {
		for _, value := range values {
			if owner.owns(value) {
				return true
			}
		}
	}
	return false
}

// codexConfigHasOurValues 判定 config.toml 是否含本应用模板的任一标记:
// 回环 /codex/v1 的 base_url,或模板证据(name = "VibeOne"、vibeone-* 模型)。
func codexConfigHasOurValues(configText string) bool {
	for _, baseURL := range scanTOMLStrings(configText, "base_url") {
		trimmed := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
		if isLocalhost(trimmed) && strings.HasSuffix(trimmed, codexRelayPathSuffix) {
			return true
		}
	}
	return codexConfigHasTemplateEvidence(configText)
}

// LiveFreeOfTakeover 是「live 已确认没有任何接管痕迹」的强判据:全部受管文件
// 都能严格解析(不存在也算)且不含我方任何值。无法确认(读失败、解析失败)一律为假,
// 调用方据此保守处理(保留旧快照、不走 no-op)。
func LiveFreeOfTakeover(clientID string) bool {
	return liveFreeOfTakeover(clientID, claudeOwnership{})
}

// liveFreeOfTakeover 同 LiveFreeOfTakeover;Claude 侧的「我方值」另认 owner 记下的写入地址。
func liveFreeOfTakeover(clientID string, owner claudeOwnership) bool {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		data, ok := readOptionalBytes(claudeSettingsPath)
		if !ok {
			return false
		}
		object, parsed := parseClaudeObject(data, true)
		return parsed && !owner.ownsAnyIn(object)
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
