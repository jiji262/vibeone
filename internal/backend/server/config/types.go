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
	DefaultRelayListenAddr                  = "127.0.0.1:18081"
	// ClientClaudeCode / ClientCodex 是客户端绑定的固定 key。
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	// RelayPlaceholderKey 写进被接管客户端配置的占位密钥,兼作「检测并修复」的识别标记。
	RelayPlaceholderKey = "cursorhub-relay"
	// CredentialSourceLocalCodex 标记本机 Codex 账号渠道:凭据由 internal/codexauth
	// 运行时注入,配置里 apiKey 恒空。空串 = 普通 Provider(静态 apiKey)。
	CredentialSourceLocalCodex = "local-codex"
)

type ModelAdapterConfig struct {
	ID                          string `json:"id,omitempty" yaml:"-"`
	DisplayName                 string `json:"displayName" yaml:"displayName"`
	Type                        string `json:"type" yaml:"type"`
	BaseURL                     string `json:"baseURL" yaml:"baseURL"`
	APIKey                      string `json:"apiKey" yaml:"apiKey"`
	CredentialSource            string `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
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
	CredentialSource     string                `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
	CustomHeadersEnabled bool                  `json:"customHeadersEnabled" yaml:"customHeadersEnabled"`
	CustomHeadersJSON    string                `json:"customHeadersJSON" yaml:"customHeadersJSON"`
	Models               []ProviderModelConfig `json:"models" yaml:"models"`
}

// TierTargetConfig 指向统一池中某个 Provider 的某个模型,relay 按 ID 直接寻址,
// 刻意不用渠道 hash:hash 随 url/key/名称漂移,而绑定要在改 key 后保持有效。
type TierTargetConfig struct {
	ProviderID string `json:"providerId" yaml:"providerId"`
	ModelID    string `json:"modelId" yaml:"modelId"`
}

// ClientIntegrationsConfig 是 Claude Code 专属的联动开关(Plan 2 消费)。
type ClientIntegrationsConfig struct {
	VSCodeExtension bool `json:"vscodeExtension" yaml:"vscodeExtension"`
	DesktopApp      bool `json:"desktopApp" yaml:"desktopApp"`
	SkipOnboarding  bool `json:"skipOnboarding" yaml:"skipOnboarding"`
}

// ClientBindingConfig 是「客户端接入」的每客户端权威状态。
type ClientBindingConfig struct {
	Enabled           bool                        `json:"enabled" yaml:"enabled"`
	PrimaryProviderID string                      `json:"primaryProviderId" yaml:"primaryProviderId"`
	TierOverrides     map[string]TierTargetConfig `json:"tierOverrides" yaml:"tierOverrides"`
	ReasoningEffort   string                      `json:"reasoningEffort,omitempty" yaml:"reasoningEffort,omitempty"`
	Integrations      ClientIntegrationsConfig    `json:"integrations" yaml:"integrations"`
}

type RoutingConfig struct {
	Mode string `json:"mode" yaml:"mode"`
}

type HomeMetricsConfig struct {
	IncludeCacheWriteInHitRate bool `json:"includeCacheWriteInHitRate" yaml:"includeCacheWriteInHitRate"`
}

type Config struct {
	Log                       bool                           `json:"log" yaml:"log"`
	ProviderStreamIdleTimeout int                            `json:"providerStreamIdleTimeout" yaml:"providerStreamIdleTimeout"`
	BackendListenAddr         string                         `json:"backendListenAddr" yaml:"backendListenAddr"`
	ProxyListenAddr           string                         `json:"proxyListenAddr" yaml:"proxyListenAddr"`
	RelayListenAddr           string                         `json:"relayListenAddr" yaml:"relayListenAddr"`
	Clients                   map[string]ClientBindingConfig `json:"clients" yaml:"clients"`
	Providers                 []ProviderConfig               `json:"providers" yaml:"providers"`
	ModelAdapters             []ModelAdapterConfig           `json:"modelAdapters" yaml:"modelAdapters"`
	Routing                   RoutingConfig                  `json:"routing" yaml:"routing"`
	HomeMetrics               HomeMetricsConfig              `json:"homeMetrics" yaml:"homeMetrics"`
	LastAgentModelHash        string                         `json:"lastAgentModelHash" yaml:"lastAgentModelHash"`
}

