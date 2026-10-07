package clients

import (
	"bytes"
	"encoding/json"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// claudeManagedEnvKeys 是接管期间由本应用拥有的 env 键白名单(对齐外部配置管理工具的 8 键清单)。
// 清洗/漂移判断只针对这 8 个键——白名单删除而非白名单保留,
// 用户自己的 env 变量(如 API_TIMEOUT_MS)一律原样保留。
var claudeManagedEnvKeys = []string{
	"ANTHROPIC_BASE_URL",
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL",
}

// readJSONObjectLoose 尽力读取 JSON 对象:任何失败都返回空 map。
// 只用于探测/收录类只读路径;写盘路径必须用严格版本(解析失败即中止)。
func readJSONObjectLoose(path string) map[string]any {
	data, err := readFileNoFollow(path)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return map[string]any{}
	}
	object, ok := value.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return object
}

func claudeLiveEnvLoose() map[string]any {
	path, err := claudeSettingsPath()
	if err != nil {
		return map[string]any{}
	}
	env, _ := readJSONObjectLoose(path)["env"].(map[string]any)
	if env == nil {
		return map[string]any{}
	}
	return env
}

func codexLiveAuthLoose() map[string]any {
	path, err := codexAuthPath()
	if err != nil {
		return map[string]any{}
	}
	return readJSONObjectLoose(path)
}

// liveIsManaged 判断客户端 live 配置当前是否由本应用接管:占位 key 命中即算。
// 占位 key 是刻意设计的可靠标记——真实密钥永不落进客户端文件。Codex 另认配置侧标记:
// config.toml 经我方 [model_providers.custom] 指向回环中继(接管期间重新登录会换掉占位 key)。
func liveIsManaged(clientID string) bool {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		env := claudeLiveEnvLoose()
		token, _ := env["ANTHROPIC_AUTH_TOKEN"].(string)
		apiKey, _ := env["ANTHROPIC_API_KEY"].(string)
		return token == serverconfig.RelayPlaceholderKey || apiKey == serverconfig.RelayPlaceholderKey
	case serverconfig.ClientCodex:
		key, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string)
		if key == serverconfig.RelayPlaceholderKey {
			return true
		}
		data, ok := readOptionalBytes(codexConfigPath)
		return ok && codexConfigRoutesToRelay(data)
	default:
		return false
	}
}

// isLocalhost 宽松子串匹配回环地址(对齐外部配置管理工具的判定):
// 刻意宽松以命中各种写法,误伤"域名恰含这些子串"的概率可接受。
func isLocalhost(rawURL string) bool {
	lowered := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.Contains(lowered, "127.0.0.1") ||
		strings.Contains(lowered, "localhost") ||
		strings.Contains(lowered, "[::1]")
}
