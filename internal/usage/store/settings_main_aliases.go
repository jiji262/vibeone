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
// internal/usage/pricing/catalog/2026-08-17.json(测试按 SHA-256 钉住)。没有已安装表时 main 读设置就拿它
// 校验 pricing.modelAliases:目标不是它认得的官方模型、或键本身是它的官方模型名,设置页、OTel 开关、
// 保存设置全部报错,用户在 main 上也删不掉这条别名。
//
//go:embed compat/main-catalog-2026-08-17.json
var mainBuildCatalogJSON []byte

// mainRejectedAliasesSettingsKey 是 main 校验不过的别名所在的独立行(value_json 为别名 → 目标的 JSON 对象)。
// 这些别名只在本分支的新精选表下有意义,放进 key="usage" 那一行会让 main 的设置页整个不可用。
const mainRejectedAliasesSettingsKey = "usage.modelAliases.rejectedByMain"

var loadMainBuildCatalog = sync.OnceValues(func() (pricing.Catalog, error) {
	return pricing.ParseCatalog(mainBuildCatalogJSON)
})

// splitAliasesForMainBuild 把别名分成 main 校验得过的(留在 usage 行)与校验不过的(放独立行),两份都非 nil。
// extra 是 main 之后也会加载的表(即将安装的候选表)。
func splitAliasesForMainBuild(aliases map[string]string, extra ...pricing.Catalog) (accepted, rejected map[string]string) {
	accepted, rejected = make(map[string]string), make(map[string]string)
	refused, judged := mainBuildRefusedAliases(aliases, extra)
	for alias, target := range aliases {
		if _, no := refused[alias]; no || !judged {
			rejected[alias] = target
		} else {
			accepted[alias] = target
		}
	}
	return accepted, rejected
}

// mainBuildRefusedAliases 判定 main 不接受哪些别名。判定不了时 judged 为 false,调用方一律算不接受:
// main 看不到别名只是少几条映射,看到校验不过的别名就整个设置页不可用。
func mainBuildRefusedAliases(aliases map[string]string, extra []pricing.Catalog) (refused map[string]struct{}, judged bool) {
	if len(aliases) == 0 {
		return nil, true
	}
	catalogs, ok := mainBuildAliasCatalogs(extra)
	if !ok {
		return nil, false
	}
	return refusedByCatalogs(catalogs, time.Now().UTC(), aliases)
}

// mainBuildAliasCatalogs 返回 main 读设置时拿来校验别名的精选表,外加 extra。
func mainBuildAliasCatalogs(extra []pricing.Catalog) ([]pricing.Catalog, bool) {
	loaded, ok := mainBuildLoadedCatalog()
	if !ok {
		return nil, false
	}
	return append([]pricing.Catalog{loaded}, extra...), true
}

// mainBuildLoadedCatalog 照 main 的 CurrentCatalog 选表:已安装文件存在就只用它(不比版本、解析不了直接报错),
// 不存在才用内置表。两个版本都没有删这个文件的代码,装上之后 main 不会再回到内置表,所以内置表不参与判定;
// 否则目标只在已安装表里的别名会被挪出 usage 行,用户在 main 上配的别名本分支每启动一次就丢一次。
// 已安装文件在却读不出、解析不了时判定不了。
func mainBuildLoadedCatalog() (pricing.Catalog, bool) {
	installed, exists, err := pricing.ReadInstalledCatalog()
	if err != nil {
		logger.Errorf("已安装的价格表读不出,模型别名全部另存,旧版本构建看不到它们: %v", err)
		return pricing.Catalog{}, false
	}
	if exists {
		return installed, true
	}
	embedded, err := loadMainBuildCatalog()
	return embedded, err == nil
}

// refusedByCatalogs 汇总每张表在 now、以及 now 之后每个截止时刻上校验不过的别名。生效的模型集合只在
// 截止时刻缩小(生效时刻只会让它变大,只可能多放行),逐个核对就覆盖了 main 今后任何时刻的结论。
// 校验出的不是逐条结论时 judged 为 false。
func refusedByCatalogs(catalogs []pricing.Catalog, now time.Time, aliases map[string]string) (refused map[string]struct{}, judged bool) {
	refused = make(map[string]struct{})
	for _, catalog := range catalogs {
		for _, at := range aliasCheckInstants(catalog, now) {
			affected, ok := refusedAt(catalog, at, aliases)
			if !ok {
				return nil, false
			}
			for _, alias := range affected {
				refused[alias] = struct{}{}
			}
		}
	}
	return refused, true
}

func aliasCheckInstants(catalog pricing.Catalog, now time.Time) []time.Time {
	instants := []time.Time{now}
	for _, entry := range catalog.Entries {
		if entry.EffectiveTo != nil && entry.EffectiveTo.After(now) {
			instants = append(instants, *entry.EffectiveTo)
		}
	}
	return instants
}

// refusedAt 用 main 同一个校验函数(ValidateAliasesAgainstCatalog)判定一个时刻。
func refusedAt(catalog pricing.Catalog, at time.Time, aliases map[string]string) ([]string, bool) {
	err := pricing.ValidateAliasesAgainstCatalog(catalog, at, aliases)
	if err == nil {
		return nil, true
	}
	var incompatible *pricing.AliasCompatibilityError
	if !errors.As(err, &incompatible) {
		return nil, false
	}
	return incompatible.AffectedAliases, true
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
