package usage

import (
	"fmt"
	"strings"
	"time"
)

const MaxModelAliasCount = 256
const MaxModelAliasLength = 256

// CatalogModelOption is an official model selectable from a pinned catalog.
type CatalogModelOption struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	CanonicalModel string `json:"canonicalModel"`
	Value          string `json:"value"`
	BillingSurface string `json:"billingSurface,omitempty"`
	Region         string `json:"region,omitempty"`
	Tier           string `json:"tier,omitempty"`
}

// PriceRates contains official per-million-token display rates.
type PriceRates struct {
	Input        *string `json:"input"`
	CacheRead    *string `json:"cacheRead"`
	CacheWrite   *string `json:"cacheWrite"`
	CacheWrite5m *string `json:"cacheWrite5m"`
	CacheWrite1h *string `json:"cacheWrite1h"`
	Output       *string `json:"output"`
	Tool         *string `json:"tool"`
}

// PriceEntrySummary is the effective price metadata for one official model.
type PriceEntrySummary struct {
	Provider       string     `json:"provider"`
	Model          string     `json:"model"`
	BillingSurface string     `json:"billingSurface,omitempty"`
	Region         string     `json:"region,omitempty"`
	Tier           string     `json:"tier,omitempty"`
	Rates          PriceRates `json:"rates"`
	ToolUnit       string     `json:"toolUnit,omitempty"`
	SourceURL      string     `json:"sourceUrl"`
	EffectiveAt    time.Time  `json:"effectiveAt"` // UTC
	EffectiveFrom  string     `json:"effectiveFrom,omitempty"`
	EffectiveTo    string     `json:"effectiveTo,omitempty"`
}

// UnknownModel identifies an observed model without an official price mapping.
type UnknownModel struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
	Reason   string `json:"reason,omitempty"` // no_public_price | other
}

// PricingSettingsView is the read-only pricing catalog and model-alias state.
type PricingSettingsView struct {
	CatalogVersion  string                `json:"catalogVersion"`
	EffectiveAt     time.Time             `json:"effectiveAt"` // UTC
	OfficialModels  []CatalogModelOption  `json:"officialModels"`
	CurrentPrices   []PriceEntrySummary   `json:"currentPrices"`
	ModelAliases    map[string]string     `json:"modelAliases"`
	UnknownModels   []UnknownModel        `json:"unknownModels"`
	CommunityTable  CommunityTableStatus  `json:"communityTable"`
	CommunityModels []CommunityModelUsage `json:"communityModels"`
	PriceMismatches []PriceMismatch       `json:"priceMismatches"`
}

// CommunityTableStatus 是设置页展示的 LiteLLM 社区价格表状态。
type CommunityTableStatus struct {
	SHA256     string     `json:"sha256"`
	FetchedAt  *time.Time `json:"fetchedAt,omitempty"` // UTC;只用内置副本时缺省
	Entries    int        `json:"entries"`
	AutoUpdate bool       `json:"autoUpdate"`
}

// CommunityModelUsage 是按社区价估算过的模型及其调用次数。
type CommunityModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
}

// PriceMismatch 是精选价与社区价不一致的模型;只提示精选表可能过时,不影响计价。
type PriceMismatch struct {
	Provider       string     `json:"provider"`
	Model          string     `json:"model"`
	CatalogRates   PriceRates `json:"catalogRates"`
	CommunityRates PriceRates `json:"communityRates"`
}

// CommunityPriceUpdateResult 报告一次手动「立即更新」。CheckedAt 为 UTC。
type CommunityPriceUpdateResult struct {
	CheckedAt time.Time `json:"checkedAt"`
	Updated   bool      `json:"updated"`
	Version   string    `json:"version,omitempty"`
	Entries   int       `json:"entries"`
}

// ClonePriceRates 深拷贝一组展示费率。
func ClonePriceRates(rates PriceRates) PriceRates {
	clone := func(value *string) *string {
		if value == nil {
			return nil
		}
		copy := *value
		return &copy
	}
	return PriceRates{Input: clone(rates.Input), CacheRead: clone(rates.CacheRead), CacheWrite: clone(rates.CacheWrite),
		CacheWrite5m: clone(rates.CacheWrite5m), CacheWrite1h: clone(rates.CacheWrite1h),
		Output: clone(rates.Output), Tool: clone(rates.Tool)}
}

// CloneCommunityPricing 深拷贝价格视图里与社区价相关的字段,供各层 clone 设置时复用;切片恒非 nil。
func CloneCommunityPricing(view *PricingSettingsView) {
	if at := view.CommunityTable.FetchedAt; at != nil {
		fetched := *at
		view.CommunityTable.FetchedAt = &fetched
	}
	view.CommunityModels = append(make([]CommunityModelUsage, 0, len(view.CommunityModels)), view.CommunityModels...)
	mismatches := make([]PriceMismatch, 0, len(view.PriceMismatches))
	for _, mismatch := range view.PriceMismatches {
		mismatch.CatalogRates = ClonePriceRates(mismatch.CatalogRates)
		mismatch.CommunityRates = ClonePriceRates(mismatch.CommunityRates)
		mismatches = append(mismatches, mismatch)
	}
	view.PriceMismatches = mismatches
}

// ValidateModelAliases prevents ambiguous or oversized pricing aliases.
func ValidateModelAliases(aliases map[string]string) error {
	if len(aliases) > MaxModelAliasCount {
		return fmt.Errorf("too many model aliases")
	}
	for alias, model := range aliases {
		if strings.TrimSpace(alias) == "" || strings.TrimSpace(model) == "" || len(alias) > MaxModelAliasLength || len(model) > MaxModelAliasLength {
			return fmt.Errorf("invalid model alias")
		}
	}
	return nil
}
