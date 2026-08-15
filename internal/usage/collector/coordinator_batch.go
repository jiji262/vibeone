package collector

import (
	"context"
	"errors"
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
	now := coordinator.now()
	if !state.lastProgress.IsZero() && now.Sub(state.lastProgress) < scanProgressInterval {
		return
	}
	state.lastProgress = now
	report := state.report
	report.Status = usage.CollectStatusPartial
	_ = coordinator.progress.RecordScanProgress(ctx, report)
}

func (coordinator *Coordinator) finishCandidateRun(
	ctx context.Context, state *candidateRunState,
) (usage.CollectReport, error) {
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
	if err := planner.PrepareScanRun(input.ctx, candidates); err != nil {
		input.state.appendContextFailure(coordinator.failedItem(err), err)
		return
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
