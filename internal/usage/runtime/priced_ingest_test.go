package runtime

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

func TestPricedIngestFreezesSnapshotWhileCurrentProjectionChanges(t *testing.T) {
	ctx := context.Background()
	catalog := pricedIngestCatalog("1")
	catalogRuntime := &catalogRuntimeStub{catalog: catalog}
	projector, err := NewPricing(catalogRuntime)
	if err != nil {
		t.Fatal(err)
	}
	projector.PublishModelAliases(map[string]string{"local-model": "official-model"})
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ingest, err := NewPricedIngest(db, projector)
	if err != nil {
		t.Fatal(err)
	}
	historyBatch := pricedIngestBatch("local-model")
	historyBatch.Attempts = nil
	source := historyRequestCollector{batch: historyBatch}
	if _, err := collector.NewCoordinator(ingest, source).Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}

	snapshot := dashboardCost(t, dashboardCostInput{db: db, mode: usage.PricingModeSnapshot})
	catalogRuntime.catalog = pricedIngestCatalog("3")
	current := dashboardCost(t, dashboardCostInput{db: db, mode: usage.PricingModeCurrent, projector: projector})
	again := dashboardCost(t, dashboardCostInput{db: db, mode: usage.PricingModeSnapshot})
	if snapshot != 1_000_000 || again != snapshot || current != 3_000_000 {
		t.Fatalf("snapshot/current costs = %d/%d/%d", snapshot, again, current)
	}
	detail, err := db.GetRequest(ctx, "request-priced", nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt := detail.Attempts[0]
	if attempt.PricingSnapshotID == "" || attempt.CostFormula != "base" ||
		!attempt.CostCovered || attempt.CostUnknownReason != "" {
		t.Fatalf("frozen attempt = %#v", attempt)
	}
	assertReplayKeepsSnapshot(t, replayAssertion{ingest: ingest, db: db, batch: historyBatch,
		snapshotID: attempt.PricingSnapshotID, cost: snapshot})
}

func TestPricedIngestLoadsOnceDeduplicatesAndDoesNotMutateCaller(t *testing.T) {
	catalogRuntime := &catalogRuntimeStub{catalog: pricedIngestCatalog("1")}
	projector, _ := NewPricing(catalogRuntime)
	sink := &pricedIngestSink{}
	ingest, err := NewPricedIngest(sink, projector)
	if err != nil {
		t.Fatal(err)
	}
	batch := pricedIngestBatch("official-model")
	batch.Attempts = append(batch.Attempts, batch.Attempts[0])
	batch.Attempts[1].ID = "attempt-priced-2"
	local := time.FixedZone("UTC+8", 8*60*60)
	batch.Attempts[0].StartedAt = batch.Attempts[0].StartedAt.In(local)
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if catalogRuntime.loads != 1 || len(sink.batch.PricingSnapshots) != 1 {
		t.Fatalf("catalog loads/snapshots = %d/%d", catalogRuntime.loads, len(sink.batch.PricingSnapshots))
	}
	if batch.Attempts[0].CostMicroUSD != nil || batch.Attempts[0].PricingSnapshotID != "" ||
		batch.Attempts[0].StartedAt.Location() != local || len(batch.PricingSnapshots) != 0 {
		t.Fatalf("caller batch was mutated: %#v", batch)
	}
	first, second := sink.batch.Attempts[0], sink.batch.Attempts[1]
	if first.PricingSnapshotID == "" || first.PricingSnapshotID != second.PricingSnapshotID {
		t.Fatalf("attempt snapshots = %q/%q", first.PricingSnapshotID, second.PricingSnapshotID)
	}
}

func TestPricedIngestForwardsBatchWithoutPriceableFactsWithoutCatalog(t *testing.T) {
	catalogRuntime := &catalogRuntimeStub{loadErr: context.DeadlineExceeded}
	projector, _ := NewPricing(catalogRuntime)
	sink := &pricedIngestSink{}
	ingest, _ := NewPricedIngest(sink, projector)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Events: []usage.Event{{ID: "event-only", Type: "heartbeat", At: time.Now().UTC(),
			CaptureLevel: usage.CaptureLevelTransportFull}},
		Artifacts: []usage.Artifact{{Content: make([]byte, 0)}},
	}
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if catalogRuntime.loads != 0 || len(sink.batch.Events) != 1 || sink.batch.Artifacts[0].Content == nil {
		t.Fatalf("catalog loads/events = %d/%d", catalogRuntime.loads, len(sink.batch.Events))
	}
}

