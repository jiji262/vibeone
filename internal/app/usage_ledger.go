package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/store"
)

// openUsageLedger 打开用量账本;只有旧布局的库时先转换一次。转换失败就报错停下,
// 不能退回去开一个空账本:历史会看起来全没了,以后也不再转换。
func openUsageLedger(ctx context.Context, path string) (*store.Store, error) {
	pending, err := store.LegacyConversionPending()
	if err != nil {
		return nil, err
	}
	if pending {
		if err := convertUsageLedger(ctx); err != nil {
			return nil, err
		}
	}
	database, err := store.Open(ctx, path)
	if err == nil && pending {
		// 转换期间用户多半就停在用量页上等:汇总也建好再算就绪,否则页面要空着等第一次查询把它建完。
		warmBucketCache(ctx, database)
	}
	return database, err
}

// convertUsageLedger 全程持有采集锁:旧版本进程还在写旧库、或两个进程同时转换时都不开工。
func convertUsageLedger(ctx context.Context) error {
	leader, err := agent.AcquireLeader()
	if err != nil {
		return fmt.Errorf("lock usage storage for conversion: %w", err)
	}
	logger.Infof("usage database conversion started")
	begin := time.Now()
	if err := errors.Join(store.ConvertLegacyUsage(ctx), leader.Release()); err != nil {
		return err
	}
	logger.Infof("usage database conversion verified elapsed=%s", time.Since(begin).Round(time.Millisecond))
	return nil
}
