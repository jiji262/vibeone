package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
)

type fixedPriceProjector struct{ cost int64 }

func (projector fixedPriceProjector) ProjectAttempt(context.Context, usage.NetworkAttempt) (*int64, bool, error) {
	return usage.Int64(projector.cost), true, nil
}

func TestSnapshotPriceIsImmutableAndCurrentIsProjectionOnly(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := queryTestFilter()
	snapshot, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	filter.PricingMode = usage.PricingModeCurrent
	current, err := db.GetDashboard(context.Background(), filter, QueryOptions{PriceProjector: fixedPriceProjector{cost: 90}})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.EstimatedCostMicroUSD == nil || *snapshot.EstimatedCostMicroUSD != 25 || snapshot.KnownCostMicroUSD != 25 {
		t.Fatalf("snapshot cost = %v/%d, want 25/25", snapshot.EstimatedCostMicroUSD, snapshot.KnownCostMicroUSD)
	}
	if current.EstimatedCostMicroUSD == nil || *current.EstimatedCostMicroUSD != 90 || current.KnownCostMicroUSD != 90 {
		t.Fatalf("current cost = %v/%d, want 90/90", current.EstimatedCostMicroUSD, current.KnownCostMicroUSD)
	}
	if len(current.ThirtyMinuteBuckets) == 0 || current.ThirtyMinuteBuckets[0].EstimatedCostMicroUSD == nil ||
		*current.ThirtyMinuteBuckets[0].EstimatedCostMicroUSD != 90 {
		t.Fatalf("current bucket cost = %#v, want 90", current.ThirtyMinuteBuckets)
	}
	if current.DailyBuckets[0].EstimatedCostMicroUSD == nil || *current.DailyBuckets[0].EstimatedCostMicroUSD != 90 {
		t.Fatalf("current daily cost = %#v, want 90", current.DailyBuckets)
	}
	for _, ranking := range current.Rankings {
		if ranking.Dimension == "model" && ranking.Key == "gpt-5" &&
			(ranking.EstimatedCostMicroUSD == nil || *ranking.EstimatedCostMicroUSD != 90) {
			t.Fatalf("current ranking cost = %#v, want 90", ranking)
		}
	}
	var stored int64
	if err := db.db.QueryRow("SELECT cost_micro_usd FROM network_attempts WHERE id='attempt-1'").Scan(&stored); err != nil || stored != 25 {
		t.Fatalf("current projection rewrote snapshot: stored=%d err=%v", stored, err)
	}
}

func TestSnapshotPriceIgnoresNonBillableSessionCostCoverage(t *testing.T) {
	db := openTestStore(t)
	filter := queryTestFilter()
	at := filter.FromUTC.Add(time.Hour)
	device := usage.DeviceIdentity{ID: "laptop"}
	terminal := usage.TerminalIdentity{ID: "zsh"}
	session := usage.Session{ID: "session-priced", SourceID: usage.SourceCodex, NativeID: "session-priced",
		Project: "cursorhub", PrimaryModel: "gpt-5", Device: device, Terminal: terminal,
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Minute),
		MessageCount: 2, UserMessageCount: 1}
	request := usage.LogicalRequest{ID: "request-priced", SessionID: session.ID, SourceID: usage.SourceCodex,
		NativeID: "request-priced", Provider: "openai", Model: "gpt-5", Device: device, Terminal: terminal,
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second),
		TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(10)}}
	attempt := usage.NetworkAttempt{ID: "attempt-priced", RequestID: request.ID, SourceID: usage.SourceCodex,
		Provider: request.Provider, Model: request.Model, Device: device, Terminal: terminal, AttemptNumber: 1,
		CaptureLevel: request.CaptureLevel, StartedAt: at, EndedAt: at.Add(time.Second),
		TokenUsage: request.TokenUsage, CostMicroUSD: usage.Int64(25), CostCovered: true}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{session}, Requests: []usage.LogicalRequest{request},
		Attempts: []usage.NetworkAttempt{attempt}}); err != nil {
		t.Fatal(err)
	}

	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.EstimatedCostMicroUSD == nil || *dashboard.EstimatedCostMicroUSD != 25 {
		t.Fatalf("snapshot cost = %v, want 25", dashboard.EstimatedCostMicroUSD)
	}
	if len(dashboard.ThirtyMinuteBuckets) != 1 || dashboard.ThirtyMinuteBuckets[0].EstimatedCostMicroUSD == nil ||
		*dashboard.ThirtyMinuteBuckets[0].EstimatedCostMicroUSD != 25 {
		t.Fatalf("snapshot bucket cost = %#v, want 25", dashboard.ThirtyMinuteBuckets)
	}
	if len(dashboard.DailyBuckets) != 1 || dashboard.DailyBuckets[0].EstimatedCostMicroUSD == nil ||
		*dashboard.DailyBuckets[0].EstimatedCostMicroUSD != 25 {
		t.Fatalf("snapshot daily cost = %#v, want 25", dashboard.DailyBuckets)
	}
	for _, ranking := range dashboard.Rankings {
		if ranking.PriceCoverage.TotalAttempts > 0 &&
			(ranking.EstimatedCostMicroUSD == nil || *ranking.EstimatedCostMicroUSD != 25) {
			t.Fatalf("snapshot ranking cost = %#v, want 25", ranking)
		}
	}

	records, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: filter, Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(records.Items) != 1 || records.Items[0].EstimatedCostMicroUSD == nil ||
		*records.Items[0].EstimatedCostMicroUSD != 25 {
		t.Fatalf("snapshot record cost = %#v, want 25", records.Items)
	}
}

