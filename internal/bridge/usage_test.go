package bridge

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

type bridgeClientStub struct {
	dashboardContext chan context.Context
	healthError      error
	setAgentCalls    int
	watch            func(context.Context, string, time.Duration) (agent.EventBatch, error)
	artifactQuery    usage.ArtifactQuery
}

func (stub *bridgeClientStub) GetDashboard(ctx context.Context, _ usage.DashboardFilter) (usage.Dashboard, error) {
	if stub.dashboardContext != nil {
		stub.dashboardContext <- ctx
	}
	return usage.Dashboard{}, nil
}
func (*bridgeClientStub) ListSessions(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return usage.ListSessionsResult{}, nil
}

func (stub *bridgeClientStub) ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return usage.ListDailyRecordsResult{}, nil
}

func (stub *bridgeClientStub) GetAnnualSummary(_ context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return usage.AnnualSummary{Year: query.Year, Timezone: query.Timezone}, nil
}

func (stub *bridgeClientStub) StopScan(context.Context) (bool, error) { return false, nil }
func (*bridgeClientStub) GetSession(context.Context, string) (usage.SessionDetail, error) {
	return usage.SessionDetail{}, nil
}
func (*bridgeClientStub) ListRequests(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return usage.ListRequestsResult{}, nil
}
func (*bridgeClientStub) GetRequest(context.Context, string) (usage.RequestDetail, error) {
	return usage.RequestDetail{}, nil
}
func (stub *bridgeClientStub) GetArtifact(_ context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	stub.artifactQuery = query
	return usage.ArtifactContent{Offset: query.Offset}, nil
}

func TestUsageBridgeForwardsTypedArtifactQuery(t *testing.T) {
	client := &bridgeClientStub{}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{})
	query := usage.ArtifactQuery{ID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Offset: 8, Limit: 1024}
	page, err := service.GetUsageArtifact(query)
	if err != nil || client.artifactQuery != query || page.Offset != query.Offset {
		t.Fatalf("artifact page/query = %#v/%#v err=%v", page, client.artifactQuery, err)
	}
}
func (*bridgeClientStub) Search(context.Context, usage.SearchQuery) (usage.SearchResults, error) {
	return usage.SearchResults{}, nil
}
func (*bridgeClientStub) GetSettings(context.Context) (usage.Settings, error) {
	return usage.Settings{}, nil
}
func (*bridgeClientStub) UpdateSettings(context.Context, usage.SettingsUpdate) (usage.Settings, error) {
	return usage.Settings{}, nil
}
func (*bridgeClientStub) RunScan(context.Context, usage.ScanRequest) (usageService.ScanSubmission, error) {
	return usageService.ScanSubmission{}, nil
}
func (*bridgeClientStub) GetScanStatus(_ context.Context, queueToken string) (usageService.ScanSubmission, error) {
	return usageService.ScanSubmission{State: "running", QueueToken: queueToken}, nil
}
func (*bridgeClientStub) Export(context.Context, usage.ExportRequest) (usage.ExportResult, error) {
	return usage.ExportResult{}, nil
}
func (*bridgeClientStub) Delete(context.Context, usage.DeleteScope) (usage.DeleteResult, error) {
	return usage.DeleteResult{}, nil
}
func (*bridgeClientStub) RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error) {
	return usage.LegacyDatabaseRemoval{FreedBytes: 7}, nil
}
func (stub *bridgeClientStub) GetHealth(context.Context) (usage.Health, error) {
	return usage.Health{}, stub.healthError
}
func (stub *bridgeClientStub) SetAgentEnabled(context.Context, bool) (usage.AgentControlResult, error) {
	stub.setAgentCalls++
	return usage.AgentControlResult{}, nil
}
func (*bridgeClientStub) SetOTelEnabled(_ context.Context, enabled bool) (usage.AgentControlResult, error) {
	return usage.AgentControlResult{Enabled: enabled}, nil
}
func (*bridgeClientStub) CheckPriceCatalogUpdate(context.Context) (usage.CatalogUpdateResult, error) {
	return usage.CatalogUpdateResult{}, nil
}
func (*bridgeClientStub) UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error) {
	return usage.CommunityPriceUpdateResult{Updated: true}, nil
}
func (stub *bridgeClientStub) WatchUsageEvents(ctx context.Context, after string, wait time.Duration) (agent.EventBatch, error) {
	if stub.watch != nil {
		return stub.watch(ctx, after, wait)
	}
	<-ctx.Done()
	return agent.EventBatch{}, ctx.Err()
}

