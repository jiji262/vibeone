package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"cursor/internal/modelcaps"
	"cursor/internal/modelchannel"
)

const (
	DefaultBackendListenAddr                = "127.0.0.1:18090"
	DefaultProxyListenAddr                  = "127.0.0.1:18080"
	DefaultFrontendBaseURL                  = "http://127.0.0.1"
	DefaultRoutingMode                      = "local"
	DefaultProviderStreamIdleTimeoutSeconds = 240
	MinProviderStreamIdleTimeoutSeconds     = 30
)

type ModelAdapterConfig struct {
	ID                          string `json:"id,omitempty" yaml:"-"`
	DisplayName                 string `json:"displayName" yaml:"displayName"`
	Type                        string `json:"type" yaml:"type"`
	BaseURL                     string `json:"baseURL" yaml:"baseURL"`
	APIKey                      string `json:"apiKey" yaml:"apiKey"`
	TooltipData                 string `json:"tooltipData" yaml:"tooltipData"`
	ModelID                     string `json:"modelID" yaml:"modelID"`
	ReasoningEffort             string `json:"reasoningEffort" yaml:"reasoningEffort"`
	OpenAIEndpoint              string `json:"openAIEndpoint" yaml:"openAIEndpoint"`
	OpenAIExtraParamsEnabled    bool   `json:"openAIExtraParamsEnabled" yaml:"openAIExtraParamsEnabled"`
	OpenAIExtraParamsJSON       string `json:"openAIExtraParamsJSON" yaml:"openAIExtraParamsJSON"`
	CustomHeadersEnabled        bool   `json:"customHeadersEnabled" yaml:"customHeadersEnabled"`
	CustomHeadersJSON           string `json:"customHeadersJSON" yaml:"customHeadersJSON"`
	AnthropicExtraParamsEnabled bool   `json:"anthropicExtraParamsEnabled" yaml:"anthropicExtraParamsEnabled"`
	AnthropicExtraParamsJSON    string `json:"anthropicExtraParamsJSON" yaml:"anthropicExtraParamsJSON"`
	ContextWindowTokens         int    `json:"contextWindowTokens" yaml:"contextWindowTokens"`
	MaxCompletionTokens         int    `json:"maxCompletionTokens" yaml:"maxCompletionTokens"`
	AnthropicMaxTokens          int    `json:"anthropicMaxTokens" yaml:"anthropicMaxTokens"`
	AnthropicThinkingEffort     string `json:"anthropicThinkingEffort,omitempty" yaml:"anthropicThinkingEffort,omitempty"`
	ThinkingBudgetTokens        int    `json:"thinkingBudgetTokens" yaml:"thinkingBudgetTokens"`
}

// ProviderModelConfig stores one model selected from a provider. Fields here
// remain model-specific so a provider can share credentials without losing the
// existing per-model tuning controls.
type ProviderModelConfig struct {
	ID                          string `json:"id,omitempty" yaml:"id,omitempty"`
	ModelID                     string `json:"modelID" yaml:"modelID"`
	DisplayName                 string `json:"displayName" yaml:"displayName"`
	TooltipData                 string `json:"tooltipData" yaml:"tooltipData"`
	Enabled                     bool   `json:"enabled" yaml:"enabled"`
	ReasoningEffort             string `json:"reasoningEffort" yaml:"reasoningEffort"`
	OpenAIEndpoint              string `json:"openAIEndpoint" yaml:"openAIEndpoint"`
	OpenAIExtraParamsEnabled    bool   `json:"openAIExtraParamsEnabled" yaml:"openAIExtraParamsEnabled"`
	OpenAIExtraParamsJSON       string `json:"openAIExtraParamsJSON" yaml:"openAIExtraParamsJSON"`
	AnthropicExtraParamsEnabled bool   `json:"anthropicExtraParamsEnabled" yaml:"anthropicExtraParamsEnabled"`
	AnthropicExtraParamsJSON    string `json:"anthropicExtraParamsJSON" yaml:"anthropicExtraParamsJSON"`
	ContextWindowTokens         int    `json:"contextWindowTokens" yaml:"contextWindowTokens"`
	MaxCompletionTokens         int    `json:"maxCompletionTokens" yaml:"maxCompletionTokens"`
	AnthropicMaxTokens          int    `json:"anthropicMaxTokens" yaml:"anthropicMaxTokens"`
	AnthropicThinkingEffort     string `json:"anthropicThinkingEffort,omitempty" yaml:"anthropicThinkingEffort,omitempty"`
	ThinkingBudgetTokens        int    `json:"thinkingBudgetTokens" yaml:"thinkingBudgetTokens"`
}

