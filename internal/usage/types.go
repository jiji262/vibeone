// Package usage defines the stable local usage data contract.
package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

const (
	SourceRelay     = "relay"
	SourceClaude    = "claude-code"
	SourceCodex     = "codex"
	StorageLocation = "data/usage"

	DefaultScanIntervalMinutes = 30
	DefaultBackfillDays        = 90
	RelayCaptureEnabled        = true
	// DefaultCommunityPriceAutoUpdate:LiteLLM 社区价格表默认每天自动拉取一次。
	DefaultCommunityPriceAutoUpdate = true
)

// RetainRawEvidence 控制是否落盘原文证据(blobs CAS 段、transport 级完整 body、
// 全文搜索语料)。facts-only 模式下恒为 false:token/费用/明细全部来自事实表,
// 原始 session 数据的唯一权威副本是 ~/.claude 与 ~/.codex 本身——本应用不再
// 保存第二份。真机曾因三重拷贝(raw-bodies 11GB + blobs 12GB + FTS 原文 2GB)
// 膨胀到 29GB。var 而非 const:保留路径的测试可临时翻开以维持覆盖。
var RetainRawEvidence = false

// DeviceIdentity is a stable local device dimension for usage facts.
type DeviceIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	OS   string `json:"os,omitempty"`
}

// TerminalIdentity is a stable terminal dimension linked to a device.
type TerminalIdentity struct {
	ID       string `json:"id"`
	DeviceID string `json:"deviceId,omitempty"`
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// CaptureLevel describes how directly a fact was observed.
type CaptureLevel string

const (
	CaptureLevelSessionOnly     CaptureLevel = "session_only"
	CaptureLevelRequestInferred CaptureLevel = "request_inferred"
	CaptureLevelRequestReported CaptureLevel = "request_reported"
	CaptureLevelTransportFull   CaptureLevel = "transport_full"
)

// SourceSettings controls a user-configurable history collector.
type SourceSettings struct {
	Enabled   bool     `json:"enabled"`
	Roots     []string `json:"roots,omitempty"`
	AutoRoots []string `json:"autoRoots,omitempty"`
}

// ToolSources is the closed set of user-configurable tool collectors.
type ToolSources struct {
	ClaudeCode SourceSettings `json:"claudeCode"`
	Codex      SourceSettings `json:"codex"`
}

// Settings controls local collection. Relay is intentionally absent from
// Sources: it is always captured when VibeOne relays traffic.
type Settings struct {
	Sources                  ToolSources         `json:"sources"`
	OTelEnabled              bool                `json:"otelEnabled"`
	ScanIntervalMinutes      int                 `json:"scanIntervalMinutes"`
	BackfillDays             int                 `json:"backfillDays"`
	CommunityPriceAutoUpdate bool                `json:"communityPriceAutoUpdate"`
	UpdatedAt                time.Time           `json:"updatedAt"` // UTC
	Pricing                  PricingSettingsView `json:"pricing"`
}

// NormalizeSettings converts persisted settings timestamps to UTC.
func NormalizeSettings(settings *Settings) error {
	settings.UpdatedAt = settings.UpdatedAt.UTC()
	settings.Pricing.EffectiveAt = settings.Pricing.EffectiveAt.UTC()
	for i := range settings.Pricing.CurrentPrices {
		settings.Pricing.CurrentPrices[i].EffectiveAt = settings.Pricing.CurrentPrices[i].EffectiveAt.UTC()
	}
	if at := settings.Pricing.CommunityTable.FetchedAt; at != nil {
		utc := at.UTC()
		settings.Pricing.CommunityTable.FetchedAt = &utc
	}
	return ValidateSettings(*settings)
}

// ValidateSettings preserves the closed ToolSources configuration contract.
func ValidateSettings(settings Settings) error {
	if settings.ScanIntervalMinutes < 0 || settings.BackfillDays < 0 {
		return fmt.Errorf("usage scan intervals must not be negative")
	}
	return nil
}

// UnmarshalJSON rejects unknown settings and source keys at the IPC/API boundary.
func (settings *Settings) UnmarshalJSON(data []byte) error {
	fields, err := strictJSONObject(data, "sources", "otelEnabled", "scanIntervalMinutes", "backfillDays", "updatedAt", "pricing", "communityPriceAutoUpdate")
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return fmt.Errorf("settings must not be empty")
	}
	if err := rejectNullJSONFields(fields, "sources", "otelEnabled", "scanIntervalMinutes", "backfillDays", "updatedAt", "pricing", "communityPriceAutoUpdate"); err != nil {
		return err
	}
	if pricing, ok := fields["pricing"]; ok {
		if err := validatePricingJSON(pricing); err != nil {
			return err
		}
	}
	if sourceFields, ok := fields["sources"]; ok {
		if _, err := strictJSONObject(sourceFields, "claudeCode", "codex"); err != nil {
			return err
		}
		if err := validateSettingsSourceFields(sourceFields); err != nil {
			return err
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	type plain Settings
	// 旧版设置没有这个字段:先填默认值,Decode 只覆盖出现的字段。
	decoded := plain{CommunityPriceAutoUpdate: DefaultCommunityPriceAutoUpdate}
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return err
	}
	result := Settings(decoded)
	if err := NormalizeSettings(&result); err != nil {
		return err
	}
	*settings = result
	return nil
}

func validateSettingsSourceFields(data json.RawMessage) error {
	sourceFields, err := strictJSONObject(data, "claudeCode", "codex")
	if err != nil {
		return err
	}
	for _, name := range []string{"claudeCode", "codex"} {
		if raw, ok := sourceFields[name]; ok {
			fields, err := strictJSONObject(raw, "enabled", "roots", "autoRoots")
			if err != nil {
				return err
			}
			if err := rejectNullJSONFields(fields, "enabled", "roots", "autoRoots"); err != nil {
				return err
			}
			if err := rejectNullJSONArrayElements(fields["roots"], fields["autoRoots"]); err != nil {
				return err
			}
		}
	}
	return nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON: %w", err)
	}
	return nil
}

