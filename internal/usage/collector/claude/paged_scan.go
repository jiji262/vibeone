package claude

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"os"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// ScanPages streams facts and raw chunks without constructing one unbounded batch.
func (collector *Collector) ScanPages(
	ctx context.Context, input base.ScanPageRequest, emit base.ScanPageEmitter,
) error {
	if emit == nil {
		return fmt.Errorf("Claude page emitter is required")
	}
	prepared, err := collector.ensurePrepared(ctx, input.Candidate)
	if err != nil {
		return err
	}
	setup, err := collector.prepareScan(ctx, prepared, input.Cursor)
	if err != nil {
		return err
	}
	if setup.unchanged {
		return emit(unchangedBatch(collector, prepared, setup.state),
			usage.CollectReport{Status: usage.CollectStatusComplete, Skipped: 1})
	}
	changed := claudeChangedPageInput{candidate: prepared, cursor: input.Cursor,
		lineage: input.Cursor, setup: setup}
	err = collector.scanChangedPages(ctx, changed, emit)
	if !errors.Is(err, ErrRawAppendRequiresRebuild) || input.Cursor.Cursor == "" {
		return err
	}
	changed.cursor = base.Cursor{}
	return collector.scanChangedPages(ctx, changed, emit)
}

type claudeChangedPageInput struct {
	candidate base.Candidate
	cursor    base.Cursor
	lineage   base.Cursor
	setup     scanSetup
}

func (collector *Collector) scanChangedPages(
	ctx context.Context, input claudeChangedPageInput, emit base.ScanPageEmitter,
) error {
	file, identity, err := openStreamingCandidate(input.candidate, input.setup.meta)
	if err != nil {
		return err
	}
	defer file.Close()
	pageState, err := collector.prepareClaudePagedState(ctx, file, input)
	if err != nil {
		return err
	}
	result := scanResult{state: pageState.state}
	writer := &claudePageWriter{emit: emit, candidate: input.candidate, state: &result.state}
	winners := collector.newWinnerCursor(ctx, winnerCursorInput{path: input.candidate.Path,
		afterLine: pageState.state.Session.LineCount, endOffset: input.candidate.Size})
	parse := claudePagedParseInput{ctx: ctx, file: file, candidate: input.candidate, setup: input.setup,
		offset: pageState.offset, appendSeed: pageState.appendSeed, digest: pageState.digest,
		result: &result, writer: writer, winners: winners}
	parsed, err := collector.parseClaudePagedRange(parse)
	if err != nil {
		return err
	}
	if err := verifyOpenedMinimum(file, identity, input.candidate.Size); err != nil {
		return err
	}
	if parsed.partial != input.setup.meta.partial {
		return fmt.Errorf("Claude complete-line boundary changed after discovery")
	}
	if digestID(parsed.digest) != input.setup.meta.snapshotID {
		return fmt.Errorf("Claude candidate content changed after discovery")
	}
	writer.deduped, writer.skipped = result.deduplicated, result.skipped
	writer.warnings = append([]string(nil), result.warnings...)
	if parsed.partial {
		return writer.emitPartial()
	}
	final := claudePagedFinalInput{ctx: ctx, candidate: input.candidate, setup: input.setup,
		previousRoot: pageState.previousRoot, parsed: parsed, result: &result, writer: writer}
	return collector.emitClaudePagedFinal(final)
}

type claudePagedState struct {
	state        checkpointState
	digest       hash.Hash
	previousRoot string
	offset       int64
	appendSeed   usage.ArtifactAppendSeed
}

func (collector *Collector) prepareClaudePagedState(
	ctx context.Context, file *os.File, input claudeChangedPageInput,
) (claudePagedState, error) {
	restore := claudeCursorRestoreInput{ctx: ctx, file: file, candidate: input.candidate,
		cursor: input.cursor, meta: input.setup.meta}
	state, digest, restored := collector.restoreClaudePagedCursor(restore)
	if !restored || collector.appendPlanner == nil {
		state = newCheckpointState()
		generation, previousRoot := claudeRawLineage(input.lineage)
		state.RawGeneration = generation
		return claudePagedState{state: state, digest: sha256.New(), previousRoot: previousRoot}, nil
	}
	seed, err := collector.prepareClaudeAppendSeed(ctx, input.candidate, state)
	if err != nil {
		return claudePagedState{}, err
	}
	if seed.PreviousBytes != input.cursor.Offset {
		return claudePagedState{}, ErrRawAppendRequiresRebuild
	}
	return claudePagedState{state: state, digest: digest, previousRoot: state.RawRootID,
		offset: input.cursor.Offset, appendSeed: seed}, nil
}

var _ base.PagedScanner = (*Collector)(nil)
