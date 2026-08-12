package store

import (
	"context"
	"errors"
	"testing"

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
	if snapshot.EstimatedCostMicroUSD == nil || *snapshot.EstimatedCostMicroUSD != 25 {
		t.Fatalf("snapshot cost = %v, want 25", snapshot.EstimatedCostMicroUSD)
	}
	if current.EstimatedCostMicroUSD == nil || *current.EstimatedCostMicroUSD != 90 {
		t.Fatalf("current cost = %v, want 90", current.EstimatedCostMicroUSD)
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
