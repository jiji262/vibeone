package store

import (
	"context"
	"errors"

	"cursor/internal/logger"
)

// costSourceIndexDDL 加速「按价格来源统计」(如设置页的社区价模型清单)。查询没有它照样正确。
const costSourceIndexDDL = `CREATE INDEX IF NOT EXISTS network_attempts_cost_source_idx ON network_attempts(cost_source, id)`

// ensureCostSourceIndex 在开库后的后台维护里补索引。放进迁移会让升级后首次开库多阻塞 6~7 秒
// (真机 54 万行实测),首个查询可能超时;这里持全局写锁执行,被取消就等下次开库再建。
func (store *Store) ensureCostSourceIndex(ctx context.Context) error {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	_, err := store.db.ExecContext(ctx, costSourceIndexDDL)
	return err
}

// buildCostSourceIndexOnOpen 是后台维护里的尽力而为步骤:取消直接返回,其余失败写 app.log。
func (store *Store) buildCostSourceIndexOnOpen(ctx context.Context) {
	err := store.ensureCostSourceIndex(ctx)
	if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
		logger.Errorf("用量库补建价格来源索引失败,下次开库重试: %v", err)
	}
}
