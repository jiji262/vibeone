package pricing

import (
	"fmt"
	"sort"
	"time"
)

// AliasMapping is one user alias targeting an official canonical model ID.
type AliasMapping struct {
	Alias          string `json:"alias"`
	CanonicalModel string `json:"canonicalModel"`
}

// UnknownModel is one unresolved model identity queued for user mapping.
type UnknownModel struct {
	Provider       string `json:"provider"`
	BillingSurface string `json:"billingSurface"`
	Region         string `json:"region,omitempty"`
	Tier           string `json:"tier,omitempty"`
	Model          string `json:"model"`
	Count          int64  `json:"count"`
}

// OfficialModelOption is a current official model and its effective prices.
type OfficialModelOption struct {
	Provider       string     `json:"provider"`
	BillingSurface string     `json:"billingSurface"`
	Region         string     `json:"region"`
	Tier           string     `json:"tier"`
	CanonicalModel string     `json:"canonicalModel"`
	Family         string     `json:"family"`
	Aliases        []string   `json:"aliases"`
	Rates          Rates      `json:"rates"`
	ToolUnit       string     `json:"toolUnit"`
	EffectiveFrom  time.Time  `json:"effectiveFrom"`
	EffectiveTo    *time.Time `json:"effectiveTo,omitempty"`
	SourceURL      string     `json:"sourceUrl"`
}

// PricingSettingsView is the pure DTO consumed by the root usage service.
type PricingSettingsView struct {
	CatalogVersion string                `json:"catalogVersion"`
	EffectiveAt    time.Time             `json:"effectiveAt"`
	OfficialModels []OfficialModelOption `json:"officialModels"`
	Aliases        []AliasMapping        `json:"aliases"`
	UnknownQueue   []UnknownModel        `json:"unknownQueue"`
}

// SettingsProjectionInput supplies user-owned aliases and observed unknowns.
type SettingsProjectionInput struct {
	At            time.Time
	Aliases       map[string]string
	UnknownModels []UnknownModel
}

// AliasCompatibilityError lists aliases incompatible with a candidate catalog.
type AliasCompatibilityError struct {
	AffectedAliases []string
}

type aliasCatalogIndex struct {
	canonical   map[string]struct{}
	officialIDs map[string]struct{}
}

func (err *AliasCompatibilityError) Error() string {
	return fmt.Sprintf("catalog update is incompatible with aliases: %v", err.AffectedAliases)
}

// ResolveInput preserves provider and billing route while resolving one alias.
type ResolveInput struct {
	Provider       string
	BillingSurface string
	Region         string
	Tier           string
	Model          string
	At             time.Time
	Aliases        map[string]string
}

// BuildPricingSettingsView projects catalog state without changing providers.
func BuildPricingSettingsView(catalog Catalog, input SettingsProjectionInput) (PricingSettingsView, error) {
	if input.At.IsZero() {
		return PricingSettingsView{}, fmt.Errorf("pricing projection time is required")
	}
	input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)
	if err := ValidateAliasesAgainstCatalog(catalog, input.At, input.Aliases); err != nil {
		return PricingSettingsView{}, err
	}
	view := PricingSettingsView{
		CatalogVersion: catalog.Version,
		EffectiveAt:    input.At.UTC(),
		OfficialModels: currentModelOptions(catalog, input.At),
		Aliases:        sortedAliasMappings(input.Aliases),
		UnknownQueue:   unresolvedModels(catalog, input),
	}
	return view, nil
}

// withoutSupersededAliases 去掉键已是官方模型名(按查价归一化后比较)的用户别名,返回新 map。
// 查价时官方条目总是优先,这类别名不起作用;拿它去校验只会让设置页整体报错。
func withoutSupersededAliases(catalog Catalog, at time.Time, aliases map[string]string) map[string]string {
	official := buildAliasCatalogIndex(catalog, at).officialIDs
	kept := make(map[string]string, len(aliases))
	for alias, target := range aliases {
		if _, superseded := official[NormalizeModelID(alias)]; !superseded {
			kept[alias] = target
		}
	}
	return kept
}

// ResolveModel checks official IDs/aliases first, then user alias targets.
// 必须与 Estimate 共用 LookupEffective:早于目录起始日时两边要落在同一条目上,
// 否则冻结进 attempt 的 pricing_snapshot_id 会指向一条没被写入的快照,外键拒绝插入。
func ResolveModel(catalog Catalog, input ResolveInput) (Entry, bool) {
	match, found := catalog.LookupEffective(LookupInput{
		Provider: input.Provider, BillingSurface: input.BillingSurface, Model: input.Model,
		Region: input.Region, Tier: input.Tier, At: input.At,
	})
	if found {
		return match.Entry, true
	}
	target, found := aliasTarget(input.Aliases, input.Model)
	if !found {
		return Entry{}, false
	}
	match, found = catalog.LookupEffective(LookupInput{
		Provider: input.Provider, BillingSurface: input.BillingSurface, Model: target,
		Region: input.Region, Tier: input.Tier, At: input.At,
	})
	return match.Entry, found
}

