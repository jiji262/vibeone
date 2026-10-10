package usage

import (
	"encoding/json"
	"fmt"
	"time"
)

// DashboardFilter is shared by dashboard, list, and export queries.
type DashboardFilter struct {
	FromUTC           time.Time      `json:"fromUTC"` // UTC
	ToUTC             time.Time      `json:"toUTC"`   // UTC
	Timezone          string         `json:"timezone"`
	PricingMode       PricingMode    `json:"pricingMode"`
	Tools             []string       `json:"tools,omitempty"`
	ProvenanceSources []string       `json:"provenanceSources,omitempty"`
	Models            []string       `json:"models,omitempty"`
	Projects          []string       `json:"projects,omitempty"`
	Devices           []string       `json:"devices,omitempty"`
	Terminals         []string       `json:"terminals,omitempty"`
	CaptureLevels     []CaptureLevel `json:"captureLevels,omitempty"`
}

// DashboardKPIs holds metrics shared by dashboard cards and aggregate buckets.
type DashboardKPIs struct {
	Sessions         int64      `json:"sessions"`
	Requests         int64      `json:"requests"`
	Attempts         int64      `json:"attempts"`
	ActiveSeconds    int64      `json:"activeSeconds"`
	TotalSeconds     int64      `json:"totalSeconds"`
	TokenUsage       TokenUsage `json:"tokenUsage"`
	TotalMessages    int64      `json:"totalMessages"`
	UserMessages     int64      `json:"userMessages"`
	Errors           int64      `json:"errors"`
	Retries          int64      `json:"retries"`
	P95LatencyMillis int64      `json:"p95LatencyMillis"`
}

// PriceCoverage states how much of a result has priced attempt evidence.
type PriceCoverage struct {
	PricedAttempts int64 `json:"pricedAttempts"`
	TotalAttempts  int64 `json:"totalAttempts"`
	PricedTokens   int64 `json:"pricedTokens"`
	TotalTokens    int64 `json:"totalTokens"`
	// ApproximateAttempts / ApproximateCostMicroUSD 是已定价部分里按社区价估算的调用数与金额,
	// 已含在 PricedAttempts 与已知费用里;界面据此写「其中 $Y 按社区价估算」。
	ApproximateAttempts     int64 `json:"approximateAttempts"`
	ApproximateCostMicroUSD int64 `json:"approximateCostMicroUsd"`
}

// UsageBucket is a versioned aggregate over a UTC range displayed in Timezone.
type UsageBucket struct {
	StartAt               time.Time     `json:"startAt"` // UTC
	EndAt                 time.Time     `json:"endAt"`   // UTC
	Timezone              string        `json:"timezone"`
	AggregationVersion    string        `json:"aggregationVersion"`
	Kpis                  DashboardKPIs `json:"kpis"`
	EstimatedCostMicroUSD *int64        `json:"estimatedCostMicroUsd,omitempty"`
	PriceCoverage         PriceCoverage `json:"priceCoverage"`
}

// HeatmapCell is one timezone-aware activity cell.
type HeatmapCell struct {
	StartAt               time.Time     `json:"startAt"` // UTC
	EndAt                 time.Time     `json:"endAt"`   // UTC
	Timezone              string        `json:"timezone"`
	AggregationVersion    string        `json:"aggregationVersion"`
	Hour                  int           `json:"hour"`
	Kpis                  DashboardKPIs `json:"kpis"`
	EstimatedCostMicroUSD *int64        `json:"estimatedCostMicroUsd,omitempty"`
	PriceCoverage         PriceCoverage `json:"priceCoverage"`
}

// Ranking is one dimension/key aggregate in the dashboard.
type Ranking struct {
	Dimension             string        `json:"dimension"`
	Key                   string        `json:"key"`
	Kpis                  DashboardKPIs `json:"kpis"`
	EstimatedCostMicroUSD *int64        `json:"estimatedCostMicroUsd,omitempty"`
	PriceCoverage         PriceCoverage `json:"priceCoverage"`
}

