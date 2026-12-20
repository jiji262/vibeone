package collector

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

type candidateFailureInput struct {
	sourceID  string
	candidate Candidate
	reason    string
	err       error
}

type checkpointPreparation struct {
	batch       *usage.IngestBatch
	collectorID string
	candidate   Candidate
	cursor      Cursor
}

func (coordinator *Coordinator) scanCandidate(ctx context.Context, source Collector, target scanTarget) (usage.CollectReport, *usage.DataGap, error) {
	candidate := target.candidate
	if err := validateDiscoveryCandidate(candidate); err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonDiscovery, err})
	}
	prepared, err := prepareScan(ctx, source, candidate)
	if err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonDiscovery, err})
	}
	candidate = prepared
	tombstoned, err := coordinator.isTombstoned(ctx, string(candidate.Identity))
	if err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonStorage, err})
	}
	if tombstoned {
		return usage.CollectReport{Status: usage.CollectStatusSkipped, Skipped: 1}, nil, nil
	}
	return coordinator.scanUntombstonedCandidate(ctx, source, candidate)
}

func (coordinator *Coordinator) scanUntombstonedCandidate(ctx context.Context, source Collector, candidate Candidate) (usage.CollectReport, *usage.DataGap, error) {
	cursor, err := coordinator.loadCursor(ctx, source.ID(), candidate)
	if err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonStorage, err})
	}
	if paged, ok := source.(PagedScanner); ok {
		input := pagedCandidateInput{sourceID: source.ID(), candidate: candidate, cursor: cursor}
		return coordinator.scanPagedCandidate(ctx, paged, input)
	}
	batch, report, err := source.Scan(ctx, candidate, cursor)
	if err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonParse, err})
	}
	report.Status = batch.Status
	checkpoint := checkpointPreparation{&batch, source.ID(), candidate, cursor}
	if err := coordinator.prepareCheckpoint(checkpoint); err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonParse, err})
	}
	if err := usage.ValidateIngestBatch(batch); err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonParse, err})
	}
	usage.NormalizeIngestBatchUTC(&batch)
	// 空批(零写入 skip)不进 Ingest:连写锁都不碰,跳过才是真 O(读)。
	if batch.Empty() {
		return report, nil, nil
	}
	if err := coordinator.store.Ingest(ctx, batch); err != nil {
		return coordinator.candidateFailure(candidateFailureInput{source.ID(), candidate, GapReasonStorage, err})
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

func (coordinator *Coordinator) candidateFailure(input candidateFailureInput) (usage.CollectReport, *usage.DataGap, error) {
	if isContextError(input.err) {
		return coordinator.failedItem(input.err), nil, input.err
	}
	return coordinator.failedItem(input.err),
		coordinator.gap(input.sourceID, input.candidate, input.reason, input.err), input.err
}

func (coordinator *Coordinator) loadCursor(ctx context.Context, collectorID string, candidate Candidate) (Cursor, error) {
	scope := candidateScope(candidate)
	cursor, found, err := coordinator.loadCheckpoint(ctx, collectorID, scope)
	if err != nil {
		return Cursor{}, err
	}
	if !found {
		cursor = usage.CollectorCheckpoint{CollectorID: collectorID, Scope: scope, Path: candidate.Path}
	}
	return cursor, nil
}

func (coordinator *Coordinator) loadCheckpoint(ctx context.Context, collectorID, scope string) (usage.CollectorCheckpoint, bool, error) {
	if coordinator.bulkCursorsOK {
		cursor, found := coordinator.bulkCursors[scope]
		return cursor, found, nil
	}
	return coordinator.store.LoadCheckpoint(ctx, collectorID, scope)
}

func (coordinator *Coordinator) isTombstoned(ctx context.Context, identity string) (bool, error) {
	if coordinator.bulkTombstonesOK {
		// 账本里会话的墓碑存折过的编号。
		_, tombstoned := coordinator.bulkTombstones[usage.CompactID(identity)]
		return tombstoned, nil
	}
	return coordinator.store.IsTombstoned(ctx, identity)
}

func (coordinator *Coordinator) prepareCheckpoint(input checkpointPreparation) error {
	if input.batch.Status != usage.CollectStatusComplete {
		input.batch.Checkpoint = nil
		return nil
	}
	if input.batch.Checkpoint == nil {
		return nil
	}
	checkpoint := input.batch.Checkpoint
	if checkpoint.Offset < 0 || checkpoint.Offset > input.candidate.Size {
		return fmt.Errorf("checkpoint offset %d outside candidate size %d", checkpoint.Offset, input.candidate.Size)
	}
	if checkpoint.Offset < input.cursor.Offset && input.candidate.Size >= input.cursor.Offset {
		return fmt.Errorf("checkpoint offset regressed from %d to %d", input.cursor.Offset, checkpoint.Offset)
	}
	checkpoint.CollectorID = input.collectorID
	checkpoint.Scope = candidateScope(input.candidate)
	checkpoint.Path = input.candidate.Path
	checkpoint.UpdatedAt = coordinator.now().UTC()
	return nil
}
