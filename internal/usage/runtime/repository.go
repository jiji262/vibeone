package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

type StoreRepository interface {
	GetDashboard(context.Context, usage.DashboardFilter, store.QueryOptions) (usage.Dashboard, error)
	ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error)
	GetAnnualSummary(context.Context, usage.AnnualSummaryQuery) (usage.AnnualSummary, error)
	ListSessions(context.Context, usage.ListSessionsQuery, store.PriceProjector) (usage.ListSessionsResult, error)
	GetSession(context.Context, string, store.PriceProjector) (usage.SessionDetail, error)
	ListRequests(context.Context, usage.ListRequestsQuery, store.PriceProjector) (usage.ListRequestsResult, error)
	GetRequest(context.Context, string, store.PriceProjector) (usage.RequestDetail, error)
	Search(context.Context, usage.SearchQuery) (usage.SearchResults, error)
	UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error)
	CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error)
	Export(context.Context, usage.ExportRequest, store.ExportOptions) (usage.ExportResult, error)
	Delete(context.Context, usage.DeleteRequest, store.DeleteOptions) (usage.DeleteResult, error)
	RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error)
	GetHealth(context.Context) (usage.Health, error)
}

type Repository struct {
	store     StoreRepository
	projector store.PriceProjector
}

func NewRepository(repository StoreRepository, projector store.PriceProjector) (*Repository, error) {
	if repository == nil || projector == nil {
		return nil, errors.New("usage repository dependencies are required")
	}
	return &Repository{store: repository, projector: projector}, nil
}

func (repository *Repository) GetDashboard(ctx context.Context, filter usage.DashboardFilter) (usage.Dashboard, error) {
	if err := contextError(ctx); err != nil {
		return usage.Dashboard{}, err
	}
	return repository.store.GetDashboard(ctx, filter, store.QueryOptions{PriceProjector: repository.projector})
}

func (repository *Repository) ListDailyRecords(ctx context.Context, query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	if err := contextError(ctx); err != nil {
		return usage.ListDailyRecordsResult{}, err
	}
	return repository.store.ListDailyRecords(ctx, query)
}

func (repository *Repository) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	if err := contextError(ctx); err != nil {
		return usage.AnnualSummary{}, err
	}
	return repository.store.GetAnnualSummary(ctx, query)
}

func (repository *Repository) ListSessions(ctx context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	if err := contextError(ctx); err != nil {
		return usage.ListSessionsResult{}, err
	}
	return repository.store.ListSessions(ctx, query, repository.projector)
}

func (repository *Repository) GetSession(ctx context.Context, id string) (usage.SessionDetail, error) {
	if err := contextError(ctx); err != nil {
		return usage.SessionDetail{}, err
	}
	return repository.store.GetSession(ctx, id, repository.projector)
}

func (repository *Repository) ListRequests(ctx context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	if err := contextError(ctx); err != nil {
		return usage.ListRequestsResult{}, err
	}
	return repository.store.ListRequests(ctx, query, repository.projector)
}

func (repository *Repository) GetRequest(ctx context.Context, id string) (usage.RequestDetail, error) {
	if err := contextError(ctx); err != nil {
		return usage.RequestDetail{}, err
	}
	return repository.store.GetRequest(ctx, id, repository.projector)
}

func (repository *Repository) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	if err := contextError(ctx); err != nil {
		return usage.SearchResults{}, err
	}
	return repository.store.Search(ctx, query)
}

func (repository *Repository) UnknownPricingModels(ctx context.Context) ([]pricing.UnknownModel, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	return repository.store.UnknownPricingModels(ctx)
}

func (repository *Repository) CommunityPricedModels(ctx context.Context) ([]pricing.CommunityModelUsage, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	return repository.store.CommunityPricedModels(ctx)
}

func (repository *Repository) Export(ctx context.Context, request usage.ExportRequest, options usageService.ExportOptions) (usage.ExportResult, error) {
	if err := contextError(ctx); err != nil {
		return usage.ExportResult{}, err
	}
	return repository.store.Export(ctx, request, store.ExportOptions{MaxBytes: options.MaxBytes})
}

func (repository *Repository) Delete(ctx context.Context, request usage.DeleteRequest) (usage.DeleteResult, error) {
	if err := contextError(ctx); err != nil {
		return usage.DeleteResult{}, err
	}
	return repository.store.Delete(ctx, request, store.DeleteOptions{})
}

func (repository *Repository) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	if err := contextError(ctx); err != nil {
		return usage.LegacyDatabaseRemoval{}, err
	}
	return repository.store.RemoveLegacyDatabase(ctx)
}

func (repository *Repository) GetHealth(ctx context.Context) (usage.Health, error) {
	if err := contextError(ctx); err != nil {
		return usage.Health{}, err
	}
	return repository.store.GetHealth(ctx)
}

var _ StoreRepository = (*store.Store)(nil)
var _ usageService.Repository = (*Repository)(nil)
