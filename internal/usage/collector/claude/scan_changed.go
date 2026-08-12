package claude

import (
	"context"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

type changedScanInput struct {
	candidate usagecollector.Candidate
	cursor    usagecollector.Cursor
	setup     scanSetup
}

type completedScanInput struct {
	candidate usagecollector.Candidate
	setup     scanSetup
	source    snapshot
	result    scanResult
}

func (collector *Collector) scanChangedCandidate(ctx context.Context, input changedScanInput) (usage.IngestBatch, usage.CollectReport, error) {
	var source snapshot
	var result scanResult
	var err error
	if input.candidate.Size > maxClaudeRawArtifactBytes {
		source, result, err = collector.walkStreamingCandidate(ctx, input)
	} else {
		source, result, err = collector.walkBufferedCandidate(ctx, input)
	}
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	completed := completedScanInput{candidate: input.candidate, setup: input.setup, source: source, result: result}
	return collector.completeChangedScan(completed)
}

func (collector *Collector) walkBufferedCandidate(ctx context.Context, input changedScanInput) (snapshot, scanResult, error) {
	source, err := readVerifiedSnapshot(ctx, input.candidate, input.setup.meta)
	if err != nil {
		return snapshot{}, scanResult{}, err
	}
	stateInput := cursorStateInput{
		candidate: input.candidate, cursor: input.cursor, source: source,
		meta: input.setup.meta, winners: input.setup.winners,
	}
	state, start, _, err := stateForCursor(stateInput)
	if err != nil {
		return snapshot{}, scanResult{}, err
	}
	walkInput := walkCandidateInput{
		candidate: input.candidate, source: source, start: int64(start), state: state,
		meta: input.setup.meta, winners: input.setup.winners,
	}
	return collector.walkCandidate(ctx, walkInput)
}

func (collector *Collector) completeChangedScan(input completedScanInput) (usage.IngestBatch, usage.CollectReport, error) {
	input.result.state.SnapshotDigest = input.source.artifactID
	digest, err := winnerDigest(input.setup.meta.winnerRefs, input.candidate.Size, input.setup.winners)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	input.result.state.WinnerDigest = digest
	if input.source.oversized > 0 {
		input.result.skipped += input.source.oversized
		input.result.addWarning("skipped %d oversized JSONL line(s)", input.source.oversized)
	}
	batchInput := batchInput{
		candidate: input.candidate, source: input.source, result: input.result, partial: input.source.partial,
	}
	batch := collector.makeBatch(batchInput)
	report := reportForChangedBatch(batch, input.result, input.source.partial)
	return batch, report, nil
}

func reportForChangedBatch(batch usage.IngestBatch, result scanResult, partial bool) usage.CollectReport {
	report := usage.CollectReport{
		Status: batch.Status, Imported: len(batch.Sessions) + len(batch.Requests),
		Deduplicated: result.deduplicated, Skipped: result.skipped,
		Recoverable: partial, Warnings: result.warnings,
	}
	if partial {
		report.Action = "wait for Claude to finish the JSONL tail and scan again"
	}
	return report
}