func TestPricedIngestSynthesizesOnlyReliableMissingAttempts(t *testing.T) {
	projector, _ := NewPricing(&catalogRuntimeStub{catalog: pricedIngestCatalog("1")})
	sink := &pricedIngestSink{}
	ingest, _ := NewPricedIngest(sink, projector)
	batch := pricedIngestBatch("official-model")
	batch.Attempts = nil
	unreliable := batch.Requests[0]
	unreliable.ID = "request-unreliable"
	unreliable.TokenUsage = usage.TokenUsage{}
	withReal := batch.Requests[0]
	withReal.ID = "request-real"
	batch.Requests = append(batch.Requests, unreliable, withReal)
	realAttempt := pricedIngestBatch("official-model").Attempts[0]
	realAttempt.ID, realAttempt.RequestID = "attempt-real", withReal.ID
	batch.Attempts = []usage.NetworkAttempt{realAttempt}
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if len(sink.batch.Attempts) != 2 {
		t.Fatalf("priced attempts = %#v", sink.batch.Attempts)
	}
	inferred := sink.batch.Attempts[1]
	if inferred.ID != usage.RequestInferredAttemptID("request-priced") ||
		!usage.IsRequestInferredAttempt(inferred) || inferred.Status != "" || inferred.HTTPStatus != 0 ||
		inferred.Error != "" || inferred.AttemptNumber != 1 {
		t.Fatalf("inferred attempt = %#v", inferred)
	}
}

func TestInferredPricingRouteUsesSourceDefaults(t *testing.T) {
	request := pricedIngestBatch("official-model").Requests[0]
	request.Provider = ""
	request.SourceID = usage.SourceCodex
	if provider, surface := inferredPricingRoute(request); provider != "openai" || surface != "api" {
		t.Fatalf("Codex route = %q/%q", provider, surface)
	}
	request.SourceID = usage.SourceClaude
	if provider, surface := inferredPricingRoute(request); provider != "anthropic" || surface != "api" {
		t.Fatalf("Claude route = %q/%q", provider, surface)
	}
}

func TestPricedIngestPreservesRangeAndUnknownAsNullCost(t *testing.T) {
	catalogRuntime := &catalogRuntimeStub{catalog: pricedIngestRangeCatalog()}
	projector, _ := NewPricing(catalogRuntime)
	projector.PublishModelAliases(map[string]string{"local-claude": "claude-priced"})
	sink := &pricedIngestSink{}
	ingest, _ := NewPricedIngest(sink, projector)
	batch := pricedIngestBatch("local-claude")
	batch.Attempts[0].Provider = "anthropic"
	batch.Attempts[0].TokenUsage = usage.TokenUsage{
		InputNonCached: usage.Int64(0), InputCacheRead: usage.Int64(0),
		InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
		InputCacheWriteUnknown: usage.Int64(1000), OutputNonReasoning: usage.Int64(0),
		OutputReasoning: usage.Int64(0),
	}
	unknown := batch.Attempts[0]
	unknown.ID, unknown.Model = "attempt-unknown", "unknown-model"
	batch.Attempts = append(batch.Attempts, unknown)
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	ranged, missing := sink.batch.Attempts[0], sink.batch.Attempts[1]
	if ranged.CostMicroUSD != nil || ranged.CostCovered || ranged.CostUnknownReason != "cache_write_ttl_unknown" ||
		ranged.PricingSnapshotID == "" {
		t.Fatalf("ranged attempt = %#v", ranged)
	}
	if missing.CostMicroUSD != nil || missing.CostCovered || missing.CostUnknownReason != "model_unpriced" ||
		missing.PricingSnapshotID != "" {
		t.Fatalf("unknown attempt = %#v", missing)
	}
	if len(sink.batch.PricingSnapshots) != 1 {
		t.Fatalf("pricing snapshots = %#v", sink.batch.PricingSnapshots)
	}
	document := sink.batch.PricingSnapshots[0].CatalogJSON
	if strings.Contains(document, "local-claude") || !strings.Contains(document, `"catalogVersion":"catalog-range"`) ||
		!strings.Contains(document, `"region":"global"`) || !strings.Contains(document, `"tier":"default"`) {
		t.Fatalf("public normalized snapshot = %s", document)
	}
}

