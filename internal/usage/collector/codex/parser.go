package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const cursorVersion = 3

type scanState struct {
	Version            int          `json:"version"`
	NativeID           string       `json:"nativeId"`
	HeadSHA256         string       `json:"headSha256"`
	ParsedRecords      int          `json:"parsedRecords"`
	RawTokenSeen       int          `json:"rawTokenSeen"`
	FirstMetaSeen      bool         `json:"firstMetaSeen"`
	PrevTotal          *tokenCounts `json:"prevTotal,omitempty"`
	PrevUITotal        *tokenCounts `json:"prevUiTotal,omitempty"`
	PrevRecordTotal    *tokenCounts `json:"prevRecordTotal,omitempty"`
	PendingUsageMirror *tokenCounts `json:"pendingUsageMirror,omitempty"`
	Totals             tokenTotals  `json:"totals"`
	UsageRecords      int          `json:"usageRecords"`
	StartedAtMS       int64        `json:"startedAtMs"`
	EndedAtMS         int64        `json:"endedAtMs"`
	MessageCount      int64        `json:"messageCount"`
	UserMessages      int64        `json:"userMessages"`
	CompletedActiveMS int64        `json:"completedActiveMs"`
	TurnStartMS       int64        `json:"turnStartMs"`
	TurnEndMS         int64        `json:"turnEndMs"`
	WaitingResponse   bool         `json:"waitingResponse"`
	TurnGroups        int          `json:"turnGroups"`
	Answered          bool         `json:"answered,omitempty"`
	CurrentModel      string       `json:"currentModel,omitempty"`
	Models            []string     `json:"models,omitempty"`
	DuplicateCount    int          `json:"duplicateCount"`
	SkippedTokenCount int          `json:"skippedTokenCount"`
	FileID            string       `json:"fileId,omitempty"`
	ChangeToken       string       `json:"changeToken,omitempty"`
	HeadGuard         string       `json:"headGuard,omitempty"`
	RawHashState      []byte       `json:"rawHashState,omitempty"`
	RawRootID         string       `json:"rawRootId,omitempty"`
	RawGeneration     uint64       `json:"rawGeneration,omitempty"`
	RawLineCount      int64        `json:"rawLineCount,omitempty"`
	RawOwnerID        string       `json:"rawOwnerId,omitempty"`
}

type parseOutput struct {
	state      scanState
	requests   []usage.LogicalRequest
	changed    bool
	duplicates int
	skipped    int
	warnings   []string
}

func (collector *Collector) Scan(ctx context.Context, candidate base.Candidate, cursor base.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	if err := ctx.Err(); err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	var err error
	candidate, err = collector.ensurePrepared(ctx, candidate)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	if err := validateCandidateSnapshot(candidate); err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, &base.GapError{
			Reason: base.GapReasonParse, Recoverable: true, Action: "retry the Codex rollout scan", Err: err,
		}
	}
	snapshot, err := collector.loadSnapshot(candidate)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	if !snapshot.selected {
		return usage.IngestBatch{Status: usage.CollectStatusSkipped},
			usage.CollectReport{Status: usage.CollectStatusSkipped, Deduplicated: 1}, nil
	}
	if state, ok := restoreUnchangedCursor(candidate.Path, cursor, snapshot.index); ok {
		return unchangedBatch(candidate, cursor, state, snapshot.index)
	}
	content, err := readSnapshot(candidate.Path, candidate.Size)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, retryGap(err)
	}
	if err := verifySnapshotContent(content, candidate, snapshot.index); err != nil {
		collector.invalidateIndex(candidate.Path)
		return usage.IngestBatch{}, usage.CollectReport{}, retryGap(err)
	}
	if snapshot.index.Header.SessionID == "" {
		return partialBatch("first session_meta missing"), partialReport("first session_meta missing"), nil
	}
	state, offset := initialState(snapshot.index), int64(0)
	if restored, ok := restoreCursor(content, cursor, snapshot.index); ok {
		state, offset = restored, cursor.Offset
	}
	if offset == snapshot.index.CompleteBytes {
		return collector.noChangeBatch(candidate, cursor, state, snapshot.index, content)
	}
	parsed, err := parseRecords(ctx, content, snapshot, state, offset)
	if err != nil {
		collector.invalidateIndex(candidate.Path)
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	return collector.buildBatch(candidate, snapshot, parsed, content)
}

func (collector *Collector) ensurePrepared(ctx context.Context, candidate base.Candidate) (base.Candidate, error) {
	collector.mu.RLock()
	_, found := collector.snapshots[snapshotKey(candidate)]
	collector.mu.RUnlock()
	if found {
		return candidate, nil
	}
	return collector.prepareDirectScan(ctx, candidate)
}

func verifySnapshotContent(content []byte, candidate base.Candidate, index fileIndex) error {
	full, err := hashSnapshotContent(content, candidate.Size)
	if err != nil {
		return err
	}
	prefix, err := hashSnapshotContent(content, index.CompleteBytes)
	if err != nil {
		return err
	}
	if full != index.SnapshotSHA256 || prefix != "sha256:"+index.ContentSHA256 {
		return fmt.Errorf("Codex rollout changed between discovery and scan")
	}
	return nil
}