// ProviderConfig stores connection and authentication details once, while its
// Models slice controls which models are projected into Cursor.
type ProviderConfig struct {
	ID                   string                `json:"id,omitempty" yaml:"id,omitempty"`
	DisplayName          string                `json:"displayName" yaml:"displayName"`
	Type                 string                `json:"type" yaml:"type"`
	BaseURL              string                `json:"baseURL" yaml:"baseURL"`
	ModelsURL            string                `json:"modelsURL,omitempty" yaml:"modelsURL,omitempty"`
	APIKey               string                `json:"apiKey" yaml:"apiKey"`
	CustomHeadersEnabled bool                  `json:"customHeadersEnabled" yaml:"customHeadersEnabled"`
	CustomHeadersJSON    string                `json:"customHeadersJSON" yaml:"customHeadersJSON"`
	Models               []ProviderModelConfig `json:"models" yaml:"models"`
}

type RoutingConfig struct {
	Mode string `json:"mode" yaml:"mode"`
}

type HomeMetricsConfig struct {
	IncludeCacheWriteInHitRate bool `json:"includeCacheWriteInHitRate" yaml:"includeCacheWriteInHitRate"`
}

type Config struct {
	Log                       bool                 `json:"log" yaml:"log"`
	ProviderStreamIdleTimeout int                  `json:"providerStreamIdleTimeout" yaml:"providerStreamIdleTimeout"`
	BackendListenAddr         string               `json:"backendListenAddr" yaml:"backendListenAddr"`
	ProxyListenAddr           string               `json:"proxyListenAddr" yaml:"proxyListenAddr"`
	Providers                 []ProviderConfig     `json:"providers" yaml:"providers"`
	ModelAdapters             []ModelAdapterConfig `json:"modelAdapters" yaml:"modelAdapters"`
	Routing                   RoutingConfig        `json:"routing" yaml:"routing"`
	HomeMetrics               HomeMetricsConfig    `json:"homeMetrics" yaml:"homeMetrics"`
	LastAgentModelHash        string               `json:"lastAgentModelHash" yaml:"lastAgentModelHash"`
}

func DefaultConfig() Config {
	return Config{
		Log:                       false,
		ProviderStreamIdleTimeout: DefaultProviderStreamIdleTimeoutSeconds,
		BackendListenAddr:         DefaultBackendListenAddr,
		ProxyListenAddr:           DefaultProxyListenAddr,
		Providers:                 []ProviderConfig{},
		ModelAdapters:             []ModelAdapterConfig{},
		Routing: RoutingConfig{
			Mode: DefaultRoutingMode,
		},
	}
}

func NormalizeConfig(input Config) (Config, error) {
	output := DefaultConfig()
	output.Log = input.Log
	output.ProviderStreamIdleTimeout = normalizeProviderStreamIdleTimeout(input.ProviderStreamIdleTimeout)
	backendListenAddr, err := normalizeListenAddr(input.BackendListenAddr, DefaultBackendListenAddr, "backendListenAddr")
	if err != nil {
		return Config{}, err
	}
	proxyListenAddr, err := normalizeListenAddr(input.ProxyListenAddr, DefaultProxyListenAddr, "proxyListenAddr")
	if err != nil {
		return Config{}, err
	}
	output.BackendListenAddr = backendListenAddr
	output.ProxyListenAddr = proxyListenAddr
	output.HomeMetrics.IncludeCacheWriteInHitRate = input.HomeMetrics.IncludeCacheWriteInHitRate
	output.LastAgentModelHash = strings.TrimSpace(input.LastAgentModelHash)
	output.Routing.Mode = normalizeRoutingMode(input.Routing.Mode)
	if output.Routing.Mode == "" {
		output.Routing.Mode = DefaultRoutingMode
	}
	if len(input.Providers) > 0 {
		providers, err := NormalizeProviderConfigs(input.Providers)
		if err != nil {
			return Config{}, err
		}
		output.Providers = providers
	} else {
		adapters, err := NormalizeModelAdapterConfigs(input.ModelAdapters)
		if err != nil {
			return Config{}, err
		}
		output.Providers = ProvidersFromModelAdapters(adapters)
	}
	adapters, err := EffectiveModelAdapters(output.Providers)
	if err != nil {
		return Config{}, err
	}
	output.ModelAdapters = adapters
	return output, nil
}

