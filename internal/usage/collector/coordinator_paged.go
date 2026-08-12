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

func (failure *pageStorageError) Error() string { return failure.err.Error() }
func (failure *pageStorageError) Unwrap() error { return failure.err }

func (coordinator *Coordinator) scanPagedCandidate(ctx context.Context, source PagedScanner, sourceID string, candidate Candidate, cursor Cursor) (usage.CollectReport, *usage.DataGap, error) {
	state := &pageScanState{coordinator: coordinator, ctx: ctx, sourceID: sourceID,
		candidate: candidate, cursor: cursor, report: usage.CollectReport{Status: usage.CollectStatusSkipped}}
	scanErr := source.ScanPages(ctx, candidate, cursor, state.emit)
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
	return coordinator.pagedFailure(sourceID, candidate, state.report, scanErr)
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
	if err := state.coordinator.prepareCheckpoint(&page.batch, state.sourceID, state.candidate, state.cursor); err != nil {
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
	if err := state.coordinator.store.Ingest(state.ctx, batch); err != nil {
		return &pageStorageError{err: err}
	}
	return nil
}

func (state *pageScanState) failEmit(err error) error {
	state.emitErr = err
	return err
}

func (coordinator *Coordinator) pagedFailure(sourceID string, candidate Candidate, report usage.CollectReport, err error) (usage.CollectReport, *usage.DataGap, error) {
	mergeReport(&report, coordinator.failedItem(err))
	if isContextError(err) {
		return report, nil, err
	}
	reason := GapReasonParse
	var storage *pageStorageError
	if errors.As(err, &storage) {
		reason = GapReasonStorage
	}
	return report, coordinator.gap(sourceID, candidate, reason, err), err
}
