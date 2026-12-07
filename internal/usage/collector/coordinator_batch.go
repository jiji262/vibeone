package collector

import (
	"context"
	"errors"
	"sync"
	"time"

	"cursor/internal/usage"
)

type scanTarget struct {
	candidate Candidate
	backfill  bool
	resumable bool
}

type candidateRunState struct {
	report        usage.CollectReport
	pendingGaps   []usage.DataGap
	outcomeErrors []error
	scanErrors    []error
	progressMu    sync.Mutex
	lastProgress  time.Time
}

type candidateBatchContext struct {
	ctx    context.Context
	source Collector
	state  *candidateRunState
}

func newCandidateRunState(run candidateRun) candidateRunState {
	return candidateRunState{
		report: run.report, pendingGaps: append([]usage.DataGap(nil), run.gaps...),
		outcomeErrors: append([]error(nil), run.errors...),
	}
}

func (coordinator *Coordinator) runCandidates(ctx context.Context, source Collector, run candidateRun) (usage.CollectReport, error) {
	state := newCandidateRunState(run)
	input := candidateBatchContext{ctx: ctx, source: source, state: &state}
	if planner, ok := source.(scanRunPlanner); ok {
		coordinator.runPlannedCandidates(input, planner, run.targets)
	} else {
		coordinator.runCandidateBatches(input, run.targets)
	}
	return coordinator.finishCandidateRun(ctx, &state)
}

func (coordinator *Coordinator) runCandidateBatches(
	input candidateBatchContext, targets []scanTarget,
) {
	for _, batch := range targetBatches(targets, coordinator.batchSize) {
		if coordinator.runCandidateBatch(input, batch) {
			break
		}
	}
}

// reportScanProgress publishes throttled intermediate progress. Failures are
// deliberately dropped: progress is advisory and must never abort a scan.
func (coordinator *Coordinator) reportScanProgress(ctx context.Context, state *candidateRunState) {
	if coordinator.progress == nil {
		return
	}
	state.progressMu.Lock()
	now := coordinator.now()
	if !state.lastProgress.IsZero() && now.Sub(state.lastProgress) < scanProgressInterval {
		state.progressMu.Unlock()
		return
	}
	state.lastProgress = now
	report := state.report
	report.Status = usage.CollectStatusPartial
	state.progressMu.Unlock()
	_ = coordinator.progress.RecordScanProgress(ctx, report)
}

func (coordinator *Coordinator) handlePrepareProgress(
	ctx context.Context, state *candidateRunState, progress PrepareProgress,
) {
	if coordinator.progress == nil {
		return
	}
	state.progressMu.Lock()
	becamePending := false
	if progress.Staged > 0 && !state.report.PendingWork {
		state.report.PendingWork = true
		becamePending = true
	}
	pending := state.report.PendingWork
	state.progressMu.Unlock()
	if !pending {
		return
	}
	coordinator.reportPreparingProgress(ctx, state, progress.Prepared, becamePending)
}

func (coordinator *Coordinator) reportPreparingProgress(
	ctx context.Context, state *candidateRunState, prepared int, force bool,
) {
	if coordinator.progress == nil || ctx.Err() != nil {
		return
	}
	state.progressMu.Lock()
	now := coordinator.now()
	if !force && !state.lastProgress.IsZero() && now.Sub(state.lastProgress) < scanProgressInterval {
		state.progressMu.Unlock()
		return
	}
	state.lastProgress = now
	report := state.report
	if prepared < 0 {
		prepared = 0
	}
	if prepared > report.Discovered {
		prepared = report.Discovered
	}
	report.Status = usage.CollectStatusPartial
	report.Phase = "preparing"
	report.PreparedCandidates = prepared
	state.progressMu.Unlock()
	_ = coordinator.progress.RecordScanProgress(ctx, report)
}

// hasUncheckpointedCandidates 判断预检缓存全部命中时是否仍有从没导入过的会话
// (上次在预检之后、导入之前被打断)。必须用预检后的会话 scope 去比 checkpoint:
// 发现期候选没有 Scope,按路径比会把每个文件都判成没扫过;Codex 落选的重复副本
// 也没有自己路径的 checkpoint,但与入选副本同属一个会话 scope。
func (coordinator *Coordinator) hasUncheckpointedCandidates(
	ctx context.Context, planner scanRunPlanner, candidates []Candidate,
) bool {
	resolver, ok := planner.(ScanPlanner)
	if !ok || !coordinator.bulkCursorsOK {
		return false
	}
	for _, candidate := range candidates {
		prepared, err := resolver.PrepareScan(ctx, candidate)
		if err != nil {
			continue
		}
		if _, found := coordinator.bulkCursors[candidateScope(prepared)]; !found {
			return true
		}
	}
	return false
}

func (coordinator *Coordinator) finishCandidateRun(
	ctx context.Context, state *candidateRunState,
) (usage.CollectReport, error) {
	state.report.Phase = ""
	state.report.PreparedCandidates = 0
	state.report.PendingWork = false
	state.report.FinishedAt = coordinator.now().UTC()
	state.scanErrors = append(state.scanErrors, coordinator.recordOutcomeResilient(ctx, outcomeRecord{
		report: state.report, gaps: state.pendingGaps, lastError: joinedErrorText(state.outcomeErrors), detached: ctx.Err() != nil,
	}))
	return state.report, errors.Join(state.scanErrors...)
}

