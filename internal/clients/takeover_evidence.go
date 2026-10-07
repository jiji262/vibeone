package clients

import (
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// 「接管证据」与 ourvalues.go 的「我方值」是两套判据,用途相反:
//   - 我方值(宽):回环 /claude、/codex/v1 地址、本会话记下的 Claude 写入地址与任何 vibeone- 字符串
//     都算。只用于保守方向——
//     判陈旧条目(LiveFreeOfTakeover,宁可保留旧快照)与有快照时的字段级恢复(原值能从快照换回)。
//   - 接管证据(窄、无歧义):占位 key、受管模型键或顶层 model 的 vibeone- 别名、Codex 模板的
//     name = "VibeOne"。只有它能触发破坏性的剥值(捕获清洗、无快照恢复):用户自己的本机服务
//     地址、自定义变量也可能长得像我方值,没有快照时剥掉就再也找不回。

// claudeTopLevelModelKey 是 Claude Code 用 /model 持久化所选模型的顶层键。
const claudeTopLevelModelKey = "model"

// claudeModelKeySuffix 标出 8 个受管键里的 5 个模型键(其余是地址与密钥)。
const claudeModelKeySuffix = "_MODEL"

// claudeHasTakeoverEvidence 判定 settings.json 对象里是否有无歧义的接管证据:
// token / api key 等于占位值,或受管模型键、顶层 model 是 vibeone- 别名。
func claudeHasTakeoverEvidence(object map[string]any) bool {
	env, _ := object[claudeEnvKey].(map[string]any)
	if isPlaceholderString(env["ANTHROPIC_AUTH_TOKEN"]) || isPlaceholderString(env[claudeAPIKeyEnv]) {
		return true
	}
	if isAliasString(object[claudeTopLevelModelKey]) {
		return true
	}
	for _, key := range claudeManagedEnvKeys {
		if strings.HasSuffix(key, claudeModelKeySuffix) && isAliasString(env[key]) {
			return true
		}
	}
	return false
}

// codexConfigHasTemplateEvidence 判定 config.toml 是否含本应用模板的无歧义标记:
// name = "VibeOne" 或 vibeone-* 模型(任意表)。单独的回环 /codex/v1 地址不算。
func codexConfigHasTemplateEvidence(configText string) bool {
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

// LiveMayCarryTakeover 判定没有快照条目时 live 是否要交给无快照恢复:能解析时只认接管证据;
// 读不了、解析失败或未知客户端时无法排除,返回真,由无快照恢复给出带原因的错误。
func LiveMayCarryTakeover(clientID string) bool {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		data, ok := readOptionalBytes(claudeSettingsPath)
		if !ok {
			return true
		}
		object, parsed := parseClaudeObject(data, true)
		return !parsed || claudeHasTakeoverEvidence(object)
	case serverconfig.ClientCodex:
		return codexMayCarryTakeover()
	default:
		return true
	}
}

func codexMayCarryTakeover() bool {
	authData, ok := readOptionalBytes(codexAuthPath)
	if !ok {
		return true
	}
	auth, parsed := parseJSONObjectAllowEmpty(authData)
	if !parsed || isPlaceholderString(auth["OPENAI_API_KEY"]) {
		return true
	}
	configData, ok := readOptionalBytes(codexConfigPath)
	return !ok || codexConfigHasTemplateEvidence(string(configData))
}

func isPlaceholderString(value any) bool {
	text, ok := value.(string)
	return ok && text == serverconfig.RelayPlaceholderKey
}

func isAliasString(value any) bool {
	text, ok := value.(string)
	return ok && isOurAliasValue(text)
}
