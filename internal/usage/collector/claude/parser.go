package claude

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

const maxClaudeWarnings = 32

type scanResult struct {
	state        checkpointState
	requests     []usage.LogicalRequest
	events       []usage.Event
	deduplicated int
	skipped      int
	warnings     []string
}

type cursorStateInput struct {
	candidate usagecollector.Candidate
	cursor    usagecollector.Cursor
	source    snapshot
	meta      fileMeta
	winners   map[string]usageWinner
}

type metadataCursorInput struct {
	candidate usagecollector.Candidate
	cursor    usagecollector.Cursor
	meta      fileMeta
	winners   map[string]usageWinner
}

type scanSetup struct {
	meta      fileMeta
	winners   map[string]usageWinner
	state     checkpointState
	unchanged bool
}

type walkCandidateInput struct {
	candidate usagecollector.Candidate
	source    snapshot
	start     int64
	state     checkpointState
	meta      fileMeta
	winners   map[string]usageWinner
}

type consumeContext struct {
	candidate usagecollector.Candidate
	meta      fileMeta
	winners   map[string]usageWinner
}

type recordWinnerInput struct {
	path  string
	line  int64
	uuid  string
	score int64
}

// Scan reads the fixed discovery snapshot and advances only across complete JSONL lines.
func (collector *Collector) Scan(ctx context.Context, candidate usagecollector.Candidate, cursor usagecollector.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	if err := ctx.Err(); err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	var err error
	candidate, err = collector.ensurePrepared(ctx, candidate)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	setup, err := collector.prepareScan(ctx, candidate, cursor)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	if setup.unchanged {
		return unchangedBatch(collector, candidate, setup.state), usage.CollectReport{
			Status: usage.CollectStatusComplete, Skipped: 1,
		}, nil
	}
	input := changedScanInput{candidate: candidate, cursor: cursor, setup: setup}
	return collector.scanChangedCandidate(ctx, input)
}

func (collector *Collector) prepareScan(ctx context.Context, candidate usagecollector.Candidate, cursor usagecollector.Cursor) (scanSetup, error) {
	meta, winners := collector.scanContext(candidate.Path)
	input := metadataCursorInput{candidate: candidate, cursor: cursor, meta: meta, winners: winners}
	state, unchanged, err := stateFromMetadata(input)
	if err != nil || !unchanged {
		return scanSetup{meta: meta, winners: winners, state: state}, err
	}
	if err := verifyCandidateStamp(ctx, candidate, meta); err != nil {
		return scanSetup{}, err
	}
	return scanSetup{meta: meta, winners: winners, state: state, unchanged: true}, nil
}

func stateForCursor(input cursorStateInput) (checkpointState, int, bool, error) {
	state, valid := loadState(input.cursor.Cursor)
	if !valid || filepath.Clean(input.cursor.Path) != filepath.Clean(input.candidate.Path) {
		return newCheckpointState(), 0, false, nil
	}
	if input.cursor.Offset < 0 || input.cursor.Offset > input.candidate.Size {
		return newCheckpointState(), 0, false, nil
	}
	prefixDigest := usage.ComputeArtifactID(input.source.content[:input.cursor.Offset])
	currentWinnerDigest, err := winnerDigest(input.meta.winnerRefs, input.cursor.Offset, input.winners)
	if err != nil {
		return checkpointState{}, 0, false, err
	}
	if prefixDigest != state.SnapshotDigest || currentWinnerDigest != state.WinnerDigest {
		return newCheckpointState(), 0, false, nil
	}
	return state, int(input.cursor.Offset), true, nil
}

func stateFromMetadata(input metadataCursorInput) (checkpointState, bool, error) {
	state, valid := loadState(input.cursor.Cursor)
	if !valid || filepath.Clean(input.cursor.Path) != filepath.Clean(input.candidate.Path) {
		return checkpointState{}, false, nil
	}
	if input.meta.snapshotID == "" || input.meta.partial ||
		input.cursor.Offset != input.candidate.Size || state.SnapshotDigest != input.meta.snapshotID {
		return checkpointState{}, false, nil
	}
	digest, err := winnerDigest(input.meta.winnerRefs, input.cursor.Offset, input.winners)
	if err != nil || digest != state.WinnerDigest {
		return checkpointState{}, false, err
	}
	return state, true, nil
}

