package clients

import (
	"encoding/json"

	serverconfig "cursor/internal/backend/server/config"
)

// sanitizeCapturedSnapshot 把带接管证据的 live 清洗成可用的恢复基线。没有证据时原样返回
// (正常接管路径与旧行为逐字节一致):用户自己的回环 /claude、/codex/v1 地址或自定义 vibeone-
// 字符串不算证据,剥掉它们会在恢复时永久丢失。有证据时:Claude 残留(占位命中)剥掉 8 个受管
// env 键,并剥掉顶层与 env 里的我方值;Codex auth 残留时剥掉占位 key(OAuth 材料保留);Codex
// config 残留或含模板证据时只剥我方写入的根键与 [model_providers.custom],无法解析或剥完只剩空白
// 才清空——空 config 即 Codex 官方默认,对齐外部配置管理工具「官方默认基线」的语义。
func sanitizeCapturedSnapshot(snapshotName string, data []byte, residue bool) []byte {
	switch snapshotName {
	case "claude-settings.json":
		return sanitizeCapturedClaude(data, residue)
	case "codex-auth.json":
		if residue {
			return sanitizeCapturedCodexAuth(data)
		}
		return data
	case "codex-config.toml":
		if residue || codexConfigHasTemplateEvidence(string(data)) {
			return stripOwnedCodexConfig(data)
		}
		return data
	default:
		return data
	}
}

func sanitizeCapturedClaude(data []byte, residue bool) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok || (!residue && !claudeHasTakeoverEvidence(object)) {
		return data
	}
	if env, ok := object[claudeEnvKey].(map[string]any); ok {
		if residue {
			for _, key := range claudeManagedEnvKeys {
				delete(env, key)
			}
		}
		claudeOwnership{}.scrub(env, nil, func(string) bool { return false })
		object[claudeEnvKey] = env
	}
	claudeOwnership{}.scrub(object, nil, func(key string) bool { return key == claudeEnvKey })
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
}

// sanitizeCapturedCodexAuth 只剥除等于占位 key 的 OPENAI_API_KEY。
// 铁律(Global Constraints 甲/乙):除剥除占位 key 外不得触碰任何字段——
// tokens/last_refresh/auth_mode 必须原样保留;该快照文件的唯一权威读取方是
// internal/codexauth,本引擎不解析 JWT、不用 token 发请求。
func sanitizeCapturedCodexAuth(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok {
		return data
	}
	if key, _ := object["OPENAI_API_KEY"].(string); key == serverconfig.RelayPlaceholderKey {
		delete(object, "OPENAI_API_KEY")
	}
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
}
