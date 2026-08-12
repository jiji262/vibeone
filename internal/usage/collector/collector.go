// Package collector coordinates incremental local usage history readers.
package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cursor/internal/usage"
)

const (
	GapReasonDiscovery        = "discovery"
	GapReasonParse            = "parse"
	GapReasonPermission       = "permission"
	GapReasonStorage          = "storage"
	GapReasonRealtime         = "realtime_loss"
	GapReasonBackfillLowSpace = "backfill_paused_low_space"
	outcomePersistTimeout     = 5 * time.Second
)

// CandidateIdentity is a stable canonical entity identity, never a file fingerprint.
type CandidateIdentity string

// NewCandidateIdentity derives identity only from a stable source-native ID.
func NewCandidateIdentity(sourceID, nativeID string) (CandidateIdentity, error) {
	if strings.TrimSpace(sourceID) == "" {
		return "", errors.New("candidate identity source is empty")
	}
	if strings.TrimSpace(nativeID) == "" {
		return "", errors.New("candidate identity native ID is empty")
	}
	return CandidateIdentity(usage.CanonicalSessionID(sourceID, nativeID)), nil
}

// ParseCandidateIdentity validates a persisted canonical SHA-256 identity.
func ParseCandidateIdentity(value string) (CandidateIdentity, error) {
	const prefix = "sha256:"
	if !strings.HasPrefix(value, prefix) {
		return "", fmt.Errorf("candidate identity must start with %q", prefix)
	}
	if value != strings.ToLower(value) {
		return "", errors.New("candidate identity must use lowercase canonical encoding")
	}
	digest, err := hex.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil || len(digest) != sha256.Size {
		return "", errors.New("candidate identity must contain one SHA-256 digest")
	}
	return CandidateIdentity(value), nil
}

// Candidate is one independently checkpointed source discovered by a collector.
type Candidate struct {
	Path          string
	FileID        string
	ChangeToken   string
	Scope         string
	Identity      CandidateIdentity
	ParserVersion string
	Size          int64
	ModifiedAt    time.Time
	Fingerprint   FileFingerprint
}

// Cursor is the persisted collector checkpoint passed back to a scanner.
type Cursor = usage.CollectorCheckpoint

// Collector discovers and incrementally scans one local usage source.
type Collector interface {
	ID() string
	Discover(context.Context, usage.Settings) ([]Candidate, error)
	Scan(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error)
}

// DiscoveryDiagnostic describes one non-fatal candidate discovery failure.
type DiscoveryDiagnostic struct {
	Candidate Candidate
	Err       error
}

// DiscoveryDiagnosticsProvider drains diagnostics produced by the last Discover call.
type DiscoveryDiagnosticsProvider interface {
	TakeDiscoveryDiagnostics() []DiscoveryDiagnostic
}

type candidateRun struct {
	targets []scanTarget
	report  usage.CollectReport
	gaps    []usage.DataGap
	errors  []error
}

// IngestStore is the narrow persistence boundary needed by Coordinator.
type IngestStore interface {
	Ingest(context.Context, usage.IngestBatch) error
	LoadCheckpoint(context.Context, string, string) (usage.CollectorCheckpoint, bool, error)
	IsTombstoned(context.Context, string) (bool, error)
	RecordCollectorOutcome(context.Context, usage.CollectReport, usage.SourceHealth, []usage.DataGap) error
}

func validateCandidate(candidate Candidate) error {
	if err := validateDiscoveryCandidate(candidate); err != nil {
		return err
	}
	if candidate.Identity == "" {
		return errors.New("collector candidate tombstone identity is empty")
	}
	if _, err := ParseCandidateIdentity(string(candidate.Identity)); err != nil {
		return err
	}
	return nil
}

func validateDiscoveryCandidate(candidate Candidate) error {
	if candidate.Path == "" {
		return errors.New("collector candidate path is empty")
	}
	if candidate.Size < 0 {
		return fmt.Errorf("collector candidate size %d is negative", candidate.Size)
	}
	return nil
}

// GapError carries a precise recoverability record across collector boundaries.
type GapError struct {
	Reason        string
	From          time.Time
	To            time.Time
	SequenceStart int64
	SequenceEnd   int64
	Recoverable   bool
	Action        string
	Err           error
}

