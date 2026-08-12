// Package pricing estimates attempt costs from immutable official catalogs.
package pricing

import (
	_ "embed"
	"time"
)

//go:embed catalog/2026-08-09.json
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

// LoadEmbedded parses and validates the built-in catalog without shared state.
func LoadEmbedded() (Catalog, error) {
	return ParseCatalog(embeddedCatalog)
}

// Lookup matches only an exact model or alias on the normalized pricing route.
func (catalog Catalog) Lookup(input LookupInput) (Entry, bool) {
	for _, entry := range catalog.Entries {
		if entry.Provider != input.Provider || entry.BillingSurface != input.BillingSurface {
			continue
		}
		if !matchesRoute(entry, input.Region, input.Tier) {
			continue
		}
		if !matchesModel(entry, input.Model) || !effectiveAt(entry, input.At) {
			continue
		}
		return cloneEntry(entry), true
	}
	return Entry{}, false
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
