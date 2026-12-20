package claude

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
}

type metadataCursorInput struct {
	candidate usagecollector.Candidate
	cursor    usagecollector.Cursor
	meta      fileMeta
}

type scanSetup struct {
	meta       fileMeta
	state      checkpointState
	unchanged  bool
	stateClean bool
}

type walkCandidateInput struct {
	candidate usagecollector.Candidate
	source    snapshot
	start     int64
	state     checkpointState
	meta      fileMeta
}

type consumeContext struct {
	candidate usagecollector.Candidate
	meta      fileMeta
	winners   *winnerCursor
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
		return unchangedBatch(collector, candidate, setup), usage.CollectReport{
			Status: usage.CollectStatusComplete, Skipped: 1,
		}, nil
	}
	input := changedScanInput{candidate: candidate, cursor: cursor, setup: setup}
	return collector.scanChangedCandidate(ctx, input)
}

func (collector *Collector) prepareScan(ctx context.Context, candidate usagecollector.Candidate, cursor usagecollector.Cursor) (scanSetup, error) {
	meta := collector.scanContext(candidate.Path)
	input := metadataCursorInput{candidate: candidate, cursor: cursor, meta: meta}
	state, match, err := collector.stateFromMetadata(ctx, input)
	if err != nil || !match.unchanged {
		return scanSetup{meta: meta, state: state}, err
	}
	if err := verifyCandidateStamp(ctx, candidate, meta); err != nil {
		return scanSetup{}, err
	}
	return scanSetup{meta: meta, state: state, unchanged: true, stateClean: match.clean}, nil
}

func (collector *Collector) stateForCursor(ctx context.Context,
	input cursorStateInput,
) (checkpointState, int, bool, error) {
	state, valid := loadState(input.cursor.Cursor)
	if !valid || filepath.Clean(input.cursor.Path) != filepath.Clean(input.candidate.Path) {
		return newCheckpointState(), 0, false, nil
	}
	if input.cursor.Offset < 0 || input.cursor.Offset > input.candidate.Size {
		return newCheckpointState(), 0, false, nil
	}
	prefixDigest := usage.ComputeArtifactID(input.source.content[:input.cursor.Offset])
	currentWinnerDigest, err := collector.winnerDigest(ctx, input.candidate.Path, input.cursor.Offset)
	if err != nil {
		return checkpointState{}, 0, false, err
	}
	if prefixDigest != state.SnapshotDigest || !winnerStateMatches(currentWinnerDigest, state.WinnerDigest) {
		return newCheckpointState(), 0, false, nil
	}
	state.WinnerDigest = currentWinnerDigest
	return state, int(input.cursor.Offset), true, nil
}

// metadataMatch 描述元数据信任的判定结果:unchanged=可跳过;clean=存量 checkpoint
// 与当前状态逐字节一致,跳过时无需回写(零写入 skip 的前提)。
type metadataMatch struct {
	unchanged bool
	clean     bool
}

func (collector *Collector) stateFromMetadata(ctx context.Context,
	input metadataCursorInput,
) (checkpointState, metadataMatch, error) {
	state, valid := loadState(input.cursor.Cursor)
	if !valid || filepath.Clean(input.cursor.Path) != filepath.Clean(input.candidate.Path) {
		return checkpointState{}, metadataMatch{}, nil
	}
	if input.meta.snapshotID == "" || input.meta.partial ||
		input.cursor.Offset != input.candidate.Size || state.SnapshotDigest != input.meta.snapshotID {
		return checkpointState{}, metadataMatch{}, nil
	}
	digest, err := collector.skipWinnerDigest(ctx, input.candidate.Path, input.cursor.Offset)
	if err != nil || !winnerStateMatches(digest, state.WinnerDigest) {
		return checkpointState{}, metadataMatch{}, err
	}
	// unchanged 回写的 checkpoint 带上当前(新格式)指纹,旧 sha 格式随 skip 升级;
	// 已是新格式且一致的,标记 clean,跳过时不再回写。
	clean := state.WinnerDigest == digest
	state.WinnerDigest = digest
	return state, metadataMatch{unchanged: true, clean: clean}, nil
}

// winnerStateMatches 校验 winner 指纹。存量 checkpoint 里是旧的逐行 SHA 格式
// (sha256:...),新算法是聚合指纹(agg1:...)——旧格式直接升级信任,skip 回写时
// 换成新格式。放弃的是「升级那一轮对旧 state 的 winner 校验」:该校验防的是
// fork/copy 文件间的竞争变化,窗口一轮且场景罕见;换来的是存量用户不必为格式
// 迁移重扫一晚。
func winnerStateMatches(current, stored string) bool {
	if !strings.HasPrefix(stored, "agg1:") {
		return true
	}
	return current == stored
}

