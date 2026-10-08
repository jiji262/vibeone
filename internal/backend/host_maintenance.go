package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"cursor/internal/logger"
)

// historyMaintenance 管理 forwarder history 维护的后台生命周期。
//
// 维护原先由 forwarder.NewService 在构造时 fire-and-forget 启动,没有属主:Stop 与退出流程
// 不等它,测试的 TempDir 清理也与它赛跑。现在每次 rebuild 换上新的 forwarder 服务时在后台
// 跑一轮(时机与原先一致,不进启动关键路径);Stop 统一取消并在 ctx 内等待。
//
// rebuild 不取消被换掉的那一轮:新一轮撞上它的锁文件会直接跳过,取消旧的就谁都跑不完。
// 旧一轮留在 runs 里照样由 Stop 等待,所以换服务不会留下无人等待的 goroutine。
type historyMaintenance struct {
	run func(context.Context, string) error

	mu   sync.Mutex
	runs []maintenanceRun
}

type maintenanceRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (run maintenanceRun) finished() bool {
	select {
	case <-run.done:
		return true
	default:
		return false
	}
}

func (maintenance *historyMaintenance) start(historyRoot string) {
	maintenance.mu.Lock()
	defer maintenance.mu.Unlock()
	if maintenance.run == nil {
		return
	}
	maintenance.runs = slices.DeleteFunc(maintenance.runs, maintenanceRun.finished)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	maintenance.runs = append(maintenance.runs, maintenanceRun{cancel: cancel, done: done})
	go func(run func(context.Context, string) error) {
		defer close(done)
		defer cancel()
		// 被 Stop 取消是正常收尾,不记成失败。
		if err := run(ctx, historyRoot); err != nil && !errors.Is(err, context.Canceled) {
			logger.Infof("forwarder history maintenance failed: %v", err)
		}
	}(maintenance.run)
}

// cancelRun 取消全部在途维护并立即返回它们的 done,调用方先关 HTTP 服务再 await,
// 两段等待重叠。上一次 Stop 等超时的维护仍留在 runs 里,下一次 Stop 会再等一次。
func (maintenance *historyMaintenance) cancelRun() []<-chan struct{} {
	maintenance.mu.Lock()
	defer maintenance.mu.Unlock()
	maintenance.runs = slices.DeleteFunc(maintenance.runs, maintenanceRun.finished)
	dones := make([]<-chan struct{}, 0, len(maintenance.runs))
	for _, run := range maintenance.runs {
		run.cancel()
		dones = append(dones, run.done)
	}
	return dones
}

// await 在 ctx 内等全部维护退出,等不到返回错误(调用方只记日志:单个文件操作不感知 ctx,
// 不能因此把停止服务或退出流程卡住)。
func (maintenance *historyMaintenance) await(ctx context.Context, dones []<-chan struct{}) error {
	for _, done := range dones {
		if err := awaitClosed(ctx, done); err != nil {
			return fmt.Errorf("等待 history 维护退出超时: %w", err)
		}
	}
	return nil
}
