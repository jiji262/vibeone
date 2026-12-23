// Package service exposes the local usage domain operations independently of
// SQLite, Wails, and the background-agent transport.
package service

import (
	"context"
	"errors"
	"io"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

var ErrSettingsConflict = errors.New("usage settings revision conflict")

type DashboardRepository interface {
	GetDashboard(context.Context, usage.DashboardFilter) (usage.Dashboard, error)
	ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error)
	GetAnnualSummary(context.Context, usage.AnnualSummaryQuery) (usage.AnnualSummary, error)
}

type SessionRepository interface {
	ListSessions(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error)
	GetSession(context.Context, string) (usage.SessionDetail, error)
}

type RequestRepository interface {
	ListRequests(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error)
	GetRequest(context.Context, string) (usage.RequestDetail, error)
}

type SearchRepository interface {
	Search(context.Context, usage.SearchQuery) (usage.SearchResults, error)
	UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error)
	CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error)
}

type MutationRepository interface {
	Export(context.Context, usage.ExportRequest, ExportOptions) (usage.ExportResult, error)
	Delete(context.Context, usage.DeleteRequest) (usage.DeleteResult, error)
	RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error)
}

// ExportOptions is an enforced repository boundary, not only response metadata.
// Implementations must stop encoding before writing more than MaxBytes.
type ExportOptions struct {
	MaxBytes int64
}

type HealthRepository interface {
	GetHealth(context.Context) (usage.Health, error)
}

type Repository interface {
	DashboardRepository
	SessionRepository
	RequestRepository
	SearchRepository
	MutationRepository
	HealthRepository
}

type ArtifactReader interface {
	Open(context.Context, string) (usage.Artifact, io.ReadCloser, error)
}

type SettingsSnapshot struct {
	Settings usage.Settings
	Revision uint64
	Exists   bool
}

type SettingsStore interface {
	Load(context.Context) (SettingsSnapshot, error)
	CompareAndSwap(context.Context, uint64, usage.Settings) error
}

type ScanSubmission struct {
	State      string            `json:"state"`
	QueueToken string            `json:"queueToken"`
	RunToken   string            `json:"runToken,omitempty"`
	Failed     bool              `json:"failed,omitempty"`
	Request    usage.ScanRequest `json:"request"`
}

type ScanController interface {
	Submit(context.Context, usage.ScanRequest) (ScanSubmission, error)
	Status(context.Context, string) (ScanSubmission, error)
	Stop(context.Context) (bool, error)
}

type PricingUpdater interface {
	Project(context.Context, pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error)
	Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error)
}

type AgentControl interface {
	SetEnabled(context.Context, bool) error
}

type OTelControl interface {
	SetEnabled(context.Context, bool) error
}

// CommunityPriceUpdater 是社区价格表「立即更新」的属主,与自动拉取、补价串行。
type CommunityPriceUpdater interface {
	UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)
}

type Config struct {
	// OnError 记录被 publicError 脱敏掉的真实原因；不设置则无诊断通道。
	OnError              ErrorObserver
	Repository           Repository
	ArtifactReader       ArtifactReader
	SettingsStore        SettingsStore
	ScanController       ScanController
	PricingUpdater       PricingUpdater
	AgentControl         AgentControl
	OTelControl          OTelControl
	CommunityPrices      CommunityPriceUpdater // 可选;为空时「立即更新」报不可用
	QueryTimeout         time.Duration
	MutationTimeout      time.Duration
	MaxConcurrentQueries int
	ArtifactReadLimit    int64
	MaxExportBytes       int64
	Now                  func() time.Time
}
