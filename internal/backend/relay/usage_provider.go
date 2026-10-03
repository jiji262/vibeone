package relay

import (
	"strings"

	"cursor/internal/providerusage"
)

// ProviderUsage 保留 relay 对外类型名，实际语义由公共 providerusage 模块维护。
type ProviderUsage = providerusage.ProviderUsage

func ParseAnthropicUsage(payload []byte) (ProviderUsage, error) {
	return providerusage.ParseAnthropic(payload)
}

func ParseOpenAIUsage(payload []byte) (ProviderUsage, error) {
	return providerusage.ParseOpenAI(payload)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
