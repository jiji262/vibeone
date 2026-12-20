package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// CanonicalSessionID returns an untruncated, source-scoped SHA-256 identity.
func CanonicalSessionID(source, native string) string {
	sum := sha256.Sum256([]byte(canonicalToolID(source) + "\x00" + native))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// 前缀把推导出来的 attempt 与上报的分开:后者的编号可以是对方给的任意文本,会和请求编号重名。
const inferredAttemptPrefix = "inferred:"

// RequestInferredAttemptID returns the deterministic price-evidence attempt for one request.
func RequestInferredAttemptID(requestID string) string {
	return inferredAttemptPrefix + requestID
}

// InferredAttemptRequest returns the request whose projection carries attemptID, if any.
func InferredAttemptRequest(attemptID string) (string, bool) {
	return strings.CutPrefix(attemptID, inferredAttemptPrefix)
}

// IsRequestInferredAttempt reports whether an attempt is the deterministic request projection.
func IsRequestInferredAttempt(attempt NetworkAttempt) bool {
	return attempt.RequestID != "" && attempt.ID == RequestInferredAttemptID(attempt.RequestID)
}

func canonicalToolID(source string) string {
	if source == "claude" {
		return SourceClaude
	}
	return source
}

// Session is a source-native session normalized into the local fact store.
// Every time is an instant in UTC.
type Session struct {
	ID               string           `json:"id"`
	SourceID         string           `json:"sourceId"`
	NativeID         string           `json:"nativeId"`
	ParentID         string           `json:"parentId,omitempty"`
	Project          string           `json:"project,omitempty"`
	WorkingDir       string           `json:"workingDir,omitempty"`
	Device           DeviceIdentity   `json:"device"`
	Terminal         TerminalIdentity `json:"terminal"`
	MessageCount     int64            `json:"messageCount"`
	UserMessageCount int64            `json:"userMessageCount"`
	ActiveSeconds    int64            `json:"activeSeconds"`
	PrimaryModel     string           `json:"primaryModel,omitempty"`
	Models           []string         `json:"models,omitempty"`
	Status           string           `json:"status,omitempty"`
	CaptureLevel     CaptureLevel     `json:"captureLevel"`
	StartedAt        time.Time        `json:"startedAt"` // UTC
	EndedAt          time.Time        `json:"endedAt"`   // UTC
	TokenUsage       TokenUsage       `json:"tokenUsage"`
}

// LogicalRequest is one user-visible model call. Retries are NetworkAttempts.
// Every time is an instant in UTC.
type LogicalRequest struct {
	ID           string           `json:"id"`
	SessionID    string           `json:"sessionId,omitempty"`
	SourceID     string           `json:"sourceId"`
	NativeID     string           `json:"nativeId,omitempty"`
	Provider     string           `json:"provider,omitempty"`
	Model        string           `json:"model,omitempty"`
	Device       DeviceIdentity   `json:"device"`
	Terminal     TerminalIdentity `json:"terminal"`
	Status       string           `json:"status,omitempty"`
	CaptureLevel CaptureLevel     `json:"captureLevel"`
	StartedAt    time.Time        `json:"startedAt"` // UTC
	EndedAt      time.Time        `json:"endedAt"`   // UTC
	TokenUsage   TokenUsage       `json:"tokenUsage"`
}

// NetworkAttempt is one physical network send for a LogicalRequest.
// Every time is an instant in UTC.
type NetworkAttempt struct {
	ID                string           `json:"id"`
	RequestID         string           `json:"requestId"`
	SourceID          string           `json:"sourceId"`
	Provider          string           `json:"provider,omitempty"`
	Model             string           `json:"model,omitempty"`
	BillingSurface    string           `json:"billingSurface,omitempty"`
	Region            string           `json:"region,omitempty"`
	Tier              string           `json:"tier,omitempty"`
	Device            DeviceIdentity   `json:"device"`
	Terminal          TerminalIdentity `json:"terminal"`
	AttemptNumber     int              `json:"attemptNumber"`
	Status            string           `json:"status,omitempty"`
	HTTPStatus        int              `json:"httpStatus,omitempty"`
	Error             string           `json:"error,omitempty"`
	CaptureLevel      CaptureLevel     `json:"captureLevel"`
	StartedAt         time.Time        `json:"startedAt"` // UTC
	EndedAt           time.Time        `json:"endedAt"`   // UTC
	TokenUsage        TokenUsage       `json:"tokenUsage"`
	ToolCalls         int64            `json:"toolCalls"`
	CostMicroUSD      *int64           `json:"costMicroUsd,omitempty"`
	CostCovered       bool             `json:"costCovered"`
	CostFormula       string           `json:"costFormula,omitempty"`
	CostUnknownReason string           `json:"costUnknownReason,omitempty"`
	PricingSnapshotID string           `json:"pricingSnapshotId,omitempty"`
	// CostSource 是冻结价的来源:catalog(精选表)/ litellm(社区价)/ 空(未定价,或 2026-10
	// 之前的版本按精选表定的价;两者用 CostCovered 区分)。只有 litellm 有专门含义。
	// 与冻结价同进同退,重算范围按它筛选。
	CostSource string `json:"costSource,omitempty"`
}

// Event is a time-ordered request, stream, or tool event. At is UTC.
type Event struct {
	ID           string       `json:"id"`
	SessionID    string       `json:"sessionId,omitempty"`
	RequestID    string       `json:"requestId,omitempty"`
	AttemptID    string       `json:"attemptId,omitempty"`
	Sequence     int64        `json:"sequence"`
	Type         string       `json:"type"`
	At           time.Time    `json:"at"` // UTC
	CaptureLevel CaptureLevel `json:"captureLevel"`
	ArtifactID   string       `json:"artifactId,omitempty"`
}

// EvidenceMediaType 是 relay 证据 artifact 的媒体类型。
const EvidenceMediaType = "application/vnd.vibeone.usage-evidence.v1"

// Artifact references a content-addressed local object. CapturedAt is UTC.
type Artifact struct {
	ID           string       `json:"id"`
	SourceID     string       `json:"sourceId"`
	MediaType    string       `json:"mediaType,omitempty"`
	Filename     string       `json:"filename,omitempty"`
	SizeBytes    int64        `json:"sizeBytes"`
	CapturedAt   time.Time    `json:"capturedAt"` // UTC
	CaptureLevel CaptureLevel `json:"captureLevel"`
	Content      []byte       `json:"-"`
}

// ComputeArtifactID returns the SHA-256 identity for raw artifact content.
func ComputeArtifactID(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func isArtifactID(value string) bool {
	if !strings.HasPrefix(value, "sha256:") || len(value) != len("sha256:")+64 {
		return false
	}
	encoded := strings.TrimPrefix(value, "sha256:")
	return encoded == strings.ToLower(encoded) && isSHA256Hex(encoded)
}

func isSHA256Hex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil
}

// LegacyDailyUsage preserves a source daily aggregate when request facts are unavailable.
// Date is a local calendar date interpreted in Timezone.
type LegacyDailyUsage struct {
	ID                string     `json:"id"`
	SourceID          string     `json:"sourceId"`
	Date              string     `json:"date"`
	Timezone          string     `json:"timezone"`
	ProviderCalls     int64      `json:"providerCalls"`
	TurnsTotal        int64      `json:"turnsTotal"`
	ValidTurnsTotal   int64      `json:"validTurnsTotal"`
	InvalidTurnsTotal int64      `json:"invalidTurnsTotal"`
	TokenUsage        TokenUsage `json:"tokenUsage"`
	TotalTokens       *int64     `json:"totalTokens,omitempty"`
	ArtifactID        string     `json:"artifactId,omitempty"`
	ImportedAt        time.Time  `json:"importedAt"` // UTC
}

// Observation preserves independent evidence for a normalized fact.
// ObservedAt is UTC.
type Observation struct {
	ID             string       `json:"id"`
	SourceID       string       `json:"sourceId"`
	SubjectType    string       `json:"subjectType"`
	SubjectID      string       `json:"subjectId"`
	Kind           string       `json:"kind"`
	ObservedAt     time.Time    `json:"observedAt"` // UTC
	CaptureLevel   CaptureLevel `json:"captureLevel"`
	ArtifactID     string       `json:"artifactId,omitempty"`
	RollupExcluded bool         `json:"rollupExcluded"`
}

// CollectorCheckpoint advances only with the facts in an IngestBatch.
// UpdatedAt is UTC.
type CollectorCheckpoint struct {
	CollectorID string    `json:"collectorId"`
	Scope       string    `json:"scope,omitempty"`
	Cursor      string    `json:"cursor,omitempty"`
	Path        string    `json:"path,omitempty"`
	Offset      int64     `json:"offset,omitempty"`
	TailHash    string    `json:"tailHash,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"` // UTC
}

// PricingSnapshot freezes one public catalog entry used by attempt pricing.
type PricingSnapshot struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	EffectiveAt time.Time `json:"effectiveAt"` // UTC
	CatalogJSON string    `json:"catalogJson"`
	SourceURL   string    `json:"sourceUrl,omitempty"`
	CreatedAt   time.Time `json:"createdAt"` // UTC
}

