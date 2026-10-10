package store

import (
	"encoding/json"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// persistedSettings 是 key="usage" 那一行的落盘形态,只放用户自己的状态。
//
// 用户会在 main 构建与本分支构建之间来回切换,而 main 的 Settings.UnmarshalJSON 逐层严格解码,
// 多一个键就整份拒绝、用量功能起不来。所以这里的键必须都在 main 的白名单里
// (settings_persist_test.go 的 mainSettingsWhitelist)。定价投影读时由 service.applyPricing 重算,
// 不落盘;sources 的 autoRoots 是派生值,也不落盘;社区价开关存在独立行(settings_community_flag.go);
// main 校验不过的模型别名也存在独立行(settings_main_aliases.go)。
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

// settingsWrite 是一次设置写入要落的全部内容:usage 行本身,加上随它同事务写的独立行。
type settingsWrite struct {
	revision        uint64         // CAS 期望的 usage 行 revision;0 表示新建
	settings        usage.Settings // 已归一化
	usageRow        string         // key="usage" 的落盘 JSON
	rejectedAliases map[string]string
}

// newSettingsWrite 归一化后编码;main 校验不过的别名不进 usage 行,另存(settings_main_aliases.go)。
// extra 是 main 之后也会加载的精选表(即将安装的候选表),别名同样要它放行才留在 usage 行。
func newSettingsWrite(revision uint64, settings usage.Settings, extra ...pricing.Catalog) (settingsWrite, error) {
	if err := usage.NormalizeSettings(&settings); err != nil {
		return settingsWrite{}, err
	}
	accepted, rejected := splitAliasesForMainBuild(settings.Pricing.ModelAliases, extra...)
	encoded, err := encodePersistedSettings(settings, accepted)
	if err != nil {
		return settingsWrite{}, fmt.Errorf("encode usage settings: %w", err)
	}
	return settingsWrite{revision: revision, settings: settings, usageRow: string(encoded),
		rejectedAliases: rejected}, nil
}

func encodePersistedSettings(settings usage.Settings, aliases map[string]string) ([]byte, error) {
	return json.Marshal(persistedSettings{
		Sources: persistedSources{
			ClaudeCode: persistedSourceOf(settings.Sources.ClaudeCode),
			Codex:      persistedSourceOf(settings.Sources.Codex),
		},
		OTelEnabled:         settings.OTelEnabled,
		ScanIntervalMinutes: settings.ScanIntervalMinutes,
		BackfillDays:        settings.BackfillDays,
		UpdatedAt:           settings.UpdatedAt.UTC(),
		Pricing:             persistedPricing{ModelAliases: aliases},
	})
}

func persistedSourceOf(source usage.SourceSettings) persistedSource {
	return persistedSource{Enabled: source.Enabled, Roots: source.Roots}
}
