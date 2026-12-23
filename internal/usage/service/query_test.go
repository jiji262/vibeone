package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestQueriesValidateNormalizeAndDelegate(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	repo.sessionsFn = func(_ context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
		if query.Limit != DefaultListLimit || query.Filter.PricingMode != usage.PricingModeSnapshot {
			t.Fatalf("normalized query = %#v", query)
		}
		return usage.ListSessionsResult{NextCursor: "next"}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	filter := testFilter()
	filter.PricingMode = ""
	result, err := service.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: filter})
	if err != nil || result.NextCursor != "next" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	filter.ToUTC = filter.FromUTC
	if _, err := service.GetDashboard(context.Background(), filter); err == nil {
		t.Fatal("expected invalid filter rejection")
	}
}

// 年份或时区不对时在服务层就拒绝,错误里不带用户传来的内容。
func TestAnnualSummaryValidatesThenDelegates(t *testing.T) {
	config, calls := testServiceConfig(), 0
	config.Repository.(*fakeRepository).annualFn = func(_ context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
		calls++
		return usage.AnnualSummary{Year: query.Year}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []usage.AnnualSummaryQuery{{Year: 1999, Timezone: "UTC"}, {Year: 2026}, {Year: 2026, Timezone: "/private/raw"}} {
		if _, err := service.GetAnnualSummary(context.Background(), query); err == nil || strings.Contains(err.Error(), "/private") {
			t.Fatalf("query %#v error = %v", query, err)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid queries reached the repository %d times", calls)
	}
	if summary, err := service.GetAnnualSummary(context.Background(), usage.AnnualSummaryQuery{Year: 2026, Timezone: "UTC"}); err != nil || summary.Year != 2026 {
		t.Fatalf("summary = %#v, %v", summary, err)
	}
}

func TestQueriesAlwaysHaveDeadlineAndRespectSemaphoreCancellation(t *testing.T) {
	config := testServiceConfig()
	config.MaxConcurrentQueries = 1
	config.QueryTimeout = time.Minute
	repo := config.Repository.(*fakeRepository)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	repo.dashboardFn = func(ctx context.Context, _ usage.DashboardFilter) (usage.Dashboard, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("repository query has no deadline")
		}
		calls.Add(1)
		close(entered)
		<-release
		return usage.Dashboard{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	firstDone := make(chan error, 1)
	go func() { _, queryErr := service.GetDashboard(context.Background(), testFilter()); firstDone <- queryErr }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := service.GetDashboard(ctx, testFilter()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second query error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("repository calls = %d", calls.Load())
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
}

func TestDependencyFailuresDoNotLeakPathsOrRawPayloads(t *testing.T) {
	config := testServiceConfig()
	config.Repository.(*fakeRepository).dashboardFn = func(context.Context, usage.DashboardFilter) (usage.Dashboard, error) {
		return usage.Dashboard{}, errors.New(`/Users/private/.codex/session.jsonl: {"secret":"TOKEN"}`)
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.GetDashboard(context.Background(), testFilter())
	if err == nil || strings.Contains(err.Error(), "/Users/private") || strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("unsafe error = %v", err)
	}
}

func TestValidationErrorsDoNotEchoUserControlledPaths(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	filter := testFilter()
	filter.Timezone = "/Users/private/zone"
	_, err = service.GetDashboard(context.Background(), filter)
	if err == nil || strings.Contains(err.Error(), "/Users/private") {
		t.Fatalf("unsafe validation error = %v", err)
	}
	_, err = service.RunScan(context.Background(), usage.ScanRequest{SourceIDs: []string{"/private/source"}, Mode: usage.ScanModeScan})
	if err == nil || strings.Contains(err.Error(), "/private/source") {
		t.Fatalf("unsafe scan error = %v", err)
	}
}

func TestDashboardFilterRejectsOversizedDimensions(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	filter := testFilter()
	filter.Projects = make([]string, MaxFilterValuesPerDimension+1)
	for index := range filter.Projects {
		filter.Projects[index] = "project"
	}
	if _, err := service.GetDashboard(context.Background(), filter); err == nil {
		t.Fatal("expected oversized dimension rejection")
	}
	filter = testFilter()
	filter.Models = []string{strings.Repeat("m", MaxFilterValueLength+1)}
	if _, err := service.GetDashboard(context.Background(), filter); err == nil {
		t.Fatal("expected oversized value rejection")
	}
}

func TestListQueriesBoundAndNormalizeAggregationVersion(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	repo.sessionsFn = func(_ context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
		if query.AggregationVersion != "v1" {
			t.Fatalf("aggregation version = %q", query.AggregationVersion)
		}
		return usage.ListSessionsResult{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: testFilter(), AggregationVersion: "  v1  "}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: testFilter(), AggregationVersion: strings.Repeat("v", MaxAggregationVersionLength+1)}); err == nil {
		t.Fatal("expected oversized aggregation version rejection")
	}
	if _, err := service.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: testFilter(), AggregationVersion: "v1\nraw"}); err == nil {
		t.Fatal("expected control character rejection")
	}
}

func TestAllReadMethodsDelegateWithBoundedInputs(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	repo.sessionFn = func(_ context.Context, id string) (usage.SessionDetail, error) {
		return usage.SessionDetail{Summary: usage.SessionSummary{Session: usage.Session{ID: id}}}, nil
	}
	repo.requestFn = func(_ context.Context, id string) (usage.RequestDetail, error) {
		return usage.RequestDetail{Summary: usage.RequestSummary{Request: usage.LogicalRequest{ID: id}}}, nil
	}
	repo.requestsFn = func(_ context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
		return usage.ListRequestsResult{NextCursor: query.Cursor}, nil
	}
	repo.searchFn = func(_ context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
		return usage.SearchResults{NextCursor: query.Text}, nil
	}
	repo.healthFn = func(context.Context) (usage.Health, error) {
		return usage.Health{Agent: usage.AgentHealth{LastError: "/private/raw"},
			Storage: usage.StorageHealth{DatabaseBytes: 1, Location: "/private/raw"}}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if detail, err := service.GetSession(context.Background(), "session-1"); err != nil || detail.Summary.Session.ID != "session-1" {
		t.Fatalf("session=%#v err=%v", detail, err)
	}
	if detail, err := service.GetRequest(context.Background(), "request-1"); err != nil || detail.Summary.Request.ID != "request-1" {
		t.Fatalf("request=%#v err=%v", detail, err)
	}
	if result, err := service.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: testFilter(), Cursor: "next"}); err != nil || result.NextCursor != "next" {
		t.Fatalf("requests=%#v err=%v", result, err)
	}
	if result, err := service.Search(context.Background(), usage.SearchQuery{Filter: testFilter(), Text: "needle"}); err != nil || result.NextCursor != "needle" {
		t.Fatalf("search=%#v err=%v", result, err)
	}
	if health, err := service.GetHealth(context.Background()); err != nil || strings.Contains(health.Agent.LastError, "/private") || health.Storage.Location != usage.StorageLocation {
		t.Fatalf("health=%#v err=%v", health, err)
	}
}
