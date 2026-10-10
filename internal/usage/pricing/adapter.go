package pricing

import (
	"time"

	usagecontract "cursor/internal/usage"
)

// ToUsagePricingSettingsView adapts the pure projection to the root settings contract.
func ToUsagePricingSettingsView(view PricingSettingsView) usagecontract.PricingSettingsView {
	effectiveAt := view.EffectiveAt.UTC()
	return usagecontract.PricingSettingsView{
		CatalogVersion:  view.CatalogVersion,
		EffectiveAt:     effectiveAt,
		OfficialModels:  rootModelOptions(view.OfficialModels),
		CurrentPrices:   rootPriceEntries(view.OfficialModels, effectiveAt),
		ModelAliases:    aliasMap(view.Aliases),
		UnknownModels:   rootUnknownModels(view.UnknownQueue),
		CommunityTable:  rootCommunityTable(view.Community),
		CommunityModels: rootCommunityModels(view.CommunityModels),
		PriceMismatches: rootPriceMismatches(view.PriceMismatches),
	}
}

func rootModelOptions(options []OfficialModelOption) []usagecontract.CatalogModelOption {
	result := make([]usagecontract.CatalogModelOption, 0, len(options))
	for _, option := range options {
		result = append(result, usagecontract.CatalogModelOption{
			Provider: option.Provider, Model: option.CanonicalModel,
			CanonicalModel: option.CanonicalModel, Value: option.CanonicalModel,
			BillingSurface: option.BillingSurface, Region: option.Region, Tier: option.Tier,
		})
	}
	return result
}

func rootPriceEntries(options []OfficialModelOption, at time.Time) []usagecontract.PriceEntrySummary {
	result := make([]usagecontract.PriceEntrySummary, 0, len(options))
	for _, option := range options {
		result = append(result, usagecontract.PriceEntrySummary{
			Provider: option.Provider, Model: option.CanonicalModel,
			BillingSurface: option.BillingSurface, Region: option.Region, Tier: option.Tier,
			Rates: rootRates(option.Rates), SourceURL: option.SourceURL, EffectiveAt: at,
			ToolUnit:      option.ToolUnit,
			EffectiveFrom: formatEffectiveDate(option.EffectiveFrom),
			EffectiveTo:   formatOptionalEffectiveDate(option.EffectiveTo),
		})
	}
	return result
}

func rootRates(rates Rates) usagecontract.PriceRates {
	return usagecontract.PriceRates{
		Input: cloneString(rates.Input), CacheRead: cloneString(rates.CacheRead),
		CacheWrite: cloneString(rates.CacheWrite), CacheWrite5m: cloneString(rates.CacheWrite5m),
		CacheWrite1h: cloneString(rates.CacheWrite1h), Output: cloneString(rates.Output),
		Tool: cloneString(rates.Tool),
	}
}

func aliasMap(mappings []AliasMapping) map[string]string {
	result := make(map[string]string, len(mappings))
	for _, mapping := range mappings {
		result[mapping.Alias] = mapping.CanonicalModel
	}
	return result
}

func rootUnknownModels(models []UnknownModel) []usagecontract.UnknownModel {
	result := make([]usagecontract.UnknownModel, 0, len(models))
	for _, model := range models {
		result = append(result, usagecontract.UnknownModel{Provider: model.Provider, Model: model.Model, Count: model.Count, Reason: model.Reason})
	}
	return result
}

func formatEffectiveDate(value time.Time) string {
	return value.UTC().Format(time.RFC3339)
}

func formatOptionalEffectiveDate(value *time.Time) string {
	if value == nil {
		return ""
	}
	return formatEffectiveDate(*value)
}
