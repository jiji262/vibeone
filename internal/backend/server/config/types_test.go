package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	legacyruntime "cursor/internal/runtime"
	"gopkg.in/yaml.v3"
)

func TestNormalizeConfigMigratesLegacyAdaptersAndPreservesChannels(t *testing.T) {
	legacyAdapters := []ModelAdapterConfig{
		validOpenAIAdapter("First", "model-a", "/v1/responses"),
		validOpenAIAdapter("Second", "model-b", "/v1/chat/completions"),
	}
	normalizedLegacy, err := NormalizeModelAdapterConfigs(legacyAdapters)
	if err != nil {
		t.Fatalf("normalize legacy adapters: %v", err)
	}

	cfg, err := NormalizeConfig(Config{ModelAdapters: legacyAdapters})
	if err != nil {
		t.Fatalf("normalize migrated config: %v", err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("expected one shared provider, got %d", len(cfg.Providers))
	}
	if len(cfg.Providers[0].Models) != 2 {
		t.Fatalf("expected two provider models, got %d", len(cfg.Providers[0].Models))
	}
	if cfg.Providers[0].Models[0].ModelID != "model-a" || cfg.Providers[0].Models[1].ModelID != "model-b" {
		t.Fatalf("migration changed model order: %#v", cfg.Providers[0].Models)
	}
	if len(cfg.ModelAdapters) != len(normalizedLegacy) {
		t.Fatalf("expected %d projected adapters, got %d", len(normalizedLegacy), len(cfg.ModelAdapters))
	}
	for index := range normalizedLegacy {
		if cfg.ModelAdapters[index].ID != normalizedLegacy[index].ID {
			t.Fatalf("channel %d changed from %q to %q", index, normalizedLegacy[index].ID, cfg.ModelAdapters[index].ID)
		}
	}
}

func TestNormalizeConfigSplitsLegacyDuplicateModelIDs(t *testing.T) {
	legacyAdapters := []ModelAdapterConfig{
		validOpenAIAdapter("Shared alias", "same-model", "/v1/responses"),
		validOpenAIAdapter("Shared alias", "same-model", "/v1/chat/completions"),
	}

	cfg, err := NormalizeConfig(Config{ModelAdapters: legacyAdapters})
	if err != nil {
		t.Fatalf("normalize duplicate legacy model IDs: %v", err)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("expected duplicate model IDs to remain in separate providers, got %d", len(cfg.Providers))
	}
	if len(cfg.ModelAdapters) != 2 || cfg.ModelAdapters[0].ID == cfg.ModelAdapters[1].ID {
		t.Fatalf("expected two distinct projected channels: %#v", cfg.ModelAdapters)
	}
}

func TestProviderProjectionPreservesOrderAndRoutesSameModelID(t *testing.T) {
	input := Config{Providers: []ProviderConfig{
		{
			DisplayName: "Primary",
			Type:        "openai",
			BaseURL:     "https://primary.example.com/v1/",
			APIKey:      "primary-key",
			Models: []ProviderModelConfig{
				{ModelID: "disabled-model", Enabled: false},
				{ModelID: "shared-model", DisplayName: "Primary model", Enabled: true, ReasoningEffort: "high", MaxCompletionTokens: 8192},
			},
		},
		{
			DisplayName: "Backup",
			Type:        "openai",
			BaseURL:     "https://backup.example.com/v1",
			APIKey:      "backup-key",
			Models: []ProviderModelConfig{
				{ModelID: "shared-model", DisplayName: "Backup model", Enabled: true},
			},
		},
	}}

	cfg, err := NormalizeConfig(input)
	if err != nil {
		t.Fatalf("normalize provider config: %v", err)
	}
	if len(cfg.ModelAdapters) != 2 {
		t.Fatalf("expected only two enabled adapters, got %d", len(cfg.ModelAdapters))
	}
	if cfg.ModelAdapters[0].DisplayName != "Primary model" || cfg.ModelAdapters[1].DisplayName != "Backup model" {
		t.Fatalf("provider/model order changed: %#v", cfg.ModelAdapters)
	}
	if cfg.ModelAdapters[0].ID == cfg.ModelAdapters[1].ID {
		t.Fatal("same model ID on different providers produced duplicate channel IDs")
	}

	primary, err := resolveModelAdapterChannel(cfg.ModelAdapters, cfg.ModelAdapters[0].ID)
	if err != nil {
		t.Fatalf("resolve primary channel: %v", err)
	}
	backup, err := resolveModelAdapterChannel(cfg.ModelAdapters, cfg.ModelAdapters[1].ID)
	if err != nil {
		t.Fatalf("resolve backup channel: %v", err)
	}
	if primary.Model != "shared-model" || primary.APIKey != "primary-key" || primary.BaseURL != "https://primary.example.com/v1" {
		t.Fatalf("primary channel routed incorrectly: %#v", primary)
	}
	if backup.Model != "shared-model" || backup.APIKey != "backup-key" || backup.BaseURL != "https://backup.example.com/v1" {
		t.Fatalf("backup channel routed incorrectly: %#v", backup)
	}
	if _, err := resolveModelAdapterChannel(cfg.ModelAdapters, "shared-model"); !errors.Is(err, legacyruntime.ErrChannelNotAvailable) {
		t.Fatalf("ambiguous raw model ID should not resolve, got %v", err)
	}
}

func TestNormalizeProviderConfigsValidatesSelectionsAndStableIDs(t *testing.T) {
	provider := ProviderConfig{
		DisplayName: "Stable",
		Type:        "anthropic",
		BaseURL:     "https://api.anthropic.com/",
		APIKey:      "secret",
		Models: []ProviderModelConfig{
			{ModelID: "claude-a", Enabled: true},
			{ModelID: "claude-b", Enabled: false},
		},
	}
	first, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("first normalization: %v", err)
	}
	second, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("second normalization: %v", err)
	}
	if first[0].ID == "" || first[0].ID != second[0].ID {
		t.Fatalf("provider ID is not stable: %q vs %q", first[0].ID, second[0].ID)
	}
	for index := range first[0].Models {
		if first[0].Models[index].ID == "" || first[0].Models[index].ID != second[0].Models[index].ID {
			t.Fatalf("model %d ID is not stable", index)
		}
	}

	provider.Models[0].Enabled = false
	if _, err := NormalizeProviderConfigs([]ProviderConfig{provider}); err == nil || !strings.Contains(err.Error(), "至少需要启用一个模型") {
		t.Fatalf("expected empty selection error, got %v", err)
	}
}

func TestStoreLoadPersistsLegacyProviderMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	legacy := Config{
		ProviderStreamIdleTimeout: DefaultProviderStreamIdleTimeoutSeconds,
		BackendListenAddr:         DefaultBackendListenAddr,
		ProxyListenAddr:           DefaultProxyListenAddr,
		ModelAdapters: []ModelAdapterConfig{
			validOpenAIAdapter("First", "model-a", "/v1/responses"),
			validOpenAIAdapter("Second", "model-b", "/v1/responses"),
		},
	}
	raw, err := yaml.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy config: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	store := NewStore(path, "")
	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("load legacy config: %v", err)
	}
	if len(loaded.Providers) != 1 || len(loaded.ModelAdapters) != 2 {
		t.Fatalf("unexpected migrated config: %#v", loaded)
	}
	persistedRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted config: %v", err)
	}
	var persisted Config
	if err := yaml.Unmarshal(persistedRaw, &persisted); err != nil {
		t.Fatalf("decode persisted config: %v", err)
	}
	if len(persisted.Providers) != 1 || len(persisted.ModelAdapters) != 2 {
		t.Fatalf("migration was not persisted: %#v", persisted)
	}
}

func TestManagerSelectChannelUsesProviderProjection(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{{
		DisplayName: "Provider",
		Type:        "openai",
		BaseURL:     "https://example.com/v1",
		APIKey:      "key",
		Models:      []ProviderModelConfig{{ModelID: "model", Enabled: true}},
	}}})
	if err != nil {
		t.Fatalf("normalize config: %v", err)
	}
	manager := &Manager{}
	manager.setCurrent(cfg)
	resolved, err := manager.SelectChannelForModel(context.Background(), cfg.ModelAdapters[0].ID)
	if err != nil {
		t.Fatalf("select channel: %v", err)
	}
	if resolved.Model != "model" || resolved.APIKey != "key" {
		t.Fatalf("unexpected resolved channel: %#v", resolved)
	}
}

func validOpenAIAdapter(displayName string, modelID string, endpoint string) ModelAdapterConfig {
	return ModelAdapterConfig{
		DisplayName:     displayName,
		Type:            "openai",
		BaseURL:         "https://gateway.example.com/v1",
		APIKey:          "shared-key",
		TooltipData:     displayName + " tooltip",
		ModelID:         modelID,
		ReasoningEffort: "medium",
		OpenAIEndpoint:  endpoint,
	}
}
