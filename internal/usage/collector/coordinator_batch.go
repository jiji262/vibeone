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
	for _, batch := range targetBatches(run.targets, coordinator.batchSize) {
		if coordinator.runCandidateBatch(ctx, source, batch, &state) {
			break
		}
	}
	state.report.FinishedAt = coordinator.now().UTC()
	state.scanErrors = append(state.scanErrors, coordinator.recordOutcomeResilient(ctx, outcomeRecord{
		report: state.report, gaps: state.pendingGaps, lastError: joinedErrorText(state.outcomeErrors), detached: ctx.Err() != nil,
	}))
	return state.report, errors.Join(state.scanErrors...)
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
