package cursoraccount

// Secrets 返回 VibeOne 自己的 Cursor 登录令牌(access 与 refresh),只供诊断信息脱敏使用;
// 未登录时返回空。空串由调用方的脱敏器统一跳过。
func (manager *Manager) Secrets() []string {
	if manager == nil {
		return nil
	}
	manager.mu.RLock()
	defer manager.mu.RUnlock()
	return []string{manager.credentials.AccessToken, manager.credentials.RefreshToken}
}
