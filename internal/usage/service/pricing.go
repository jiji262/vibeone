package service

import (
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func mapPricingView(view pricing.PricingSettingsView) usage.PricingSettingsView {
	return pricing.ToUsagePricingSettingsView(view)
}

func validateProjectedPricing(view usage.PricingSettingsView) error {
	if view.CatalogVersion == "" {
		return fmt.Errorf("price catalog version is missing")
	}
	if view.EffectiveAt.IsZero() || view.EffectiveAt.Location() != time.UTC {
		return fmt.Errorf("price catalog effective time is invalid")
	}
	for _, price := range view.CurrentPrices {
		if price.EffectiveAt.Location() != time.UTC || !price.EffectiveAt.Equal(view.EffectiveAt) {
			return fmt.Errorf("price effective time is inconsistent")
		}
	}
	return usage.ValidateModelAliases(view.ModelAliases)
}