// DefaultSettings returns the enabled-by-default local collection policy.
func DefaultSettings() Settings {
	return Settings{
		Sources: ToolSources{
			ClaudeCode: SourceSettings{Enabled: true},
			Codex:      SourceSettings{Enabled: true},
		},
		OTelEnabled:              false,
		ScanIntervalMinutes:      DefaultScanIntervalMinutes,
		BackfillDays:             DefaultBackfillDays,
		CommunityPriceAutoUpdate: DefaultCommunityPriceAutoUpdate,
	}
}

// TokenUsage contains only mutually exclusive token components. InputCacheWrite
// is the generic provider-reported cache-write value; it is never a TTL alias. A nil pointer
// means the component is unknown; a pointer to zero means it was reported as 0.
type TokenUsage struct {
	InputNonCached         *int64 `json:"inputNonCached,omitempty"`
	InputCacheRead         *int64 `json:"inputCacheRead,omitempty"`
	InputCacheWrite        *int64 `json:"inputCacheWrite,omitempty"`
	InputCacheWrite5m      *int64 `json:"inputCacheWrite5m,omitempty"`
	InputCacheWrite1h      *int64 `json:"inputCacheWrite1h,omitempty"`
	InputCacheWriteUnknown *int64 `json:"inputCacheWriteUnknown,omitempty"`
	OutputNonReasoning     *int64 `json:"outputNonReasoning,omitempty"`
	OutputReasoning        *int64 `json:"outputReasoning,omitempty"`
}

// Int64 returns an optional known value.
func Int64(value int64) *int64 {
	return &value
}

// CollectStatus records the terminal result of one collector execution.
type CollectStatus string

const (
	CollectStatusComplete CollectStatus = "complete"
	CollectStatusPartial  CollectStatus = "partial"
	CollectStatusSkipped  CollectStatus = "skipped"
	CollectStatusFailed   CollectStatus = "failed"
)