func TestCurrentPricingPreparesProjectorOncePerDashboardAndList(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	seedChildRequest(t, store)
	filter := queryTestFilter()
	filter.PricingMode = usage.PricingModeCurrent

	tests := []struct {
		name  string
		query func(PriceProjector) error
	}{
		{"dashboard", func(projector PriceProjector) error {
			_, err := store.GetDashboard(context.Background(), filter, QueryOptions{PriceProjector: projector})
			return err
		}},
		{"request list", func(projector PriceProjector) error {
			_, err := store.ListRequests(context.Background(), usage.ListRequestsQuery{Filter: filter, Limit: 20}, projector)
			return err
		}},
		{"session list", func(projector PriceProjector) error {
			_, err := store.ListSessions(context.Background(), usage.ListSessionsQuery{Filter: filter, Limit: 20}, projector)
			return err
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			projector := &queryScopedPriceProjector{cost: 90}
			if err := test.query(projector); err != nil {
				t.Fatal(err)
			}
			if projector.prepares != 1 {
				t.Fatalf("prepared catalog %d times, want 1", projector.prepares)
			}
			if projector.projects != 2 {
				t.Fatalf("projected %d attempts, want 2", projector.projects)
			}
		})
	}
}

func TestCurrentPricingReturnsPrepareErrorsBeforeProjectingAttempts(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	filter := queryTestFilter()
	filter.PricingMode = usage.PricingModeCurrent
	sentinel := errors.New("catalog unavailable")
	projector := &queryScopedPriceProjector{prepareErr: sentinel}
	_, err := store.GetDashboard(context.Background(), filter, QueryOptions{PriceProjector: projector})
	if !errors.Is(err, sentinel) {
		t.Fatalf("GetDashboard() error = %v, want catalog error", err)
	}
	if projector.prepares != 1 || projector.projects != 0 {
		t.Fatalf("prepares=%d projects=%d, want 1 and 0", projector.prepares, projector.projects)
	}
}

type queryScopedPriceProjector struct {
	cost       int64
	prepareErr error
	prepares   int
	projects   int
}

func (projector *queryScopedPriceProjector) ProjectAttempt(context.Context, usage.NetworkAttempt) (*int64, bool, error) {
	projector.projects++
	return usage.Int64(projector.cost), true, nil
}

func (projector *queryScopedPriceProjector) PrepareCurrent(context.Context) (PriceProjector, error) {
	projector.prepares++
	if projector.prepareErr != nil {
		return nil, projector.prepareErr
	}
	return projector, nil
}
