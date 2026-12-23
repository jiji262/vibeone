package service

import (
	"context"
	"strings"

	"cursor/internal/usage"
)

func (service *Service) GetDashboard(ctx context.Context, filter usage.DashboardFilter) (usage.Dashboard, error) {
	normalized, err := normalizedFilter(filter)
	if err != nil {
		return usage.Dashboard{}, inputError("dashboard filter")
	}
	return withQuery(service, ctx, "get usage dashboard", func(queryContext context.Context) (usage.Dashboard, error) {
		result, queryErr := service.repository.GetDashboard(queryContext, normalized)
		result.Health = sanitizeHealth(result.Health)
		return result, queryErr
	})
}

func (service *Service) ListSessions(ctx context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	normalized, err := normalizeSessionsQuery(query)
	if err != nil {
		return usage.ListSessionsResult{}, inputError("session query")
	}
	return withQuery(service, ctx, "list usage sessions", func(queryContext context.Context) (usage.ListSessionsResult, error) {
		return service.repository.ListSessions(queryContext, normalized)
	})
}

func (service *Service) ListDailyRecords(ctx context.Context, query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	normalized, err := normalizeDailyRecordsQuery(query)
	if err != nil {
		return usage.ListDailyRecordsResult{}, inputError("daily records query")
	}
	return withQuery(service, ctx, "list usage daily records", func(queryContext context.Context) (usage.ListDailyRecordsResult, error) {
		return service.repository.ListDailyRecords(queryContext, normalized)
	})
}

func (service *Service) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	if _, err := query.Filter(); err != nil {
		return usage.AnnualSummary{}, inputError("annual summary query")
	}
	return withQuery(service, ctx, "get usage annual summary", func(queryContext context.Context) (usage.AnnualSummary, error) {
		return service.repository.GetAnnualSummary(queryContext, query)
	})
}

func (service *Service) GetSession(ctx context.Context, id string) (usage.SessionDetail, error) {
	if err := validateIdentity(id); err != nil {
		return usage.SessionDetail{}, inputError("session identity")
	}
	return withQuery(service, ctx, "get usage session", func(queryContext context.Context) (usage.SessionDetail, error) {
		return service.repository.GetSession(queryContext, id)
	})
}

func (service *Service) ListRequests(ctx context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	normalized, err := normalizeRequestsQuery(query)
	if err != nil {
		return usage.ListRequestsResult{}, inputError("request query")
	}
	return withQuery(service, ctx, "list usage requests", func(queryContext context.Context) (usage.ListRequestsResult, error) {
		return service.repository.ListRequests(queryContext, normalized)
	})
}

func (service *Service) GetRequest(ctx context.Context, id string) (usage.RequestDetail, error) {
	if err := validateIdentity(id); err != nil {
		return usage.RequestDetail{}, inputError("request identity")
	}
	return withQuery(service, ctx, "get usage request", func(queryContext context.Context) (usage.RequestDetail, error) {
		return service.repository.GetRequest(queryContext, id)
	})
}

func (service *Service) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	normalized, err := normalizeSearchQuery(query)
	if err != nil {
		return usage.SearchResults{}, inputError("search query")
	}
	return withQuery(service, ctx, "search usage", func(queryContext context.Context) (usage.SearchResults, error) {
		return service.repository.Search(queryContext, normalized)
	})
}

func (service *Service) GetHealth(ctx context.Context) (usage.Health, error) {
	return withQuery(service, ctx, "get usage health", func(queryContext context.Context) (usage.Health, error) {
		result, err := service.repository.GetHealth(queryContext)
		return sanitizeHealth(result), err
	})
}

func normalizeDailyRecordsQuery(query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsQuery, error) {
	filter, err := normalizedFilter(query.Filter)
	if err != nil {
		return usage.ListDailyRecordsQuery{}, err
	}
	limit, err := normalizedLimit(query.Limit)
	if err != nil {
		return usage.ListDailyRecordsQuery{}, err
	}
	if err := validateCursor(query.Cursor); err != nil {
		return usage.ListDailyRecordsQuery{}, err
	}
	version, err := normalizedAggregationVersion(query.AggregationVersion)
	if err != nil {
		return usage.ListDailyRecordsQuery{}, err
	}
	return usage.ListDailyRecordsQuery{Filter: filter, Cursor: query.Cursor, Limit: limit,
		AggregationVersion: version}, nil
}

func normalizeSessionsQuery(query usage.ListSessionsQuery) (usage.ListSessionsQuery, error) {
	filter, err := normalizedFilter(query.Filter)
	if err != nil {
		return usage.ListSessionsQuery{}, err
	}
	limit, err := normalizedLimit(query.Limit)
	if err != nil {
		return usage.ListSessionsQuery{}, err
	}
	if err := validateCursor(query.Cursor); err != nil {
		return usage.ListSessionsQuery{}, err
	}
	version, err := normalizedAggregationVersion(query.AggregationVersion)
	if err != nil {
		return usage.ListSessionsQuery{}, err
	}
	query.Filter, query.Limit = filter, limit
	query.AggregationVersion = version
	return query, nil
}

func normalizeRequestsQuery(query usage.ListRequestsQuery) (usage.ListRequestsQuery, error) {
	filter, err := normalizedFilter(query.Filter)
	if err != nil {
		return usage.ListRequestsQuery{}, err
	}
	limit, err := normalizedLimit(query.Limit)
	if err != nil {
		return usage.ListRequestsQuery{}, err
	}
	if err := validateCursor(query.Cursor); err != nil {
		return usage.ListRequestsQuery{}, err
	}
	version, err := normalizedAggregationVersion(query.AggregationVersion)
	if err != nil {
		return usage.ListRequestsQuery{}, err
	}
	if query.SessionID != "" {
		if err := validateIdentity(query.SessionID); err != nil {
			return usage.ListRequestsQuery{}, err
		}
	}
	query.Filter, query.Limit = filter, limit
	query.AggregationVersion = version
	return query, nil
}

func normalizeSearchQuery(query usage.SearchQuery) (usage.SearchQuery, error) {
	filter, err := normalizedFilter(query.Filter)
	if err != nil {
		return usage.SearchQuery{}, err
	}
	limit, err := normalizedLimit(query.Limit)
	if err != nil {
		return usage.SearchQuery{}, err
	}
	if err := validateCursor(query.Cursor); err != nil {
		return usage.SearchQuery{}, err
	}
	if err := validateSearchText(query.Text); err != nil {
		return usage.SearchQuery{}, err
	}
	query.Filter, query.Limit, query.Text = filter, limit, strings.TrimSpace(query.Text)
	return query, nil
}