type agentControlStub struct {
	calls    []bool
	deadline bool
	err      error
}

func (stub *agentControlStub) SetEnabled(ctx context.Context, enabled bool) error {
	_, stub.deadline = ctx.Deadline()
	stub.calls = append(stub.calls, enabled)
	return stub.err
}

func newBridgeForTest(t *testing.T, client UsageAgentClient, control UsageAgentControl, options UsageServiceConfig) *UsageService {
	t.Helper()
	options.Client, options.AgentControl = client, control
	service, err := NewUsageService(options)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestUsageServiceExportsExactlyTwentyEightMethods(t *testing.T) {
	typeOf := reflect.TypeOf((*UsageService)(nil))
	methods := make([]string, 0, typeOf.NumMethod())
	for index := 0; index < typeOf.NumMethod(); index++ {
		methods = append(methods, typeOf.Method(index).Name)
	}
	sort.Strings(methods)
	want := []string{
		"CheckUsagePriceCatalogUpdate", "DeleteUsage", "ExportUsage", "GetUsageAnnualShare", "GetUsageAnnualSummary", "GetUsageArtifact",
		"GetUsageCommunityPriceNotice", "GetUsageDashboard", "GetUsageHealth", "GetUsageRequest", "GetUsageScanStatus", "GetUsageSession",
		"GetUsageSettings", "ListUsageDailyRecords", "ListUsageRequests", "ListUsageSessions", "RunUsageScan",
		"RemoveUsageLegacyDatabase", "SaveUsageAnnualFile", "SaveUsageExport", "SearchUsage", "SetUsageAgentEnabled", "ShareUsageAnnualReport",
		"StopUsageAnnualShare", "StopUsageScan", "SetUsageOTelEnabled",
		"UpdateUsageCommunityPrices", "UpdateUsageSettings",
	}
	sort.Strings(want)
	if !reflect.DeepEqual(methods, want) {
		t.Fatalf("public methods = %v, want %v", methods, want)
	}
}

func TestUsageBridgeUsesBoundedContextsAndLocalAgentControl(t *testing.T) {
	client := &bridgeClientStub{dashboardContext: make(chan context.Context, 1)}
	control := &agentControlStub{}
	service := newBridgeForTest(t, client, control, UsageServiceConfig{QueryTimeout: 100 * time.Millisecond})
	if _, err := service.GetUsageDashboard(usage.DashboardFilter{}); err != nil {
		t.Fatal(err)
	}
	ctx := <-client.dashboardContext
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 100*time.Millisecond {
		t.Fatalf("query context deadline = %v, ok=%v", deadline, ok)
	}
	// false 路径(关闭并卸载后台采集器)保持旧行为:本地控制恰好调用一次且带预算。
	result, err := service.SetUsageAgentEnabled(false)
	if err != nil || result.Enabled || len(control.calls) != 1 || control.calls[0] || !control.deadline {
		t.Fatalf("local uninstall result=%#v calls=%v deadline=%v err=%v", result, control.calls, control.deadline, err)
	}
	if client.setAgentCalls != 0 {
		t.Fatalf("agent IPC SetAgentEnabled called %d times", client.setAgentCalls)
	}
}

// 后台采集器(launchd agent)已退役,用量改在桌面进程内采集。true 路径会经 Cleanup 调
// installer.Install 把它装回来,所以必须在 bridge 入口直接拒绝,一次本地控制都不能发生。
func TestSetUsageAgentEnabledTrueRejectedNeverInstalls(t *testing.T) {
	client := &bridgeClientStub{}
	control := &agentControlStub{}
	service := newBridgeForTest(t, client, control, UsageServiceConfig{})
	result, err := service.SetUsageAgentEnabled(true)
	if err == nil || !strings.Contains(err.Error(), "已退役") {
		t.Fatalf("SetUsageAgentEnabled(true) err=%v, want 已退役", err)
	}
	if len(control.calls) != 0 || client.setAgentCalls != 0 {
		t.Fatalf("退役的采集器被装回: control calls=%v ipc calls=%d", control.calls, client.setAgentCalls)
	}
	if result != (usage.AgentControlResult{}) {
		t.Fatalf("被拒时不应返回结果: %#v", result)
	}
}

func TestUsageBridgeReturnsDisconnectedHealth(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.FixedZone("local", 8*60*60))
	client := &bridgeClientStub{healthError: agent.ErrUnavailable}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{Now: func() time.Time { return now }})
	health, err := service.GetUsageHealth()
	if err != nil {
		t.Fatal(err)
	}
	if health.Agent.IPCConnected || health.Agent.Running || !health.Agent.Recoverable {
		t.Fatalf("disconnected health = %#v", health.Agent)
	}
	if health.GeneratedAt != now.UTC() || !errors.Is(client.healthError, agent.ErrUnavailable) {
		t.Fatalf("generatedAt = %v, want %v", health.GeneratedAt, now.UTC())
	}
}