func NormalizeProviderConfigs(input []ProviderConfig) ([]ProviderConfig, error) {
	if len(input) == 0 {
		return []ProviderConfig{}, nil
	}

	output := make([]ProviderConfig, 0, len(input))
	seenProviderIDs := make(map[string]struct{}, len(input))
	for providerIndex, item := range input {
		providerType := normalizeModelAdapterType(item.Type)
		baseURL, err := modelchannel.NormalizeBaseURL(item.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("Provider %d: %w", providerIndex+1, err)
		}
		modelsURL, err := normalizeOptionalHTTPURL(item.ModelsURL)
		if err != nil {
			return nil, fmt.Errorf("Provider %d 的 modelsURL 不是合法 http/https URL", providerIndex+1)
		}
		next := ProviderConfig{
			ID:                   strings.TrimSpace(item.ID),
			DisplayName:          strings.TrimSpace(item.DisplayName),
			Type:                 providerType,
			BaseURL:              baseURL,
			ModelsURL:            modelsURL,
			APIKey:               strings.TrimSpace(item.APIKey),
			CustomHeadersEnabled: item.CustomHeadersEnabled,
			CustomHeadersJSON:    strings.TrimSpace(item.CustomHeadersJSON),
			Models:               make([]ProviderModelConfig, 0, len(item.Models)),
		}
		switch {
		case next.DisplayName == "":
			return nil, fmt.Errorf("Provider %d 的 displayName 不能为空", providerIndex+1)
		case next.Type == "":
			return nil, fmt.Errorf("Provider %d 的 type 仅支持 openai 或 anthropic", providerIndex+1)
		case next.APIKey == "":
			return nil, fmt.Errorf("Provider %d 的 apiKey 不能为空", providerIndex+1)
		case next.CustomHeadersEnabled:
			if err := validateHeadersJSON(next.CustomHeadersJSON); err != nil {
				return nil, err
			}
		}
		if next.ID == "" {
			next.ID = buildProviderConfigID(next.Type, next.BaseURL, next.DisplayName, next.APIKey, next.ModelsURL, next.CustomHeadersJSON)
		}
		if _, exists := seenProviderIDs[next.ID]; exists {
			return nil, errors.New("Provider ID 不能重复")
		}
		seenProviderIDs[next.ID] = struct{}{}

		seenModelIDs := make(map[string]struct{}, len(item.Models))
		seenModelConfigIDs := make(map[string]struct{}, len(item.Models))
		enabledModelCount := 0
		for modelIndex, model := range item.Models {
			normalizedModel, err := normalizeProviderModelConfig(next.Type, model)
			if err != nil {
				return nil, fmt.Errorf("Provider %d 的模型 %d: %w", providerIndex+1, modelIndex+1, err)
			}
			if _, exists := seenModelIDs[normalizedModel.ModelID]; exists {
				return nil, fmt.Errorf("Provider %d 中的 modelID %q 不能重复", providerIndex+1, normalizedModel.ModelID)
			}
			seenModelIDs[normalizedModel.ModelID] = struct{}{}
			if normalizedModel.ID == "" {
				normalizedModel.ID = buildProviderModelConfigID(next.ID, normalizedModel.ModelID)
			}
			if _, exists := seenModelConfigIDs[normalizedModel.ID]; exists {
				return nil, fmt.Errorf("Provider %d 中的模型 ID 不能重复", providerIndex+1)
			}
			seenModelConfigIDs[normalizedModel.ID] = struct{}{}
			if normalizedModel.Enabled {
				enabledModelCount++
			}
			next.Models = append(next.Models, normalizedModel)
		}
		if enabledModelCount == 0 {
			return nil, fmt.Errorf("Provider %d 至少需要启用一个模型", providerIndex+1)
		}
		output = append(output, next)
	}
	return output, nil
}