func validateCandidateSnapshot(candidate base.Candidate) error {
	info, err := os.Stat(candidate.Path)
	if err != nil {
		return err
	}
	if info.Size() < candidate.Size {
		return fmt.Errorf("rollout shrank from %d to %d bytes", candidate.Size, info.Size())
	}
	head, err := headHash(candidate.Path, candidate.Size)
	if err != nil {
		return err
	}
	tail, err := fingerprintTailHash(candidate.Path, candidate.Size)
	if err != nil {
		return err
	}
	if candidate.Fingerprint.HeadSHA256 != "" && (head != candidate.Fingerprint.HeadSHA256 || tail != candidate.Fingerprint.TailSHA256) {
		return fmt.Errorf("rollout changed after discovery")
	}
	return nil
}

func (collector *Collector) loadSnapshot(candidate base.Candidate) (snapshot, error) {
	collector.mu.RLock()
	value, found := collector.snapshots[snapshotKey(candidate)]
	collector.mu.RUnlock()
	if found {
		return value, nil
	}
	return snapshot{}, retryGap(fmt.Errorf("Codex discovery snapshot expired; retry discovery"))
}

func (collector *Collector) invalidateIndex(path string) {
	collector.mu.Lock()
	delete(collector.indexes, path)
	collector.mu.Unlock()
}

func initialState(index fileIndex) scanState {
	state := scanState{Version: cursorVersion, NativeID: index.Header.SessionID}
	if !index.Header.StartedAt.IsZero() {
		state.StartedAtMS = index.Header.StartedAt.UnixMilli()
		state.EndedAtMS = state.StartedAtMS
	}
	return state
}

func parseRecords(ctx context.Context, content []byte, snapshot snapshot, state scanState, offset int64) (parseOutput, error) {
	output := parseOutput{state: state}
	digest := sha256.New()
	startingDuplicates := state.DuplicateCount
	startingSkipped := state.SkippedTokenCount
	_, _, err := walkSnapshotContent(content, offset, snapshot.index.CompleteBytes, func(line []byte, lineOffset int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var record rolloutRecord
		if err := json.Unmarshal(bytes.TrimSpace(line), &record); err != nil {
			return fmt.Errorf("parse codex record at %d: %w", lineOffset, err)
		}
		_, _ = digest.Write(line)
		request := applyRecord(&output.state, snapshot, record)
		if request != nil {
			output.requests = append(output.requests, *request)
		}
		output.changed = true
		return nil
	})
	output.duplicates = output.state.DuplicateCount - startingDuplicates
	output.skipped = output.state.SkippedTokenCount - startingSkipped
	if output.skipped > 0 {
		output.warnings = append(output.warnings, "Codex token totals overflowed and were skipped")
	}
	if err != nil {
		return output, err
	}
	if err := verifySecondPass(output, snapshot.index, offset, digest.Sum(nil)); err != nil {
		return output, retryGap(err)
	}
	return output, nil
}

func verifySecondPass(output parseOutput, index fileIndex, offset int64, digest []byte) error {
	if offset != 0 {
		return nil
	}
	actual := hex.EncodeToString(digest)
	if output.state.ParsedRecords != index.ParsedRecords || output.state.RawTokenSeen != index.RawTokenCount || actual != index.ContentSHA256 {
		return fmt.Errorf("Codex rollout changed between discovery and scan")
	}
	return nil
}

func retryGap(err error) error {
	return &base.GapError{
		Reason: base.GapReasonParse, Recoverable: true, Action: "retry the Codex rollout scan", Err: err,
	}
}

func (collector *Collector) buildBatch(candidate base.Candidate, snapshot snapshot, parsed parseOutput, content []byte) (usage.IngestBatch, usage.CollectReport, error) {
	status := usage.CollectStatusComplete
	if snapshot.index.Partial {
		status = usage.CollectStatusPartial
		parsed.warnings = append(parsed.warnings, "rollout has an incomplete or corrupt tail")
	}
	batch := usage.IngestBatch{Status: status, Requests: parsed.requests}
	if parsed.changed {
		batch.Sessions = []usage.Session{sessionFact(snapshot.index.Header, parsed.state, candidate.Path)}
		addRawEvidence(&batch, candidate, batch.Sessions[0], content)
	}
	if status == usage.CollectStatusComplete {
		checkpoint, err := makeCheckpoint(candidate, parsed.state, snapshot.index.CompleteBytes, content)
		if err != nil {
			return usage.IngestBatch{}, usage.CollectReport{}, err
		}
		batch.Checkpoint = &checkpoint
	}
	report := usage.CollectReport{
		Status: status, Imported: len(batch.Sessions) + len(batch.Requests),
		Deduplicated: parsed.duplicates, Skipped: parsed.skipped, Warnings: parsed.warnings,
	}
	return batch, report, nil
}

func (collector *Collector) noChangeBatch(candidate base.Candidate, cursor base.Cursor, state scanState, index fileIndex, content []byte) (usage.IngestBatch, usage.CollectReport, error) {
	if index.Partial {
		return partialBatch("rollout has an incomplete or corrupt tail"), partialReport("rollout has an incomplete or corrupt tail"), nil
	}
	checkpoint, err := makeCheckpoint(candidate, state, index.CompleteBytes, content)
	if err != nil {
		return usage.IngestBatch{}, usage.CollectReport{}, err
	}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint},
		usage.CollectReport{Status: usage.CollectStatusComplete, Deduplicated: boolInt(cursor.Offset > 0)}, nil
}

func partialBatch(warning string) usage.IngestBatch {
	return usage.IngestBatch{Status: usage.CollectStatusPartial}
}

func partialReport(warning string) usage.CollectReport {
	return usage.CollectReport{Status: usage.CollectStatusPartial, Warnings: []string{warning}}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

var _ base.Collector = (*Collector)(nil)
