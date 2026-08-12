package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestDashboardLatencyUsesExactPartialBucketWindow(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	requests, attempts := latencyWindowFacts(start)
	observation := usage.Observation{ID: "partial-relay-proof", SourceID: usage.SourceRelay,
		SubjectType: "request", SubjectID: "request-inside-first", Kind: "wire",
		ObservedAt: start.Add(10 * time.Minute), CaptureLevel: usage.CaptureLevelTransportFull}
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts,
		Observations: []usage.Observation{observation}})
	filter := latencyFilter()
	filter.FromUTC, filter.ToUTC = start.Add(5*time.Minute), start.Add(45*time.Minute)
	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.Attempts != 2 || dashboard.Totals.P95LatencyMillis != 900 ||
		len(dashboard.ThirtyMinuteBuckets) != 2 || dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 900 ||
		dashboard.ThirtyMinuteBuckets[1].Kpis.P95LatencyMillis != 200 || dashboard.DailyBuckets[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("partial-window latency dashboard = %#v", dashboard)
	}
	if dashboard.PriceCoverage.TotalAttempts != 2 || dashboard.EstimatedCostMicroUSD == nil ||
		*dashboard.EstimatedCostMicroUSD != 2 || dashboard.DailyBuckets[0].Kpis.Attempts != 2 ||
		len(dashboard.Heatmap) != 1 || dashboard.Heatmap[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("partial-window aggregate consistency = %#v", dashboard)
	}
	filter.ProvenanceSources = []string{usage.SourceRelay}
	filtered, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil || filtered.Totals.Attempts != 1 || len(filtered.ThirtyMinuteBuckets) != 1 ||
		filtered.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 900 {
		t.Fatalf("partial-window provenance filter = %#v, err=%v", filtered, err)
	}
}

func TestDashboardLatencyPartialWindowHandlesChathamTransition(t *testing.T) {
	db := openTestStore(t)
	start := time.Date(2026, 9, 26, 14, 0, 0, 0, time.UTC)
	var requests []usage.LogicalRequest
	var attempts []usage.NetworkAttempt
	for index, value := range []struct {
		at      time.Time
		latency time.Duration
	}{{start.Add(10 * time.Minute), 100 * time.Millisecond},
		{start.Add(20 * time.Minute), 300 * time.Millisecond},
		{start.Add(35 * time.Minute), 700 * time.Millisecond}} {
		fact := latencyFact{id: string(rune('a' + index)), at: value.at, duration: value.latency,
			capture: usage.CaptureLevelRequestReported, tokens: 1, cost: 1}
		requests, attempts = appendLatencyFact(requests, attempts, fact)
	}
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	filter := usage.DashboardFilter{FromUTC: start.Add(5 * time.Minute), ToUTC: start.Add(45 * time.Minute),
		Timezone: "Pacific/Chatham", PricingMode: usage.PricingModeSnapshot}
	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.Totals.P95LatencyMillis != 700 || len(dashboard.ThirtyMinuteBuckets) != 2 ||
		dashboard.ThirtyMinuteBuckets[0].Kpis.P95LatencyMillis != 100 ||
		dashboard.ThirtyMinuteBuckets[1].Kpis.P95LatencyMillis != 700 {
		t.Fatalf("Chatham partial-window latency = %#v/%#v", dashboard.Totals, dashboard.ThirtyMinuteBuckets)
	}
	if !dashboard.ThirtyMinuteBuckets[0].EndAt.Equal(dashboard.ThirtyMinuteBuckets[1].StartAt) {
		t.Fatalf("Chatham buckets overlap: %#v", dashboard.ThirtyMinuteBuckets)
	}
	var storedEnd int64
	if err := db.db.QueryRow(`SELECT bucket_end_utc FROM usage_buckets
		WHERE timezone=? AND bucket_start_utc=? LIMIT 1`, filter.Timezone, timestamp(start)).Scan(&storedEnd); err != nil {
		t.Fatal(err)
	}
	if storedEnd != timestamp(start.Add(15*time.Minute)) {
		t.Fatalf("stored Chatham bucket end = %s, want %s", timeFromMicros(storedEnd), start.Add(15*time.Minute))
	}
}

func latencyWindowFacts(start time.Time) ([]usage.LogicalRequest, []usage.NetworkAttempt) {
	var requests []usage.LogicalRequest
	var attempts []usage.NetworkAttempt
	for _, fact := range []latencyFact{
		{"before", start.Add(time.Minute), 5 * time.Second, usage.CaptureLevelRequestReported, 1, 1},
		{"inside-first", start.Add(10 * time.Minute), 900 * time.Millisecond, usage.CaptureLevelRequestReported, 1, 1},
		{"inside-last", start.Add(40 * time.Minute), 200 * time.Millisecond, usage.CaptureLevelTransportFull, 1, 1},
		{"after", start.Add(50 * time.Minute), 9 * time.Second, usage.CaptureLevelTransportFull, 1, 1},
	} {
		requests, attempts = appendLatencyFact(requests, attempts, fact)
	}
	return requests, attempts
}

func TestBoundedFactProvenanceUsesSubjectIndexes(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	args := []any{timestamp(start), timestamp(start.Add(time.Hour)), timestamp(start),
		timestamp(start.Add(time.Hour)), timestamp(start), timestamp(start.Add(time.Hour))}
	assertPlanUses(t, db, boundedFactProvenanceSQL, args, "observations_subject_source_time_idx")
	assertPlanUses(t, db, boundedFactProvenanceSQL, args, "network_attempts_request_time_idx")
}