func normalizeProviderModelConfig(providerType string, item ProviderModelConfig) (ProviderModelConfig, error) {
	next := ProviderModelConfig{
		ID:                          strings.TrimSpace(item.ID),
		ModelID:                     strings.TrimSpace(item.ModelID),
		DisplayName:                 strings.TrimSpace(item.DisplayName),
		TooltipData:                 strings.TrimSpace(item.TooltipData),
		Enabled:                     item.Enabled,
		ReasoningEffort:             normalizeReasoningEffort(item.ReasoningEffort),
		OpenAIEndpoint:              modelchannel.NormalizeOpenAIEndpoint(providerType, item.OpenAIEndpoint),
		OpenAIExtraParamsEnabled:    item.OpenAIExtraParamsEnabled,
		OpenAIExtraParamsJSON:       strings.TrimSpace(item.OpenAIExtraParamsJSON),
		AnthropicExtraParamsEnabled: item.AnthropicExtraParamsEnabled,
		AnthropicExtraParamsJSON:    strings.TrimSpace(item.AnthropicExtraParamsJSON),
		ContextWindowTokens:         normalizeMaxCompletionTokens(item.ContextWindowTokens),
		MaxCompletionTokens:         normalizeMaxCompletionTokens(item.MaxCompletionTokens),
		AnthropicMaxTokens:          normalizeMaxCompletionTokens(item.AnthropicMaxTokens),
		AnthropicThinkingEffort:     normalizeAnthropicThinkingEffort(item.AnthropicThinkingEffort),
		ThinkingBudgetTokens:        normalizeMaxCompletionTokens(item.ThinkingBudgetTokens),
	}
	if next.DisplayName == "" {
		next.DisplayName = next.ModelID
	}
	if next.TooltipData == "" {
		next.TooltipData = next.DisplayName
	}
	switch {
	case next.ModelID == "":
		return ProviderModelConfig{}, errors.New("modelID 不能为空")
	case next.DisplayName == "":
		return ProviderModelConfig{}, errors.New("displayName 不能为空")
	case providerType == "openai" && next.ReasoningEffort == "":
		return ProviderModelConfig{}, errors.New("reasoningEffort 仅支持 low、medium、high、xhigh、max")
	case providerType == "openai" && next.OpenAIEndpoint == "":
		return ProviderModelConfig{}, errors.New("openAIEndpoint 仅支持 /v1/responses、/v1/chat/completions 或 /custom")
	case providerType == "openai" && next.OpenAIExtraParamsEnabled:
		if err := validateJSONMap(next.OpenAIExtraParamsJSON, "openAIExtraParamsJSON"); err != nil {
			return ProviderModelConfig{}, err
		}
	case providerType == "anthropic" && next.AnthropicExtraParamsEnabled:
		if err := validateJSONMap(next.AnthropicExtraParamsJSON, "anthropicExtraParamsJSON"); err != nil {
			return ProviderModelConfig{}, err
		}
	case providerType == "anthropic" && next.AnthropicThinkingEffort == "":
		return ProviderModelConfig{}, errors.New("anthropicThinkingEffort 仅支持 low、medium、high、xhigh、max")
	}
	if providerType != "openai" {
		next.ReasoningEffort = ""
		next.OpenAIEndpoint = ""
		next.OpenAIExtraParamsEnabled = false
		next.OpenAIExtraParamsJSON = ""
	}
	if providerType != "anthropic" {
		next.AnthropicExtraParamsEnabled = false
		next.AnthropicExtraParamsJSON = ""
		next.AnthropicThinkingEffort = ""
	}
	return next, nil
}