func unchangedBatch(collector *Collector, candidate usagecollector.Candidate, state checkpointState) usage.IngestBatch {
	checkpoint := collector.checkpoint(candidate, state)
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}
}

func (collector *Collector) scanContext(path string) (fileMeta, map[string]usageWinner) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	meta := collector.meta[path]
	winners := make(map[string]usageWinner, len(collector.winners))
	for uuid, winner := range collector.winners {
		winners[uuid] = winner
	}
	return meta, winners
}

func (collector *Collector) walkCandidate(ctx context.Context, input walkCandidateInput) (snapshot, scanResult, error) {
	result := scanResult{state: input.state}
	consume := consumeContext{candidate: input.candidate, meta: input.meta, winners: input.winners}
	source, err := walkSnapshotContent(input.source, input.start, collector.lineVisitor(ctx, consume, &result))
	return source, result, err
}

func (collector *Collector) lineVisitor(ctx context.Context, consume consumeContext, result *scanResult) func([]byte) error {
	return func(line []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		result.state.Session.LineCount++
		record, err := decodeRecord(line)
		if err != nil {
			result.addWarning("malformed JSONL line %d", result.state.Session.LineCount)
			result.skipped++
			return nil
		}
		collector.consumeRecord(record, consume, result)
		return nil
	}
}

func (collector *Collector) consumeRecord(record rawRecord, consume consumeContext, result *scanResult) {
	at, hasTime := recordTime(record)
	if hasTime {
		result.state.Session.observe(record, at, consume.meta.fallback)
	} else {
		result.state.Session.observeLocation(record, consume.meta.fallback)
		result.state.Session.observeIdentity(record)
	}
	if event := makeEvent(eventInput{nativeID: consume.candidate.Scope, sequence: result.state.Session.LineCount, record: record, at: at, hasTime: hasTime}); event != nil {
		result.events = append(result.events, *event)
	}
	if record.Type != "assistant" || len(record.Message.Usage) == 0 {
		return
	}
	model := resolveModel(&result.state.Session, record.Message.Model)
	tokens, err := normalizeUsage(record.Message.Usage)
	if err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return
	}
	score, err := usageScore(tokens)
	if err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return
	}
	if score == 0 {
		result.skipped++
		return
	}
	winnerInput := recordWinnerInput{path: consume.candidate.Path, line: result.state.Session.LineCount, uuid: record.UUID, score: score}
	if !recordWins(winnerInput, consume.winners) {
		result.deduplicated++
		return
	}
	inferred := strings.TrimSpace(record.UUID) != "" && hasTime
	if err := result.state.Session.addUsage(tokens, model, inferred); err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return
	}
	if inferred {
		result.requests = append(result.requests, makeRequest(requestInput{sessionID: consume.candidate.Scope, nativeID: record.UUID, model: model, at: at, tokens: tokens}))
	}
}

func (result *scanResult) skipUsage(line int64, err error) {
	result.skipped++
	result.addWarning("skipped invalid usage at JSONL line %d: %v", line, err)
}

func (result *scanResult) addWarning(format string, values ...any) {
	if len(result.warnings) >= maxClaudeWarnings {
		return
	}
	if len(result.warnings) == maxClaudeWarnings-1 {
		result.warnings = append(result.warnings, "additional Claude JSONL warnings suppressed")
		return
	}
	result.warnings = append(result.warnings, fmt.Sprintf(format, values...))
}

func resolveModel(state *sessionProgress, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw != "" && raw != "<synthetic>" {
		state.LastModel = raw
		return raw
	}
	if state.LastModel != "" {
		return state.LastModel
	}
	return "claude-unknown"
}

func recordWins(input recordWinnerInput, winners map[string]usageWinner) bool {
	if strings.TrimSpace(input.uuid) == "" {
		return true
	}
	winner, exists := winners[input.uuid]
	if !exists {
		return true
	}
	return winner.path == input.path && winner.line == input.line && winner.score == input.score
}
