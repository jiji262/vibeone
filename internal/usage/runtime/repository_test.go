package runtime

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

func TestRepositoryInjectsCurrentPriceProjector(t *testing.T) {
	backend := &repositoryStub{}
	projector := &priceProjectorStub{}
	repository, err := NewRepository(backend, projector)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	filter := usage.DashboardFilter{Timezone: "UTC"}
	if _, err := repository.GetDashboard(ctx, filter); err != nil {
		t.Fatal(err)
	}
	if backend.dashboardOptions.PriceProjector != projector {
		t.Fatal("dashboard did not receive current price projector")
	}
	if _, err := repository.ListSessions(ctx, usage.ListSessionsQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetSession(ctx, "session"); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ListRequests(ctx, usage.ListRequestsQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.GetRequest(ctx, "request"); err != nil {
		t.Fatal(err)
	}
	if backend.projectorCalls != 4 {
		t.Fatalf("projector calls = %d, want 4", backend.projectorCalls)
	}
	if summary, err := repository.GetAnnualSummary(ctx, usage.AnnualSummaryQuery{Year: 2026}); err != nil || summary.Year != 2026 {
		t.Fatalf("annual summary = %#v, %v", summary, err)
	}
}

func TestRepositoryMapsExportLimitAndDefaultDeleteHooks(t *testing.T) {
	backend := &repositoryStub{}
	repository, err := NewRepository(backend, &priceProjectorStub{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repository.Export(context.Background(), usage.ExportRequest{Format: "json"}, usageService.ExportOptions{MaxBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if backend.exportOptions.MaxBytes != 4096 {
		t.Fatalf("export max bytes = %d", backend.exportOptions.MaxBytes)
	}
	_, err = repository.Delete(context.Background(), usage.DeleteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if backend.deleteOptions.GarbageCollect != nil || backend.deleteOptions.Rebuild != nil {
		t.Fatal("runtime replaced store default delete hooks")
	}
}

func TestRepositoryRejectsMissingDependenciesAndCanceledCalls(t *testing.T) {
	if _, err := NewRepository(nil, &priceProjectorStub{}); err == nil {
		t.Fatal("NewRepository(nil, projector) succeeded")
	}
	if _, err := NewRepository(&repositoryStub{}, nil); err == nil {
		t.Fatal("NewRepository(store, nil) succeeded")
	}
	backend := &repositoryStub{}
	repository, _ := NewRepository(backend, &priceProjectorStub{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := repository.GetHealth(ctx)
	if !errors.Is(err, context.Canceled) || backend.healthCalls != 0 {
		t.Fatalf("GetHealth() error=%v calls=%d", err, backend.healthCalls)
	}
}

type repositoryStub struct {
	dashboardOptions store.QueryOptions
	exportOptions    store.ExportOptions
	deleteOptions    store.DeleteOptions
	projectorCalls   int
	healthCalls      int
}

func (stub *repositoryStub) GetDashboard(_ context.Context, _ usage.DashboardFilter, options store.QueryOptions) (usage.Dashboard, error) {
	stub.dashboardOptions = options
	return usage.Dashboard{}, nil
}

func (stub *repositoryStub) ListSessions(context.Context, usage.ListSessionsQuery, store.PriceProjector) (usage.ListSessionsResult, error) {
	stub.projectorCalls++
	return usage.ListSessionsResult{}, nil
}

func (stub *repositoryStub) ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return usage.ListDailyRecordsResult{}, nil
}

func (stub *repositoryStub) GetAnnualSummary(_ context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return usage.AnnualSummary{Year: query.Year}, nil
}

func (stub *repositoryStub) GetSession(context.Context, string, store.PriceProjector) (usage.SessionDetail, error) {
	stub.projectorCalls++
	return usage.SessionDetail{}, nil
}

func (stub *repositoryStub) ListRequests(context.Context, usage.ListRequestsQuery, store.PriceProjector) (usage.ListRequestsResult, error) {
	stub.projectorCalls++
	return usage.ListRequestsResult{}, nil
}

func (stub *repositoryStub) GetRequest(context.Context, string, store.PriceProjector) (usage.RequestDetail, error) {
	stub.projectorCalls++
	return usage.RequestDetail{}, nil
}

func (stub *repositoryStub) Search(context.Context, usage.SearchQuery) (usage.SearchResults, error) {
	return usage.SearchResults{}, nil
}

func (stub *repositoryStub) UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error) {
	return []pricing.UnknownModel{}, nil
}

func (stub *repositoryStub) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) {
	return nil, nil
}

func (stub *repositoryStub) Export(_ context.Context, _ usage.ExportRequest, options store.ExportOptions) (usage.ExportResult, error) {
	stub.exportOptions = options
	return usage.ExportResult{}, nil
}

func (stub *repositoryStub) Delete(_ context.Context, _ usage.DeleteRequest, options store.DeleteOptions) (usage.DeleteResult, error) {
	stub.deleteOptions = options
	return usage.DeleteResult{}, nil
}

func (stub *repositoryStub) RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error) {
	return usage.LegacyDatabaseRemoval{}, nil
}

func (stub *repositoryStub) GetHealth(context.Context) (usage.Health, error) {
	stub.healthCalls++
	return usage.Health{}, nil
}

type priceProjectorStub struct{}

func (*priceProjectorStub) ProjectAttempt(context.Context, usage.NetworkAttempt) (*int64, bool, error) {
	return nil, false, nil
}
