package collector

import (
	"context"
	"path/filepath"
	"sort"
	"time"

	"cursor/internal/usage"
)

func (coordinator *Coordinator) acquireRun(ctx context.Context) error {
	select {
	case <-coordinator.runGate:
		return nil
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-coordinator.runGate:
		return nil
	}
}

func (coordinator *Coordinator) releaseRun() {
	coordinator.runGate <- struct{}{}
}

type outcomeRecord struct {
	report    usage.CollectReport
	gaps      []usage.DataGap
	lastError string
	detached  bool
}

func (coordinator *Coordinator) recordOutcomeResilient(ctx context.Context, record outcomeRecord) error {
	if !record.detached && ctx.Err() == nil {
		return coordinator.recordOutcome(ctx, record.report, record.gaps, record.lastError)
	}
	outcomeCtx, cancel := detachedOutcomeContext(ctx)
	defer cancel()
	return coordinator.recordOutcome(outcomeCtx, record.report, record.gaps, record.lastError)
}

// CheckpointScopeLister 是排序用的可选能力:一次拿到该 collector 全部已有
// checkpoint 的 scope,避免逐候选查询。store 实现;包装链需透传。
type CheckpointScopeLister interface {
	ListCheckpointScopes(ctx context.Context, collectorID string) (map[string]struct{}, error)
}

func classifyAndOrderTargets(ctx context.Context, store IngestStore, source Collector,
	candidates []Candidate, cutoff time.Time) []scanTarget {
	// 已有 checkpoint 的候选排最前。真机教训:按 mtime 新在前排序时,未扫的新文件
	// 永远插队、已扫的垫底,每轮启动都从最重的开始;一旦中途被打断(装包重启),
	// 能秒跳的从没轮到,进度条每次从 0 慢慢爬,观感即「每次打开都从头扫」。
	// 先冲已扫部分还让每轮重启的有效推进最大化。
	checkpointed := map[string]struct{}{}
	if lister, ok := store.(CheckpointScopeLister); ok {
		if scopes, err := lister.ListCheckpointScopes(ctx, source.ID()); err == nil && scopes != nil {
			checkpointed = scopes
		}
	}
	targets := make([]scanTarget, 0, len(candidates))
	for _, candidate := range candidates {
		_, resumable := checkpointed[candidateScope(candidate)]
		targets = append(targets, scanTarget{
			candidate: candidate,
			backfill:  isBackfillCandidate(source, candidate, cutoff),
			resumable: resumable,
		})
	}
	sort.SliceStable(targets, func(left, right int) bool {
		return targetBefore(targets[left], targets[right])
	})
	return targets
}

func targetBefore(left, right scanTarget) bool {
	if left.resumable != right.resumable {
		return left.resumable
	}
	if left.backfill != right.backfill {
		return !left.backfill
	}
	if !left.candidate.ModifiedAt.Equal(right.candidate.ModifiedAt) {
		return left.candidate.ModifiedAt.After(right.candidate.ModifiedAt)
	}
	return filepath.Clean(left.candidate.Path) < filepath.Clean(right.candidate.Path)
}

func targetBatches(targets []scanTarget, size int) [][]scanTarget {
	if size <= 0 {
		size = defaultCandidateBatchSize
	}
	batches := make([][]scanTarget, 0, (len(targets)+size-1)/size)
	for start := 0; start < len(targets); start += size {
		end := min(start+size, len(targets))
		batches = append(batches, targets[start:end])
	}
	return batches
}
