package license

// Secrets 返回本机激活凭据里所有可能被当成口令使用的取值(激活码两种写法、长短 token 的载荷与签名),
// 只供诊断信息脱敏使用;未激活时返回空。空串与过短值由调用方的脱敏器统一跳过。
func (m *Manager) Secrets() []string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	stored := m.stored
	if stored == nil {
		return nil
	}
	return []string{
		stored.LicenseKey, NormalizeKey(stored.LicenseKey),
		stored.LongLicense.Payload, stored.LongLicense.Signature,
		stored.ShortToken.Payload, stored.ShortToken.Signature,
	}
}