func TestUsageBridgeMapsActiveIPCTimeoutToDisconnectedHealth(t *testing.T) {
	client := &bridgeClientStub{healthError: context.DeadlineExceeded}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{})
	health, err := service.GetUsageHealth()
	if err != nil || health.Agent.IPCConnected || health.Agent.Running {
		t.Fatalf("timed-out health = %#v, err=%v", health.Agent, err)
	}
}

// 运行时启动失败时,病因必须随健康态一起送到界面。只报一句「不可用」,
// 用户面板空白却拿不出任何可回传的线索——线上问题直接变成不可诊断。
func TestUsageBridgeCarriesStartFailureCauseIntoHealth(t *testing.T) {
	cause := errors.New("open usage store: database disk image is malformed")
	client := &bridgeClientStub{healthError: &agent.UnavailableError{Cause: cause}}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{})
	health, err := service.GetUsageHealth()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(health.Agent.LastError, cause.Error()) {
		t.Fatalf("健康态丢掉了启动失败原因: LastError=%q", health.Agent.LastError)
	}
}

// 转换旧用量库不是故障:界面按 action 显示「正在转换」,不能只靠错误文案去猜。
func TestUsageBridgeMarksConversionInHealth(t *testing.T) {
	client := &bridgeClientStub{healthError: &agent.UnavailableError{Cause: agent.ErrConverting}}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{})
	health, err := service.GetUsageHealth()
	if err != nil || health.Agent.Action != "converting" {
		t.Fatalf("health during conversion = %#v, %v", health.Agent, err)
	}
}

// 没有具体病因时保持原样，不能凭空拼出一句带冒号的空原因。
func TestUsageBridgeKeepsGenericHealthErrorWithoutCause(t *testing.T) {
	client := &bridgeClientStub{healthError: agent.ErrUnavailable}
	service := newBridgeForTest(t, client, &agentControlStub{}, UsageServiceConfig{})
	health, err := service.GetUsageHealth()
	if err != nil {
		t.Fatal(err)
	}
	if health.Agent.LastError != agent.ErrUnavailable.Error() {
		t.Fatalf("无病因时不应改写文案: %q", health.Agent.LastError)
	}
}

func TestRemoveUsageLegacyDatabaseForwardsToAgent(t *testing.T) {
	service := newBridgeForTest(t, &bridgeClientStub{}, &agentControlStub{}, UsageServiceConfig{})
	if removal, err := service.RemoveUsageLegacyDatabase(); err != nil || removal.FreedBytes != 7 {
		t.Fatalf("bridge removal = %#v, %v", removal, err)
	}
}

func TestUpdateUsageCommunityPricesForwardsToAgent(t *testing.T) {
	service := newBridgeForTest(t, &bridgeClientStub{}, &agentControlStub{}, UsageServiceConfig{})
	result, err := service.UpdateUsageCommunityPrices()
	if err != nil || !result.Updated {
		t.Fatalf("bridge community update = %#v, %v", result, err)
	}
}
