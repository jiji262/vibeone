package store

import (
	"encoding/json"
	"time"

	"cursor/internal/usage"
)

// persistedSettings 是 key="usage" 那一行的落盘形态,只放用户自己的状态。
//
// 用户会在 main 构建与本分支构建之间来回切换,而 main 的 Settings.UnmarshalJSON 逐层严格解码,
// 多一个键就整份拒绝、用量功能起不来。所以这里的键必须都在 main 的白名单里
// (settings_persist_test.go 的 mainSettingsWhitelist)。定价投影读时由 service.applyPricing 重算,
// 不落盘;sources 的 autoRoots 是派生值,也不落盘;社区价开关存在独立行(settings_community_flag.go)。
type persistedSettings struct {
	Sources             persistedSources `json:"sources"`
	OTelEnabled         bool             `json:"otelEnabled"`
	ScanIntervalMinutes int              `json:"scanIntervalMinutes"`
	BackfillDays        int              `json:"backfillDays"`
	UpdatedAt           time.Time        `json:"updatedAt"` // UTC
	Pricing             persistedPricing `json:"pricing"`
}

type persistedSources struct {
	ClaudeCode persistedSource `json:"claudeCode"`
	Codex      persistedSource `json:"codex"`
}

type persistedSource struct {
	Enabled bool     `json:"enabled"`
	Roots   []string `json:"roots,omitempty"`
}

type persistedPricing struct {
	ModelAliases map[string]string `json:"modelAliases,omitempty"`
}

func encodePersistedSettings(settings usage.Settings) ([]byte, error) {
	return json.Marshal(persistedSettings{
		Sources: persistedSources{
			ClaudeCode: persistedSourceOf(settings.Sources.ClaudeCode),
			Codex:      persistedSourceOf(settings.Sources.Codex),
		},
		OTelEnabled:         settings.OTelEnabled,
		ScanIntervalMinutes: settings.ScanIntervalMinutes,
		BackfillDays:        settings.BackfillDays,
		UpdatedAt:           settings.UpdatedAt.UTC(),
		Pricing:             persistedPricing{ModelAliases: settings.Pricing.ModelAliases},
	})
}

func persistedSourceOf(source usage.SourceSettings) persistedSource {
	return persistedSource{Enabled: source.Enabled, Roots: source.Roots}
}
