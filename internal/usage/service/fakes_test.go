package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type fakeRepository struct {
	annualFn        func(context.Context, usage.AnnualSummaryQuery) (usage.AnnualSummary, error)
	dashboardFn     func(context.Context, usage.DashboardFilter) (usage.Dashboard, error)
	sessionsFn      func(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error)
	sessionFn       func(context.Context, string) (usage.SessionDetail, error)
	requestsFn      func(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error)
	requestFn       func(context.Context, string) (usage.RequestDetail, error)
	searchFn        func(context.Context, usage.SearchQuery) (usage.SearchResults, error)
	exportFn        func(context.Context, usage.ExportRequest, ExportOptions) (usage.ExportResult, error)
	deleteFn        func(context.Context, usage.DeleteRequest) (usage.DeleteResult, error)
	removeLegacyFn  func(context.Context) (usage.LegacyDatabaseRemoval, error)
	healthFn        func(context.Context) (usage.Health, error)
	unknownModels   []pricing.UnknownModel
	communityModels []pricing.CommunityModelUsage
}

func (repo *fakeRepository) GetDashboard(ctx context.Context, filter usage.DashboardFilter) (usage.Dashboard, error) {
	return repo.dashboardFn(ctx, filter)
}
func (repo *fakeRepository) ListSessions(ctx context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return repo.sessionsFn(ctx, query)
}

func (repository *fakeRepository) ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return usage.ListDailyRecordsResult{}, nil
}
func (repo *fakeRepository) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return repo.annualFn(ctx, query)
}
func (repo *fakeRepository) GetSession(ctx context.Context, id string) (usage.SessionDetail, error) {
	return repo.sessionFn(ctx, id)
}
func (repo *fakeRepository) ListRequests(ctx context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return repo.requestsFn(ctx, query)
}
func (repo *fakeRepository) GetRequest(ctx context.Context, id string) (usage.RequestDetail, error) {
	return repo.requestFn(ctx, id)
}
func (repo *fakeRepository) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	return repo.searchFn(ctx, query)
}
func (repo *fakeRepository) Export(ctx context.Context, request usage.ExportRequest, options ExportOptions) (usage.ExportResult, error) {
	return repo.exportFn(ctx, request, options)
}
func (repo *fakeRepository) Delete(ctx context.Context, request usage.DeleteRequest) (usage.DeleteResult, error) {
	return repo.deleteFn(ctx, request)
}
func (repo *fakeRepository) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	return repo.removeLegacyFn(ctx)
}
func (repo *fakeRepository) GetHealth(ctx context.Context) (usage.Health, error) {
	return repo.healthFn(ctx)
}
func (repo *fakeRepository) UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error) {
	return append([]pricing.UnknownModel(nil), repo.unknownModels...), nil
}
func (repo *fakeRepository) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) {
	return append([]pricing.CommunityModelUsage(nil), repo.communityModels...), nil
}

func usableRepository() *fakeRepository {
	return &fakeRepository{
		dashboardFn: func(context.Context, usage.DashboardFilter) (usage.Dashboard, error) { return usage.Dashboard{}, nil },
		sessionsFn: func(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
			return usage.ListSessionsResult{}, nil
		},
		sessionFn: func(context.Context, string) (usage.SessionDetail, error) { return usage.SessionDetail{}, nil },
		requestsFn: func(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
			return usage.ListRequestsResult{}, nil
		},
		requestFn: func(context.Context, string) (usage.RequestDetail, error) { return usage.RequestDetail{}, nil },
		searchFn: func(context.Context, usage.SearchQuery) (usage.SearchResults, error) {
			return usage.SearchResults{}, nil
		},
		exportFn: func(context.Context, usage.ExportRequest, ExportOptions) (usage.ExportResult, error) {
			return usage.ExportResult{}, nil
		},
		deleteFn: func(context.Context, usage.DeleteRequest) (usage.DeleteResult, error) {
			return usage.DeleteResult{}, nil
		},
		healthFn: func(context.Context) (usage.Health, error) { return usage.Health{}, nil },
	}
}

type memorySettingsStore struct {
	mu        sync.Mutex
	settings  usage.Settings
	revision  uint64
	exists    bool
	conflicts int
}

func (store *memorySettingsStore) Load(context.Context) (SettingsSnapshot, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return SettingsSnapshot{Settings: cloneSettings(store.settings), Revision: store.revision, Exists: store.exists}, nil
}

func (store *memorySettingsStore) CompareAndSwap(_ context.Context, revision uint64, settings usage.Settings) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.conflicts > 0 {
		store.conflicts--
		store.revision++
		return ErrSettingsConflict
	}
	if revision != store.revision {
		return ErrSettingsConflict
	}
	store.settings, store.revision, store.exists = cloneSettings(settings), store.revision+1, true
	return nil
}

type fakeArtifactReader struct {
	artifact usage.Artifact
	content  []byte
	err      error
}

func (reader fakeArtifactReader) Open(context.Context, string) (usage.Artifact, io.ReadCloser, error) {
	if reader.err != nil {
		return usage.Artifact{}, nil, reader.err
	}
	return reader.artifact, io.NopCloser(bytes.NewReader(reader.content)), nil
}

type fakePricing struct {
	view       pricing.PricingSettingsView
	check      pricing.UpdateResult
	projectErr error
	checkErr   error
	input      pricing.SettingsProjectionInput
	projectFn  func(context.Context, pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error)
	checkFn    func(context.Context, pricing.CheckInput) (pricing.UpdateResult, error)
}

func (service *fakePricing) Project(ctx context.Context, input pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
	service.input = input
	if service.projectFn != nil {
		return service.projectFn(ctx, input)
	}
	return service.view, service.projectErr
}

func (service *fakePricing) Check(ctx context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	if service.checkFn != nil {
		return service.checkFn(ctx, input)
	}
	return service.check, service.checkErr
}

type fakeScanController struct {
	request usage.ScanRequest
	result  ScanSubmission
	err     error
}

func (controller *fakeScanController) Submit(_ context.Context, request usage.ScanRequest) (ScanSubmission, error) {
	controller.request = request
	return controller.result, controller.err
}

func (controller *fakeScanController) Status(context.Context, string) (ScanSubmission, error) {
	return controller.result, controller.err
}

func (controller *fakeScanController) Stop(context.Context) (bool, error) { return false, nil }

type fakeControl struct {
	mu     sync.Mutex
	values []bool
	err    error
	errors []error
	states []error
}

func (control *fakeControl) SetEnabled(ctx context.Context, enabled bool) error {
	control.mu.Lock()
	defer control.mu.Unlock()
	control.values = append(control.values, enabled)
	control.states = append(control.states, ctx.Err())
	if len(control.errors) > 0 {
		err := control.errors[0]
		control.errors = control.errors[1:]
		return err
	}
	return control.err
}

func testFilter() usage.DashboardFilter {
	return usage.DashboardFilter{
		FromUTC:  time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
		ToUTC:    time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC),
		Timezone: "UTC", PricingMode: usage.PricingModeSnapshot,
	}
}

func testServiceConfig() Config {
	now := func() time.Time { return time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC) }
	return Config{
		Repository: usableRepository(), ArtifactReader: fakeArtifactReader{},
		SettingsStore: &memorySettingsStore{}, ScanController: &fakeScanController{},
		PricingUpdater: &fakePricing{view: pricing.PricingSettingsView{CatalogVersion: "test-catalog", EffectiveAt: now()}}, AgentControl: &fakeControl{}, OTelControl: &fakeControl{},
		Now: now,
	}
}

var errFixture = errors.New("fixture")
