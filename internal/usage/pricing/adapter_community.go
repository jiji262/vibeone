package pricing

import usagecontract "cursor/internal/usage"

// rootCommunityTable:正在用内置副本时不写 fetchedAt(前端据此显示「内置副本」)。
func rootCommunityTable(status CommunityStatus) usagecontract.CommunityTableStatus {
	table := usagecontract.CommunityTableStatus{SHA256: status.SHA256, Entries: status.Entries}
	if !status.Bundled && !status.FetchedAt.IsZero() {
		fetched := status.FetchedAt.UTC()
		table.FetchedAt = &fetched
	}
	return table
}

func rootCommunityModels(models []CommunityModelUsage) []usagecontract.CommunityModelUsage {
	result := make([]usagecontract.CommunityModelUsage, 0, len(models))
	for _, model := range models {
		result = append(result, usagecontract.CommunityModelUsage{Provider: model.Provider, Model: model.Model, Count: model.Count})
	}
	return result
}

func rootPriceMismatches(mismatches []PriceMismatch) []usagecontract.PriceMismatch {
	result := make([]usagecontract.PriceMismatch, 0, len(mismatches))
	for _, mismatch := range mismatches {
		result = append(result, usagecontract.PriceMismatch{Provider: mismatch.Provider, Model: mismatch.Model,
			CatalogRates: rootRates(mismatch.CatalogRates), CommunityRates: rootRates(mismatch.CommunityRates)})
	}
	return result
}