// aliasTarget 先按原名查用户别名,再按归一化后的模型名查:用户可能照库里看到的
// 带前缀原名配别名,也可能只配了去前缀的名字。
func aliasTarget(aliases map[string]string, model string) (string, bool) {
	if target, found := aliases[model]; found {
		return target, true
	}
	target, found := aliases[NormalizeModelID(model)]
	return target, found
}

// ValidateAliasesAgainstCatalog requires current canonical targets and forbids shadowing official IDs.
func ValidateAliasesAgainstCatalog(catalog Catalog, at time.Time, aliases map[string]string) error {
	if at.IsZero() {
		return fmt.Errorf("alias validation time is required")
	}
	index := buildAliasCatalogIndex(catalog, at)
	affected := make([]string, 0)
	for alias, target := range aliases {
		if !compatibleAlias(index, alias, target) {
			affected = append(affected, alias)
		}
	}
	if len(affected) == 0 {
		return nil
	}
	sort.Strings(affected)
	return &AliasCompatibilityError{AffectedAliases: affected}
}

func buildAliasCatalogIndex(catalog Catalog, at time.Time) aliasCatalogIndex {
	index := aliasCatalogIndex{canonical: make(map[string]struct{}), officialIDs: make(map[string]struct{})}
	for _, entry := range catalog.Entries {
		index.officialIDs[entry.CanonicalModel] = struct{}{}
		for _, alias := range entry.Aliases {
			index.officialIDs[alias] = struct{}{}
		}
		if effectiveAt(entry, at) {
			index.canonical[entry.CanonicalModel] = struct{}{}
		}
	}
	return index
}

func compatibleAlias(index aliasCatalogIndex, alias, target string) bool {
	_, targetFound := index.canonical[target]
	_, shadowsOfficial := index.officialIDs[alias]
	return alias != "" && target != "" && targetFound && !shadowsOfficial
}

func currentModelOptions(catalog Catalog, at time.Time) []OfficialModelOption {
	options := make([]OfficialModelOption, 0, len(catalog.Entries))
	for _, entry := range catalog.Entries {
		if !effectiveAt(entry, at) {
			continue
		}
		copy := cloneEntry(entry)
		options = append(options, OfficialModelOption{
			Provider: copy.Provider, BillingSurface: copy.BillingSurface,
			Region: normalizedRegion(copy.Region), Tier: normalizedTier(copy.Tier),
			CanonicalModel: copy.CanonicalModel, Family: copy.Family, Aliases: copy.Aliases,
			Rates: copy.Rates, ToolUnit: copy.ToolUnit, EffectiveFrom: copy.EffectiveFrom,
			EffectiveTo: copy.EffectiveTo, SourceURL: copy.SourceURL,
		})
	}
	sort.Slice(options, func(i, j int) bool { return optionKey(options[i]) < optionKey(options[j]) })
	return options
}

func optionKey(option OfficialModelOption) string {
	return option.Provider + "\x00" + option.BillingSurface + "\x00" +
		option.Region + "\x00" + option.Tier + "\x00" + option.CanonicalModel
}

func sortedAliasMappings(aliases map[string]string) []AliasMapping {
	mappings := make([]AliasMapping, 0, len(aliases))
	for alias, target := range aliases {
		mappings = append(mappings, AliasMapping{Alias: alias, CanonicalModel: target})
	}
	sort.Slice(mappings, func(i, j int) bool { return mappings[i].Alias < mappings[j].Alias })
	return mappings
}

func unresolvedModels(catalog Catalog, input SettingsProjectionInput) []UnknownModel {
	unknown := make([]UnknownModel, 0, len(input.UnknownModels))
	for _, model := range input.UnknownModels {
		_, found := ResolveModel(catalog, ResolveInput{
			Provider: model.Provider, BillingSurface: model.BillingSurface,
			Region: model.Region, Tier: model.Tier, Model: model.Model,
			At: input.At, Aliases: input.Aliases,
		})
		if !found {
			unknown = append(unknown, model)
		}
	}
	sort.Slice(unknown, func(i, j int) bool { return unknownKey(unknown[i]) < unknownKey(unknown[j]) })
	return unknown
}

func unknownKey(model UnknownModel) string {
	return model.Provider + "\x00" + model.BillingSurface + "\x00" +
		model.Region + "\x00" + model.Tier + "\x00" + model.Model
}