func EffectiveModelAdapters(providers []ProviderConfig) ([]ModelAdapterConfig, error) {
	normalizedProviders, err := NormalizeProviderConfigs(providers)
	if err != nil {
		return nil, err
	}
	adapters := make([]ModelAdapterConfig, 0)
	for _, provider := range normalizedProviders {
		for _, model := range provider.Models {
			if !model.Enabled {
				continue
			}
			// 留空的 token 字段在投影阶段回填内置能力值：providers 保存用户意图
			// （0 = 自动），modelAdapters 保存实际生效值，下游无需各自兜底。
			contextWindowTokens := modelcaps.ResolveContextWindowTokens(provider.Type, model.ModelID, model.ContextWindowTokens)
			maxOutputTokens := modelcaps.ResolveMaxOutputTokens(provider.Type, model.ModelID, 0)
			maxCompletionTokens := model.MaxCompletionTokens
			anthropicMaxTokens := model.AnthropicMaxTokens
			if provider.Type == "openai" && maxCompletionTokens <= 0 {
				maxCompletionTokens = maxOutputTokens
			}
			if provider.Type == "anthropic" && anthropicMaxTokens <= 0 {
				anthropicMaxTokens = maxOutputTokens
			}
			adapters = append(adapters, ModelAdapterConfig{
				DisplayName:                 model.DisplayName,
				Type:                        provider.Type,
				BaseURL:                     provider.BaseURL,
				APIKey:                      provider.APIKey,
				TooltipData:                 model.TooltipData,
				ModelID:                     model.ModelID,
				ReasoningEffort:             model.ReasoningEffort,
				OpenAIEndpoint:              model.OpenAIEndpoint,
				OpenAIExtraParamsEnabled:    model.OpenAIExtraParamsEnabled,
				OpenAIExtraParamsJSON:       model.OpenAIExtraParamsJSON,
				CustomHeadersEnabled:        provider.CustomHeadersEnabled,
				CustomHeadersJSON:           provider.CustomHeadersJSON,
				AnthropicExtraParamsEnabled: model.AnthropicExtraParamsEnabled,
				AnthropicExtraParamsJSON:    model.AnthropicExtraParamsJSON,
				ContextWindowTokens:         contextWindowTokens,
				MaxCompletionTokens:         maxCompletionTokens,
				AnthropicMaxTokens:          anthropicMaxTokens,
				AnthropicThinkingEffort:     model.AnthropicThinkingEffort,
				ThinkingBudgetTokens:        model.ThinkingBudgetTokens,
			})
		}
	}
	return NormalizeModelAdapterConfigs(adapters)
}

func ProvidersFromModelAdapters(adapters []ModelAdapterConfig) []ProviderConfig {
	if len(adapters) == 0 {
		return []ProviderConfig{}
	}
	providers := make([]ProviderConfig, 0)
	indexes := make(map[string]int)
	for _, adapter := range adapters {
		key := strings.Join([]string{
			strings.TrimSpace(adapter.Type),
			strings.TrimSpace(adapter.BaseURL),
			strings.TrimSpace(adapter.APIKey),
			strconv.FormatBool(adapter.CustomHeadersEnabled),
			strings.TrimSpace(adapter.CustomHeadersJSON),
		}, "\n")
		providerIndex, exists := indexes[key]
		if exists {
			for _, model := range providers[providerIndex].Models {
				if strings.TrimSpace(model.ModelID) == strings.TrimSpace(adapter.ModelID) {
					key += "\nlegacy-duplicate:" + strings.TrimSpace(adapter.ID)
					providerIndex, exists = indexes[key]
					break
				}
			}
		}
		if !exists {
			providerName := providerDisplayNameFromAdapter(adapter)
			provider := ProviderConfig{
				ID:                   buildProviderConfigID(adapter.Type, adapter.BaseURL, providerName, adapter.APIKey, adapter.CustomHeadersJSON, key),
				DisplayName:          providerName,
				Type:                 adapter.Type,
				BaseURL:              adapter.BaseURL,
				APIKey:               adapter.APIKey,
				CustomHeadersEnabled: adapter.CustomHeadersEnabled,
				CustomHeadersJSON:    adapter.CustomHeadersJSON,
				Models:               []ProviderModelConfig{},
			}
			providers = append(providers, provider)
			providerIndex = len(providers) - 1
			indexes[key] = providerIndex
		}
		provider := &providers[providerIndex]
		provider.Models = append(provider.Models, ProviderModelConfig{
			ID:                          buildProviderModelConfigID(provider.ID, adapter.ModelID),
			ModelID:                     adapter.ModelID,
			DisplayName:                 adapter.DisplayName,
			TooltipData:                 adapter.TooltipData,
			Enabled:                     true,
			ReasoningEffort:             adapter.ReasoningEffort,
			OpenAIEndpoint:              adapter.OpenAIEndpoint,
			OpenAIExtraParamsEnabled:    adapter.OpenAIExtraParamsEnabled,
			OpenAIExtraParamsJSON:       adapter.OpenAIExtraParamsJSON,
			AnthropicExtraParamsEnabled: adapter.AnthropicExtraParamsEnabled,
			AnthropicExtraParamsJSON:    adapter.AnthropicExtraParamsJSON,
			ContextWindowTokens:         adapter.ContextWindowTokens,
			MaxCompletionTokens:         adapter.MaxCompletionTokens,
			AnthropicMaxTokens:          adapter.AnthropicMaxTokens,
			AnthropicThinkingEffort:     adapter.AnthropicThinkingEffort,
			ThinkingBudgetTokens:        adapter.ThinkingBudgetTokens,
		})
	}
	return providers
}