// CollectReport is the collector's persistent, user-visible result. Times are UTC.
type CollectReport struct {
	ID            string        `json:"id"`
	SourceID      string        `json:"sourceId"`
	ProducerID    string        `json:"producerId"`
	Status        CollectStatus `json:"status"`
	SequenceStart int64         `json:"sequenceStart"`
	SequenceEnd   int64         `json:"sequenceEnd"`
	Discovered    int           `json:"discovered"`
	// CompletedCandidates 与 Discovered 同为「候选文件」单位,专供进度显示。
	// Imported/Deduplicated/Skipped 是事实条数(Claude 每页报 len(requests),
	// Codex 每文件报 1),混用会让进度显示成 16610/7110 这种越界值。
	CompletedCandidates int `json:"completedCandidates"`
	// PreparedCandidates 记录预检阶段(Phase=="preparing")已完成预检的候选数,
	// 与 CompletedCandidates 分开,避免进入扫描循环后进度倒退。
	PreparedCandidates int `json:"preparedCandidates,omitempty"`
	Imported           int `json:"imported"`
	Deduplicated       int `json:"deduplicated"`
	Skipped            int `json:"skipped"`
	// PendingWork 标记本轮已确认存在新增或变化候选(非纯跳过扫描),
	// 让前端在预检与跳过前段就能立刻展示进度,同时保持纯跳过扫描静默。
	PendingWork bool `json:"pendingWork,omitempty"`
	// Phase 标明扫描子阶段(如 "preparing"),空串表示常规扫描。
	Phase       string    `json:"phase,omitempty"`
	Recoverable bool      `json:"recoverable"`
	Action      string    `json:"action,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
	StartedAt   time.Time `json:"startedAt"`  // UTC
	FinishedAt  time.Time `json:"finishedAt"` // UTC
}

// AgentHealth reports the single local usage agent. Times are UTC.
type AgentHealth struct {
	ID                           string    `json:"id"`
	ProducerID                   string    `json:"producerId"`
	SequenceStart                int64     `json:"sequenceStart"`
	SequenceEnd                  int64     `json:"sequenceEnd"`
	Running                      bool      `json:"running"`
	IPCConnected                 bool      `json:"ipcConnected"`
	EventConnected               bool      `json:"eventConnected"`
	ReceiverReady                bool      `json:"receiverReady"`
	PersistedSequence            int64     `json:"persistedSequence"`
	CaptureBacklog               int64     `json:"captureBacklog"`
	FanoutBacklog                int64     `json:"fanoutBacklog"`
	FanoutDuplicateRisk          bool      `json:"fanoutDuplicateRisk"`
	CaptureQuarantinedGroups     int64     `json:"captureQuarantinedGroups"`
	CaptureQuarantinedBytes      int64     `json:"captureQuarantinedBytes"`
	CaptureSpoolUnavailableSince int64     `json:"captureSpoolUnavailableSince"`
	OverlayCursor                string    `json:"overlayCursor,omitempty"`
	RawCursor                    string    `json:"rawCursor,omitempty"`
	Recoverable                  bool      `json:"recoverable"`
	Action                       string    `json:"action,omitempty"`
	LastStartedAt                time.Time `json:"lastStartedAt"` // UTC
	LastSuccessAt                time.Time `json:"lastSuccessAt"` // UTC
	LastError                    string    `json:"lastError,omitempty"`
}

// SourceHealth reports the health and freshness of one source. Times are UTC.
type SourceHealth struct {
	ID            string        `json:"id"`
	SourceID      string        `json:"sourceId"`
	ProducerID    string        `json:"producerId"`
	Status        CollectStatus `json:"status"`
	SequenceStart int64         `json:"sequenceStart"`
	SequenceEnd   int64         `json:"sequenceEnd"`
	Recoverable   bool          `json:"recoverable"`
	Action        string        `json:"action,omitempty"`
	LastAttemptAt time.Time     `json:"lastAttemptAt"` // UTC
	LastSuccessAt time.Time     `json:"lastSuccessAt"` // UTC
	Discovered    int           `json:"discovered"`
	// CompletedCandidates 与 Discovered 同为「候选文件」单位,专供进度显示。
	// Imported/Deduplicated/Skipped 是事实条数(Claude 每页报 len(requests),
	// Codex 每文件报 1),混用会让进度显示成 16610/7110 这种越界值。
	CompletedCandidates int    `json:"completedCandidates"`
	Imported            int    `json:"imported"`
	Deduplicated        int    `json:"deduplicated"`
	Skipped             int    `json:"skipped"`
	LastError           string `json:"lastError,omitempty"`
}

// DataGap records a range that could not be recovered. Times are UTC.
type DataGap struct {
	ID            string    `json:"id"`
	SourceID      string    `json:"sourceId"`
	ProducerID    string    `json:"producerId"`
	SequenceStart int64     `json:"sequenceStart"`
	SequenceEnd   int64     `json:"sequenceEnd"`
	Recoverable   bool      `json:"recoverable"`
	Exact         bool      `json:"exact"`
	Action        string    `json:"action,omitempty"`
	From          time.Time `json:"from"` // UTC
	To            time.Time `json:"to"`   // UTC
	Reason        string    `json:"reason"`
	RecordedAt    time.Time `json:"recordedAt"` // UTC
}

// StorageHealth reports bounded storage metrics without exposing machine paths.
type StorageHealth struct {
	DatabaseBytes int64  `json:"databaseBytes"`
	BlobBytes     int64  `json:"blobBytes"`
	FTSBytes      int64  `json:"ftsBytes"`
	Location      string `json:"location"`
	Approximate   bool   `json:"approximate"`
	// LegacyDatabaseBytes 是已转换、等用户确认删除的旧用量库占用;0 表示没有。
	LegacyDatabaseBytes int64 `json:"legacyDatabaseBytes"`
	// LegacyDatabaseChanged 表示旧库在转换之后又被写过,里面可能有账本没有的记录,不能当备份删掉。
	LegacyDatabaseChanged bool `json:"legacyDatabaseChanged"`
}

// Health combines local agent, collector, storage, and irrecoverable-gap status.
type Health struct {
	ID      string         `json:"id"`
	Action  string         `json:"action,omitempty"`
	Agent   AgentHealth    `json:"agent"`
	Sources []SourceHealth `json:"sources"`
	Gaps    []DataGap      `json:"gaps"`
	Storage StorageHealth  `json:"storage"`
	// ScanProgress 是"进行中"的扫描快照:让新打开的页面不必等下一条节流事件
	// 就能恢复进度横幅。终态由 Sources(collector_health)承载,这里只有未完成的。
	ScanProgress []ScanProgressSnapshot `json:"scanProgress,omitempty"`
	// Scanning 是有没有扫描任务在跑或排队。列文件、预检时 ScanProgress 是空的,判断「扫完没有」得看这个;
	// 第一次扫描的两轮交接时它会有一瞬间是 false,要连着几次都是 false 才算扫完。
	Scanning    bool      `json:"scanning,omitempty"`
	GeneratedAt time.Time `json:"generatedAt"` // UTC
}

// QuickTallyRow 是快速通道的一行:单文件×模型×30 分钟桶的轻解析 token 计数。
// 完整管线消化该文件(checkpoint 落地)后,查询侧自动排除这些行。
type QuickTallyRow struct {
	Path             string    `json:"path"`
	SourceTool       string    `json:"sourceTool"`
	Model            string    `json:"model"`
	Project          string    `json:"project"`
	Terminal         string    `json:"terminal,omitempty"`
	BucketStart      time.Time `json:"bucketStart"` // UTC
	InputTokens      int64     `json:"inputTokens"`
	CacheReadTokens  int64     `json:"cacheReadTokens"`
	CacheWriteTokens int64     `json:"cacheWriteTokens"`
	OutputTokens     int64     `json:"outputTokens"`
	ReasoningTokens  int64     `json:"reasoningTokens"`
}

// ScanProgressSnapshot 单位与 CollectReport 一致:候选文件数。
type ScanProgressSnapshot struct {
	SourceID            string    `json:"sourceId"`
	Discovered          int       `json:"discovered"`
	CompletedCandidates int       `json:"completedCandidates"`
	PreparedCandidates  int       `json:"preparedCandidates,omitempty"`
	Imported            int       `json:"imported,omitempty"`
	PendingWork         bool      `json:"pendingWork,omitempty"`
	Phase               string    `json:"phase,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt"` // UTC
}
