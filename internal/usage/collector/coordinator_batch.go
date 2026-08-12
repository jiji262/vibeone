package collector

import (
	"context"
	"errors"

	"cursor/internal/usage"
)

type scanTarget struct {
	candidate Candidate
	backfill  bool
}

type candidateRunState struct {
	report        usage.CollectReport
	pendingGaps   []usage.DataGap
	outcomeErrors []error
	scanErrors    []error
}

func newCandidateRunState(run candidateRun) candidateRunState {
	return candidateRunState{
		report: run.report, pendingGaps: append([]usage.DataGap(nil), run.gaps...),
		outcomeErrors: append([]error(nil), run.errors...),
	}
}

func (coordinator *Coordinator) runCandidates(ctx context.Context, source Collector, run candidateRun) (usage.CollectReport, error) {
	state := newCandidateRunState(run)
	if planner, ok := source.(scanRunPlanner); ok {
		coordinator.runPlannedCandidates(ctx, source, planner, run.targets, &state)
	} else {
		coordinator.runCandidateBatches(ctx, source, run.targets, &state)
	}
	return coordinator.finishCandidateRun(ctx, &state)
}

func (coordinator *Coordinator) runCandidateBatches(
	ctx context.Context, source Collector, targets []scanTarget, state *candidateRunState,
) {
	for _, batch := range targetBatches(targets, coordinator.batchSize) {
		if coordinator.runCandidateBatch(ctx, source, batch, state) {
			break
		}
	}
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
	ctx context.Context, source Collector, planner scanRunPlanner, targets []scanTarget, state *candidateRunState,
) {
	batches, candidates := coordinator.preflightCandidateRun(ctx, source.ID(), targets, state)
	if err := planner.PrepareScanRun(ctx, candidates); err != nil {
		state.appendContextFailure(coordinator.failedItem(err), err)
		return
	}
	for _, batch := range batches {
		for _, target := range batch.targets {
			if coordinator.runOneCandidate(ctx, source, target, state, batch.result) {
				return
			}
		}
	}
}

func (coordinator *Coordinator) preflightCandidateRun(
	ctx context.Context, sourceID string, targets []scanTarget, state *candidateRunState,
) ([]preflightedCandidateBatch, []Candidate) {
	var batches []preflightedCandidateBatch
	var candidates []Candidate
	for _, targets := range targetBatches(targets, coordinator.batchSize) {
		gap, err := coordinator.preflightBackfillBatch(ctx, sourceID, targets)
		state.appendBatchGap(gap)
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

func (coordinator *Coordinator) runCandidateBatch(ctx context.Context, source Collector, batch []scanTarget, state *candidateRunState) bool {
	lowSpaceGap, preflightErr := coordinator.preflightBackfillBatch(ctx, source.ID(), batch)
	state.appendBatchGap(lowSpaceGap)
	for _, target := range batch {
		if coordinator.runOneCandidate(ctx, source, target, state, batchResult{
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

func (coordinator *Coordinator) runOneCandidate(ctx context.Context, source Collector, target scanTarget, state *candidateRunState, batch batchResult) bool {
	if err := ctx.Err(); err != nil {
		state.appendContextFailure(coordinator.failedItem(err), err)
		return true
	}
	item, gap, scanErr := coordinator.scanBatchTarget(ctx, source, target, batch)
	state.append(item, gap, scanErr)
	return isContextError(scanErr)
}

func (coordinator *Coordinator) scanBatchTarget(ctx context.Context, source Collector, target scanTarget, batch batchResult) (usage.CollectReport, *usage.DataGap, error) {
	if !target.backfill || batch.lowSpaceGap == nil {
		if target.backfill && batch.preflightErr != nil {
			return coordinator.candidateFailure(source.ID(), target.candidate, GapReasonStorage, batch.preflightErr)
		}
		return coordinator.scanCandidate(ctx, source, target)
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
