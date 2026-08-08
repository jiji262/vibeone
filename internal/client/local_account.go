package client

import (
	"encoding/json"
	"os"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/clients"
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
	Email            string `json:"email"`            // oauthAccount.emailAddress 元数据;缺失为空
	OrganizationName string `json:"organizationName"` // oauthAccount.organizationName 元数据;缺失为空
}

// LocalAccountStatus 是「模型接入」页本机账号卡片的数据源。
type LocalAccountStatus struct {
	Codex  LocalCodexAccountState `json:"codex"`
	Claude LocalClaudeAccountInfo `json:"claude"`
	// CodexLastRequestUnix 表示本机 Codex 渠道最近一次经中继或 Cursor 直连
	// 被实际使用的时间(Unix 秒);0 表示尚无记录(设计 spec §6.1「已启用」态)。
	CodexLastRequestUnix int64 `json:"codexLastRequestUnix"`
}

// GetLocalAccountStatus 每次调用重新探测本机账号:Codex 半边 = codexauth.Load()
// (重新读盘),Claude 半边 = ~/.claude.json 宽松读取。无 error 返回值,
// 任何失败降级零值——探测失败不该打断前端页面。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return LocalAccountStatus{
		Codex:                codexauth.Load(),
		Claude:               detectLocalClaudeAccount(),
		CodexLastRequestUnix: modeladapter.ProviderActivityUnix(serverconfig.CredentialSourceLocalCodex),
	}
}

// detectLocalClaudeAccount 宽松读取 ~/.claude.json 顶层 oauthAccount 对象的
// organizationType/emailAddress/organizationName 元数据。任何失败降级
// Detected=false;绝不读 Keychain、绝不含令牌。路径复用 clients.ClaudeOnboardingPath,
// 避免与 internal/clients 包重复手写同一路径(C1)。
func detectLocalClaudeAccount() LocalClaudeAccountInfo {
	path, err := clients.ClaudeOnboardingPath()
	if err != nil {
		return LocalClaudeAccountInfo{}
	}
	data, err := os.ReadFile(path)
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
	email, _ := account["emailAddress"].(string)
	organizationName, _ := account["organizationName"].(string)
	return LocalClaudeAccountInfo{
		Detected:         true,
		OrganizationType: organizationType,
		Email:            email,
		OrganizationName: organizationName,
	}
}
