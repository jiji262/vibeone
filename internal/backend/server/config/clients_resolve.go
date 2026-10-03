package config

import (
	"fmt"
	"strings"
)

// TierAliasPrefix 是写入客户端配置的稳定模型别名前缀。
// 别名永不随 Provider 切换变化,切换只改「别名→渠道模型」映射,这是免重启热切的关键。
const TierAliasPrefix = "vibeone-"

// TierAlias 返回档位对应的稳定别名,如 vibeone-sonnet。
func TierAlias(tier string) string {
	return TierAliasPrefix + tier
}

// DefaultTier 返回客户端的默认档位:非别名模型名一律落到默认档,
// 保证用户在客户端里手填任意模型名时请求仍可路由而不是 404。
func DefaultTier(clientID string) string {
	switch clientID {
	case ClientClaudeCode:
		return "sonnet"
	case ClientCodex:
		return "main"
	default:
		return ""
	}
}

// TierFromAlias 从请求体的 model 字段解析档位。
// 剥掉别名前缀(全程小写比较,大小写不敏感),不命中才回落默认档。
func TierFromAlias(clientID string, modelValue string) string {
	trimmed := strings.ToLower(strings.TrimSpace(modelValue))
	candidate, ok := strings.CutPrefix(trimmed, strings.ToLower(TierAliasPrefix))
	if ok {
		for _, tier := range ClientTiers(clientID) {
			if candidate == tier {
				return tier
			}
		}
	}
	return DefaultTier(clientID)
}

// MatchTierModel 在 Provider 已启用模型中按档位关键词匹配(spec §2:
// 模型 ID 含 haiku/sonnet/opus/fable 即命中),无命中回退首个启用模型。
func MatchTierModel(provider ProviderConfig, tier string) (ProviderModelConfig, bool) {
	var first *ProviderModelConfig
	for index := range provider.Models {
		model := provider.Models[index]
		if !model.Enabled {
			continue
		}
		if first == nil {
			first = &provider.Models[index]
		}
		if tier != "main" && strings.Contains(strings.ToLower(model.ModelID), tier) {
			return model, true
		}
	}
	if first != nil {
		return *first, true
	}
	return ProviderModelConfig{}, false
}

// ResolveClientTierTarget 把「客户端 + 档位」解析为渠道连接目标:
// 覆写优先,否则主 Provider + 关键词匹配。config 可能在请求间隙被改,
// 所有失败都返回明确错误由 relay 转成 503,不做静默降级。
func ResolveClientTierTarget(cfg Config, clientID string, tier string) (ProviderConfig, ProviderModelConfig, error) {
	binding, ok := cfg.Clients[clientID]
	if !ok || !binding.Enabled {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 未启用接管", clientID)
	}
	if target, exists := binding.TierOverrides[tier]; exists && target.ProviderID != "" {
		provider, found := findProviderByID(cfg.Providers, target.ProviderID)
		if !found {
			return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("档位 %s 覆写指向的 Provider 不存在", tier)
		}
		for _, model := range provider.Models {
			if model.Enabled && model.ModelID == target.ModelID {
				return provider, model, nil
			}
		}
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("档位 %s 覆写指向的模型不可用", tier)
	}
	provider, found := findProviderByID(cfg.Providers, binding.PrimaryProviderID)
	if !found {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 的主 Provider 不存在", clientID)
	}
	model, matched := MatchTierModel(provider, tier)
	if !matched {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 的主 Provider 没有已启用模型", clientID)
	}
	return provider, model, nil
}
