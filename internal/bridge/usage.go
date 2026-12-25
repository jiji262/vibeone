package bridge

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/client"
	"cursor/internal/logger"
	"cursor/internal/sharelink"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

const (
	defaultBridgeQueryTimeout    = 20 * time.Second
	defaultBridgeMutationTimeout = 34 * time.Second
	maxBridgeQueryTimeout        = 30 * time.Second
	maxBridgeMutationTimeout     = 35 * time.Second
)

// UsageAgentClient is the authenticated IPC boundary used by the desktop bridge.
type UsageAgentClient interface {
	GetDashboard(context.Context, usage.DashboardFilter) (usage.Dashboard, error)
	ListSessions(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error)
	ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error)
	GetAnnualSummary(context.Context, usage.AnnualSummaryQuery) (usage.AnnualSummary, error)
	StopScan(context.Context) (bool, error)
	GetSession(context.Context, string) (usage.SessionDetail, error)
	ListRequests(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error)
	GetRequest(context.Context, string) (usage.RequestDetail, error)
	GetArtifact(context.Context, usage.ArtifactQuery) (usage.ArtifactContent, error)
	Search(context.Context, usage.SearchQuery) (usage.SearchResults, error)
	GetSettings(context.Context) (usage.Settings, error)
	UpdateSettings(context.Context, usage.SettingsUpdate) (usage.Settings, error)
	RunScan(context.Context, usage.ScanRequest) (usageService.ScanSubmission, error)
	GetScanStatus(context.Context, string) (usageService.ScanSubmission, error)
	Export(context.Context, usage.ExportRequest) (usage.ExportResult, error)
	Delete(context.Context, usage.DeleteScope) (usage.DeleteResult, error)
	RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error)
	GetHealth(context.Context) (usage.Health, error)
	SetOTelEnabled(context.Context, bool) (usage.AgentControlResult, error)
	CheckPriceCatalogUpdate(context.Context) (usage.CatalogUpdateResult, error)
	UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)
	WatchUsageEvents(context.Context, string, time.Duration) (agent.EventBatch, error)
}

// UsageAgentControl changes local registration and restores owned overlays.
type UsageAgentControl interface {
	SetEnabled(context.Context, bool) error
}

var (
	_ UsageAgentClient  = (*agent.Client)(nil)
	_ UsageAgentControl = (*agent.Cleanup)(nil)
)

// Emitter is the small subset of Wails event delivery used by UsageService.
type Emitter interface {
	Emit(string, ...any) bool
}

// UsageServiceConfig provides desktop-owned dependencies without opening SQLite.
type UsageServiceConfig struct {
	Client          UsageAgentClient
	AgentControl    UsageAgentControl
	Emitter         Emitter
	Context         context.Context
	QueryTimeout    time.Duration
	MutationTimeout time.Duration
	Now             func() time.Time
	// SaveDialog 弹系统保存框并阻塞到用户关闭;为空时用应用自己的保存框。
	SaveDialog SaveDialogFunc
	// Share 管年度报告的临时链接;为空时自己建一个,随 Context 结束而关。
	Share AnnualSharer
}

// UsageService is the fixed Wails API for local usage data.
type UsageService struct {
	client          UsageAgentClient
	agentControl    UsageAgentControl
	parent          context.Context
	queryTimeout    time.Duration
	mutationTimeout time.Duration
	now             func() time.Time
	emitter         Emitter
	events          eventPumpOptions
	saveDialog      SaveDialogFunc
	share           AnnualSharer
}

