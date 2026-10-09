package service

import (
	"context"
	"errors"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func (service *Service) GetSettings(ctx context.Context) (usage.Settings, error) {
	return withQuery(service, ctx, "get usage settings", func(queryContext context.Context) (usage.Settings, error) {
		snapshot, err := service.settings.Load(queryContext)
		if err != nil {
			return usage.Settings{}, err
		}
		settings := service.settingsFromSnapshot(snapshot)
		if err := service.applyPricing(queryContext, &settings); err != nil {
			return usage.Settings{}, err
		}
		return cloneSettings(settings), nil
	})
}

func (service *Service) UpdateSettings(ctx context.Context, update usage.SettingsUpdate) (usage.Settings, error) {
	if err := usage.ValidateSettingsUpdate(update); err != nil {
		return usage.Settings{}, inputError("usage settings update")
	}
	return withMutation(service, ctx, "update usage settings", func(operationContext context.Context) (usage.Settings, error) {
		if err := service.lockSettings(operationContext); err != nil {
			return usage.Settings{}, err
		}
		defer service.unlockSettings()
		return service.updateSettingsLocked(operationContext, update)
	})
}

func (service *Service) updateSettingsLocked(ctx context.Context, update usage.SettingsUpdate) (usage.Settings, error) {
	for range settingsConflictRetries {
		snapshot, err := service.settings.Load(ctx)
		if err != nil {
			return usage.Settings{}, err
		}
		settings := service.rebaseSettings(snapshot, update)
		if err := service.applyPricing(ctx, &settings); err != nil {
			return usage.Settings{}, err
		}
		err = service.settings.CompareAndSwap(ctx, snapshot.Revision, settings)
		if err == nil {
			return cloneSettings(settings), nil
		}
		if !errors.Is(err, ErrSettingsConflict) {
			return usage.Settings{}, err
		}
	}
	return usage.Settings{}, ErrSettingsConflict
}

func (service *Service) rebaseSettings(snapshot SettingsSnapshot, update usage.SettingsUpdate) usage.Settings {
	settings := service.settingsFromSnapshot(snapshot)
	settings.Sources.ClaudeCode.Enabled = update.Sources.ClaudeCode.Enabled
	settings.Sources.ClaudeCode.Roots = append([]string(nil), update.Sources.ClaudeCode.Roots...)
	settings.Sources.Codex.Enabled = update.Sources.Codex.Enabled
	settings.Sources.Codex.Roots = append([]string(nil), update.Sources.Codex.Roots...)
	settings.ScanIntervalMinutes = update.ScanIntervalMinutes
	settings.BackfillDays = update.BackfillDays
	if update.ModelAliases != nil {
		settings.Pricing.ModelAliases = cloneAliases(update.ModelAliases)
	}
	if update.CommunityPriceAutoUpdate != nil {
		settings.CommunityPriceAutoUpdate = *update.CommunityPriceAutoUpdate
	}
	settings.UpdatedAt = service.now().UTC()
	return settings
}

func (service *Service) settingsFromSnapshot(snapshot SettingsSnapshot) usage.Settings {
	if !snapshot.Exists {
		settings := usage.DefaultSettings()
		settings.UpdatedAt = service.now().UTC()
		return settings
	}
	return cloneSettings(snapshot.Settings)
}

func (service *Service) applyPricing(ctx context.Context, settings *usage.Settings) error {
	unknown, err := service.repository.UnknownPricingModels(ctx)
	if err != nil {
		return err
	}
	community, err := service.repository.CommunityPricedModels(ctx)
	if err != nil {
		return err
	}
	input := pricing.SettingsProjectionInput{At: service.now().UTC(), Aliases: cloneAliases(settings.Pricing.ModelAliases),
		UnknownModels: unknown, CommunityModels: community}
	view, err := service.pricing.Project(ctx, input)
	if err != nil {
		return err
	}
	settings.Pricing = mapPricingView(view)
	settings.Pricing.CommunityTable.AutoUpdate = settings.CommunityPriceAutoUpdate
	return validateProjectedPricing(settings.Pricing)
}

func cloneSettings(settings usage.Settings) usage.Settings {
	settings.Sources.ClaudeCode = cloneSourceSettings(settings.Sources.ClaudeCode)
	settings.Sources.Codex = cloneSourceSettings(settings.Sources.Codex)
	settings.Pricing.OfficialModels = append([]usage.CatalogModelOption(nil), settings.Pricing.OfficialModels...)
	settings.Pricing.CurrentPrices = clonePriceEntries(settings.Pricing.CurrentPrices)
	settings.Pricing.ModelAliases = cloneAliases(settings.Pricing.ModelAliases)
	settings.Pricing.UnknownModels = append([]usage.UnknownModel(nil), settings.Pricing.UnknownModels...)
	usage.CloneCommunityPricing(&settings.Pricing)
	return settings
}

func cloneSourceSettings(source usage.SourceSettings) usage.SourceSettings {
	source.Roots = append([]string(nil), source.Roots...)
	source.AutoRoots = append([]string(nil), source.AutoRoots...)
	return source
}

func cloneAliases(aliases map[string]string) map[string]string {
	result := make(map[string]string, len(aliases))
	for alias, model := range aliases {
		result[alias] = model
	}
	return result
}

func clonePriceEntries(entries []usage.PriceEntrySummary) []usage.PriceEntrySummary {
	result := append([]usage.PriceEntrySummary(nil), entries...)
	for index := range result {
		rates := result[index].Rates
		result[index].Rates = usage.PriceRates{Input: cloneOptionalString(rates.Input), CacheRead: cloneOptionalString(rates.CacheRead), CacheWrite: cloneOptionalString(rates.CacheWrite), CacheWrite5m: cloneOptionalString(rates.CacheWrite5m), CacheWrite1h: cloneOptionalString(rates.CacheWrite1h), Output: cloneOptionalString(rates.Output), Tool: cloneOptionalString(rates.Tool)}
	}
	return result
}

func cloneOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
