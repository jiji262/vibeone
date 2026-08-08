package client

import (
	"encoding/json"
	"os"
	"path/filepath"

	"cursor/internal/codexauth"
)

// LocalCodexAccountState 复用 codexauth 的状态 DTO(不含任何 token 原文)。
type LocalCodexAccountState = codexauth.AccountState

// LocalClaudeAccountInfo 是 Claude 本机登录的只读元数据(纯元数据,永不含令牌;
// 读 ~/.claude.json 的 oauthAccount)。Claude 订阅令牌不可复用(条款禁止 + 服务端
// 拒绝),本应用对 Claude 侧只做识别与引导,绝不尝试解密 Keychain 或复用订阅令牌。
type LocalClaudeAccountInfo struct {
	Detected         bool   `json:"detected"`         // ~/.claude.json 存在且含 oauthAccount 对象
	OrganizationType string `json:"organizationType"` // oauthAccount.organizationType(如 claude_pro / claude_max);缺失为空
}

// LocalAccountStatus 是「模型接入」页本机账号卡片的数据源。
type LocalAccountStatus struct {
	Codex  LocalCodexAccountState `json:"codex"`
	Claude LocalClaudeAccountInfo `json:"claude"`
}

// GetLocalAccountStatus 每次调用重新探测本机账号:Codex 半边 = codexauth.Load()
// (重新读盘),Claude 半边 = ~/.claude.json 宽松读取。无 error 返回值,
// 任何失败降级零值——探测失败不该打断前端页面。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return LocalAccountStatus{
		Codex:  codexauth.Load(),
		Claude: detectLocalClaudeAccount(),
	}
}

// detectLocalClaudeAccount 宽松读取 ~/.claude.json 顶层 oauthAccount 对象的
// organizationType 元数据。任何失败降级 Detected=false;绝不读 Keychain、绝不含令牌。
func detectLocalClaudeAccount() LocalClaudeAccountInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		return LocalClaudeAccountInfo{}
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return LocalClaudeAccountInfo{}
	}
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return LocalClaudeAccountInfo{}
	}
	account, ok := root["oauthAccount"].(map[string]any)
	if !ok {
		return LocalClaudeAccountInfo{}
	}
	organizationType, _ := account["organizationType"].(string)
	return LocalClaudeAccountInfo{Detected: true, OrganizationType: organizationType}
}
