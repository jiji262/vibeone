package runtime

import (
	"context"
	"time"
)

const (
	// OpenRetryInitial/OpenRetryMax 控制 capture spool 打不开后的退避重试。
	// 与 RetryInterval 分开:那个旋钮服务 drain 循环,不能一值两用。
	defaultCaptureOpenRetryInitial = 5 * time.Second
	defaultCaptureOpenRetryMax     = 5 * time.Minute
)

// openSpool 打开 capture spool;打不开时记健康状态(失败码、不可用时间戳),
// 打得开则清除上述状态。这里不刷新隔离统计——默认实现要 readdir 隔离区并逐文件
// stat,挡在 Start 的同步路径上会让「捕获不可用」拖慢/阻塞整个用量运行时启动,
// 而触发这条失败分支的前提(spool 打不开)与隔离区正在积压往往同源,不是理论场景。
// 首次刷新交给 serve 的后台重试循环。
func (hook *RealtimeHook) openSpool() (CaptureReplaySpool, error) {
	spool, err := hook.config.OpenSpool()
	if err != nil {
		hook.config.Health.setFailure("capture_spool_open_failed")
		hook.config.Health.setCaptureSpoolUnavailable(time.Now().UTC())
		return nil, err
	}
	hook.config.Health.clearCaptureSpoolUnavailable()
	hook.config.Health.clearFailure("capture_spool_open_failed")
	return spool, nil
}

// serve 在 capture spool 打不开时退避重试。Start 里已经同步做过第一次尝试,
// 这里从第二次开始,先等退避窗口再重试,窗口内 ctx 取消必须立即返回。进入循环即
// 刷新一次隔离统计(把 openSpool 里省下的那次挪到这个后台 goroutine 里),
// 之后每轮重试失败再刷新一次。
func (hook *RealtimeHook) serve(ctx context.Context) error {
	hook.publishQuarantineStats()
	backoff := hook.config.OpenRetryInitial
	for {
		if !waitInterval(ctx, backoff) {
			return nil
		}
		spool, err := hook.openSpool()
		if err == nil {
			return hook.run(ctx, spool)
		}
		hook.publishQuarantineStats()
		if backoff = backoff * 2; backoff > hook.config.OpenRetryMax {
			backoff = hook.config.OpenRetryMax
		}
	}
}

func (hook *RealtimeHook) publishQuarantineStats() {
	stats, err := hook.config.QuarantineStats()
	if err != nil {
		return
	}
	hook.config.Health.setCaptureQuarantine(stats.Groups, stats.Bytes)
}