// KPI is one frontend-safe dashboard metric card.
type KPI struct {
	Key   string   `json:"key"`
	Value float64  `json:"value"`
	Delta *float64 `json:"delta,omitempty"`
	Known bool     `json:"known"`
}

// Dashboard is the complete timezone-aware overview response.
type Dashboard struct {
	Filter                DashboardFilter `json:"filter"`
	Kpis                  []KPI           `json:"kpis"`
	Totals                DashboardKPIs   `json:"totals"`
	EstimatedCostMicroUSD *int64          `json:"estimatedCostMicroUsd,omitempty"`
	// KnownCostMicroUSD is the exact subtotal of priced attempts. It equals
	// EstimatedCostMicroUSD when coverage is complete and remains useful as a
	// disclosed lower bound when custom or unknown models are not priced.
	KnownCostMicroUSD   int64         `json:"knownCostMicroUsd"`
	PriceCoverage       PriceCoverage `json:"priceCoverage"`
	DailyBuckets        []UsageBucket `json:"dailyBuckets"`
	ThirtyMinuteBuckets []UsageBucket `json:"thirtyMinuteBuckets"`
	Heatmap             []HeatmapCell `json:"heatmap"`
	Rankings            []Ranking     `json:"rankings"`
	Health              Health        `json:"health"`
	GeneratedAt         time.Time     `json:"generatedAt"` // UTC
}

// ListSessionsQuery provides stable cursor pagination for sessions.
type ListSessionsQuery struct {
	Filter             DashboardFilter `json:"filter"`
	Cursor             string          `json:"cursor,omitempty"`
	Limit              int             `json:"limit,omitempty"`
	AggregationVersion string          `json:"aggregationVersion,omitempty"`
}

// ListRequestsQuery provides stable cursor pagination for logical requests.
type ListRequestsQuery struct {
	Filter             DashboardFilter `json:"filter"`
	SessionID          string          `json:"sessionId,omitempty"`
	Cursor             string          `json:"cursor,omitempty"`
	Limit              int             `json:"limit,omitempty"`
	AggregationVersion string          `json:"aggregationVersion,omitempty"`
}

