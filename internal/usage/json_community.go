package usage

import "encoding/json"

var priceRateJSONFields = []string{"input", "cacheRead", "cacheWrite", "cacheWrite5m", "cacheWrite1h", "output", "tool"}

func validateCommunityPricingJSON(fields map[string]json.RawMessage) error {
	if table, ok := fields["communityTable"]; ok {
		if _, err := strictJSONObject(table, "sha256", "fetchedAt", "entries", "autoUpdate"); err != nil {
			return err
		}
	}
	if err := validatePricingArray(fields["communityModels"], validateCommunityModelJSON); err != nil {
		return err
	}
	return validatePricingArray(fields["priceMismatches"], validatePriceMismatchJSON)
}

func validateCommunityModelJSON(data json.RawMessage) error {
	_, err := strictJSONObject(data, "provider", "model", "count")
	return err
}

func validatePriceMismatchJSON(data json.RawMessage) error {
	fields, err := strictJSONObject(data, "provider", "model", "catalogRates", "communityRates")
	if err != nil {
		return err
	}
	for _, name := range []string{"catalogRates", "communityRates"} {
		if rates, ok := fields[name]; ok {
			if _, err := strictJSONObject(rates, priceRateJSONFields...); err != nil {
				return err
			}
		}
	}
	return nil
}
