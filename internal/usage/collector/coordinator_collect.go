package collector

import (
	"context"
	"errors"
	"time"

	"cursor/internal/usage"
)

func (coordinator *Coordinator) runCollector(ctx context.Context, source Collector, settings usage.Settings) (usage.CollectReport, error) {
	startedAt := coordinator.now().UTC()
	report := coordinator.newReport(source.ID(), startedAt)
	coordinator.preloadBulkState(ctx, source.ID())
	candidates, err := source.Discover(ctx, settings)
	diagnostics := takeDiscoveryDiagnostics(source)
	if err != nil {
		return coordinator.handleDiscoveryFailure(ctx, source.ID(), diagnostics, report, err)
	}
	return coordinator.handleDiscoveredCandidates(ctx, source, candidates, report, diagnostics, startedAt.AddDate(0, 0, -settings.BackfillDays))
}

// preloadBulkState 把 checkpoint/墓碑整批装进内存,失败回退逐文件点查(fail-open)。
func (coordinator *Coordinator) preloadBulkState(ctx context.Context, collectorID string) {
	coordinator.bulkCursors, coordinator.bulkCursorsOK = nil, false
	coordinator.bulkTombstones, coordinator.bulkTombstonesOK = nil, false
	if lister, ok := coordinator.store.(CheckpointBulkLister); ok {
		if cursors, err := lister.ListCheckpoints(ctx, collectorID); err == nil && cursors != nil {
			coordinator.bulkCursors, coordinator.bulkCursorsOK = cursors, true
		}
	}
	if lister, ok := coordinator.store.(TombstoneBulkLister); ok {
		if tombstones, err := lister.ListTombstones(ctx); err == nil && tombstones != nil {
			coordinator.bulkTombstones, coordinator.bulkTombstonesOK = tombstones, true
		}
	}
}

func (coordinator *Coordinator) handleDiscoveryFailure(ctx context.Context, sourceID string, diagnostics []DiscoveryDiagnostic, report usage.CollectReport, err error) (usage.CollectReport, error) {
	report.Status = usage.CollectStatusFailed
	report.FinishedAt = coordinator.now().UTC()
	if !isContextError(err) {
		gap := coordinator.makeGap(sourceID, Candidate{}, GapReasonDiscovery, err)
		report.Recoverable, report.Action = gap.Recoverable, gap.Action
		persistErr := coordinator.recordOutcome(ctx, report, []usage.DataGap{gap}, err.Error())
		return report, errors.Join(err, persistErr)
	}
	gaps, diagnosticErrors := coordinator.discoveryGaps(sourceID, diagnostics, &report)
	persistErr := coordinator.recordOutcomeResilient(ctx, outcomeRecord{
		report: report, gaps: gaps, lastError: joinedErrorText(append(diagnosticErrors, err)), detached: true,
	})
	return report, errors.Join(err, persistErr)
}

func (coordinator *Coordinator) handleDiscoveredCandidates(ctx context.Context, source Collector, candidates []Candidate, report usage.CollectReport, diagnostics []DiscoveryDiagnostic, cutoff time.Time) (usage.CollectReport, error) {
	report.Discovered = len(candidates)
	gaps, diagnosticErrors := coordinator.discoveryGaps(source.ID(), diagnostics, &report)
	if len(candidates) == 0 {
		return coordinator.finishEmptyCollector(ctx, report, gaps, diagnosticErrors)
	}
	return coordinator.runCandidates(ctx, source, candidateRun{
		targets: classifyAndOrderTargets(ctx, coordinator.store, source, candidates, cutoff),
		report:  report, gaps: gaps, errors: diagnosticErrors,
	})
}

func (coordinator *Coordinator) finishEmptyCollector(ctx context.Context, report usage.CollectReport, gaps []usage.DataGap, diagnosticErrors []error) (usage.CollectReport, error) {
	if cancelErr := ctx.Err(); cancelErr != nil {
		report.Status = usage.CollectStatusFailed
		report.Warnings = append(report.Warnings, cancelErr.Error())
		diagnosticErrors = append(diagnosticErrors, cancelErr)
	}
	if len(gaps) == 0 && report.Status != usage.CollectStatusFailed {
		report.Status = usage.CollectStatusComplete
	}
	report.FinishedAt = coordinator.now().UTC()
	persistErr := coordinator.recordOutcomeResilient(ctx, outcomeRecord{
		report: report, gaps: gaps, lastError: joinedErrorText(diagnosticErrors), detached: ctx.Err() != nil,
	})
	return report, errors.Join(ctx.Err(), persistErr)
}

func (coordinator *Coordinator) discoveryGaps(sourceID string, diagnostics []DiscoveryDiagnostic, report *usage.CollectReport) ([]usage.DataGap, []error) {
	var gaps []usage.DataGap
	var diagnosticErrors []error
	for _, diagnostic := range diagnostics {
		if diagnostic.Err == nil || isContextError(diagnostic.Err) {
			continue
		}
		gap := coordinator.makeGap(sourceID, diagnostic.Candidate, GapReasonDiscovery, diagnostic.Err)
		gaps = append(gaps, gap)
		diagnosticErrors = append(diagnosticErrors, diagnostic.Err)
		mergeReport(report, usage.CollectReport{
			Status: usage.CollectStatusPartial, Recoverable: gap.Recoverable,
			Action: gap.Action, Warnings: []string{diagnostic.Err.Error()},
		})
	}
	return gaps, diagnosticErrors
}

func (coordinator *Coordinator) recordOutcome(ctx context.Context, report usage.CollectReport, gaps []usage.DataGap, lastError string) error {
	return coordinator.store.RecordCollectorOutcome(ctx, report, sourceHealth(report, lastError), gaps)
}
