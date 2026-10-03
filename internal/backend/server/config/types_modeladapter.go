package config

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"cursor/internal/modelchannel"
	"cursor/internal/promptcache"
)

type ModelAdapterConfig struct {
	ID                          string `json:"id,omitempty" yaml:"-"`
	DisplayName                 string `json:"displayName" yaml:"displayName"`
	Type                        string `json:"type" yaml:"type"`
	BaseURL                     string `json:"baseURL" yaml:"baseURL"`
	APIKey                      string `json:"apiKey" yaml:"apiKey"`
	CredentialSource            string `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
	AnthropicImagePlacement     string `json:"anthropicImagePlacement,omitempty" yaml:"anthropicImagePlacement,omitempty"`
	TooltipData                 string `json:"tooltipData" yaml:"tooltipData"`
	ModelID                     string `json:"modelID" yaml:"modelID"`
	ReasoningEffort             string `json:"reasoningEffort" yaml:"reasoningEffort"`
	OpenAIEndpoint              string `json:"openAIEndpoint" yaml:"openAIEndpoint"`
	OpenAIExtraParamsEnabled    bool   `json:"openAIExtraParamsEnabled" yaml:"openAIExtraParamsEnabled"`
	OpenAIExtraParamsJSON       string `json:"openAIExtraParamsJSON" yaml:"openAIExtraParamsJSON"`
	PromptCacheMode             string `json:"promptCacheMode,omitempty" yaml:"promptCacheMode,omitempty"`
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
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, err
		}
		next := ModelAdapterConfig{
			DisplayName:             strings.TrimSpace(item.DisplayName),
			Type:                    nextType,
			BaseURL:                 baseURL,
			APIKey:                  strings.TrimSpace(item.APIKey),
			CredentialSource:        credentialSource,
			AnthropicImagePlacement: string(promptcache.NormalizeImagePlacement(item.AnthropicImagePlacement)),
			TooltipData:             strings.TrimSpace(item.TooltipData),
			ModelID:                 strings.TrimSpace(item.ModelID),
			ReasoningEffort:         normalizeReasoningEffort(item.ReasoningEffort),
			OpenAIEndpoint:          modelchannel.NormalizeOpenAIEndpoint(item.Type, item.OpenAIEndpoint),
			ContextWindowTokens:     normalizeMaxCompletionTokens(item.ContextWindowTokens),
			MaxCompletionTokens:     normalizeMaxCompletionTokens(item.MaxCompletionTokens),
			AnthropicMaxTokens:      normalizeMaxCompletionTokens(item.AnthropicMaxTokens),
			ThinkingBudgetTokens:    normalizeMaxCompletionTokens(item.ThinkingBudgetTokens),
		}
		if next.CredentialSource == CredentialSourceLocalCodex {
			next.APIKey = ""
			next.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses
		}
		if next.Type == "openai" {
			next.AnthropicImagePlacement = ""
			next.AnthropicMaxTokens = 0
			next.ThinkingBudgetTokens = 0
			next.OpenAIExtraParamsEnabled = item.OpenAIExtraParamsEnabled
			next.OpenAIExtraParamsJSON = strings.TrimSpace(item.OpenAIExtraParamsJSON)
			next.PromptCacheMode = string(promptcache.NormalizeMode(item.PromptCacheMode))
		} else if next.Type == "anthropic" {
			next.ReasoningEffort = ""
			next.MaxCompletionTokens = 0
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
		case next.APIKey == "" && next.CredentialSource != CredentialSourceLocalCodex:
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
			strings.TrimSpace(adapter.CredentialSource),
			strings.TrimSpace(adapter.AnthropicImagePlacement),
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
				ID:                      buildProviderConfigID(adapter.Type, adapter.BaseURL, providerName, adapter.APIKey, adapter.CustomHeadersJSON, key),
				DisplayName:             providerName,
				Type:                    adapter.Type,
				BaseURL:                 adapter.BaseURL,
				APIKey:                  adapter.APIKey,
				CredentialSource:        adapter.CredentialSource,
				AnthropicImagePlacement: adapter.AnthropicImagePlacement,
				CustomHeadersEnabled:    adapter.CustomHeadersEnabled,
				CustomHeadersJSON:       adapter.CustomHeadersJSON,
				Models:                  []ProviderModelConfig{},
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
			PromptCacheMode:             adapter.PromptCacheMode,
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