func DefaultConfig() Config {
	return Config{
		Log:                       false,
		ProviderStreamIdleTimeout: DefaultProviderStreamIdleTimeoutSeconds,
		BackendListenAddr:         DefaultBackendListenAddr,
		ProxyListenAddr:           DefaultProxyListenAddr,
		RelayListenAddr:           DefaultRelayListenAddr,
		Clients:                   map[string]ClientBindingConfig{},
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
	relayListenAddr, err := normalizeListenAddr(input.RelayListenAddr, DefaultRelayListenAddr, "relayListenAddr")
	if err != nil {
		return Config{}, err
	}
	output.RelayListenAddr = relayListenAddr
	clients, err := normalizeClients(input.Clients, output.Providers)
	if err != nil {
		return Config{}, err
	}
	output.Clients = clients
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
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, fmt.Errorf("Provider %d: %w", providerIndex+1, err)
		}
		next := ProviderConfig{
			ID:                   strings.TrimSpace(item.ID),
			DisplayName:          strings.TrimSpace(item.DisplayName),
			Type:                 providerType,
			BaseURL:              baseURL,
			ModelsURL:            modelsURL,
			APIKey:               strings.TrimSpace(item.APIKey),
			CredentialSource:     credentialSource,
			CustomHeadersEnabled: item.CustomHeadersEnabled,
			CustomHeadersJSON:    strings.TrimSpace(item.CustomHeadersJSON),
			Models:               make([]ProviderModelConfig, 0, len(item.Models)),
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
		case next.APIKey == "" && next.CredentialSource != CredentialSourceLocalCodex:
			return nil, fmt.Errorf("Provider %d 的 apiKey 不能为空", providerIndex+1)
		case next.CustomHeadersEnabled:
			if err := validateHeadersJSON(next.CustomHeadersJSON); err != nil {
				return nil, err
			}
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
				CredentialSource:            provider.CredentialSource,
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
			strings.TrimSpace(adapter.CredentialSource),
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
				CredentialSource:     adapter.CredentialSource,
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
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, err
		}
		next := ModelAdapterConfig{
			DisplayName:          strings.TrimSpace(item.DisplayName),
			Type:                 nextType,
			BaseURL:              baseURL,
			APIKey:               strings.TrimSpace(item.APIKey),
			CredentialSource:     credentialSource,
			TooltipData:          strings.TrimSpace(item.TooltipData),
			ModelID:              strings.TrimSpace(item.ModelID),
			ReasoningEffort:      normalizeReasoningEffort(item.ReasoningEffort),
			OpenAIEndpoint:       modelchannel.NormalizeOpenAIEndpoint(item.Type, item.OpenAIEndpoint),
			ContextWindowTokens:  normalizeMaxCompletionTokens(item.ContextWindowTokens),
			MaxCompletionTokens:  normalizeMaxCompletionTokens(item.MaxCompletionTokens),
			AnthropicMaxTokens:   normalizeMaxCompletionTokens(item.AnthropicMaxTokens),
			ThinkingBudgetTokens: normalizeMaxCompletionTokens(item.ThinkingBudgetTokens),
		}
		if next.CredentialSource == CredentialSourceLocalCodex {
			next.APIKey = ""
			next.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses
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

// normalizeCredentialSource 归一化凭据来源。未知取值显式报错而非静默抹除:
// 静默抹除会让渠道悄悄退化成「apiKey 为空的普通 Provider」,报错信息与真实
// 原因不符,极难排查(设计 spec §4.1 的教训)。
func normalizeCredentialSource(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "", CredentialSourceLocalCodex:
		return normalized, nil
	default:
		return "", fmt.Errorf("credentialSource 仅支持留空或 %s", CredentialSourceLocalCodex)
	}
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

// ClientTiers 返回客户端支持的档位;档位即写入客户端配置的稳定别名后缀。
func ClientTiers(clientID string) []string {
	switch clientID {
	case ClientClaudeCode:
		return []string{"haiku", "sonnet", "opus", "fable"}
	case ClientCodex:
		return []string{"main"}
	default:
		return nil
	}
}

// ClientProviderType 返回客户端可绑定的 Provider 协议类型(V1 无协议互转)。
func ClientProviderType(clientID string) string {
	switch clientID {
	case ClientClaudeCode:
		return "anthropic"
	case ClientCodex:
		return "openai"
	default:
		return ""
	}
}

func findProviderByID(providers []ProviderConfig, id string) (ProviderConfig, bool) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ProviderConfig{}, false
	}
	for _, provider := range providers {
		if provider.ID == trimmed {
			return provider, true
		}
	}
	return ProviderConfig{}, false
}

