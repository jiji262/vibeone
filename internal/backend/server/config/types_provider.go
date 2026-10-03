package config

import (
	"errors"
	"fmt"
	"strings"

	"cursor/internal/modelcaps"
	"cursor/internal/modelchannel"
	"cursor/internal/promptcache"
)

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
	PromptCacheMode             string `json:"promptCacheMode,omitempty" yaml:"promptCacheMode,omitempty"`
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
	ID                      string                `json:"id,omitempty" yaml:"id,omitempty"`
	DisplayName             string                `json:"displayName" yaml:"displayName"`
	Type                    string                `json:"type" yaml:"type"`
	BaseURL                 string                `json:"baseURL" yaml:"baseURL"`
	ModelsURL               string                `json:"modelsURL,omitempty" yaml:"modelsURL,omitempty"`
	APIKey                  string                `json:"apiKey" yaml:"apiKey"`
	CredentialSource        string                `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
	AnthropicImagePlacement string                `json:"anthropicImagePlacement,omitempty" yaml:"anthropicImagePlacement,omitempty"`
	CustomHeadersEnabled    bool                  `json:"customHeadersEnabled" yaml:"customHeadersEnabled"`
	CustomHeadersJSON       string                `json:"customHeadersJSON" yaml:"customHeadersJSON"`
	Models                  []ProviderModelConfig `json:"models" yaml:"models"`
}

func NormalizeProviderConfigs(input []ProviderConfig) ([]ProviderConfig, error) {
	if len(input) == 0 {
		return []ProviderConfig{}, nil
	}

	output := make([]ProviderConfig, 0, len(input))
	seenProviderIDs := make(map[string]struct{}, len(input))
	seenLocalCodexProvider := false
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
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, fmt.Errorf("Provider %d: %w", providerIndex+1, err)
		}
		next := ProviderConfig{
			ID:                      strings.TrimSpace(item.ID),
			DisplayName:             strings.TrimSpace(item.DisplayName),
			Type:                    providerType,
			BaseURL:                 baseURL,
			ModelsURL:               modelsURL,
			APIKey:                  strings.TrimSpace(item.APIKey),
			CredentialSource:        credentialSource,
			AnthropicImagePlacement: string(promptcache.NormalizeImagePlacement(item.AnthropicImagePlacement)),
			CustomHeadersEnabled:    item.CustomHeadersEnabled,
			CustomHeadersJSON:       strings.TrimSpace(item.CustomHeadersJSON),
			Models:                  make([]ProviderModelConfig, 0, len(item.Models)),
		}
		if next.Type != "anthropic" {
			next.AnthropicImagePlacement = ""
		}
		if next.CredentialSource == CredentialSourceLocalCodex {
			// 凭据铁律:本机账号渠道 apiKey 恒空。误填的静态 key(乃至误贴的 token)
			// 在进入校验与 ID hash 之前清空,保证既不落盘也不影响 ID 稳定。
			next.APIKey = ""
		}
		switch {
		case next.DisplayName == "":
			return nil, fmt.Errorf("Provider %d 的 displayName 不能为空", providerIndex+1)
		case next.Type == "":
			return nil, fmt.Errorf("Provider %d 的 type 仅支持 openai 或 anthropic", providerIndex+1)
		case next.CredentialSource == CredentialSourceLocalCodex && next.Type != "openai":
			return nil, fmt.Errorf("Provider %d 使用本机 Codex 账号时 type 必须为 openai", providerIndex+1)
		case next.CredentialSource == CredentialSourceLocalCodex && seenLocalCodexProvider:
			// 本机只有一份 ~/.codex/auth.json,多个 local-codex Provider 会共享
			// 同一个全局并发槽位,造成语义混乱,故硬性只允许一个。
			return nil, fmt.Errorf("Provider %d: 本机 Codex 账号渠道最多只能配置一个", providerIndex+1)
		case next.APIKey == "" && next.CredentialSource != CredentialSourceLocalCodex:
			return nil, fmt.Errorf("Provider %d 的 apiKey 不能为空", providerIndex+1)
		case next.CustomHeadersEnabled:
			if err := validateHeadersJSON(next.CustomHeadersJSON); err != nil {
				return nil, err
			}
		}
		if next.CredentialSource == CredentialSourceLocalCodex {
			seenLocalCodexProvider = true
		}
		if next.ID == "" {
			next.ID = buildProviderConfigID(next.Type, next.BaseURL, next.DisplayName, next.APIKey, next.ModelsURL, next.CustomHeadersJSON, next.CredentialSource)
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
			if next.CredentialSource == CredentialSourceLocalCodex {
				// 私有端点只有 responses 形态,强制归一,杜绝 /custom 或
				// chat/completions 误配导致请求打到不存在的路径。
				normalizedModel.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses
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
		PromptCacheMode:             string(promptcache.NormalizeMode(item.PromptCacheMode)),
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
		next.PromptCacheMode = ""
		next.MaxCompletionTokens = 0
	}
	if providerType != "anthropic" {
		next.AnthropicExtraParamsEnabled = false
		next.AnthropicExtraParamsJSON = ""
		next.AnthropicThinkingEffort = ""
		next.AnthropicMaxTokens = 0
		next.ThinkingBudgetTokens = 0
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
				CredentialSource:            provider.CredentialSource,
				AnthropicImagePlacement:     provider.AnthropicImagePlacement,
				TooltipData:                 model.TooltipData,
				ModelID:                     model.ModelID,
				ReasoningEffort:             model.ReasoningEffort,
				OpenAIEndpoint:              model.OpenAIEndpoint,
				OpenAIExtraParamsEnabled:    model.OpenAIExtraParamsEnabled,
				OpenAIExtraParamsJSON:       model.OpenAIExtraParamsJSON,
				PromptCacheMode:             model.PromptCacheMode,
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