func providerDisplayNameFromAdapter(adapter ModelAdapterConfig) string {
	if displayName := strings.TrimSpace(adapter.DisplayName); displayName != "" {
		return displayName
	}
	if parsed, err := url.Parse(strings.TrimSpace(adapter.BaseURL)); err == nil && strings.TrimSpace(parsed.Host) != "" {
		return parsed.Host
	}
	return strings.TrimSpace(adapter.Type)
}

func normalizeOptionalHTTPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", errors.New("invalid http url")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	return strings.TrimRight(parsed.String(), "/"), nil
}

func buildProviderConfigID(providerType string, baseURL string, displayName string, identityParts ...string) string {
	parts := []string{"provider", providerType, baseURL, displayName}
	parts = append(parts, identityParts...)
	return buildConfigID(parts...)
}

func buildProviderModelConfigID(providerID string, modelID string) string {
	return buildConfigID("model", providerID, modelID)
}

func buildConfigID(parts ...string) string {
	payload := strings.Join(parts, "\n")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])[:modelchannel.ChannelIDHexLength]
}

func NormalizeModelAdapterConfigs(input []ModelAdapterConfig) ([]ModelAdapterConfig, error) {
	if len(input) == 0 {
		return []ModelAdapterConfig{}, nil
	}

	normalized := make([]ModelAdapterConfig, 0, len(input))
	seenChannelIDs := make(map[string]struct{}, len(input))
	for _, item := range input {
		baseURL, err := modelchannel.NormalizeBaseURL(item.BaseURL)
		if err != nil {
			return nil, err
		}
		nextType := normalizeModelAdapterType(item.Type)
		next := ModelAdapterConfig{
			DisplayName:          strings.TrimSpace(item.DisplayName),
			Type:                 nextType,
			BaseURL:              baseURL,
			APIKey:               strings.TrimSpace(item.APIKey),
			TooltipData:          strings.TrimSpace(item.TooltipData),
			ModelID:              strings.TrimSpace(item.ModelID),
			ReasoningEffort:      normalizeReasoningEffort(item.ReasoningEffort),
			OpenAIEndpoint:       modelchannel.NormalizeOpenAIEndpoint(item.Type, item.OpenAIEndpoint),
			ContextWindowTokens:  normalizeMaxCompletionTokens(item.ContextWindowTokens),
			MaxCompletionTokens:  normalizeMaxCompletionTokens(item.MaxCompletionTokens),
			AnthropicMaxTokens:   normalizeMaxCompletionTokens(item.AnthropicMaxTokens),
			ThinkingBudgetTokens: normalizeMaxCompletionTokens(item.ThinkingBudgetTokens),
		}
		if next.Type == "openai" {
			next.OpenAIExtraParamsEnabled = item.OpenAIExtraParamsEnabled
			next.OpenAIExtraParamsJSON = strings.TrimSpace(item.OpenAIExtraParamsJSON)
		} else if next.Type == "anthropic" {
			next.AnthropicThinkingEffort = normalizeAnthropicThinkingEffort(item.AnthropicThinkingEffort)
			next.AnthropicExtraParamsEnabled = item.AnthropicExtraParamsEnabled
			next.AnthropicExtraParamsJSON = strings.TrimSpace(item.AnthropicExtraParamsJSON)
		}
		next.CustomHeadersEnabled = item.CustomHeadersEnabled
		next.CustomHeadersJSON = strings.TrimSpace(item.CustomHeadersJSON)
		switch {
		case next.DisplayName == "":
			return nil, errors.New("模型适配器 displayName 不能为空")
		case next.Type == "":
			return nil, errors.New("模型适配器 type 仅支持 openai 或 anthropic")
		case next.APIKey == "":
			return nil, errors.New("模型适配器 apiKey 不能为空")
		case next.TooltipData == "":
			return nil, errors.New("模型适配器 tooltipData 不能为空")
		case next.ModelID == "":
			return nil, errors.New("模型适配器 modelID 不能为空")
		case next.Type == "openai" && next.ReasoningEffort == "":
			return nil, errors.New("模型适配器 reasoningEffort 仅支持 low、medium、high、xhigh、max")
		case next.Type == "openai" && next.OpenAIEndpoint == "":
			return nil, errors.New("模型适配器 openAIEndpoint 仅支持 /v1/responses、/v1/chat/completions 或 /custom（自定义路径）")
		case next.Type == "openai" && next.OpenAIExtraParamsEnabled:
			if err := validateJSONMap(next.OpenAIExtraParamsJSON, "openAIExtraParamsJSON"); err != nil {
				return nil, err
			}
		case next.CustomHeadersEnabled:
			if err := validateHeadersJSON(next.CustomHeadersJSON); err != nil {
				return nil, err
			}
		case next.Type == "anthropic" && next.AnthropicExtraParamsEnabled:
			if err := validateJSONMap(next.AnthropicExtraParamsJSON, "anthropicExtraParamsJSON"); err != nil {
				return nil, err
			}
		case next.Type == "anthropic" && next.AnthropicThinkingEffort == "":
			return nil, errors.New("模型适配器 anthropicThinkingEffort 仅支持 low、medium、high、xhigh、max")
		}
		next.ID = modelchannel.BuildChannelID(next.BaseURL, next.ModelID, next.APIKey, next.DisplayName, next.OpenAIEndpoint)
		if _, exists := seenChannelIDs[next.ID]; exists {
			return nil, errors.New("模型适配器渠道不能重复，请检查 url、modelID、apiKey、displayName、endpoint 组合")
		}
		seenChannelIDs[next.ID] = struct{}{}
		normalized = append(normalized, next)
	}
	return normalized, nil
}

