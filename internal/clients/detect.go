package clients

import (
	"encoding/json"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// State 是单个客户端的接管状态探测结果(只读,供前端列表页/详情页)。
type State struct {
	ClientID string `json:"clientId"`
	// Installed 表示本机检测到客户端配置目录(~/.claude / ~/.codex)。
	Installed bool `json:"installed"`
	// Managed 表示 live 配置当前由本应用接管(占位 key 命中)。
	Managed bool `json:"managed"`
	// Drift 表示接管已启用但 live 与期望不一致(外部改动/残留损坏/配置变更未重放)。
	Drift bool `json:"drift"`
	// SnapshotCaptured / SnapshotCapturedAt 描述原始快照状态(毫秒时间戳)。
	SnapshotCaptured   bool  `json:"snapshotCaptured"`
	SnapshotCapturedAt int64 `json:"snapshotCapturedAt"`
	// SnapshotBroken 表示快照清单读取失败(损坏)。此时 Restore 会保护性拒绝,
	// 前端据此提示用户从备份目录手工恢复(错误信息里带确切路径)。
	SnapshotBroken bool `json:"snapshotBroken"`
	// CodexLoginMaterial 仅 codex:auth.json 含 OAuth 登录材料,
	// 前端据此在接管前提示「登录态将被快照保存,停用接管时找回」(spec §2)。
	CodexLoginMaterial bool `json:"codexLoginMaterial"`
}

// Detect 探测客户端安装/接管/漂移状态。全程只读,任何文件损坏都降级为状态位
// (探测路径的容错策略与写盘路径的「解析失败即中止」相反,刻意分开)。
func Detect(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) (State, error) {
	dir, err := clientDirPath(clientID)
	if err != nil {
		return State{}, err
	}
	state := State{ClientID: clientID}
	if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
		state.Installed = true
	}
	state.Managed = liveIsManaged(clientID)
	captured, capturedAt, snapErr := SnapshotInfo(clientID)
	if snapErr != nil {
		// manifest 损坏/读失败降级为状态位:探测是只读路径,整页可用性优先。
		// 保护性拒绝只留给写路径(CaptureOriginal/Restore)。
		state.SnapshotBroken = true
	}
	state.SnapshotCaptured = captured
	state.SnapshotCapturedAt = capturedAt
	if clientID == serverconfig.ClientCodex {
		state.CodexLoginMaterial = codexHasLoginMaterial(codexLiveAuthLoose())
	}
	if binding.Enabled {
		state.Drift = !liveMatchesExpected(clientID, binding, relayBaseURL)
	}
	return state, nil
}

// liveMatchesExpected 逐受管字段比对 live 与「按当前绑定应写入的值」。
// 刻意不做整文件 hash:用户自有配置(hooks、MCP server 等)的变化不算漂移。
func liveMatchesExpected(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) bool {
	if clientID == serverconfig.ClientClaudeCode {
		env := claudeLiveEnvLoose()
		for key, want := range claudeEnvForRelay(relayBaseURL) {
			if got, _ := env[key].(string); got != want {
				return false
			}
		}
		return true
	}
	return codexLiveMatches(binding, relayBaseURL)
}

func codexLiveMatches(binding serverconfig.ClientBindingConfig, relayBaseURL string) bool {
	if key, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string); key != serverconfig.RelayPlaceholderKey {
		return false
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return false
	}
	data, err := readFileNoFollow(configPath)
	if err != nil {
		return false
	}
	return codexConfigMatches(data, binding, relayBaseURL)
}

// codexConfigMatches 按表定位比对受管字段:根部 model_provider/model/推理强度,
// 以及 model_provider 指向的 [model_providers.custom] 里的 base_url 与 wire_api。
// 合并写入后文件里还有用户自己的表,逐行取第一个同名键会拿到别的表里的值。无法严格解析即不一致。
func codexConfigMatches(data []byte, binding serverconfig.ClientBindingConfig, relayBaseURL string) bool {
	doc, err := parseCodexDoc(data)
	if err != nil {
		return false
	}
	section, ok := doc.table(codexProvidersKey, codexProviderID)
	if !ok {
		return false
	}
	provider, _ := doc.rootString(codexModelProviderKey)
	model, _ := doc.rootString(codexModelKey)
	effort, _ := doc.rootString(codexReasoningEffortKey)
	baseURL, _ := section.stringField("base_url")
	wireAPI, _ := section.stringField("wire_api")
	return provider == codexProviderID &&
		baseURL == strings.TrimRight(relayBaseURL, "/")+codexRelayPathSuffix &&
		wireAPI == "responses" &&
		model == serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientCodex)) &&
		effort == codexReasoningEffort(binding.ReasoningEffort)
}

// scanTOMLString 逐行扫描 TOML 字符串赋值。不引入 TOML 解析器,对齐外部配置
// 管理工具的文本扫描手法——本应用生成的 config.toml 模板固定,不含多行字符串等边界结构。
func scanTOMLString(configText string, key string) string {
	for _, line := range strings.Split(configText, "\n") {
		if value, ok := tomlLineString(line, key); ok {
			return value
		}
	}
	return ""
}

// scanTOMLStrings 与 scanTOMLString 同一套逐行规则,但收集全部命中(所有表里的同名键)。
func scanTOMLStrings(configText string, key string) []string {
	var values []string
	for _, line := range strings.Split(configText, "\n") {
		if value, ok := tomlLineString(line, key); ok {
			values = append(values, value)
		}
	}
	return values
}

func tomlLineString(line string, key string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), key)
	// 前缀之后必须是空白或等号,防止 key=model 误匹配 model_provider
	if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t' && rest[0] != '=') {
		return "", false
	}
	rest, ok = strings.CutPrefix(strings.TrimSpace(rest), "=")
	if !ok {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	var value string
	if err := json.Unmarshal([]byte(rest), &value); err == nil {
		return value, true
	}
	return strings.Trim(rest, `"`), true
}

// codexHasLoginMaterial 判定 auth 对象是否含真实 OAuth 登录材料
// (对齐外部配置管理工具的三类条件)。OPENAI_API_KEY 不参与判定——
// 中转 key 也写在这个字段,看它会把「只配了中转」误判成「已登录」。
func codexHasLoginMaterial(auth map[string]any) bool {
	if tokens, ok := auth["tokens"].(map[string]any); ok && len(tokens) > 0 {
		return true
	}
	for _, key := range []string{"access_token", "refresh_token", "id_token"} {
		if value, _ := auth[key].(string); strings.TrimSpace(value) != "" {
			return true
		}
	}
	mode, _ := auth["auth_mode"].(string)
	mode = strings.ToLower(strings.TrimSpace(mode))
	return mode != "" && mode != "apikey" && mode != "api_key"
}
