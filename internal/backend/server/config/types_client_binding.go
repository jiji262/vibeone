package config

import (
	"fmt"
	"strings"
)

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
