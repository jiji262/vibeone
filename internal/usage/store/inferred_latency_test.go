package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestDashboardLatencyExcludesSyntheticInferredAttempts(t *testing.T) {
	db := openTestStore(t)
	session, requests, attempts := latencyFacts()
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{session}, Requests: requests, Attempts: attempts}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertLatencyDashboard(t, dashboard)
	assertInferredAttemptDetail(t, db, "request-inferred-00")
}

func TestDashboardLatencyIsZeroWithOnlyInferredAttempts(t *testing.T) {
	db := openTestStore(t)
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"inferred-only", latencyFilter().FromUTC,
		0, usage.CaptureLevelRequestInferred, 1, 1})
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: requests, Attempts: attempts}); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.Attempts != 1 || dashboard.Totals.P95LatencyMillis != 0 ||
		len(dashboard.ThirtyMinuteBuckets) != 1 || dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 0 {
		t.Fatalf("inferred-only latency dashboard = %#v", dashboard)
	}
	if len(dashboard.DailyBuckets) != 1 || dashboard.DailyBuckets[0].Kpis.P95LatencyMillis != 0 ||
		len(dashboard.Heatmap) != 1 || dashboard.Heatmap[0].Kpis.P95LatencyMillis != 0 {
		t.Fatalf("inferred-only derived latency = daily:%#v heatmap:%#v", dashboard.DailyBuckets, dashboard.Heatmap)
	}
	for _, ranking := range dashboard.Rankings {
		if ranking.Kpis.P95LatencyMillis != 0 {
			t.Fatalf("inferred-only ranking latency = %#v", ranking)
		}
	}
}

func TestDashboardLatencyCacheUpdatesIncrementally(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"first", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 1, 1})
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	if _, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	requests[0].CaptureLevel = usage.CaptureLevelTransportFull
	requests[0].EndedAt = requests[0].StartedAt.Add(400 * time.Millisecond)
	attempts[0].CaptureLevel = usage.CaptureLevelTransportFull
	attempts[0].EndedAt = attempts[0].StartedAt.Add(400 * time.Millisecond)
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	updated, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil || updated.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 400 {
		t.Fatalf("updated cached bucket latency = %#v, err=%v", updated.ThirtyMinuteBuckets, err)
	}
	requests, attempts = appendLatencyFact(nil, nil, latencyFact{"second", start.Add(35 * time.Minute),
		900 * time.Millisecond, usage.CaptureLevelTransportFull, 1, 1})
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.P95LatencyMillis != 900 || len(dashboard.ThirtyMinuteBuckets) != 2 ||
		dashboard.ThirtyMinuteBuckets[1].Kpis.P95LatencyMillis != 900 || dashboard.DailyBuckets[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("incremental latency cache = %#v", dashboard)
	}
}

func TestDashboardLatencyUsesExactNearestRank(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC.Add(5 * time.Minute)
	var requests []usage.LogicalRequest
	var attempts []usage.NetworkAttempt
	for index := 1; index <= 20; index++ {
		fact := latencyFact{fmt.Sprintf("rank-%02d", index), start.Add(time.Duration(index) * time.Second),
			time.Duration(index) * time.Millisecond, usage.CaptureLevelRequestReported, 1, 1}
		requests, attempts = appendLatencyFact(requests, attempts, fact)
	}
	for index := range 20 {
		fact := latencyFact{fmt.Sprintf("rank-inferred-%02d", index), start, 0,
			usage.CaptureLevelRequestInferred, 1, 1}
		requests, attempts = appendLatencyFact(requests, attempts, fact)
	}
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.Attempts != 40 || dashboard.Totals.P95LatencyMillis != 19 ||
		dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 19 {
		t.Fatalf("nearest-rank p95 = totals:%#v buckets:%#v", dashboard.Totals, dashboard.ThirtyMinuteBuckets)
	}
}

func TestDashboardLatencyUsesNewVersionAfterPreLatencyCache(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"migration", start.Add(5 * time.Minute),
		275 * time.Millisecond, usage.CaptureLevelRequestReported, 1, 1})
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	if _, err := db.GetDashboard(context.Background(), latencyFilter(),
		QueryOptions{AggregationVersion: "v2"}); err != nil {
		t.Fatal(err)
	}
	var packed []byte
	if err := db.db.QueryRow("SELECT metrics FROM bucket_rows").Scan(&packed); err != nil {
		t.Fatal(err)
	}
	metrics, err := unpackText(packed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`UPDATE bucket_rows SET metrics=
		json_remove(?,'$.metricsVersion','$.latencyMillis')`, metrics); err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(dashboard.ThirtyMinuteBuckets) != 1 || dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 275 {
		t.Fatalf("pre-latency cache was not rebuilt: %#v", dashboard.ThirtyMinuteBuckets)
	}
	if dashboard.ThirtyMinuteBuckets[0].AggregationVersion != "v3" {
		t.Fatalf("aggregation version = %q, want v3", dashboard.ThirtyMinuteBuckets[0].AggregationVersion)
	}
}

