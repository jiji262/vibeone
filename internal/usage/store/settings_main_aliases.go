package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// mainBuildCatalogJSON 是 main 构建内置的精选价格表,原样拷贝自 main 的
// internal/usage/pricing/catalog/2026-08-17.json(测试按 SHA-256 钉住)。main 读设置时用它校验
// pricing.modelAliases:目标不是它认得的官方模型、或键本身是它的官方模型名,设置页、OTel 开关、
// 保存设置全部报错,用户在 main 上也删不掉这条别名。
//
//go:embed compat/main-catalog-2026-08-17.json
var mainBuildCatalogJSON []byte

// mainRejectedAliasesSettingsKey 是 main 校验不过的别名所在的独立行(value_json 为别名 → 目标的 JSON 对象)。
// 这些别名只在本分支的新精选表下有意义,放进 key="usage" 那一行会让 main 的设置页整个不可用。
const mainRejectedAliasesSettingsKey = "usage.modelAliases.rejectedByMain"

type mainBuildAliasCatalog struct {
	catalog pricing.Catalog
	// settledAt 是全部条目都已生效的时刻。表里没有截止日期(测试守着),此后 main 看到的模型集合
	// 不再变,按这个时刻判定就等于 main 任何时候的判定,不随本机时钟变化。
	settledAt time.Time
}

var loadMainBuildAliasCatalog = sync.OnceValues(func() (mainBuildAliasCatalog, error) {
	catalog, err := pricing.ParseCatalog(mainBuildCatalogJSON)
	if err != nil {
		return mainBuildAliasCatalog{}, err
	}
	result := mainBuildAliasCatalog{catalog: catalog}
	for _, entry := range catalog.Entries {
		if entry.EffectiveFrom.After(result.settledAt) {
			result.settledAt = entry.EffectiveFrom
		}
	}
	return result, nil
})

// splitAliasesForMainBuild 把别名分成 main 校验得过的(留在 usage 行)与校验不过的(放独立行),两份都非 nil。
func splitAliasesForMainBuild(aliases map[string]string) (accepted, rejected map[string]string) {
	accepted, rejected = make(map[string]string), make(map[string]string)
	refuses := mainBuildRefuses(aliases)
	for alias, target := range aliases {
		if refuses(alias) {
			rejected[alias] = target
		} else {
			accepted[alias] = target
		}
	}
	return accepted, rejected
}

// mainBuildRefuses 判定哪些别名 main 不接受。内置表用不了时一律算不接受:
// main 看不到别名只是少几条映射,看到校验不过的别名就整个设置页不可用。
func mainBuildRefuses(aliases map[string]string) func(string) bool {
	compat, err := loadMainBuildAliasCatalog()
	if err != nil {
		return refuseAllAliases
	}
	return compat.refuses(aliases)
}

func refuseAllAliases(string) bool { return true }

// refuses 用 main 同一套校验(ValidateAliasesAgainstCatalog)判定;校验出的不是逐条结论时一律算不接受。
func (compat mainBuildAliasCatalog) refuses(aliases map[string]string) func(string) bool {
	err := pricing.ValidateAliasesAgainstCatalog(compat.catalog, compat.settledAt, aliases)
	if err == nil {
		return func(string) bool { return false }
	}
	var incompatible *pricing.AliasCompatibilityError
	if !errors.As(err, &incompatible) {
		return refuseAllAliases
	}
	refused := make(map[string]struct{}, len(incompatible.AffectedAliases))
	for _, alias := range incompatible.AffectedAliases {
		refused[alias] = struct{}{}
	}
	return func(alias string) bool {
		_, ok := refused[alias]
		return ok
	}
}

// loadMainRejectedAliasesTx 把独立行里的别名并回设置。usage 行里已有同一个键时以 usage 行为准:
// 那是用户切回 main 后在 main 上配的,比这里的新。这一行解不开时只记日志、不并入。
func loadMainRejectedAliasesTx(ctx context.Context, tx *sql.Tx, settings *usage.Settings) error {
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key=?`,
		mainRejectedAliasesSettingsKey).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load main-rejected model aliases: %w", err)
	}
	var aliases map[string]string
	if err := json.Unmarshal([]byte(encoded), &aliases); err != nil {
		logger.Errorf("用量设置里另存的模型别名无法解析,本次不并入: %v", err)
		return nil
	}
	if len(aliases) > 0 && settings.Pricing.ModelAliases == nil {
		settings.Pricing.ModelAliases = make(map[string]string, len(aliases))
	}
	for alias, target := range aliases {
		if _, exists := settings.Pricing.ModelAliases[alias]; !exists {
			settings.Pricing.ModelAliases[alias] = target
		}
	}
	return nil
}

// writeMainRejectedAliasesTx 与 usage 行同事务写入;调用方须先确认 usage 行的 CAS 已成功。
func writeMainRejectedAliasesTx(ctx context.Context, tx *sql.Tx, write settingsWrite) error {
	encoded, err := json.Marshal(write.rejectedAliases)
	if err != nil {
		return fmt.Errorf("encode main-rejected model aliases: %w", err)
	}
	return upsertSettingsRowTx(ctx, tx, auxSettingsRow{key: mainRejectedAliasesSettingsKey,
		encoded: string(encoded), updatedAt: write.settings.UpdatedAt})
}