// IngestBatch is atomically stored: the checkpoint advances only with its facts.
type IngestBatch struct {
	Status            CollectStatus        `json:"status"`
	Sessions          []Session            `json:"sessions,omitempty"`
	Requests          []LogicalRequest     `json:"requests,omitempty"`
	Attempts          []NetworkAttempt     `json:"attempts,omitempty"`
	Events            []Event              `json:"events,omitempty"`
	Artifacts         []Artifact           `json:"artifacts,omitempty"`
	ArtifactManifests []ArtifactManifest   `json:"artifactManifests,omitempty"`
	Observations      []Observation        `json:"observations,omitempty"`
	LegacyDaily       []LegacyDailyUsage   `json:"legacyDaily,omitempty"`
	PricingSnapshots  []PricingSnapshot    `json:"pricingSnapshots,omitempty"`
	Checkpoint        *CollectorCheckpoint `json:"checkpoint,omitempty"`
}

// Empty reports whether the batch carries no persistable payload at all.
// 空批直接短路,不进写锁——skip 路径靠它做到零写入。
func (batch IngestBatch) Empty() bool {
	return len(batch.Sessions) == 0 && len(batch.Requests) == 0 && len(batch.Attempts) == 0 &&
		len(batch.Events) == 0 && len(batch.Artifacts) == 0 && len(batch.ArtifactManifests) == 0 &&
		len(batch.Observations) == 0 && len(batch.LegacyDaily) == 0 &&
		len(batch.PricingSnapshots) == 0 && batch.Checkpoint == nil
}
