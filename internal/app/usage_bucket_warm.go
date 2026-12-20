package app

import (
	"context"
	"errors"

	"cursor/internal/logger"
	"cursor/internal/usage/store"
)

// bucketWarmHook 启动后后台预建桶缓存。首次构建是 O(全库)(真机 30~40 秒),
// 留给用户点开用量页时做,就是先看一次 15 秒超时错误;提前预热掉,点进去直接命中。
type bucketWarmHook struct {
	store  *store.Store
	cancel context.CancelFunc
	done   chan struct{}
}

func (hook *bucketWarmHook) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	hook.cancel, hook.done = cancel, make(chan struct{})
	go func() {
		defer close(hook.done)
		warmBucketCache(ctx, hook.store)
	}()
	return nil
}

// warmBucketCache 按系统时区预建桶缓存;没建成只记日志,第一次查询会再建。
func warmBucketCache(ctx context.Context, database *store.Store) {
	zone := systemIANATimezone()
	if zone == "" {
		return
	}
	// 关停一开始 store 的后台工作就被叫停(早于 bucketWarmHook 的 Shutdown),这时返回的
	// 取消是正常退出,不记成故障。
	if err := database.WarmBucketCache(ctx, zone); err != nil && ctx.Err() == nil &&
		!errors.Is(err, context.Canceled) {
		logger.Errorf("用量桶缓存预热失败 timezone=%s: %v", zone, err)
	}
}

// Shutdown 叫停预热并等它退出(受关停预算约束),owner 关库时就不再有构建在跑。
func (hook *bucketWarmHook) Shutdown(ctx context.Context) error {
	if hook.cancel != nil {
		hook.cancel()
	}
	if hook.done != nil {
		select {
		case <-hook.done:
		case <-ctx.Done():
		}
	}
	return nil
}