// ListSessionsResult is one stable page of list-safe session projections.
type ListSessionsResult struct {
	Items      []SessionSummary `json:"items"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

// ListRequestsResult is one stable page of list-safe request projections.
type ListRequestsResult struct {
	Items      []RequestSummary `json:"items"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

// ListDailyRecordsQuery pages the day × dimension-combination usage ledger.
type ListDailyRecordsQuery struct {
	Filter             DashboardFilter `json:"filter"`
	Cursor             string          `json:"cursor,omitempty"`
	Limit              int             `json:"limit,omitempty"`
	AggregationVersion string          `json:"aggregationVersion,omitempty"`
}

// DailyUsageRecord is one day of one (tool, model, project, terminal) combination.
// Input 只含非缓存输入,Cache 是全部缓存分量,与 vibe-usage 的表列口径一致
// (KPI 卡的「输入 Token」则把缓存并进输入,两者刻意不同)。
type DailyUsageRecord struct {
	Date                  string `json:"date"` // 本地时区日,YYYY-MM-DD
	SourceTool            string `json:"sourceTool"`
	Model                 string `json:"model"`
	Project               string `json:"project,omitempty"`
	Terminal              string `json:"terminal,omitempty"`
	InputTokens           int64  `json:"inputTokens"`
	OutputTokens          int64  `json:"outputTokens"`
	CacheTokens           int64  `json:"cacheTokens"`
	EstimatedCostMicroUSD *int64 `json:"estimatedCostMicroUsd,omitempty"`
}

// ListDailyRecordsResult is one stable page plus the exact total for the pager.
type ListDailyRecordsResult struct {
	Items      []DailyUsageRecord `json:"items"`
	NextCursor string             `json:"nextCursor,omitempty"`
	Total      int                `json:"total"`
}

// SearchQuery searches indexed local usage evidence within a shared filter.
type SearchQuery struct {
	Filter DashboardFilter `json:"filter"`
	Text   string          `json:"text"`
	Cursor string          `json:"cursor,omitempty"`
	Limit  int             `json:"limit,omitempty"`
}

// SearchResult identifies a matched fact and indexed field.
type SearchResult struct {
	EntityType string `json:"entityType"`
	EntityID   string `json:"entityId"`
	Field      string `json:"field"`
	Snippet    string `json:"snippet"`
}

// SearchResults is one stable page of local full-text matches.
type SearchResults struct {
	Items      []SearchResult `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

// ExportRequest asks the agent to write a local export for a shared filter.
type ExportRequest struct {
	Filter DashboardFilter `json:"filter"`
	Format string          `json:"format"`
}

// ExportResult describes the export artifact generated locally. CreatedAt is UTC.
type ExportResult struct {
	Artifact  Artifact  `json:"artifact"`
	CreatedAt time.Time `json:"createdAt"` // UTC
}

// DeleteScope selects facts for irreversible local removal. Identities are the
// canonical, targeted deletion source; Filter only narrows its presentation.
type DeleteScope struct {
	Identities []string        `json:"identities"`
	Filter     DashboardFilter `json:"filter"`
}

// DeleteRequest requests deletion and tombstoning of selected local facts.
type DeleteRequest struct {
	Scope DeleteScope `json:"scope"`
}

// DeleteResult reports committed local deletion. MaintenancePending means facts
// and tombstones committed, but derived-cache or blob cleanup needs a retry.
type DeleteResult struct {
	SessionsDeleted    int64     `json:"sessionsDeleted"`
	RequestsDeleted    int64     `json:"requestsDeleted"`
	DeletedAt          time.Time `json:"deletedAt"` // UTC
	MaintenancePending bool      `json:"maintenancePending"`
	MaintenanceAction  string    `json:"maintenanceAction,omitempty"`
}

// AgentControlResult reports a persisted agent or OTel enablement change.
type AgentControlResult struct {
	Enabled   bool      `json:"enabled"`
	ChangedAt time.Time `json:"changedAt"` // UTC
}

// CatalogUpdateResult reports a local price-catalog update check. CheckedAt is UTC.
type CatalogUpdateResult struct {
	CheckedAt time.Time `json:"checkedAt"` // UTC
	Updated   bool      `json:"updated"`
	Version   string    `json:"version,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// PricingMode selects frozen or current official prices.
type PricingMode string

const (
	PricingModeSnapshot PricingMode = "snapshot"
	PricingModeCurrent  PricingMode = "current"
)

// ScanMode selects a routine collection scan or FTS rebuild.
type ScanMode string

const (
	ScanModeScan         ScanMode = "scan"
	ScanModeRebuildIndex ScanMode = "rebuild_index"
)

// ScanRequest is the typed scan/rebuild control message.
type ScanRequest struct {
	SourceIDs []string `json:"sourceIDs"`
	Mode      ScanMode `json:"mode"`
}

// MarshalJSON keeps the wire symmetric with UnmarshalJSON, which requires
// sourceIDs to be present. Producers copy the slice with
// append([]string(nil), ...), so an all-sources scan carries a nil slice that
// would otherwise encode as null and be rejected on the way back.
func (request ScanRequest) MarshalJSON() ([]byte, error) {
	sources := request.SourceIDs
	if sources == nil {
		sources = []string{}
	}
	return json.Marshal(struct {
		SourceIDs []string `json:"sourceIDs"`
		Mode      ScanMode `json:"mode"`
	}{SourceIDs: sources, Mode: request.Mode})
}

// ValidateScanRequest rejects unsupported scan modes.
func ValidateScanRequest(request ScanRequest) error {
	if request.Mode != ScanModeScan && request.Mode != ScanModeRebuildIndex {
		return fmt.Errorf("invalid scan mode %q", request.Mode)
	}
	for _, sourceID := range request.SourceIDs {
		if sourceID != SourceClaude && sourceID != SourceCodex {
			return fmt.Errorf("invalid scan source %q", sourceID)
		}
	}
	return nil
}
