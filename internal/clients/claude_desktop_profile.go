package clients

import (
	serverconfig "cursor/internal/backend/server/config"
)

// buildClaudeDesktopProfile 构造 3p 网关 profile:base_url 指向本地中继的
// /claude 前缀,key 用占位符(中继会剥离并注入渠道真实 key)。
// inferenceModels 写四档稳定别名而非真实模型名——CursorHub 是仅中继模式,
// 别名让切 Provider 只动中继内存映射,桌面 App 侧零写盘(spec §4.1)。
func buildClaudeDesktopProfile(gatewayBaseURL string, gatewayAPIKey string) map[string]any {
	models := make([]any, 0, 4)
	for _, tier := range serverconfig.ClientTiers(serverconfig.ClientClaudeCode) {
		alias := serverconfig.TierAlias(tier)
		// 刻意不写 supports1m:是否支持 1M 上下文取决于当前绑定的渠道,
		// 静态 profile 无法保证,写了反而给用户暴露会报错的选项。
		models = append(models, map[string]any{"name": alias, "labelOverride": alias})
	}
	return map[string]any{
		"coworkEgressAllowedHosts":     []any{"*"},
		"disableDeploymentModeChooser": true,
		"inferenceGatewayApiKey":       gatewayAPIKey,
		"inferenceGatewayAuthScheme":   "bearer",
		"inferenceGatewayBaseUrl":      gatewayBaseURL,
		"inferenceModels":              models,
		"inferenceProvider":            "gateway",
	}
}

// writeClaudeDesktopMeta 维护 configLibrary/_meta.json:entries 只增删自己
// 那条;appliedId 仅在恰好指向我们时才改写/让位——用户手动切到其它工具的
// profile 时绝不覆盖,与其他工具共存不踩踏(r2 §1.6)。
func writeClaudeDesktopMeta(metaPath string, applied bool) error {
	payload := readJSONObjectLenient(metaPath)
	entries, _ := payload["entries"].([]any)
	kept := make([]any, 0, len(entries)+1)
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		if ok && entry["id"] == claudeDesktopProfileID {
			continue
		}
		kept = append(kept, raw)
	}
	if applied {
		kept = append(kept, map[string]any{"id": claudeDesktopProfileID, "name": claudeDesktopProfileName})
		payload["appliedId"] = claudeDesktopProfileID
	} else if payload["appliedId"] == claudeDesktopProfileID {
		if len(kept) > 0 {
			if first, ok := kept[0].(map[string]any); ok {
				payload["appliedId"] = first["id"]
			} else {
				delete(payload, "appliedId")
			}
		} else {
			delete(payload, "appliedId")
		}
	}
	payload["entries"] = kept
	return writeJSONObjectAtomic(metaPath, payload)
}
