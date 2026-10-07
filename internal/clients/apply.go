package clients

import (
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// Apply 对指定客户端执行接管写盘,顺序固定:
// 先快照(幂等,残留态自动清洗)→ 写前备份 → 原子写 → 失败回滚。
// 重复调用安全:内容不变时只是原样重写,兼作崩溃残留自愈(spec §4.5-1)。
func Apply(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) error {
	if clientFiles(clientID) == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	if strings.TrimSpace(relayBaseURL) == "" {
		return fmt.Errorf("中继地址为空,无法接管客户端")
	}
	claudeBaseURL := ""
	if clientID == serverconfig.ClientClaudeCode {
		claudeBaseURL = claudeBaseURLForRelay(relayBaseURL)
	}
	if err := captureOriginal(clientID, claudeBaseURL); err != nil {
		return fmt.Errorf("捕获 %s 原始快照失败: %w", clientID, err)
	}
	if clientID == serverconfig.ClientClaudeCode {
		return applyClaude(relayBaseURL)
	}
	return applyCodex(binding, relayBaseURL)
}
