package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestQueryUsesOneFilteredFactSetAndStableCursors(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := queryTestFilter()

	first, err := db.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: filter, Limit: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.NextCursor == "" {
		t.Fatalf("first session page = %#v", first)
	}
	second, err := db.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: filter, Limit: 1, Cursor: first.NextCursor}, nil)
	if err != nil || len(second.Items) != 1 || second.Items[0].Session.ID == first.Items[0].Session.ID {
		t.Fatalf("second session page = %#v, err=%v", second, err)
	}

	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{AggregationVersion: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	requests, err := db.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: filter, Limit: 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.Sessions != 2 || dashboard.Totals.Requests != int64(len(requests.Items)) {
		t.Fatalf("dashboard/list mismatch: totals=%#v requests=%d", dashboard.Totals, len(requests.Items))
	}
}

func TestSessionDetailIncludesParentChildrenWithoutOpeningCAS(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	detail, err := db.GetSession(context.Background(), "session-parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.ChildSessionIDs) != 1 || detail.ChildSessionIDs[0] != "session-child" {
		t.Fatalf("child sessions = %v", detail.ChildSessionIDs)
	}
	if detail.Summary.Session.ParentID != "" || len(detail.Requests) != 1 {
		t.Fatalf("session detail = %#v", detail)
	}
}