func normalizeClients(input map[string]ClientBindingConfig, providers []ProviderConfig) (map[string]ClientBindingConfig, error) {
	output := make(map[string]ClientBindingConfig, len(input))
	for clientID, binding := range input {
		if ClientProviderType(clientID) == "" {
			return nil, fmt.Errorf("clients 仅支持 %s 与 %s", ClientClaudeCode, ClientCodex)
		}
		next, err := normalizeClientBinding(clientID, binding, providers)
		if err != nil {
			return nil, err
		}
		output[clientID] = next
	}
	return output, nil
}

func normalizeClientBinding(clientID string, binding ClientBindingConfig, providers []ProviderConfig) (ClientBindingConfig, error) {
	next := ClientBindingConfig{
		Enabled:           binding.Enabled,
		PrimaryProviderID: strings.TrimSpace(binding.PrimaryProviderID),
		TierOverrides:     map[string]TierTargetConfig{},
		Integrations:      binding.Integrations,
	}
	if clientID == ClientCodex {
		next.ReasoningEffort = normalizeReasoningEffort(binding.ReasoningEffort)
		if next.ReasoningEffort == "" {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 的 reasoningEffort 仅支持 low、medium、high、xhigh、max", clientID)
		}
	} else {
		next.ReasoningEffort = ""
	}
	if clientID != ClientClaudeCode {
		next.Integrations = ClientIntegrationsConfig{}
	}
	if err := normalizeTierOverrides(clientID, binding.TierOverrides, providers, &next); err != nil {
		return ClientBindingConfig{}, err
	}
	// 禁用状态允许悬空引用:删除 Provider 不应被休眠中的绑定阻塞;
	// 启用时必须完整校验,避免 relay 在请求路径上才发现配置坏掉。
	if next.Enabled {
		provider, found := findProviderByID(providers, next.PrimaryProviderID)
		if !found {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 的主 Provider 不存在", clientID)
		}
		if provider.Type != ClientProviderType(clientID) {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 仅支持 %s 型 Provider", clientID, ClientProviderType(clientID))
		}
	}
	return next, nil
}

func normalizeTierOverrides(clientID string, overrides map[string]TierTargetConfig, providers []ProviderConfig, next *ClientBindingConfig) error {
	validTiers := make(map[string]struct{})
	for _, tier := range ClientTiers(clientID) {
		validTiers[tier] = struct{}{}
	}
	for tier, target := range overrides {
		if _, ok := validTiers[tier]; !ok {
			return fmt.Errorf("客户端 %s 不支持档位 %q", clientID, tier)
		}
		normalizedTarget := TierTargetConfig{
			ProviderID: strings.TrimSpace(target.ProviderID),
			ModelID:    strings.TrimSpace(target.ModelID),
		}
		if normalizedTarget.ProviderID == "" && normalizedTarget.ModelID == "" {
			continue // 空覆写等同「跟随主 Provider」,不落盘
		}
		if next.Enabled {
			if err := validateTierTarget(clientID, tier, normalizedTarget, providers); err != nil {
				return err
			}
		}
		next.TierOverrides[tier] = normalizedTarget
	}
	return nil
}

func validateTierTarget(clientID string, tier string, target TierTargetConfig, providers []ProviderConfig) error {
	provider, found := findProviderByID(providers, target.ProviderID)
	if !found {
		return fmt.Errorf("客户端 %s 档位 %s 覆写指向的 Provider 不存在", clientID, tier)
	}
	if provider.Type != ClientProviderType(clientID) {
		return fmt.Errorf("客户端 %s 档位 %s 覆写仅支持 %s 型 Provider", clientID, tier, ClientProviderType(clientID))
	}
	for _, model := range provider.Models {
		if model.Enabled && model.ModelID == target.ModelID {
			return nil
		}
	}
	return fmt.Errorf("客户端 %s 档位 %s 覆写指向的模型未启用或不存在", clientID, tier)
}
