package backend

import (
	"context"
	"fmt"
	"sync"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/backend/forwarder"
	"cursor/internal/logger"
)

// transcriptBackfill 管理 Cursor transcript 回填的后台生命周期。
//
// 回填原先挂在 forwarder.NewService 上同步执行,主窗口要等它跑完(真机 26s),
// Host.Start 持 runMu 重建时还要再跑一遍。现在服务起来后在后台跑一次:
// 跑完就不再重跑,被 Stop 取消的下次 Start 重来(指纹索引让重来几乎零成本)。
type transcriptBackfill struct {
	run func(context.Context, string) (forwarder.TranscriptBackfillReport, error)

	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	completed bool
	// rerun 记录「上一轮还在退出时又被 Start 了」:Stop 等超时后旧一轮可能还卡在
	// 会话锁上,它以取消告终时要补跑一轮,否则本次会话都没有回填。
	rerun bool
}

func (backfill *transcriptBackfill) start() {
	backfill.mu.Lock()
	defer backfill.mu.Unlock()
	if backfill.run == nil || backfill.completed {
		return
	}
	if backfill.done != nil {
		backfill.rerun = true
		return
	}
	backfill.launchLocked()
}

func (backfill *transcriptBackfill) launchLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	backfill.cancel, backfill.done = cancel, done
	go backfill.execute(ctx, done)
}

func (backfill *transcriptBackfill) execute(ctx context.Context, done chan struct{}) {
	defer close(done)
	began := time.Now()
	report, err := backfill.run(ctx, appdata.HistoryRootPath())
	elapsed := time.Since(began).Round(time.Millisecond)
	backfill.mu.Lock()
	backfill.completed = err == nil
	backfill.cancel, backfill.done = nil, nil
	if backfill.rerun && !backfill.completed {
		backfill.launchLocked()
	}
	backfill.rerun = false
	backfill.mu.Unlock()
	if err != nil {
		logger.Infof("transcript 回填未完成 elapsed=%s err=%v report=%+v", elapsed, err, report)
		return
	}
	logger.Infof("transcript 回填完成 elapsed=%s report=%+v", elapsed, report)
}

// cancelRun 取消在途回填并立即返回它的 done;调用方先去关 HTTP 服务,
// 再用 await 等它,两段等待重叠而不是串行分摊同一个 ctx 预算。
func (backfill *transcriptBackfill) cancelRun() <-chan struct{} {
	backfill.mu.Lock()
	defer backfill.mu.Unlock()
	backfill.rerun = false
	if backfill.cancel == nil {
		return nil
	}
	backfill.cancel()
	return backfill.done
}

// await 在 ctx 内等回填退出,等不到返回错误(调用方只记日志:单个会话的锁等待不感知
// ctx,最长 30s,不能因此把停止服务或退出流程卡住)。
func (backfill *transcriptBackfill) await(ctx context.Context, done <-chan struct{}) error {
	if err := awaitClosed(ctx, done); err != nil {
		return fmt.Errorf("等待 transcript 回填退出超时: %w", err)
	}
	return nil
}

// awaitClosed 在 ctx 内等 done 关闭,nil 视为无事可等。先非阻塞看一眼 done:Shutdown 常把
// ctx 用到截止,两路同时就绪时 select 随机选边,会把「已按时退出」误报成超时。
func awaitClosed(ctx context.Context, done <-chan struct{}) error {
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