func ingestLatencyFacts(t *testing.T, db *Store, batch usage.IngestBatch) {
	t.Helper()
	batch.Status = usage.CollectStatusComplete
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func latencyFacts() (usage.Session, []usage.LogicalRequest, []usage.NetworkAttempt) {
	start := latencyFilter().FromUTC
	requests := make([]usage.LogicalRequest, 0, 23)
	attempts := make([]usage.NetworkAttempt, 0, 23)
	requests, attempts = appendLatencyFact(requests, attempts, latencyFact{"reported", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 10})
	requests, attempts = appendLatencyFact(requests, attempts, latencyFact{"transport", start.Add(35 * time.Minute),
		900 * time.Millisecond, usage.CaptureLevelTransportFull, 20, 20})
	requests, attempts = appendLatencyFact(requests, attempts, latencyFact{"invalid", start.Add(15 * time.Minute),
		-time.Second, usage.CaptureLevelRequestReported, 1, 1})
	for index := range 20 {
		at := start.Add(10 * time.Minute)
		if index >= 10 {
			at = start.Add(40 * time.Minute)
		}
		requests, attempts = appendLatencyFact(requests, attempts, latencyFact{fmt.Sprintf("inferred-%02d", index),
			at, 0, usage.CaptureLevelRequestInferred, 1, 1})
	}
	for index := range requests {
		requests[index].SessionID = "session-latency"
	}
	session := usage.Session{ID: "session-latency", SourceID: usage.SourceCodex, NativeID: "latency",
		Project: "vibeone", CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: start,
		EndedAt: start.Add(time.Hour)}
	return session, requests, attempts
}

type latencyFact struct {
	id       string
	at       time.Time
	duration time.Duration
	capture  usage.CaptureLevel
	tokens   int64
	cost     int64
}

func appendLatencyFact(requests []usage.LogicalRequest, attempts []usage.NetworkAttempt,
	fact latencyFact) ([]usage.LogicalRequest, []usage.NetworkAttempt) {
	request := usage.LogicalRequest{ID: "request-" + fact.id, SourceID: usage.SourceCodex, NativeID: fact.id,
		Provider: "openai", Model: "gpt-5", CaptureLevel: fact.capture, StartedAt: fact.at,
		EndedAt: fact.at.Add(fact.duration), TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(fact.tokens)}}
	attempt := usage.NetworkAttempt{ID: "attempt-" + fact.id, RequestID: request.ID, SourceID: usage.SourceCodex,
		Provider: request.Provider, Model: request.Model, AttemptNumber: 1, CaptureLevel: fact.capture,
		StartedAt: fact.at, EndedAt: fact.at.Add(fact.duration), TokenUsage: request.TokenUsage,
		CostMicroUSD: usage.Int64(fact.cost), CostCovered: true}
	return append(requests, request), append(attempts, attempt)
}

func latencyFilter() usage.DashboardFilter {
	return usage.DashboardFilter{FromUTC: time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		ToUTC: time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), Timezone: "UTC",
		PricingMode: usage.PricingModeSnapshot}
}

func assertLatencyDashboard(t *testing.T, dashboard usage.Dashboard) {
	t.Helper()
	if dashboard.Totals.Attempts != 23 || dashboard.Totals.P95LatencyMillis != 900 {
		t.Fatalf("totals attempts/p95 = %d/%d, want 23/900", dashboard.Totals.Attempts, dashboard.Totals.P95LatencyMillis)
	}
	if dashboard.PriceCoverage.TotalAttempts != 23 || dashboard.PriceCoverage.PricedAttempts != 23 {
		t.Fatalf("price coverage = %#v, want all 23 attempts", dashboard.PriceCoverage)
	}
	if dashboard.EstimatedCostMicroUSD == nil || *dashboard.EstimatedCostMicroUSD != 51 ||
		dashboard.Totals.TokenUsage.InputNonCached == nil || *dashboard.Totals.TokenUsage.InputNonCached != 51 {
		t.Fatalf("cost/tokens must retain inferred attempts: cost=%v tokens=%v",
			dashboard.EstimatedCostMicroUSD, dashboard.Totals.TokenUsage.InputNonCached)
	}
	if len(dashboard.ThirtyMinuteBuckets) != 2 || dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 100 ||
		dashboard.ThirtyMinuteBuckets[1].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("30m latency buckets = %#v, want 100/900", dashboard.ThirtyMinuteBuckets)
	}
	if len(dashboard.DailyBuckets) != 1 || dashboard.DailyBuckets[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("daily latency buckets = %#v, want p95 900", dashboard.DailyBuckets)
	}
	if len(dashboard.Heatmap) != 1 || dashboard.Heatmap[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("heatmap latency = %#v, want p95 900", dashboard.Heatmap)
	}
	for _, ranking := range dashboard.Rankings {
		if ranking.Kpis.P95LatencyMillis != 900 {
			t.Fatalf("ranking %s/%s p95 = %d, want 900", ranking.Dimension, ranking.Key, ranking.Kpis.P95LatencyMillis)
		}
	}
	if len(dashboard.Rankings) != 3 {
		t.Fatalf("ranking dimensions = %#v, want tool/model/project", dashboard.Rankings)
	}
}

func assertInferredAttemptDetail(t *testing.T, db *Store, requestID string) {
	t.Helper()
	detail, err := db.GetRequest(context.Background(), requestID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.Attempts != 1 || len(detail.Attempts) != 1 {
		t.Fatalf("inferred attempt count = %d/%d, want 1/1", detail.Summary.Attempts, len(detail.Attempts))
	}
	if detail.Summary.EstimatedCostMicroUSD == nil || *detail.Summary.EstimatedCostMicroUSD != 1 ||
		detail.Summary.PriceCoverage.TotalAttempts != 1 {
		t.Fatalf("inferred attempt cost coverage = %#v", detail.Summary)
	}
	if detail.Attempts[0].Status != "" || !detail.Attempts[0].EndedAt.Equal(detail.Attempts[0].StartedAt) {
		t.Fatalf("synthetic attempt wire fields = %#v", detail.Attempts[0])
	}
}
