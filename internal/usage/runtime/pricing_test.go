package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

func TestPricingProjectsSettingsAndCurrentAttempt(t *testing.T) {
	catalog := testCatalog(t)
	runtime := &catalogRuntimeStub{catalog: catalog}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	adapter.PublishModelAliases(map[string]string{"local-terra": "gpt-5.6-terra"})
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	view, err := adapter.Project(context.Background(), pricing.SettingsProjectionInput{
		At: at, Aliases: map[string]string{"local-terra": "gpt-5.6-terra"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.CatalogVersion != catalog.Version || len(view.OfficialModels) == 0 {
		t.Fatalf("projected view = %#v", view)
	}
	cost, covered, err := adapter.ProjectAttempt(context.Background(), usage.NetworkAttempt{
		Provider: "openai", BillingSurface: "api", Model: "local-terra", StartedAt: at,
		TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(100_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite: usage.Int64(0), InputCacheWrite5m: usage.Int64(0),
			InputCacheWrite1h: usage.Int64(0), OutputNonReasoning: usage.Int64(0),
			OutputReasoning: usage.Int64(0),
		},
	})
	if err != nil || !covered || cost == nil || *cost != 200_000 {
		t.Fatalf("ProjectAttempt() cost=%v covered=%v err=%v", cost, covered, err)
	}
}

func TestPricingProjectionDoesNotPublishUncommittedAliases(t *testing.T) {
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: testCatalog(t)})
	if err != nil {
		t.Fatal(err)
	}
	adapter.PublishModelAliases(map[string]string{"committed": "gpt-5.6-terra"})
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	_, err = adapter.Project(context.Background(), pricing.SettingsProjectionInput{
		At: at, Aliases: map[string]string{"staged": "gpt-5.6-terra"},
	})
	if err != nil {
		t.Fatal(err)
	}
	aliases := adapter.currentAliases()
	if aliases["committed"] != "gpt-5.6-terra" || aliases["staged"] != "" {
		t.Fatalf("active aliases changed before settings CAS: %#v", aliases)
	}
}

func TestPricingRootProjectionIsDetached(t *testing.T) {
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: testCatalog(t)})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	view, err := adapter.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: at})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.CurrentPrices) == 0 || view.CurrentPrices[0].Rates.Input == nil {
		t.Fatalf("root view = %#v", view)
	}
	original := *view.CurrentPrices[0].Rates.Input
	*view.CurrentPrices[0].Rates.Input = "changed"
	again, err := adapter.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: at})
	if err != nil {
		t.Fatal(err)
	}
	if got := *again.CurrentPrices[0].Rates.Input; got != original {
		t.Fatalf("root price aliased prior result: %q", got)
	}
}

func TestPricingProjectAttemptPreservesUnpricedToolCalls(t *testing.T) {
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: testCatalog(t)})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	if _, err := adapter.Project(context.Background(), pricing.SettingsProjectionInput{At: at}); err != nil {
		t.Fatal(err)
	}
	zero := usage.Int64(0)
	cost, covered, err := adapter.ProjectAttempt(context.Background(), usage.NetworkAttempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex", StartedAt: at,
		ToolCalls: 1, TokenUsage: usage.TokenUsage{
			InputNonCached: zero, InputCacheRead: zero, InputCacheWrite: zero,
			InputCacheWrite5m: zero, InputCacheWrite1h: zero,
			OutputNonReasoning: zero, OutputReasoning: zero,
		},
	})
	if err != nil || covered || cost != nil {
		t.Fatalf("unpriced tool attempt cost=%v covered=%v err=%v", cost, covered, err)
	}
}

func TestPricingCheckForwardsAliasesAndPreservesErrors(t *testing.T) {
	sentinel := errors.New("check failed")
	runtime := &catalogRuntimeStub{catalog: testCatalog(t), checkErr: sentinel}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	input := pricing.CheckInput{At: time.Now().UTC(), Aliases: map[string]string{"x": "gpt-5.6-terra"}}
	_, err = adapter.Check(context.Background(), input)
	if !errors.Is(err, sentinel) {
		t.Fatalf("Check() error = %v", err)
	}
	input.Aliases["x"] = "mutated"
	if runtime.checked.Aliases["x"] != "gpt-5.6-terra" {
		t.Fatal("Check passed caller-owned aliases")
	}
}

func TestPricingRejectsNilRuntimeAndCancellation(t *testing.T) {
	if _, err := NewPricing(nil); err == nil {
		t.Fatal("NewPricing(nil) succeeded")
	}
	runtime := &catalogRuntimeStub{catalog: testCatalog(t)}
	adapter, _ := NewPricing(runtime)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := adapter.Project(ctx, pricing.SettingsProjectionInput{At: time.Now().UTC()})
	if !errors.Is(err, context.Canceled) || runtime.loads != 0 {
		t.Fatalf("Project() error=%v loads=%d", err, runtime.loads)
	}
}

