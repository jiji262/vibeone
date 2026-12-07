package claude

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

// hangGuardTimeout 只用于「必须完成」方向,不是性能预算。
const hangGuardTimeout = 10 * time.Second

const cancelPlanCandidateCount = 12

// stalledStageRepository 让每个 worker 都停在 BeginRecordStage:收到 fail 的那个报错,
// 其余等到 ctx 取消才返回。
type stalledStageRepository struct {
	*memoryDiscoveryIndex
	entered atomic.Int64
	fail    chan error
}

func (repository *stalledStageRepository) BeginRecordStage(ctx context.Context,
	_ usagecollector.DiscoveryIndexMetadata,
) (usagecollector.DiscoveryRecordStage, error) {
	repository.entered.Add(1)
	select {
	case err := <-repository.fail:
		return usagecollector.DiscoveryRecordStage{}, err
	case <-ctx.Done():
		return usagecollector.DiscoveryRecordStage{}, ctx.Err()
	}
}

// 预检期间点「暂停」(取消 ctx)或单个文件出错时,worker 会全部退出;派发方正卡在把下一个
// 候选交出去,不跟着取消返回就会永久占住 planMu 与扫描队列,之后的扫描都排不上。
func TestPrepareScanRunReturnsWhenWorkersExitEarly(t *testing.T) {
	broken := errors.New("session file vanished")
	for _, test := range []struct {
		name string
		stop func(cancel context.CancelFunc, repository *stalledStageRepository)
		want error
	}{
		{name: "cancelled", want: context.Canceled,
			stop: func(cancel context.CancelFunc, _ *stalledStageRepository) { cancel() }},
		{name: "one candidate fails", want: broken,
			stop: func(_ context.CancelFunc, repository *stalledStageRepository) { repository.fail <- broken }},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &stalledStageRepository{memoryDiscoveryIndex: newMemoryDiscoveryIndex(), fail: make(chan error)}
			instance, candidates := newCancelPlanFixture(t, repository)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- instance.PrepareScanRun(ctx, candidates) }()
			waitForBlockedPlanDispatch(t, repository)
			test.stop(cancel, repository)
			select {
			case err := <-result:
				if !errors.Is(err, test.want) {
					t.Fatalf("PrepareScanRun() error = %v, want %v", err, test.want)
				}
			case <-time.After(hangGuardTimeout):
				t.Fatalf("PrepareScanRun() did not return within %s", hangGuardTimeout)
			}
		})
	}
}

func newCancelPlanFixture(t *testing.T, repository *stalledStageRepository) (*Collector, []usagecollector.Candidate) {
	t.Helper()
	root := t.TempDir()
	for index := range cancelPlanCandidateCount {
		name := fmt.Sprintf("session-%02d", index)
		writeJSONL(t, filepath.Join(root, "projects", "p", name+".jsonl"), usageLine(name, 3))
	}
	instance := newPlanningCollector(t, repository)
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != cancelPlanCandidateCount {
		t.Fatalf("discovery = %d candidates, err %v", len(candidates), err)
	}
	return instance, candidates
}

// waitForBlockedPlanDispatch 等到所有 worker 都占满、派发方停在交出下一个候选上。
// 靠调用栈握手,不靠 sleep:取消若落在派发方检查 ctx 之前,旧代码也不会卡住。
func waitForBlockedPlanDispatch(t *testing.T, repository *stalledStageRepository) {
	t.Helper()
	workers := int64(min(4, runtime.GOMAXPROCS(0)))
	deadline := time.Now().Add(hangGuardTimeout)
	for time.Now().Before(deadline) {
		if repository.entered.Load() == workers && planDispatchBlocked() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("plan dispatch never blocked: entered=%d workers=%d", repository.entered.Load(), workers)
}

func planDispatchBlocked() bool {
	buffer := make([]byte, 1<<20)
	for _, stack := range strings.Split(string(buffer[:runtime.Stack(buffer, true)]), "\n\n") {
		header, rest, _ := strings.Cut(stack, "\n")
		top, _, _ := strings.Cut(rest, "\n")
		if (strings.Contains(top, ".planCandidates(") || strings.Contains(top, ".dispatchPlanIndexes(")) &&
			(strings.Contains(header, "[chan send") || strings.Contains(header, "[select")) {
			return true
		}
	}
	return false
}
