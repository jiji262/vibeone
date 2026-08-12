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
}

// PricingSettingsView is the read-only pricing catalog and model-alias state.
type PricingSettingsView struct {
	CatalogVersion string               `json:"catalogVersion"`
	EffectiveAt    time.Time            `json:"effectiveAt"` // UTC
	OfficialModels []CatalogModelOption `json:"officialModels"`
	CurrentPrices  []PriceEntrySummary  `json:"currentPrices"`
	ModelAliases   map[string]string    `json:"modelAliases"`
	UnknownModels  []UnknownModel       `json:"unknownModels"`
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
