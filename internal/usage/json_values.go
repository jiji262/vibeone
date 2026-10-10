package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
)

func isJSONNull(value json.RawMessage) bool {
	return len(value) != 0 && bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

func rejectNullJSONFields(fields map[string]json.RawMessage, names ...string) error {
	for _, name := range names {
		if isJSONNull(fields[name]) {
			return fmt.Errorf("JSON field %q must not be null", name)
		}
	}
	return nil
}

func rejectNullJSONArrayElements(arrays ...json.RawMessage) error {
	for _, data := range arrays {
		if len(data) == 0 {
			continue
		}
		var values []json.RawMessage
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		for _, value := range values {
			if isJSONNull(value) {
				return fmt.Errorf("JSON array elements must not be null")
			}
		}
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := walkJSONValue(decoder); err != nil {
		return err
	}
	return requireJSONEOF(decoder)
}

func walkJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token := token.(type) {
	case json.Delim:
		if token == '{' {
			return walkJSONObject(decoder)
		}
		if token == '[' {
			for decoder.More() {
				if err := walkJSONValue(decoder); err != nil {
					return err
				}
			}
			_, err := decoder.Token()
			return err
		}
	}
	return nil
}

func walkJSONObject(decoder *json.Decoder) error {
	keys := map[string]struct{}{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("JSON object key is not a string")
		}
		if _, exists := keys[key]; exists {
			return fmt.Errorf("duplicate JSON field %q", key)
		}
		keys[key] = struct{}{}
		if err := walkJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func validatePricingJSON(data json.RawMessage) error {
	fields, err := strictJSONObject(data, "catalogVersion", "effectiveAt", "officialModels", "currentPrices", "modelAliases", "unknownModels", "communityTable", "communityModels", "priceMismatches")
	if err != nil {
		return err
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return err
	}
	if err := validatePricingArray(fields["officialModels"], validateCatalogModelJSON); err != nil {
		return err
	}
	if err := validatePricingArray(fields["currentPrices"], validatePriceEntryJSON); err != nil {
		return err
	}
	if err := validatePricingArray(fields["unknownModels"], validateUnknownModelJSON); err != nil {
		return err
	}
	return validateCommunityPricingJSON(fields)
}

func validatePricingArray(data json.RawMessage, validate func(json.RawMessage) error) error {
	if len(data) == 0 {
		return nil
	}
	var values []json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	for _, value := range values {
		if err := validate(value); err != nil {
			return err
		}
	}
	return nil
}

func validateCatalogModelJSON(data json.RawMessage) error {
	_, err := strictJSONObject(data, "provider", "model", "canonicalModel", "value", "billingSurface", "region", "tier")
	return err
}

func validatePriceEntryJSON(data json.RawMessage) error {
	fields, err := strictJSONObject(data, "provider", "model", "billingSurface", "region", "tier", "rates", "toolUnit", "sourceUrl", "effectiveAt", "effectiveFrom", "effectiveTo")
	if err != nil {
		return err
	}
	if rates, ok := fields["rates"]; ok {
		_, err = strictJSONObject(rates, priceRateJSONFields...)
	}
	return err
}

func validateUnknownModelJSON(data json.RawMessage) error {
	_, err := strictJSONObject(data, "provider", "model", "count", "reason")
	return err
}
