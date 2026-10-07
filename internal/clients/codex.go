package clients

import (
	"encoding/json"
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// tomlString 用 JSON 字符串转义生成 TOML 基本字符串。JSON 与 TOML 的双引号
// 转义规则兼容,且 json.Marshal 不转义非 ASCII,与其参考实现(外部配置管理工具
// 前端模板)的 JSON.stringify 行为一致。
func tomlString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

// codexReasoningEffort 把配置层取值映射为 Codex CLI 认可的档位:
// 配置层允许 max(VibeOne 自有语义),Codex CLI 只认 minimal/low/medium/high/xhigh,
// 写错会让客户端启动报错,所以在落盘边界收敛。
func codexReasoningEffort(value string) string {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	switch trimmed {
	case "":
		return "high"
	case "max":
		return "xhigh"
	default:
		return trimmed
	}
}

// codexConfigForRelay 生成整份 config.toml。字段顺序与空行布局照抄外部配置
// 管理工具的模板;wire_api 固定 responses,
// 形态差异由 relay 转换(Plan 3),客户端侧永不改写,免重启热切换。
// 它也是定向合并的退路:不支持合并的写法、旧版本建的会话仍整份写入它。
func codexConfigForRelay(relayBaseURL string, reasoningEffort string) string {
	target := codexTarget{relayBaseURL: relayBaseURL, effort: reasoningEffort}
	var builder strings.Builder
	for _, key := range codexManagedRootKeys {
		builder.WriteString(target.rootLine(key))
	}
	builder.WriteString("\n")
	builder.WriteString(target.providerTable())
	return builder.String()
}

// codexTarget 是本次接管要写入的我方值:中继根地址与配置层的推理强度。
type codexTarget struct {
	relayBaseURL string
	effort       string
}

// rootLine 返回根部受管键的我方赋值行。
func (target codexTarget) rootLine(key string) string {
	switch key {
	case codexModelProviderKey:
		return key + " = " + tomlString(codexProviderID) + "\n"
	case codexModelKey:
		return key + " = " + tomlString(serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientCodex))) + "\n"
	case codexReasoningEffortKey:
		return key + " = " + tomlString(codexReasoningEffort(target.effort)) + "\n"
	default:
		return key + " = true\n"
	}
}

// providerTable 返回我方 [model_providers.custom] 整张表。
func (target codexTarget) providerTable() string {
	var builder strings.Builder
	builder.WriteString("[" + codexProvidersKey + "." + codexProviderID + "]\n")
	builder.WriteString("name = " + tomlString(codexProviderName) + "\n")
	builder.WriteString("base_url = " + tomlString(strings.TrimRight(target.relayBaseURL, "/")+codexRelayPathSuffix) + "\n")
	builder.WriteString("wire_api = \"responses\"\n")
	builder.WriteString("requires_openai_auth = false\n")
	return builder.String()
}

// applyCodex 双文件写:先 auth 后 config,config 失败把 auth 回滚到写入前的
// 原始字节。auth 写失败不需要回滚——atomicWrite 失败时目标文件未被触碰。
// config 内容在动任何文件之前定好(合并模式要先把移走的用户原字节记进条目)。
func applyCodex(binding serverconfig.ClientBindingConfig, relayBaseURL string) error {
	authPath, err := codexAuthPath()
	if err != nil {
		return err
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return err
	}
	backupFile(authPath, "codex-auth")
	backupFile(configPath, "codex-config")
	configBody, err := codexConfigForApply(configPath, codexTarget{relayBaseURL: relayBaseURL, effort: binding.ReasoningEffort})
	if err != nil {
		return err
	}
	oldAuth, readErr := readFileNoFollow(authPath)
	authExisted := readErr == nil
	authBody, err := encodeJSONFile(map[string]string{"OPENAI_API_KEY": serverconfig.RelayPlaceholderKey})
	if err != nil {
		return err
	}
	if err := atomicWrite(authPath, authBody); err != nil {
		return err
	}
	if err := atomicWrite(configPath, configBody); err != nil {
		if rollbackErr := rollbackFile(authPath, oldAuth, authExisted); rollbackErr != nil {
			return fmt.Errorf("写入 config.toml 失败,auth.json 回滚亦失败,请从 %s 或 %s 手工恢复: %w; 回滚错误: %v",
				originalDirPath(), backupsDirPath(), err, rollbackErr)
		}
		return fmt.Errorf("写入 config.toml 失败,auth.json 已回滚: %w", err)
	}
	return nil
}