// UsageUpdatedPayload is the registered Wails payload for usage:updated.
type UsageUpdatedPayload struct {
	Sessions        int    `json:"sessions,omitempty"`
	Requests        int    `json:"requests,omitempty"`
	Attempts        int    `json:"attempts,omitempty"`
	Events          int    `json:"events,omitempty"`
	Artifacts       int    `json:"artifacts,omitempty"`
	Observations    int    `json:"observations,omitempty"`
	LegacyDaily     int    `json:"legacyDaily,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Documents       int    `json:"documents,omitempty"`
	SessionsDeleted int64  `json:"sessionsDeleted,omitempty"`
	RequestsDeleted int64  `json:"requestsDeleted,omitempty"`
	EventCursor     string `json:"eventCursor"`
}

// UsageScanProgressPayload is the registered Wails payload for usage:scan-progress.
type UsageScanProgressPayload struct {
	SourceID     string              `json:"sourceID"`
	Status       usage.CollectStatus `json:"status"`
	Phase        string              `json:"phase"`
	Discovered   int                 `json:"discovered,omitempty"`
	Imported     int                 `json:"imported,omitempty"`
	Deduplicated int                 `json:"deduplicated,omitempty"`
	Skipped      int                 `json:"skipped,omitempty"`
	Completed    int                 `json:"completed"`
	Prepared     int                 `json:"prepared,omitempty"`
	Total        int                 `json:"total"`
	PendingWork  bool                `json:"pendingWork,omitempty"`
	EventCursor  string              `json:"eventCursor"`
}

// NewUsageService creates the bridge and starts its resumable event pump.
func NewUsageService(config UsageServiceConfig) (*UsageService, error) {
	return newUsageService(config, eventPumpOptions{})
}

func newUsageService(config UsageServiceConfig, events eventPumpOptions) (*UsageService, error) {
	if config.Client == nil || config.AgentControl == nil {
		return nil, fmt.Errorf("usage bridge dependencies are required")
	}
	applyUsageServiceDefaults(&config)
	service := &UsageService{
		client: config.Client, agentControl: config.AgentControl, emitter: config.Emitter,
		parent: config.Context, queryTimeout: config.QueryTimeout,
		mutationTimeout: config.MutationTimeout, now: config.Now,
		events: applyEventPumpDefaults(events), saveDialog: config.SaveDialog, share: config.Share,
	}
	if service.emitter != nil {
		go service.pumpUsageEvents()
	}
	return service, nil
}

func applyUsageServiceDefaults(config *UsageServiceConfig) {
	if config.Context == nil {
		config.Context = context.Background()
	}
	config.QueryTimeout = boundedDuration(config.QueryTimeout, defaultBridgeQueryTimeout, maxBridgeQueryTimeout)
	config.MutationTimeout = boundedDuration(config.MutationTimeout, defaultBridgeMutationTimeout, maxBridgeMutationTimeout)
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.SaveDialog == nil {
		config.SaveDialog = client.PromptSavePath
	}
	if config.Share == nil {
		config.Share = sharelink.NewManager(config.Context, logger.Errorf)
	}
}

func boundedDuration(value, fallback, maximum time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	if value > maximum {
		return maximum
	}
	return value
}

func bridgeCall[T any](service *UsageService, timeout time.Duration, operation func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(service.parent, timeout)
	defer cancel()
	return operation(ctx)
}

func (service *UsageService) GetUsageDashboard(filter usage.DashboardFilter) (usage.Dashboard, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.Dashboard, error) {
		return service.client.GetDashboard(ctx, filter)
	})
}

func (service *UsageService) StopUsageScan() (bool, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (bool, error) {
		return service.client.StopScan(ctx)
	})
}

func (service *UsageService) ListUsageDailyRecords(query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.ListDailyRecordsResult, error) {
		return service.client.ListDailyRecords(ctx, query)
	})
}

func (service *UsageService) ListUsageSessions(query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.ListSessionsResult, error) {
		return service.client.ListSessions(ctx, query)
	})
}

func (service *UsageService) GetUsageSession(id string) (usage.SessionDetail, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.SessionDetail, error) {
		return service.client.GetSession(ctx, id)
	})
}

func (service *UsageService) ListUsageRequests(query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.ListRequestsResult, error) {
		return service.client.ListRequests(ctx, query)
	})
}

func (service *UsageService) GetUsageRequest(id string) (usage.RequestDetail, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.RequestDetail, error) {
		return service.client.GetRequest(ctx, id)
	})
}

func (service *UsageService) GetUsageArtifact(query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.ArtifactContent, error) {
		return service.client.GetArtifact(ctx, query)
	})
}

func (service *UsageService) SearchUsage(query usage.SearchQuery) (usage.SearchResults, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.SearchResults, error) {
		return service.client.Search(ctx, query)
	})
}

func (service *UsageService) GetUsageSettings() (usage.Settings, error) {
	return bridgeCall(service, service.queryTimeout, service.client.GetSettings)
}

func (service *UsageService) UpdateUsageSettings(update usage.SettingsUpdate) (usage.Settings, error) {
	return bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (usage.Settings, error) {
		return service.client.UpdateSettings(ctx, update)
	})
}

func (service *UsageService) RunUsageScan(request usage.ScanRequest) (usageService.ScanSubmission, error) {
	return bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (usageService.ScanSubmission, error) {
		return service.client.RunScan(ctx, request)
	})
}

func (service *UsageService) GetUsageScanStatus(queueToken string) (usageService.ScanSubmission, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usageService.ScanSubmission, error) {
		return service.client.GetScanStatus(ctx, queueToken)
	})
}

func (service *UsageService) ExportUsage(request usage.ExportRequest) (usage.ExportResult, error) {
	return bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (usage.ExportResult, error) {
		return service.client.Export(ctx, request)
	})
}

func (service *UsageService) DeleteUsage(scope usage.DeleteScope) (usage.DeleteResult, error) {
	return bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (usage.DeleteResult, error) {
		return service.client.Delete(ctx, scope)
	})
}

// RemoveUsageLegacyDatabase 删除已转换的旧用量库(设置 › 用量的「删除旧库」)。
func (service *UsageService) RemoveUsageLegacyDatabase() (usage.LegacyDatabaseRemoval, error) {
	return bridgeCall(service, service.mutationTimeout, service.client.RemoveLegacyDatabase)
}

func (service *UsageService) GetUsageHealth() (usage.Health, error) {
	health, err := bridgeCall(service, service.queryTimeout, service.client.GetHealth)
	if errors.Is(err, agent.ErrUnavailable) ||
		(errors.Is(err, context.DeadlineExceeded) && service.parent.Err() == nil) {
		return disconnectedUsageHealth(service.now(), err), nil
	}
	return health, err
}

func (service *UsageService) SetUsageOTelEnabled(enabled bool) (usage.AgentControlResult, error) {
	return bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (usage.AgentControlResult, error) {
		return service.client.SetOTelEnabled(ctx, enabled)
	})
}

func (service *UsageService) CheckUsagePriceCatalogUpdate() (usage.CatalogUpdateResult, error) {
	return bridgeCall(service, service.mutationTimeout, service.client.CheckPriceCatalogUpdate)
}

// disconnectedUsageHealth 把真实病因带进 LastError。
//
// 只报一句「不可用」等于把线上问题变成不可诊断：用户看到空面板,
// 界面上唯一能读到的就是这条文案,里面没有原因就什么都回传不了。
func disconnectedUsageHealth(now time.Time, cause error) usage.Health {
	lastError, action := agent.ErrUnavailable.Error(), "reconnect"
	var unavailable *agent.UnavailableError
	if errors.As(cause, &unavailable) && unavailable.Cause != nil {
		lastError = unavailable.Error()
		if errors.Is(unavailable.Cause, agent.ErrConverting) {
			action = "converting"
		}
	}
	return usage.Health{
		ID: "local", Agent: usage.AgentHealth{
			ID: "vibeone-usage-agent", Recoverable: true, Action: action,
			LastError: lastError,
		},
		Sources: []usage.SourceHealth{}, Gaps: []usage.DataGap{}, GeneratedAt: now.UTC(),
	}
}

func parseBridgeCursor(value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 || strconv.FormatInt(parsed, 10) != value {
		return 0, fmt.Errorf("usage event cursor is invalid")
	}
	return parsed, nil
}

func bridgeCursorRelativePath() string { return bridgeUsageRelative(appdata.UsageBridgeCursorPath()) }
func bridgeCursorTempDir() string      { return bridgeUsageRelative(appdata.UsageTempRootPath()) }

func bridgeUsageRelative(path string) string {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return ""
	}
	return relative
}

func negativeUsagePayload(payload UsageUpdatedPayload) bool {
	return hasNegative([]int{payload.Sessions, payload.Requests, payload.Attempts, payload.Events,
		payload.Artifacts, payload.Observations, payload.LegacyDaily, payload.Documents}) ||
		payload.SessionsDeleted < 0 || payload.RequestsDeleted < 0
}
