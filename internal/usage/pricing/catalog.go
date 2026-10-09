// Package pricing estimates attempt costs from immutable official catalogs.
package pricing

import (
	_ "embed"
	"time"
)

//go:embed catalog/2026-08-17.json
var embeddedCatalog []byte

// Catalog is one immutable, versioned collection of official list prices.
type Catalog struct {
	Version string  `json:"version"`
	Entries []Entry `json:"entries"`
}

// Entry describes prices for one exact model and effective time range.
type Entry struct {
	Provider       string           `json:"provider"`
	BillingSurface string           `json:"billingSurface"`
	Region         string           `json:"region,omitempty"`
	Tier           string           `json:"tier,omitempty"`
	CanonicalModel string           `json:"model"`
	Aliases        []string         `json:"aliases"`
	Family         string           `json:"family"`
	EffectiveFrom  time.Time        `json:"effectiveFrom"`
	EffectiveTo    *time.Time       `json:"effectiveTo,omitempty"`
	Currency       string           `json:"currency"`
	Unit           string           `json:"unit"`
	ToolUnit       string           `json:"toolUnit"`
	Rates          Rates            `json:"rates"`
	LongContext    *LongContextRule `json:"longContext,omitempty"`
	SourceURL      string           `json:"sourceURL"`
	SourceURLs     []string         `json:"sourceURLs,omitempty"`
}

// Rates contains token USD/MTok values and a tool USD/call value.
type Rates struct {
	Input        *string `json:"input"`
	CacheRead    *string `json:"cacheRead"`
	CacheWrite   *string `json:"cacheWrite"`
	CacheWrite5m *string `json:"cacheWrite5m"`
	CacheWrite1h *string `json:"cacheWrite1h"`
	Output       *string `json:"output"`
	Tool         *string `json:"tool"`
}

// LongContextRule records the dimension and threshold used by the provider.
type LongContextRule struct {
	Scope            string `json:"scope"`
	ThresholdTokens  int64  `json:"thresholdTokens"`
	InputMultiplier  string `json:"inputMultiplier"`
	OutputMultiplier string `json:"outputMultiplier"`
	Status           string `json:"status"`
}

// LookupInput identifies one exact pricing route and effective instant.
type LookupInput struct {
	Provider       string
	BillingSurface string
	Model          string
	Region         string
	Tier           string
	At             time.Time
}

// Match is one catalog hit plus whether its price was extrapolated backwards.
type Match struct {
	Entry        Entry
	Extrapolated bool
}

// LoadEmbedded parses and validates the built-in catalog without shared state.
func LoadEmbedded() (Catalog, error) {
	return ParseCatalog(embeddedCatalog)
}

// Lookup matches only an exact model or alias on the normalized pricing route.
func (catalog Catalog) Lookup(input LookupInput) (Entry, bool) {
	for _, entry := range catalog.Entries {
		if matchesLookupRoute(entry, input) && effectiveAt(entry, input.At) {
			return cloneEntry(entry), true
		}
	}
	return Entry{}, false
}

// LookupEffective 先精确匹配生效区间;该模型的条目全部晚于 at 时回退到最早那条。
// 目录只从某天开始记价,不代表更早的调用没发生、没被上游计费——按 0 记账比按
// 最早已知价估算错得更多。模型完全不在目录里仍返回 false,model_unpriced 语义不变。
func (catalog Catalog) LookupEffective(input LookupInput) (Match, bool) {
	if entry, found := catalog.Lookup(input); found {
		return Match{Entry: entry}, true
	}
	entry, found := catalog.earliestEntry(input)
	return Match{Entry: entry, Extrapolated: found}, found
}

// earliestEntry 只在 at 早于该模型全部条目时给出 effectiveFrom 最早的那条。
// 只要有一条的生效起点不晚于 at,就说明 at 落在「价格已下线」而非「目录晚建」,
// 那是真实的目录缺口,不能拿别的计费窗口的价来顶。
func (catalog Catalog) earliestEntry(input LookupInput) (Entry, bool) {
	var earliest Entry
	found := false
	for _, entry := range catalog.Entries {
		if !matchesLookupRoute(entry, input) {
			continue
		}
		if !input.At.Before(entry.EffectiveFrom) {
			return Entry{}, false
		}
		if !found || entry.EffectiveFrom.Before(earliest.EffectiveFrom) {
			earliest, found = entry, true
		}
	}
	if !found {
		return Entry{}, false
	}
	return cloneEntry(earliest), true
}

func matchesLookupRoute(entry Entry, input LookupInput) bool {
	return entry.Provider == input.Provider && entry.BillingSurface == input.BillingSurface &&
		matchesRoute(entry, input.Region, input.Tier) && matchesModel(entry, NormalizeModelID(input.Model))
}

func matchesRoute(entry Entry, region, tier string) bool {
	return normalizedRegion(entry.Region) == normalizedRegion(region) &&
		normalizedTier(entry.Tier) == normalizedTier(tier)
}

func normalizedRegion(region string) string {
	if region == "" {
		return "global"
	}
	return region
}

func normalizedTier(tier string) string {
	if tier == "" {
		return "default"
	}
	return tier
}

func matchesModel(entry Entry, model string) bool {
	if model == entry.CanonicalModel {
		return true
	}
	for _, alias := range entry.Aliases {
		if model == alias {
			return true
		}
	}
	return false
}

func effectiveAt(entry Entry, at time.Time) bool {
	if at.Before(entry.EffectiveFrom) {
		return false
	}
	return entry.EffectiveTo == nil || at.Before(*entry.EffectiveTo)
}

func ratePointers(rates Rates) []*string {
	return []*string{
		rates.Input, rates.CacheRead, rates.CacheWrite,
		rates.CacheWrite5m, rates.CacheWrite1h, rates.Output,
	}
}

func cloneEntry(entry Entry) Entry {
	copy := entry
	copy.Aliases = append([]string(nil), entry.Aliases...)
	copy.SourceURLs = append([]string(nil), entry.SourceURLs...)
	copy.Rates = cloneRates(entry.Rates)
	if entry.EffectiveTo != nil {
		value := *entry.EffectiveTo
		copy.EffectiveTo = &value
	}
	if entry.LongContext != nil {
		value := *entry.LongContext
		copy.LongContext = &value
	}
	return copy
}

func cloneRates(rates Rates) Rates {
	return Rates{
		Input: cloneString(rates.Input), CacheRead: cloneString(rates.CacheRead),
		CacheWrite: cloneString(rates.CacheWrite), CacheWrite5m: cloneString(rates.CacheWrite5m),
		CacheWrite1h: cloneString(rates.CacheWrite1h), Output: cloneString(rates.Output),
		Tool: cloneString(rates.Tool),
	}
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
