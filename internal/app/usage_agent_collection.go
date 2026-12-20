package app

import (
	"context"
	"errors"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/collector/claude"
	"cursor/internal/usage/collector/codex"
	"cursor/internal/usage/collector/legacy"
	"cursor/internal/usage/store"
)

func newUsageCollectors(database *store.Store) []collector.Collector {
	discovery := store.NewDiscoveryIndexRepository(database)
	codexPlanner := codex.RawAppendPlannerFunc(func(ctx context.Context,
		request usage.ArtifactAppendRequest,
	) (usage.ArtifactAppendSeed, error) {
		seed, err := database.PrepareLineArtifactAppend(ctx, request)
		if errors.Is(err, store.ErrArtifactAppendRequiresRebuild) {
			return usage.ArtifactAppendSeed{}, errors.Join(codex.ErrRawAppendRequiresRebuild, err)
		}
		return seed, err
	})
	claudePlanner := claude.RawAppendPlannerFunc(func(ctx context.Context,
		request usage.ArtifactAppendRequest,
	) (usage.ArtifactAppendSeed, error) {
		seed, err := database.PrepareLineArtifactAppend(ctx, request)
		if errors.Is(err, store.ErrArtifactAppendRequiresRebuild) {
			return usage.ArtifactAppendSeed{}, errors.Join(claude.ErrRawAppendRequiresRebuild, err)
		}
		return seed, err
	})
	return []collector.Collector{
		claude.New(claude.Options{SummaryOnly: true, DiscoveryIndex: discovery, DiscoveryRecords: discovery,
			RawAppendPlanner: claudePlanner}),
		codex.NewPersistent(discovery, codexPlanner),
		legacy.New(appdata.UsageFilePath()),
	}
}