func validateJSONMap(value string, fieldName string) error {
	text := strings.TrimSpace(value)
	if text == "" {
		return fmt.Errorf("模型适配器 %s 不能为空", fieldName)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return fmt.Errorf("模型适配器 %s 必须是合法 JSON 对象", fieldName)
	}
	if parsed == nil {
		return fmt.Errorf("模型适配器 %s 必须是 JSON 对象", fieldName)
	}
	return nil
}

func validateHeadersJSON(value string) error {
	text := strings.TrimSpace(value)
	if err := validateJSONMap(text, "customHeadersJSON"); err != nil {
		return err
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return errors.New("模型适配器 customHeadersJSON 的值必须是字符串")
	}
	for key := range parsed {
		if strings.TrimSpace(key) == "" {
			return errors.New("模型适配器 customHeadersJSON 的请求头名称不能为空")
		}
	}
	return nil
}

func normalizeReasoningEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "medium":
		return "medium"
	case "low", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeAnthropicThinkingEffort(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "xhigh":
		return "xhigh"
	case "low", "medium", "high", "max":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeListenAddr(value string, defaultValue string, fieldName string) (string, error) {
	addr := strings.TrimSpace(value)
	if addr == "" {
		addr = defaultValue
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%s 必须是 host:port 格式", fieldName)
	}
	if strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("%s host 不能为空", fieldName)
	}
	parsedPort, err := strconv.Atoi(port)
	if err != nil || parsedPort < 1 || parsedPort > 65535 {
		return "", fmt.Errorf("%s port 必须在 1-65535 之间", fieldName)
	}
	return net.JoinHostPort(host, strconv.Itoa(parsedPort)), nil
}

func normalizeProviderStreamIdleTimeout(value int) int {
	if value <= 0 {
		return DefaultProviderStreamIdleTimeoutSeconds
	}
	if value < MinProviderStreamIdleTimeoutSeconds {
		return MinProviderStreamIdleTimeoutSeconds
	}
	return value
}

func normalizeMaxCompletionTokens(value int) int {
	if value <= 0 {
		return 0
	}
	return value
}

func normalizeModelAdapterType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "openai":
		return "openai"
	case "anthropic":
		return "anthropic"
	default:
		return ""
	}
}

func normalizeRoutingMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "local":
		return "local"
	case "upstream":
		return "upstream"
	default:
		return ""
	}
}