func (gap *GapError) Error() string {
	if gap.Err == nil {
		return gap.Reason
	}
	return fmt.Sprintf("%s: %v", gap.Reason, gap.Err)
}
func (gap *GapError) Unwrap() error { return gap.Err }
func classifyGap(candidate Candidate, defaultReason string, err error, now time.Time) (string, time.Time, time.Time, int64, int64, bool, string) {
	from, to := candidate.ModifiedAt, now
	var sequenceStart, sequenceEnd int64
	detail := err.Error()
	if from.IsZero() {
		from = now
	}
	reason, recoverable, action := defaultReason, true, defaultGapAction(defaultReason)
	var declared *GapError
	if errors.As(err, &declared) {
		reason, recoverable, action = declared.Reason, declared.Recoverable, declared.Action
		sequenceStart, sequenceEnd = declared.SequenceStart, declared.SequenceEnd
		if declared.Err == nil {
			detail = ""
		} else {
			detail = declared.Err.Error()
		}
		if !declared.From.IsZero() {
			from = declared.From
		}
		if !declared.To.IsZero() {
			to = declared.To
		}
	} else if errors.Is(err, fs.ErrPermission) {
		reason, action = GapReasonPermission, defaultGapAction(GapReasonPermission)
	} else if errors.Is(err, syscall.ENOSPC) {
		reason, action = GapReasonStorage, "free local storage and retry"
	}
	from, to, sequenceStart, sequenceEnd = sanitizeGapRanges(from, to, now, sequenceStart, sequenceEnd)
	if detail != "" {
		reason += ": " + detail
	}
	return reason, from, to, sequenceStart, sequenceEnd, recoverable, action
}
func sanitizeGapRanges(from, to, now time.Time, sequenceStart, sequenceEnd int64) (time.Time, time.Time, int64, int64) {
	if to.Before(from) {
		from, to = now, now
	}
	if sequenceStart < 0 || sequenceEnd < sequenceStart {
		sequenceStart, sequenceEnd = 0, 0
	}
	return from, to, sequenceStart, sequenceEnd
}
func takeDiscoveryDiagnostics(source Collector) []DiscoveryDiagnostic {
	provider, ok := source.(DiscoveryDiagnosticsProvider)
	if !ok {
		return nil
	}
	return provider.TakeDiscoveryDiagnostics()
}
func candidateScope(candidate Candidate) string {
	if candidate.Scope != "" {
		return candidate.Scope
	}
	return filepath.Clean(candidate.Path)
}
func candidateBatches(candidates []Candidate, size int) [][]Candidate {
	if size <= 0 {
		size = defaultCandidateBatchSize
	}
	batches := make([][]Candidate, 0, (len(candidates)+size-1)/size)
	for start := 0; start < len(candidates); start += size {
		end := min(start+size, len(candidates))
		batches = append(batches, candidates[start:end])
	}
	return batches
}
func mergeGap(report *usage.CollectReport, gaps []usage.DataGap, gap *usage.DataGap) []usage.DataGap {
	if gap == nil {
		return gaps
	}
	report.Recoverable = report.Recoverable || gap.Recoverable
	if report.Action == "" {
		report.Action = gap.Action
	}
	return append(gaps, *gap)
}
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
func detachedOutcomeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), outcomePersistTimeout)
}
func defaultGapAction(reason string) string {
	switch reason {
	case GapReasonPermission:
		return "restore source read access and retry"
	case GapReasonStorage:
		return "check local usage storage and retry"
	case GapReasonRealtime:
		return "restart capture and rescan available history"
	case GapReasonParse:
		return "repair or update the source parser and retry"
	default:
		return "check source configuration and retry"
	}
}
func sourceEnabled(sourceID string, settings usage.Settings) bool {
	switch sourceID {
	case usage.SourceClaude:
		return settings.Sources.ClaudeCode.Enabled
	case usage.SourceCodex:
		return settings.Sources.Codex.Enabled
	default:
		return true
	}
}
func statusRank(status usage.CollectStatus) int {
	switch status {
	case usage.CollectStatusFailed:
		return 4
	case usage.CollectStatusPartial:
		return 3
	case usage.CollectStatusComplete:
		return 2
	case usage.CollectStatusSkipped:
		return 1
	default:
		return 0
	}
}
func interimOutcome(report usage.CollectReport, final bool) usage.CollectReport {
	if !final && report.Status != usage.CollectStatusFailed {
		report.Status = usage.CollectStatusPartial
	}
	return report
}
func sourceHealth(report usage.CollectReport, lastError string) usage.SourceHealth {
	health := usage.SourceHealth{
		ID: report.SourceID, SourceID: report.SourceID, ProducerID: report.ProducerID,
		Status: report.Status, SequenceStart: report.SequenceStart, SequenceEnd: report.SequenceEnd,
		Recoverable: report.Recoverable, Action: report.Action, LastAttemptAt: report.FinishedAt,
		Discovered: report.Discovered, Imported: report.Imported, Deduplicated: report.Deduplicated,
		Skipped: report.Skipped, LastError: lastError,
	}
	if report.Status == usage.CollectStatusComplete {
		health.LastSuccessAt = report.FinishedAt
	}
	return health
}
func joinedErrorText(errs []error) string {
	if len(errs) == 0 {
		return ""
	}
	return errors.Join(errs...).Error()
}
func stableRecordID(kind, source string, at time.Time, scope string) string {
	value := fmt.Sprintf("%s\x00%s\x00%d\x00%s", kind, source, at.UnixNano(), scope)
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:])
}
