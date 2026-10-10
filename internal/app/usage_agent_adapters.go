package app

import (
	"fmt"

	"cursor/internal/appdata"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/pricing"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

type usageAgentAdapters struct {
	repository  *usageruntime.HealthDecoratedRepository
	artifacts   *usageruntime.ArtifactReader
	events      *usageruntime.EventRepository
	evidence    *usageruntime.EvidenceStore
	rawCursors  *usageruntime.RawBodyCursorAdapter
	diagnostics *usageruntime.PersistentFanoutDiagnosticSink
	outbox      *usageruntime.OutboxRegistry
	pricing     *usageruntime.Pricing
	ingest      *usageruntime.PricedIngest
	health      *usageruntime.RuntimeHealth
	runtimeGaps *usageruntime.RuntimeGapSink
	indexing    *usageruntime.IncrementalIndexHook
	community   *pricing.CommunityFetcher
}

func wireUsageOutbox(
	adapters *usageAgentAdapters, catalog *usageruntime.ExporterSnapshotCatalog,
) (map[overlay.Source]string, *usageruntime.CurrentFanoutAppender, error) {
	sourceTokens, err := loadUsageAgentSourceTokens()
	if err != nil {
		return nil, nil, err
	}
	appender := usageruntime.NewCurrentFanoutAppender()
	resolver, err := usageruntime.NewExporterSnapshotResolver(usageruntime.ExporterSnapshotResolverConfig{
		Catalog: catalog, Appender: appender,
		LocalTokens:    []string{sourceTokens[overlay.Claude], sourceTokens[overlay.Codex]},
		LocalEndpoints: []string{otel.DefaultAddress},
	})
	if err != nil {
		return nil, nil, err
	}
	adapters.outbox = usageruntime.NewOutboxRegistry(usageruntime.OutboxRegistryConfig{
		Diagnostics: adapters.diagnostics, Resolver: resolver, Health: adapters.health,
	})
	return sourceTokens, appender, nil
}

func buildUsageAgentAdapters(database *store.Store, blobs store.BlobStore) (usageAgentAdapters, error) {
	indexedIngest, indexing, err := buildUsageIndexAdapters(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	community, err := pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})
	if err != nil {
		return usageAgentAdapters{}, fmt.Errorf("create community price fetcher: %w", err)
	}
	pricingAdapter, pricedIngest, repository, err := buildUsagePricingAdapters(database, indexedIngest, community)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	health := usageruntime.NewRuntimeHealth()
	runtimeGaps, err := usageruntime.NewRuntimeGapSink(pricedIngest, health)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	healthRepository, err := usageruntime.NewHealthDecoratedRepository(repository, health)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	artifacts, err := usageruntime.NewArtifactReader(database, blobs)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	events, err := usageruntime.NewEventRepository(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	evidence, err := usageruntime.NewEvidenceStore(blobs)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	rawCursors, err := usageruntime.NewRawBodyCursorStore(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	diagnostics, err := usageruntime.NewPersistentFanoutDiagnosticSink(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	return usageAgentAdapters{repository: healthRepository,
		artifacts: artifacts, events: events, evidence: evidence, rawCursors: rawCursors,
		diagnostics: diagnostics, pricing: pricingAdapter, ingest: pricedIngest,
		health: health, runtimeGaps: runtimeGaps, indexing: indexing, community: community}, nil
}

func buildUsageIndexAdapters(
	database *store.Store,
) (collector.IngestStore, *usageruntime.IncrementalIndexHook, error) {
	indexer, err := usageruntime.NewIncrementalIndexer(database, database)
	if err != nil {
		return nil, nil, err
	}
	indexedIngest, err := usageruntime.NewIndexedIngest(database, indexer)
	if err != nil {
		return nil, nil, err
	}
	indexing, err := usageruntime.NewIncrementalIndexHook(indexer)
	return indexedIngest, indexing, err
}

func buildUsagePricingAdapters(
	database *store.Store, ingest collector.IngestStore, community *pricing.CommunityFetcher,
) (*usageruntime.Pricing, *usageruntime.PricedIngest, *usageruntime.Repository, error) {
	updater, err := pricing.NewUpdater(usagePriceUpdateConfig(database, community))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create usage pricing updater: %w", err)
	}
	pricingAdapter, err := usageruntime.NewPricing(updater)
	if err != nil {
		return nil, nil, nil, err
	}
	pricedIngest, err := usageruntime.NewPricedIngest(ingest, pricingAdapter)
	if err != nil {
		return nil, nil, nil, err
	}
	repository, err := usageruntime.NewRepository(database, pricingAdapter)
	return pricingAdapter, pricedIngest, repository, err
}

// usagePriceUpdateConfig 让「检查价格表」装新表之前先改写设置行:已安装表与 main 构建共用,
// 装上之后 main 就拿它校验设置里的别名。
func usagePriceUpdateConfig(database *store.Store, community *pricing.CommunityFetcher) pricing.UpdateConfig {
	return pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: community,
		BeforeInstall: database.PrepareSettingsForCatalogInstall}
}
