package app

import (
	"context"

	"cursor/internal/logger"
	"cursor/internal/usage/store"
)

// rewriteLegacyUsageSettings 把旧形态的用量设置行改写成 main 构建认得的形态,不等用户下一次保存。
// 尽力而为:失败只记日志,下次启动再试;行解不开时随后的读取照常报错。
func rewriteLegacyUsageSettings(ctx context.Context, database *store.Store) {
	rewritten, err := database.RewriteLegacySettingsRow(ctx)
	if err != nil {
		logger.Errorf("改写旧形态的用量设置失败,切回旧版本时用量功能可能起不来: %v", err)
		return
	}
	if rewritten {
		logger.Infof("用量设置已改写为旧版本也能读的形态")
	}
}
