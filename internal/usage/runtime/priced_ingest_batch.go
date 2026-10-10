package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type publicSnapshotDocument struct {
	CatalogVersion string        `json:"catalogVersion"`
	Entry          pricing.Entry `json:"entry"`
}

func (adapter *Pricing) priceIngestBatch(ctx context.Context, input usage.IngestBatch) (usage.IngestBatch, error) {
	if err := contextError(ctx); err != nil {
		return usage.IngestBatch{}, err
	}
	batch := cloneIngestBatch(input)
	batch.Attempts = append(batch.Attempts, inferredAttempts(batch)...)
	if len(batch.Attempts) == 0 {
		return batch, nil
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return usage.IngestBatch{}, err
	}
	aliases := adapter.currentAliases()
	snapshots := dedupePricingSnapshots(batch.PricingSnapshots)
	for index := range batch.Attempts {
		if err := ctx.Err(); err != nil {
			return usage.IngestBatch{}, err
		}
		snapshot, found, err := priceAttempt(sources, aliases, &batch.Attempts[index])
		if err != nil {
			return usage.IngestBatch{}, err
		}
		if found {
			snapshots[snapshot.ID] = snapshot
		}
	}
	batch.PricingSnapshots = sortedPricingSnapshots(snapshots)
	return batch, nil
}

func priceAttempt(
	sources pricing.Sources,
	aliases map[string]string,
	attempt *usage.NetworkAttempt,
) (usage.PricingSnapshot, bool, error) {
	input := pricingAttempt(*attempt)
	resolution, found := pricing.ResolveWithSources(sources, pricingResolveInput(input, aliases))
	result := pricing.EstimateResolved(sources, resolution, input)
	freezeAttemptPrice(attempt, result)
	if !found || result.PricingSnapshotID == "" {
		return usage.PricingSnapshot{}, false, nil
	}
	// 快照版本必须取 resolution.Version:社区价是 litellm:<sha>,与精选表版本不同。
	snapshot, err := buildPricingSnapshot(resolution.Version, resolution.Entry, result.PricingSnapshotID)
	return snapshot, err == nil, err
}

func freezeAttemptPrice(attempt *usage.NetworkAttempt, result pricing.Result) {
	attempt.CostMicroUSD = cloneInt64(result.CostMicroUSD)
	attempt.CostCovered = result.Coverage
	attempt.CostFormula = result.Rule
	attempt.CostUnknownReason = ""
	attempt.PricingSnapshotID = result.PricingSnapshotID
	// 来源只跟着定出的价走:没定出价的行来源为空,重算时才会被「未定价」范围选中。
	attempt.CostSource = ""
	if result.Coverage {
		attempt.CostSource = string(result.Source)
	} else {
		attempt.CostUnknownReason = result.Rule
	}
}

func buildPricingSnapshot(version string, entry pricing.Entry, wantID string) (usage.PricingSnapshot, error) {
	normalized := normalizedPricingEntry(entry)
	payload, err := json.Marshal(publicSnapshotDocument{CatalogVersion: version, Entry: normalized})
	if err != nil {
		return usage.PricingSnapshot{}, fmt.Errorf("encode pricing snapshot: %w", err)
	}
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	if wantID != "sha256:"+digest {
		return usage.PricingSnapshot{}, fmt.Errorf("pricing snapshot identity mismatch")
	}
	return usage.PricingSnapshot{
		ID: wantID, Version: version + ":" + digest,
		EffectiveAt: normalized.EffectiveFrom, CatalogJSON: string(payload),
		SourceURL: normalized.SourceURL, CreatedAt: normalized.EffectiveFrom,
	}, nil
}

func normalizedPricingEntry(entry pricing.Entry) pricing.Entry {
	entry.Aliases = append([]string(nil), entry.Aliases...)
	entry.SourceURLs = append([]string(nil), entry.SourceURLs...)
	sort.Strings(entry.Aliases)
	sort.Strings(entry.SourceURLs)
	entry.Region, entry.Tier = normalizedPricingRoute(entry.Region, entry.Tier)
	entry.EffectiveFrom = entry.EffectiveFrom.UTC()
	if entry.EffectiveTo != nil {
		value := entry.EffectiveTo.UTC()
		entry.EffectiveTo = &value
	}
	return entry
}

func normalizedPricingRoute(region, tier string) (string, string) {
	if region == "" {
		region = "global"
	}
	if tier == "" {
		tier = "default"
	}
	return region, tier
}

func dedupePricingSnapshots(items []usage.PricingSnapshot) map[string]usage.PricingSnapshot {
	result := make(map[string]usage.PricingSnapshot, len(items))
	for _, item := range items {
		if _, exists := result[item.ID]; !exists {
			result[item.ID] = item
		}
	}
	return result
}

func sortedPricingSnapshots(items map[string]usage.PricingSnapshot) []usage.PricingSnapshot {
	result := make([]usage.PricingSnapshot, 0, len(items))
	for _, item := range items {
		result = append(result, item)
	}
	sort.Slice(result, func(left, right int) bool { return result[left].ID < result[right].ID })
	return result
}
