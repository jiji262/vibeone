package client

import (
	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
)

// LocalCodexAccountState 复用 codexauth 的状态 DTO(不含任何 token 原文)。
type LocalCodexAccountState = codexauth.AccountState

// LocalAccountStatus 是「模型接入」页本机 Codex 账号卡片的数据源。
type LocalAccountStatus struct {
	Codex LocalCodexAccountState `json:"codex"`
	// CodexLastRequestUnix 表示本机 Codex 渠道最近一次经中继或 Cursor 直连
	// 被实际使用的时间(Unix 秒);0 表示尚无记录(设计 spec §6.1「已启用」态)。
	CodexLastRequestUnix int64 `json:"codexLastRequestUnix"`
}

// GetLocalAccountStatus 每次调用重新探测本机 Codex 账号。无 error 返回值，
// 任何失败降级零值——探测失败不该打断前端页面。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return LocalAccountStatus{
		Codex:                codexauth.Load(),
		CodexLastRequestUnix: modeladapter.ProviderActivityUnix(serverconfig.CredentialSourceLocalCodex),
	}
}
