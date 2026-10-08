package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// readClaudeSettings 严格读取 settings.json:非法 JSON / 顶层非对象一律报错中止,
// 绝不覆盖用户手写的内容(可能是手误,也可能是别的工具写到一半的半截文件);
// 文件不存在或为空视为首次写入(空对象)。
func readClaudeSettings() (map[string]any, error) {
	path, err := claudeSettingsPath()
	if err != nil {
		return nil, err
	}
	data, err := readFileNoFollow(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("%s 不是合法 JSON,已中止写入以防丢失你的其它配置", path)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s 顶层不是 JSON 对象,已中止写入以防覆盖", path)
	}
	return object, nil
}

// claudeBaseURLForRelay 是接管写进 ANTHROPIC_BASE_URL 的值。
func claudeBaseURLForRelay(relayBaseURL string) string {
	return strings.TrimRight(relayBaseURL, "/") + claudeRelayPathSuffix
}

// claudeEnvForRelay 生成接管期间由本应用拥有的 7 个 env 键值:
// 稳定别名 + 占位 key。切 Provider 只动 config.yaml 里的映射,客户端文件零改动,
// 这是免重启热切换的关键(spec §4.1)。
func claudeEnvForRelay(relayBaseURL string) map[string]string {
	return map[string]string{
		"ANTHROPIC_BASE_URL":             claudeBaseURLForRelay(relayBaseURL),
		"ANTHROPIC_AUTH_TOKEN":           serverconfig.RelayPlaceholderKey,
		"ANTHROPIC_MODEL":                serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientClaudeCode)),
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  serverconfig.TierAlias("haiku"),
		"ANTHROPIC_DEFAULT_SONNET_MODEL": serverconfig.TierAlias("sonnet"),
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   serverconfig.TierAlias("opus"),
		"ANTHROPIC_DEFAULT_FABLE_MODEL":  serverconfig.TierAlias("fable"),
	}
}

// applyClaude 只合并 env 段:先删 8 个受管键(含 ANTHROPIC_API_KEY,防止旧 key
// 与占位 token 打架)再写入本应用的 7 个键;用户自己的 env 变量与
// 其余顶层键(hooks/statusLine/permissions 等)原样保留。
func applyClaude(relayBaseURL string) error {
	settings, err := readClaudeSettings()
	if err != nil {
		return err
	}
	path, err := claudeSettingsPath()
	if err != nil {
		return err
	}
	backupFile(path, "claude-settings")
	env := map[string]any{}
	if existing, ok := settings["env"].(map[string]any); ok {
		for key, value := range existing {
			env[key] = value
		}
	}
	for _, key := range claudeManagedEnvKeys {
		delete(env, key)
	}
	for key, value := range claudeEnvForRelay(relayBaseURL) {
		env[key] = value
	}
	settings["env"] = env
	encoded, err := encodeJSONFile(settings)
	if err != nil {
		return err
	}
	return atomicWrite(path, encoded)
}
