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
		if _, err := service.applyPricing(queryContext, &settings, nil); err != nil {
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
		aliases, err := service.applyPricing(ctx, &settings, snapshot.Settings.Pricing.ModelAliases)
		if err != nil {
			return usage.Settings{}, err
		}
		err = service.settings.CompareAndSwap(ctx, snapshot.Revision, withAliases(settings, aliases))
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

// applyPricing 补齐读时投影,返回该落盘的别名:设置页可见的别名,加上 stored(库里已存的别名)中
// 键已是当前精选表官方模型名、因而不显示的那些。后者在本版本不起作用,但精选表里还没有这个模型的
// 旧版本仍要用;设置页看不到也改不了它们,保存其它设置时不能因此删掉。
func (service *Service) applyPricing(ctx context.Context, settings *usage.Settings, stored map[string]string) (map[string]string, error) {
	unknown, err := service.repository.UnknownPricingModels(ctx)
	if err != nil {
		return nil, err
	}
	community, err := service.repository.CommunityPricedModels(ctx)
	if err != nil {
		return nil, err
	}
	input := pricing.SettingsProjectionInput{At: service.now().UTC(), Aliases: cloneAliases(settings.Pricing.ModelAliases),
		StoredAliases: cloneAliases(stored), UnknownModels: unknown, CommunityModels: community}
	view, err := service.pricing.Project(ctx, input)
	if err != nil {
		return nil, err
	}
	settings.Pricing = mapPricingView(view)
	settings.Pricing.CommunityTable.AutoUpdate = settings.CommunityPriceAutoUpdate
	if err := validateProjectedPricing(settings.Pricing); err != nil {
		return nil, err
	}
	aliases := cloneAliases(settings.Pricing.ModelAliases)
	for alias, target := range view.HiddenAliases {
		if _, visible := aliases[alias]; !visible {
			aliases[alias] = target
		}
	}
	return aliases, nil
}

// withAliases 返回落盘用的设置:别名换成 applyPricing 给出的落盘别名,其余与返回给前端的相同。
func withAliases(settings usage.Settings, aliases map[string]string) usage.Settings {
	settings.Pricing.ModelAliases = aliases
	return settings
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
