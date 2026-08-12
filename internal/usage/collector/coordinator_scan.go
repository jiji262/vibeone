package collector

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

func (coordinator *Coordinator) scanCandidate(ctx context.Context, source Collector, target scanTarget) (usage.CollectReport, *usage.DataGap, error) {
	candidate := target.candidate
	if err := validateDiscoveryCandidate(candidate); err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonDiscovery, err)
	}
	prepared, err := prepareScan(ctx, source, candidate)
	if err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonDiscovery, err)
	}
	candidate = prepared
	tombstoned, err := coordinator.store.IsTombstoned(ctx, string(candidate.Identity))
	if err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonStorage, err)
	}
	if tombstoned {
		return usage.CollectReport{Status: usage.CollectStatusSkipped, Skipped: 1}, nil, nil
	}
	return coordinator.scanUntombstonedCandidate(ctx, source, candidate)
}

func (coordinator *Coordinator) scanUntombstonedCandidate(ctx context.Context, source Collector, candidate Candidate) (usage.CollectReport, *usage.DataGap, error) {
	cursor, err := coordinator.loadCursor(ctx, source.ID(), candidate)
	if err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonStorage, err)
	}
	if paged, ok := source.(PagedScanner); ok {
		return coordinator.scanPagedCandidate(ctx, paged, source.ID(), candidate, cursor)
	}
	batch, report, err := source.Scan(ctx, candidate, cursor)
	if err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonParse, err)
	}
	report.Status = batch.Status
	if err := coordinator.prepareCheckpoint(&batch, source.ID(), candidate, cursor); err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonParse, err)
	}
	if err := usage.ValidateIngestBatch(batch); err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonParse, err)
	}
	usage.NormalizeIngestBatchUTC(&batch)
	if err := coordinator.store.Ingest(ctx, batch); err != nil {
		return coordinator.candidateFailure(source.ID(), candidate, GapReasonStorage, err)
	}
	return report, nil, nil
}

func prepareScan(ctx context.Context, source Collector, candidate Candidate) (Candidate, error) {
	planner, ok := source.(ScanPlanner)
	prepared := candidate
	if ok {
		var err error
		prepared, err = planner.PrepareScan(ctx, candidate)
		if err != nil {
			return Candidate{}, err
		}
	}
	if err := validateCandidate(prepared); err != nil {
		return Candidate{}, fmt.Errorf("validate prepared candidate: %w", err)
	}
	if prepared.Path != candidate.Path || prepared.Size != candidate.Size ||
		!prepared.ModifiedAt.Equal(candidate.ModifiedAt) || prepared.FileID != candidate.FileID ||
		prepared.ChangeToken != candidate.ChangeToken || prepared.ParserVersion != candidate.ParserVersion {
		return Candidate{}, fmt.Errorf("prepared candidate changed discovery metadata")
	}
	return prepared, nil
}

func (coordinator *Coordinator) candidateFailure(sourceID string, candidate Candidate, reason string, err error) (usage.CollectReport, *usage.DataGap, error) {
	if isContextError(err) {
		return coordinator.failedItem(err), nil, err
	}
	return coordinator.failedItem(err), coordinator.gap(sourceID, candidate, reason, err), err
}

func (coordinator *Coordinator) loadCursor(ctx context.Context, collectorID string, candidate Candidate) (Cursor, error) {
	scope := candidateScope(candidate)
	cursor, found, err := coordinator.store.LoadCheckpoint(ctx, collectorID, scope)
	if err != nil {
		return Cursor{}, err
	}
	if !found {
		cursor = usage.CollectorCheckpoint{CollectorID: collectorID, Scope: scope, Path: candidate.Path}
	}
	return cursor, nil
}

func (coordinator *Coordinator) prepareCheckpoint(batch *usage.IngestBatch, collectorID string, candidate Candidate, cursor Cursor) error {
	if batch.Status != usage.CollectStatusComplete {
		batch.Checkpoint = nil
		return nil
	}
	if batch.Checkpoint == nil {
		return nil
	}
	checkpoint := batch.Checkpoint
	if checkpoint.Offset < 0 || checkpoint.Offset > candidate.Size {
		return fmt.Errorf("checkpoint offset %d outside candidate size %d", checkpoint.Offset, candidate.Size)
	}
	if checkpoint.Offset < cursor.Offset && candidate.Size >= cursor.Offset {
		return fmt.Errorf("checkpoint offset regressed from %d to %d", cursor.Offset, checkpoint.Offset)
	}
	checkpoint.CollectorID = collectorID
	checkpoint.Scope = candidateScope(candidate)
	checkpoint.Path = candidate.Path
	checkpoint.UpdatedAt = coordinator.now().UTC()
	return nil
}
