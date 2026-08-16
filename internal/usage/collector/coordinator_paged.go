package collector

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/usage"
)

type scanPage struct {
	batch  usage.IngestBatch
	report usage.CollectReport
}

type pageScanState struct {
	coordinator *Coordinator
	ctx         context.Context
	sourceID    string
	candidate   Candidate
	cursor      Cursor
	report      usage.CollectReport
	final       *scanPage
	emitErr     error
}

type pageStorageError struct{ err error }

type pagedCandidateInput struct {
	sourceID  string
	candidate Candidate
	cursor    Cursor
}

func (failure *pageStorageError) Error() string { return failure.err.Error() }
func (failure *pageStorageError) Unwrap() error { return failure.err }

func (coordinator *Coordinator) scanPagedCandidate(
	ctx context.Context, source PagedScanner, input pagedCandidateInput,
) (usage.CollectReport, *usage.DataGap, error) {
	state := &pageScanState{coordinator: coordinator, ctx: ctx, sourceID: input.sourceID,
		candidate: input.candidate, cursor: input.cursor,
		report: usage.CollectReport{Status: usage.CollectStatusSkipped}}
	scanErr := source.ScanPages(ctx, ScanPageRequest{Candidate: input.candidate, Cursor: input.cursor}, state.emit)
	if state.emitErr != nil {
		scanErr = errors.Join(scanErr, state.emitErr)
	}
	if scanErr == nil {
		scanErr = ctx.Err()
	}
	if scanErr == nil {
		scanErr = state.flushFinal()
	}
	if scanErr == nil {
		return state.report, nil, nil
	}
	return state.failure(scanErr)
}

func (state *pageScanState) emit(batch usage.IngestBatch, report usage.CollectReport) error {
	if state.emitErr != nil {
		return state.emitErr
	}
	if state.final != nil {
		return state.failEmit(errors.New("paged scan emitted after its checkpoint page"))
	}
	report.Status = batch.Status
	if err := validateScanPageSize(batch); err != nil {
		return state.failEmit(err)
	}
	if batch.Checkpoint != nil {
		ownedBatch, ownedReport := cloneScanPage(batch, report)
		state.final = &scanPage{batch: ownedBatch, report: ownedReport}
		return nil
	}
	if err := state.ingest(batch); err != nil {
		return state.failEmit(err)
	}
	mergeReport(&state.report, report)
	return nil
}

func (state *pageScanState) flushFinal() error {
	if state.final == nil {
		return nil
	}
	page := state.final
	if state.report.Status == usage.CollectStatusPartial || state.report.Status == usage.CollectStatusFailed {
		page.batch.Checkpoint = nil
	}
	checkpoint := checkpointPreparation{&page.batch, state.sourceID, state.candidate, state.cursor}
	if err := state.coordinator.prepareCheckpoint(checkpoint); err != nil {
		return err
	}
	if err := state.ingest(page.batch); err != nil {
		return err
	}
	mergeReport(&state.report, page.report)
	return nil
}

func (state *pageScanState) ingest(batch usage.IngestBatch) error {
	if err := usage.ValidateIngestBatch(batch); err != nil {
		return fmt.Errorf("validate scan page: %w", err)
	}
	usage.NormalizeIngestBatchUTC(&batch)
	if batch.Empty() {
		return nil
	}
	if err := state.coordinator.store.Ingest(state.ctx, batch); err != nil {
		return &pageStorageError{err: err}
	}
	return nil
}

func (state *pageScanState) failEmit(err error) error {
	state.emitErr = err
	return err
}

func (state *pageScanState) failure(err error) (usage.CollectReport, *usage.DataGap, error) {
	report := state.report
	mergeReport(&report, state.coordinator.failedItem(err))
	if isContextError(err) {
		return report, nil, err
	}
	reason := GapReasonParse
	var storage *pageStorageError
	if errors.As(err, &storage) {
		reason = GapReasonStorage
	}
	return report, state.coordinator.gap(state.sourceID, state.candidate, reason, err), err
}
