package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

type SettingsRepository interface {
	LoadSettings(context.Context) (store.SettingsSnapshot, error)
	CompareAndSwapSettings(context.Context, uint64, usage.Settings) error
}

type AliasSink interface {
	PublishModelAliases(map[string]string)
}

type SettingsAdapter struct {
	store     SettingsRepository
	aliases   AliasSink
	observers []SettingsPostCommitObserver
}

func NewSettingsStore(repository SettingsRepository, aliases AliasSink, observers ...SettingsPostCommitObserver) (*SettingsAdapter, error) {
	if repository == nil || aliases == nil {
		return nil, errors.New("usage settings dependencies are required")
	}
	for _, observer := range observers {
		if observer == nil {
			return nil, errors.New("usage settings observer is nil")
		}
	}
	return &SettingsAdapter{store: repository, aliases: aliases, observers: append([]SettingsPostCommitObserver(nil), observers...)}, nil
}

func (adapter *SettingsAdapter) Load(ctx context.Context) (usageService.SettingsSnapshot, error) {
	if err := contextError(ctx); err != nil {
		return usageService.SettingsSnapshot{}, err
	}
	snapshot, err := adapter.store.LoadSettings(ctx)
	if err != nil {
		return usageService.SettingsSnapshot{}, err
	}
	settings := cloneRuntimeSettings(snapshot.Settings)
	if snapshot.Exists {
		if err := usage.NormalizeSettings(&settings); err != nil {
			return usageService.SettingsSnapshot{}, err
		}
	}
	adapter.aliases.PublishModelAliases(settings.Pricing.ModelAliases)
	return usageService.SettingsSnapshot{Settings: settings, Revision: snapshot.Revision, Exists: snapshot.Exists}, nil
}

func (adapter *SettingsAdapter) CompareAndSwap(ctx context.Context, revision uint64, settings usage.Settings) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	settings = cloneRuntimeSettings(settings)
	if err := usage.NormalizeSettings(&settings); err != nil {
		return err
	}
	if err := adapter.validateCommittedSettings(settings); err != nil {
		return err
	}
	err := adapter.store.CompareAndSwapSettings(ctx, revision, settings)
	if errors.Is(err, store.ErrSettingsConflict) {
		return usageService.ErrSettingsConflict
	}
	if err != nil {
		return err
	}
	adapter.aliases.PublishModelAliases(settings.Pricing.ModelAliases)
	adapter.notifySettingsCommitted(settings)
	return nil
}

func (adapter *SettingsAdapter) notifySettingsCommitted(settings usage.Settings) {
	for _, observer := range adapter.observers {
		observer.SettingsCommitted(cloneRuntimeSettings(settings))
	}
}

func (adapter *SettingsAdapter) validateCommittedSettings(settings usage.Settings) error {
	for _, observer := range adapter.observers {
		if err := observer.ValidateCommittedSettings(cloneRuntimeSettings(settings)); err != nil {
			return err
		}
	}
	return nil
}

func cloneRuntimeSettings(settings usage.Settings) usage.Settings {
	settings.Sources.ClaudeCode = cloneRuntimeSource(settings.Sources.ClaudeCode)
	settings.Sources.Codex = cloneRuntimeSource(settings.Sources.Codex)
	settings.Pricing.OfficialModels = append([]usage.CatalogModelOption(nil), settings.Pricing.OfficialModels...)
	settings.Pricing.CurrentPrices = cloneRuntimePrices(settings.Pricing.CurrentPrices)
	settings.Pricing.ModelAliases = copyAliases(settings.Pricing.ModelAliases)
	settings.Pricing.UnknownModels = append([]usage.UnknownModel(nil), settings.Pricing.UnknownModels...)
	usage.CloneCommunityPricing(&settings.Pricing)
	return settings
}

func cloneRuntimeSource(source usage.SourceSettings) usage.SourceSettings {
	source.Roots = append([]string(nil), source.Roots...)
	source.AutoRoots = append([]string(nil), source.AutoRoots...)
	return source
}

func cloneRuntimePrices(values []usage.PriceEntrySummary) []usage.PriceEntrySummary {
	result := append([]usage.PriceEntrySummary(nil), values...)
	for index := range result {
		rates := result[index].Rates
		result[index].Rates = usage.PriceRates{
			Input: copyString(rates.Input), CacheRead: copyString(rates.CacheRead),
			CacheWrite: copyString(rates.CacheWrite), CacheWrite5m: copyString(rates.CacheWrite5m),
			CacheWrite1h: copyString(rates.CacheWrite1h), Output: copyString(rates.Output), Tool: copyString(rates.Tool),
		}
	}
	return result
}

func copyString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

var _ SettingsRepository = (*store.Store)(nil)
var _ usageService.SettingsStore = (*SettingsAdapter)(nil)