func unchangedBatch(collector *Collector, candidate usagecollector.Candidate, setup scanSetup) usage.IngestBatch {
	// checkpoint 与当前状态一致时不回写:skip 必须是零写入的,任何 per-file 写
	// 事务都会在写锁上与采集/摄入争抢,把整轮跳过拖回分钟级。
	if setup.stateClean {
		return usage.IngestBatch{Status: usage.CollectStatusComplete}
	}
	checkpoint := collector.checkpoint(candidate, setup.state)
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}
}

func (collector *Collector) scanContext(path string) fileMeta {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	return collector.meta[path]
}

func (collector *Collector) walkCandidate(ctx context.Context, input walkCandidateInput) (snapshot, scanResult, error) {
	result := scanResult{state: input.state}
	winners := collector.newWinnerCursor(ctx, winnerCursorInput{path: input.candidate.Path,
		afterLine: input.state.Session.LineCount, endOffset: input.candidate.Size})
	consume := consumeContext{candidate: input.candidate, meta: input.meta, winners: winners}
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
		return collector.consumeRecord(record, consume, result)
	}
}

func (collector *Collector) consumeRecord(record rawRecord, consume consumeContext, result *scanResult) error {
	at, hasTime := recordTime(record)
	if hasTime {
		result.state.Session.observe(record, at, consume.meta.fallback)
	} else {
		result.state.Session.observeLocation(record, consume.meta.fallback)
		result.state.Session.observeIdentity(record)
	}
	if !collector.options.SummaryOnly {
		if event := makeEvent(eventInput{nativeID: consume.candidate.Scope, sequence: result.state.Session.LineCount, record: record, at: at, hasTime: hasTime}); event != nil {
			result.events = append(result.events, *event)
		}
	}
	input := usageRecordInput{consume: consume, at: at, hasTime: hasTime}
	return collector.consumeUsageRecord(record, input, result)
}

type normalizedRecordUsage struct {
	model  string
	tokens usage.TokenUsage
	score  int64
	ok     bool
}

type usageRecordInput struct {
	consume consumeContext
	at      time.Time
	hasTime bool
}

func (collector *Collector) consumeUsageRecord(
	record rawRecord, input usageRecordInput, result *scanResult,
) error {
	if record.Type != "assistant" || len(record.Message.Usage) == 0 {
		return nil
	}
	normalized := normalizeRecordUsage(record, result)
	if !normalized.ok {
		return nil
	}
	wins, err := input.consume.winners.Wins(result.state.Session.LineCount, record.usageKey(), normalized.score)
	if err != nil {
		return err
	}
	if !wins {
		result.deduplicated++
		return nil
	}
	storeInput := recordUsageStoreInput{record: record, normalized: normalized,
		at: input.at, hasTime: input.hasTime, sessionID: input.consume.candidate.Scope}
	return storeRecordUsage(storeInput, result)
}

func normalizeRecordUsage(record rawRecord, result *scanResult) normalizedRecordUsage {
	model := resolveModel(&result.state.Session, record.Message.Model)
	tokens, err := normalizeUsage(record.Message.Usage)
	if err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return normalizedRecordUsage{}
	}
	score, err := usageScore(tokens)
	if err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return normalizedRecordUsage{}
	}
	if score == 0 {
		result.skipped++
		return normalizedRecordUsage{}
	}
	return normalizedRecordUsage{model: model, tokens: tokens, score: score, ok: true}
}

type recordUsageStoreInput struct {
	record     rawRecord
	normalized normalizedRecordUsage
	at         time.Time
	hasTime    bool
	sessionID  string
}

func storeRecordUsage(input recordUsageStoreInput, result *scanResult) error {
	// nativeID 用 API 调用身份而非行 uuid:同一次调用的多行折成一条请求,
	// 跨文件(fork/resume 复制历史)也能靠 canonical id 收敛成同一条。
	callKey := input.record.usageKey()
	inferred := callKey != "" && input.hasTime
	if err := result.state.Session.addUsage(input.normalized.tokens, input.normalized.model, inferred); err != nil {
		result.skipUsage(result.state.Session.LineCount, err)
		return nil
	}
	if inferred {
		result.requests = append(result.requests, makeRequest(requestInput{sessionID: input.sessionID,
			nativeID: callKey, model: input.normalized.model, at: input.at,
			tokens: input.normalized.tokens}))
	}
	return nil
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
