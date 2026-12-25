package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

// inProcessUsageClient adapts the in-process usage runtime to the bridge's
// client contract. It is the same surface the IPC client exposed, minus the
// socket, the token file and the separate launchd process.
type inProcessUsageClient struct {
	holder *inProcessUsageRuntime
}

func newInProcessUsageClient(holder *inProcessUsageRuntime) *inProcessUsageClient {
	return &inProcessUsageClient{holder: holder}
}

// inProcessCall waits for the runtime, then forwards one operation. It keeps
// each method a single line instead of repeating the readiness dance 15 times.
func inProcessCall[T any](client *inProcessUsageClient, ctx context.Context,
	call func(agent.Service) (T, error),
) (T, error) {
	var zero T
	service, _, err := client.await(ctx)
	if err != nil {
		return zero, err
	}
	return call(service)
}

func (client *inProcessUsageClient) await(ctx context.Context) (agent.Service, *agent.InProcess, error) {
	runtime, err := client.holder.Await(ctx)
	if err != nil {
		// 复用既有的「agent 不可用」语义：桥接层据此优雅降级为断连健康态,
		// 而不是把原始错误抛到界面上。
		return nil, nil, &agent.UnavailableError{Cause: err}
	}
	return runtime.Service(), runtime, nil
}

func (client *inProcessUsageClient) GetDashboard(ctx context.Context, filter usage.DashboardFilter) (usage.Dashboard, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.Dashboard, error) {
		return service.GetDashboard(ctx, filter)
	})
}

func (client *inProcessUsageClient) ListDailyRecords(ctx context.Context, query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.ListDailyRecordsResult, error) {
		return service.ListDailyRecords(ctx, query)
	})
}

func (client *inProcessUsageClient) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.AnnualSummary, error) {
		return service.GetAnnualSummary(ctx, query)
	})
}

func (client *inProcessUsageClient) StopScan(ctx context.Context) (bool, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (bool, error) {
		return service.StopScan(ctx)
	})
}

func (client *inProcessUsageClient) ListSessions(ctx context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.ListSessionsResult, error) {
		return service.ListSessions(ctx, query)
	})
}

func (client *inProcessUsageClient) GetSession(ctx context.Context, id string) (usage.SessionDetail, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.SessionDetail, error) {
		return service.GetSession(ctx, id)
	})
}

func (client *inProcessUsageClient) ListRequests(ctx context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.ListRequestsResult, error) {
		return service.ListRequests(ctx, query)
	})
}

func (client *inProcessUsageClient) GetRequest(ctx context.Context, id string) (usage.RequestDetail, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.RequestDetail, error) {
		return service.GetRequest(ctx, id)
	})
}

func (client *inProcessUsageClient) GetArtifact(ctx context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.ArtifactContent, error) {
		return service.GetArtifact(ctx, query)
	})
}

func (client *inProcessUsageClient) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.SearchResults, error) {
		return service.Search(ctx, query)
	})
}

func (client *inProcessUsageClient) GetSettings(ctx context.Context) (usage.Settings, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.Settings, error) {
		return service.GetSettings(ctx)
	})
}

func (client *inProcessUsageClient) UpdateSettings(ctx context.Context, update usage.SettingsUpdate) (usage.Settings, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.Settings, error) {
		return service.UpdateSettings(ctx, update)
	})
}

func (client *inProcessUsageClient) RunScan(ctx context.Context, request usage.ScanRequest) (usageService.ScanSubmission, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usageService.ScanSubmission, error) {
		return service.RunScan(ctx, request)
	})
}

func (client *inProcessUsageClient) GetScanStatus(ctx context.Context, queueToken string) (usageService.ScanSubmission, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usageService.ScanSubmission, error) {
		return service.GetScanStatus(ctx, queueToken)
	})
}

func (client *inProcessUsageClient) Export(ctx context.Context, request usage.ExportRequest) (usage.ExportResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.ExportResult, error) {
		return service.Export(ctx, request)
	})
}

func (client *inProcessUsageClient) Delete(ctx context.Context, scope usage.DeleteScope) (usage.DeleteResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.DeleteResult, error) {
		return service.Delete(ctx, scope)
	})
}

func (client *inProcessUsageClient) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.LegacyDatabaseRemoval, error) {
		return service.RemoveLegacyDatabase(ctx)
	})
}

// GetHealth 在库里记的健康状态上补一项只有运行时知道的:扫描任务还在不在。
func (client *inProcessUsageClient) GetHealth(ctx context.Context) (usage.Health, error) {
	service, runtime, err := client.await(ctx)
	if err != nil {
		return usage.Health{}, err
	}
	health, err := service.GetHealth(ctx)
	health.Scanning = runtime.Scanning()
	return health, err
}

func (client *inProcessUsageClient) SetOTelEnabled(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.AgentControlResult, error) {
		return service.SetOTelEnabled(ctx, enabled)
	})
}

func (client *inProcessUsageClient) CheckPriceCatalogUpdate(ctx context.Context) (usage.CatalogUpdateResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.CatalogUpdateResult, error) {
		return service.CheckPriceCatalogUpdate(ctx)
	})
}

func (client *inProcessUsageClient) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.CommunityPriceUpdateResult, error) {
		return service.UpdateCommunityPrices(ctx)
	})
}

func (client *inProcessUsageClient) WatchUsageEvents(ctx context.Context, after string, wait time.Duration) (agent.EventBatch, error) {
	_, runtime, err := client.await(ctx)
	if err != nil {
		return agent.EventBatch{}, err
	}
	return runtime.WatchUsageEvents(ctx, after, wait)
}

// startInProcessUsageRuntime opens storage and starts collectors, scheduler and
// OTel inside the desktop process.
func startInProcessUsageRuntime(ctx context.Context) (*agent.InProcess, error) {
	config, owner, err := buildUsageRuntimeConfig(ctx, productionUsageAgentDependencies())
	if err != nil {
		return nil, err
	}
	runtime, err := agent.NewInProcess(config)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create in-process usage runtime: %w", err), owner.closeIfNeeded())
	}
	if err := runtime.Start(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("start in-process usage runtime: %w", err), owner.closeIfNeeded())
	}
	return runtime, nil
}