type dashboardCostInput struct {
	db        *store.Store
	mode      usage.PricingMode
	projector store.PriceProjector
}

func dashboardCost(t *testing.T, input dashboardCostInput) int64 {
	t.Helper()
	dashboard, err := input.db.GetDashboard(context.Background(), usage.DashboardFilter{
		FromUTC: time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		ToUTC:   time.Date(2026, 8, 11, 0, 0, 0, 0, time.UTC), Timezone: "UTC", PricingMode: input.mode,
	}, store.QueryOptions{PriceProjector: input.projector})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.EstimatedCostMicroUSD == nil {
		t.Fatalf("dashboard cost is unknown: %#v", dashboard.PriceCoverage)
	}
	return *dashboard.EstimatedCostMicroUSD
}

type replayAssertion struct {
	ingest     *PricedIngest
	db         *store.Store
	batch      usage.IngestBatch
	snapshotID string
	cost       int64
}

func assertReplayKeepsSnapshot(t *testing.T, input replayAssertion) {
	t.Helper()
	if err := input.ingest.Ingest(context.Background(), input.batch); err != nil {
		t.Fatal(err)
	}
	detail, err := input.db.GetRequest(context.Background(), "request-priced", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := detail.Attempts[0].PricingSnapshotID; got != input.snapshotID {
		t.Fatalf("replay rewrote frozen snapshot: got %q want %q", got, input.snapshotID)
	}
	got := dashboardCost(t, dashboardCostInput{db: input.db, mode: usage.PricingModeSnapshot})
	if got != input.cost {
		t.Fatalf("replay rewrote frozen cost: got %d want %d", got, input.cost)
	}
}

func pricedIngestBatch(model string) usage.IngestBatch {
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	zero := usage.Int64(0)
	tokens := usage.TokenUsage{
		InputNonCached: usage.Int64(1_000_000), InputCacheRead: zero,
		InputCacheWrite: zero, OutputNonReasoning: zero, OutputReasoning: zero,
	}
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session-priced", SourceID: usage.SourceCodex,
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at, TokenUsage: tokens}},
		Requests: []usage.LogicalRequest{{ID: "request-priced", SessionID: "session-priced",
			SourceID: usage.SourceCodex, Model: model, CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: at, EndedAt: at, TokenUsage: tokens}},
		Attempts: []usage.NetworkAttempt{{ID: "attempt-priced", RequestID: "request-priced",
			SourceID: usage.SourceCodex, Provider: "openai", BillingSurface: "api", Model: model,
			AttemptNumber: 1, CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: at, EndedAt: at, TokenUsage: tokens}},
	}
}

func pricedIngestCatalog(inputRate string) pricing.Catalog {
	outputRate := "2"
	return pricing.Catalog{Version: "catalog-v1", Entries: []pricing.Entry{{
		Provider: "openai", BillingSurface: "api", CanonicalModel: "official-model",
		EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Currency: "USD",
		Unit: "USD/MTok", Rates: pricing.Rates{Input: &inputRate, Output: &outputRate},
		SourceURL: "https://developers.openai.com/api/docs/models/official-model",
	}}}
}

func pricedIngestRangeCatalog() pricing.Catalog {
	read, write5m, write1h, output := "0.1", "1", "2", "3"
	return pricing.Catalog{Version: "catalog-range", Entries: []pricing.Entry{{
		Provider: "anthropic", BillingSurface: "api", CanonicalModel: "claude-priced",
		EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Currency: "USD",
		Unit: "USD/MTok", Rates: pricing.Rates{CacheRead: &read, CacheWrite5m: &write5m,
			CacheWrite1h: &write1h, Output: &output},
		SourceURL: "https://platform.claude.com/docs/en/about-claude/pricing",
	}}}
}

type pricedIngestSink struct{ batch usage.IngestBatch }

func (sink *pricedIngestSink) Ingest(_ context.Context, batch usage.IngestBatch) error {
	sink.batch = batch
	return nil
}

func (*pricedIngestSink) LoadCheckpoint(context.Context, string, string) (usage.CollectorCheckpoint, bool, error) {
	return usage.CollectorCheckpoint{}, false, nil
}

func (*pricedIngestSink) IsTombstoned(context.Context, string) (bool, error) { return false, nil }

func (*pricedIngestSink) RecordCollectorOutcome(context.Context, usage.CollectReport, usage.SourceHealth, []usage.DataGap) error {
	return nil
}