type preflightedCandidateBatch struct {
	targets []scanTarget
	result  batchResult
}

func (coordinator *Coordinator) runPlannedCandidates(
	input candidateBatchContext, planner scanRunPlanner, targets []scanTarget,
) {
	batches, candidates := coordinator.preflightCandidateRun(input, targets)
	planCtx := WithPrepareProgress(input.ctx, func(progress PrepareProgress) {
		coordinator.handlePrepareProgress(input.ctx, input.state, progress)
	})
	if err := planner.PrepareScanRun(planCtx, candidates); err != nil {
		input.state.appendContextFailure(coordinator.failedItem(err), err)
		return
	}
	uncheckpointed := coordinator.hasUncheckpointedCandidates(input.ctx, planner, candidates)
	// 预检完成进入扫描循环:清掉 preparing 标记;已确认有工作量时立即发一条过渡快照,
	// 避免第 1 个大文件扫描耗时较长时横幅一直停在「预检中」。
	input.state.progressMu.Lock()
	input.state.report.Phase = ""
	input.state.report.PreparedCandidates = 0
	input.state.report.PendingWork = input.state.report.PendingWork || uncheckpointed
	pending := input.state.report.PendingWork
	input.state.lastProgress = time.Time{}
	input.state.progressMu.Unlock()
	if pending && len(candidates) > 0 {
		coordinator.reportScanProgress(input.ctx, input.state)
	}
	for _, batch := range batches {
		for _, target := range batch.targets {
			if coordinator.runOneCandidate(input, target, batch.result) {
				return
			}
		}
	}
}

func (coordinator *Coordinator) preflightCandidateRun(
	input candidateBatchContext, targets []scanTarget,
) ([]preflightedCandidateBatch, []Candidate) {
	var batches []preflightedCandidateBatch
	var candidates []Candidate
	for _, targets := range targetBatches(targets, coordinator.batchSize) {
		gap, err := coordinator.preflightBackfillBatch(input.ctx, input.source.ID(), targets)
		input.state.appendBatchGap(gap)
		result := batchResult{lowSpaceGap: gap, preflightErr: err}
		batches = append(batches, preflightedCandidateBatch{targets: targets, result: result})
		candidates = append(candidates, eligiblePlanCandidates(targets, result)...)
	}
	return batches, candidates
}

func eligiblePlanCandidates(targets []scanTarget, result batchResult) []Candidate {
	resultCandidates := make([]Candidate, 0, len(targets))
	for _, target := range targets {
		if !target.backfill || (result.lowSpaceGap == nil && result.preflightErr == nil) {
			resultCandidates = append(resultCandidates, target.candidate)
		}
	}
	return resultCandidates
}

func (coordinator *Coordinator) runCandidateBatch(input candidateBatchContext, batch []scanTarget) bool {
	lowSpaceGap, preflightErr := coordinator.preflightBackfillBatch(input.ctx, input.source.ID(), batch)
	input.state.appendBatchGap(lowSpaceGap)
	for _, target := range batch {
		if coordinator.runOneCandidate(input, target, batchResult{
			lowSpaceGap: lowSpaceGap, preflightErr: preflightErr,
		}) {
			return true
		}
	}
	return false
}

type batchResult struct {
	lowSpaceGap  *usage.DataGap
	preflightErr error
}

func (coordinator *Coordinator) runOneCandidate(
	input candidateBatchContext, target scanTarget, batch batchResult,
) bool {
	if err := input.ctx.Err(); err != nil {
		input.state.appendContextFailure(coordinator.failedItem(err), err)
		return true
	}
	item, gap, scanErr := coordinator.scanBatchTarget(input, target, batch)
	input.state.append(item, gap, scanErr)
	input.state.report.CompletedCandidates++
	coordinator.reportScanProgress(input.ctx, input.state)
	return isContextError(scanErr)
}

func (coordinator *Coordinator) scanBatchTarget(
	input candidateBatchContext, target scanTarget, batch batchResult,
) (usage.CollectReport, *usage.DataGap, error) {
	if !target.backfill || batch.lowSpaceGap == nil {
		if target.backfill && batch.preflightErr != nil {
			failure := candidateFailureInput{input.source.ID(), target.candidate, GapReasonStorage, batch.preflightErr}
			return coordinator.candidateFailure(failure)
		}
		return coordinator.scanCandidate(input.ctx, input.source, target)
	}
	return usage.CollectReport{Status: usage.CollectStatusPartial, Skipped: 1, Recoverable: true, Action: backfillLowSpaceAction}, nil, nil
}

func (state *candidateRunState) appendBatchGap(gap *usage.DataGap) {
	state.pendingGaps = mergeGap(&state.report, state.pendingGaps, gap)
}

func (state *candidateRunState) appendContextFailure(item usage.CollectReport, err error) {
	mergeReport(&state.report, item)
	state.scanErrors = append(state.scanErrors, err)
	state.outcomeErrors = append(state.outcomeErrors, err)
}

func (state *candidateRunState) append(item usage.CollectReport, gap *usage.DataGap, scanErr error) {
	mergeReport(&state.report, item)
	state.pendingGaps = mergeGap(&state.report, state.pendingGaps, gap)
	if scanErr != nil {
		state.scanErrors = append(state.scanErrors, scanErr)
		state.outcomeErrors = append(state.outcomeErrors, scanErr)
	}
}
