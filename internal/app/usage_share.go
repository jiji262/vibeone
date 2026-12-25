package app

import (
	"context"

	"cursor/internal/bridge"
	"cursor/internal/logger"
	"cursor/internal/sharelink"
)

// newAnnualShare 建一个管年度报告临时链接的对象;用户点「生成链接」之前不开端口、不起进程。
func newAnnualShare(ctx context.Context) bridge.AnnualSharer {
	return sharelink.NewManager(ctx, logger.Errorf)
}