func TestPricingPreparesOneCurrentCatalogProjector(t *testing.T) {
	runtime := &catalogRuntimeStub{catalog: testCatalog(t)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	prepared := queryScopedPricing(t, adapter, context.Background())
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	for range 2 {
		cost, covered, err := prepared.ProjectAttempt(context.Background(), pricedAttempt(at))
		if err != nil || !covered || cost == nil || *cost != 200_000 {
			t.Fatalf("prepared ProjectAttempt() cost=%v covered=%v err=%v", cost, covered, err)
		}
	}
	if runtime.loads != 1 {
		t.Fatalf("CurrentCatalog() calls = %d, want 1", runtime.loads)
	}
}

func TestPricingCurrentPreparationHonorsCancellationAndCatalogError(t *testing.T) {
	catalogErr := errors.New("catalog unavailable")
	tests := []struct {
		name    string
		ctx     context.Context
		runtime *catalogRuntimeStub
		want    error
		loads   int
	}{
		{"canceled", canceledContext(), &catalogRuntimeStub{catalog: testCatalog(t)}, context.Canceled, 0},
		{"catalog error", context.Background(), &catalogRuntimeStub{loadErr: catalogErr}, catalogErr, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter, err := NewPricing(test.runtime)
			if err != nil {
				t.Fatal(err)
			}
			_, err = queryScopedPricingResult(adapter, test.ctx)
			if !errors.Is(err, test.want) {
				t.Fatalf("PrepareCurrent() error = %v, want %v", err, test.want)
			}
			if test.runtime.loads != test.loads {
				t.Fatalf("CurrentCatalog() calls = %d, want %d", test.runtime.loads, test.loads)
			}
		})
	}
}

func TestPricingCurrentPreparationRejectsCancellationDuringCatalogLoad(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runtime := &catalogRuntimeStub{catalog: testCatalog(t), onLoad: cancel}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	_, err = queryScopedPricingResult(adapter, ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PrepareCurrent() error = %v, want context canceled", err)
	}
	if runtime.loads != 1 {
		t.Fatalf("CurrentCatalog() calls = %d, want 1", runtime.loads)
	}
}

func TestPricingCurrentPreparationReloadsCatalogForEachQuery(t *testing.T) {
	runtime := &catalogRuntimeStub{catalog: testCatalog(t)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := queryScopedPricingResult(adapter, context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.loads != 2 {
		t.Fatalf("CurrentCatalog() calls = %d, want 2", runtime.loads)
	}
}

func pricedAttempt(at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-terra", StartedAt: at,
		TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(100_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite: usage.Int64(0), InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
			OutputNonReasoning: usage.Int64(0), OutputReasoning: usage.Int64(0)}}
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

type currentPricingPreparer interface {
	PrepareCurrent(context.Context) (store.PriceProjector, error)
}

func queryScopedPricing(t *testing.T, adapter *Pricing, ctx context.Context) store.PriceProjector {
	t.Helper()
	prepared, err := queryScopedPricingResult(adapter, ctx)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

func queryScopedPricingResult(adapter *Pricing, ctx context.Context) (store.PriceProjector, error) {
	preparer, ok := any(adapter).(currentPricingPreparer)
	if !ok {
		return nil, errors.New("Pricing does not prepare query-scoped projections")
	}
	return preparer.PrepareCurrent(ctx)
}

type catalogRuntimeStub struct {
	catalog         pricing.Catalog
	community       *pricing.CommunityTable
	communityStatus pricing.CommunityStatus
	loadErr         error
	checkErr        error
	checked         pricing.CheckInput
	loads           int
	onLoad          func()
}

func (runtime *catalogRuntimeStub) CurrentCatalog(context.Context) (pricing.Catalog, error) {
	runtime.loads++
	if runtime.onLoad != nil {
		runtime.onLoad()
	}
	return runtime.catalog, runtime.loadErr
}

func (runtime *catalogRuntimeStub) CurrentCommunity(ctx context.Context) (*pricing.CommunityTable, error) {
	return runtime.community, ctx.Err()
}

func (runtime *catalogRuntimeStub) CommunityStatus(context.Context) (pricing.CommunityStatus, error) {
	return runtime.communityStatus, nil
}

func (runtime *catalogRuntimeStub) Check(_ context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	runtime.checked = input
	return pricing.UpdateResult{CatalogVersion: runtime.catalog.Version}, runtime.checkErr
}

func testCatalog(t *testing.T) pricing.Catalog {
	t.Helper()
	catalog, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestPricingProjectionCarriesCommunityStatus(t *testing.T) {
	fetched := time.Date(2026, 10, 9, 6, 0, 0, 0, time.UTC)
	runtime := &catalogRuntimeStub{catalog: testCatalog(t), communityStatus: pricing.CommunityStatus{
		Version: "litellm:0123456789ab", SHA256: strings.Repeat("a", 64), Entries: 321, FetchedAt: fetched}}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	models := []pricing.CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	view, err := adapter.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: fetched, CommunityModels: models})
	if err != nil {
		t.Fatal(err)
	}
	table := view.CommunityTable
	if table.Entries != 321 || table.FetchedAt == nil || !table.FetchedAt.Equal(fetched) {
		t.Fatalf("community table = %#v", table)
	}
	models[0].Count = 99
	if len(view.CommunityModels) != 1 || view.CommunityModels[0].Count != 4 {
		t.Fatalf("community models = %#v", view.CommunityModels)
	}
}