func TestDashboardLazilyBuildsTimezoneVersionCache(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := queryTestFilter()
	filter.Timezone = "Asia/Shanghai"
	for range 2 {
		if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{AggregationVersion: "v7"}); err != nil {
			t.Fatal(err)
		}
	}
	var registrations int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM bucket_cache_timezones
		WHERE timezone='Asia/Shanghai' AND aggregation_version='v7'`).Scan(&registrations); err != nil {
		t.Fatal(err)
	}
	if registrations != 1 || rowCount(t, db, "usage_buckets") == 0 {
		t.Fatalf("cache registrations/buckets = %d/%d", registrations, rowCount(t, db, "usage_buckets"))
	}
}

func TestToolAndProvenanceFiltersAreIndependent(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Observations: []usage.Observation{{ID: "wire-observation", SourceID: usage.SourceRelay,
			SubjectType: "request", SubjectID: "request-1", Kind: "wire", ObservedAt: queryTestFilter().FromUTC.Add(time.Hour),
			CaptureLevel: usage.CaptureLevelTransportFull}}}); err != nil {
		t.Fatal(err)
	}
	filter := queryTestFilter()
	filter.Tools = []string{usage.SourceCodex}
	filter.ProvenanceSources = []string{usage.SourceRelay}
	requests, err := db.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: filter}, nil)
	if err != nil || len(requests.Items) != 1 {
		t.Fatalf("independent tool/provenance filter = %#v, err=%v", requests, err)
	}
	filter.ProvenanceSources = []string{"missing-provenance"}
	requests, err = db.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: filter}, nil)
	if err != nil || len(requests.Items) != 0 {
		t.Fatalf("missing provenance filter = %#v, err=%v", requests, err)
	}
}

func TestDashboardCacheKeepsProvenanceGroupsAndCounts(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	at := queryTestFilter().FromUTC.Add(8*time.Hour + 30*time.Minute)
	request := usage.LogicalRequest{ID: "request-relay", SessionID: "session-parent", SourceID: usage.SourceCodex,
		NativeID: "relay-r", Model: "gpt-5", Device: usage.DeviceIdentity{ID: "laptop"},
		Terminal: usage.TerminalIdentity{ID: "zsh"}, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at, EndedAt: at.Add(time.Second), TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(7)}}
	attempt := usage.NetworkAttempt{ID: "attempt-relay", RequestID: request.ID, SourceID: usage.SourceCodex,
		Provider: "openai", Model: "gpt-5", Device: request.Device, Terminal: request.Terminal,
		AttemptNumber: 1, CaptureLevel: request.CaptureLevel, StartedAt: at, EndedAt: at.Add(time.Second),
		TokenUsage: request.TokenUsage, CostMicroUSD: usage.Int64(10), CostCovered: true}
	observation := usage.Observation{ID: "relay-proof", SourceID: usage.SourceRelay, SubjectType: "attempt",
		SubjectID: attempt.ID, Kind: "wire", ObservedAt: at, CaptureLevel: usage.CaptureLevelTransportFull}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{request}, Attempts: []usage.NetworkAttempt{attempt},
		Observations: []usage.Observation{observation}}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(context.Background(), queryTestFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.Requests != 2 || dashboard.Totals.Attempts != 2 || len(dashboard.Heatmap) != 2 {
		t.Fatalf("dashboard totals/heatmap = %#v/%#v", dashboard.Totals, dashboard.Heatmap)
	}
	if dashboard.DailyBuckets[0].Kpis.Requests != 2 || dashboard.Heatmap[0].Kpis.Requests != 2 {
		t.Fatalf("bucket request counts = daily:%d heatmap:%d", dashboard.DailyBuckets[0].Kpis.Requests, dashboard.Heatmap[0].Kpis.Requests)
	}
	filter := queryTestFilter()
	filter.ProvenanceSources = []string{usage.SourceRelay}
	filtered, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil || filtered.Totals.Requests != 1 || len(filtered.ThirtyMinuteBuckets) != 1 {
		t.Fatalf("relay provenance dashboard = %#v, err=%v", filtered, err)
	}
}

func TestDashboardRetryAndLegacyCoverageAreExact(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	at := queryTestFilter().FromUTC.Add(8*time.Hour + 15*time.Minute)
	retry := usage.NetworkAttempt{ID: "attempt-retry", RequestID: "request-1", SourceID: usage.SourceCodex,
		Provider: "openai", Model: "gpt-5", Device: usage.DeviceIdentity{ID: "laptop"},
		Terminal: usage.TerminalIdentity{ID: "zsh"}, AttemptNumber: 2, Status: "error", Error: "retry failed",
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second),
		TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(3)}}
	legacy := usage.LegacyDailyUsage{ID: "legacy-dashboard", SourceID: usage.SourceCodex, Date: "2026-08-09",
		Timezone: "UTC", ProviderCalls: 7, TurnsTotal: 2, ValidTurnsTotal: 1, InvalidTurnsTotal: 1,
		TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(11)}, TotalTokens: usage.Int64(11), ImportedAt: at}
	zeroAttempt := usage.LogicalRequest{ID: "request-without-attempt", SessionID: "session-parent",
		SourceID: usage.SourceCodex, NativeID: "zero-attempt", Model: "gpt-5",
		Device: retry.Device, Terminal: retry.Terminal, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at.Add(time.Minute), EndedAt: at.Add(2 * time.Minute)}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{zeroAttempt}, Attempts: []usage.NetworkAttempt{retry},
		LegacyDaily: []usage.LegacyDailyUsage{legacy}}); err != nil {
		t.Fatal(err)
	}
	filter := queryTestFilter()
	filter.Projects = nil
	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	coverage := dashboard.PriceCoverage
	if dashboard.Totals.Requests != 9 || dashboard.Totals.Attempts != 2 || dashboard.Totals.Retries != 1 {
		t.Fatalf("legacy/retry totals = %#v", dashboard.Totals)
	}
	if coverage.PricedAttempts != 1 || coverage.TotalAttempts != 2 || coverage.PricedTokens != 10 || coverage.TotalTokens != 13 {
		t.Fatalf("dashboard coverage = %#v", coverage)
	}
	if dashboard.EstimatedCostMicroUSD != nil || dashboard.KnownCostMicroUSD != 25 {
		t.Fatalf("partially priced dashboard cost = complete:%v known:%d, want nil/25",
			dashboard.EstimatedCostMicroUSD, dashboard.KnownCostMicroUSD)
	}
	daily := dashboard.DailyBuckets[0]
	if daily.Kpis.Requests != 9 || daily.PriceCoverage != coverage || daily.EstimatedCostMicroUSD != nil {
		t.Fatalf("daily legacy/retry metrics = %#v", daily)
	}
}

func queryTestFilter() usage.DashboardFilter {
	return usage.DashboardFilter{
		FromUTC:  time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		ToUTC:    time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC),
		Timezone: "UTC", PricingMode: usage.PricingModeSnapshot,
		Projects: []string{"vibeone"},
	}
}

func seedQueryFacts(t *testing.T, db *Store) {
	t.Helper()
	at := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	device := usage.DeviceIdentity{ID: "laptop"}
	terminal := usage.TerminalIdentity{ID: "zsh"}
	sessions := []usage.Session{
		{ID: "session-parent", SourceID: usage.SourceCodex, NativeID: "parent", Project: "vibeone", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Hour), TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(10)}},
		{ID: "session-child", SourceID: usage.SourceCodex, NativeID: "child", ParentID: "session-parent", Project: "vibeone", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at.Add(time.Hour), EndedAt: at.Add(2 * time.Hour), TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(5)}},
	}
	request := usage.LogicalRequest{ID: "request-1", SessionID: sessions[0].ID, SourceID: usage.SourceCodex, NativeID: "r1", Model: "gpt-5", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second), TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(10)}}
	attempt := usage.NetworkAttempt{ID: "attempt-1", RequestID: request.ID, SourceID: usage.SourceCodex, Provider: "openai", Model: "gpt-5", Device: device, Terminal: terminal, AttemptNumber: 1, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second), TokenUsage: request.TokenUsage, CostMicroUSD: usage.Int64(25), CostCovered: true}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: sessions, Requests: []usage.LogicalRequest{request}, Attempts: []usage.NetworkAttempt{attempt}}); err != nil {
		t.Fatal(err)
	}
}
