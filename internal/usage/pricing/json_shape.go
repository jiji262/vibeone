package pricing

import (
	"bytes"
	"encoding/json"
	"fmt"
)

var catalogJSONFields = keySet("version", "entries")
var entryJSONFields = keySet(
	"provider", "billingSurface", "region", "tier", "model", "aliases", "family",
	"effectiveFrom", "effectiveTo", "currency", "unit", "toolUnit", "rates", "longContext",
	"sourceURL", "sourceURLs",
)
var ratesJSONFields = keySet(
	"input", "cacheRead", "cacheWrite", "cacheWrite5m", "cacheWrite1h", "output", "tool",
)
var longContextJSONFields = keySet(
	"scope", "thresholdTokens", "inputMultiplier", "outputMultiplier", "status",
)
var signatureJSONFields = keySet("key_id", "signature_base64")

func validateCatalogJSONShape(data []byte) error {
	root, err := exactJSONObject(data, catalogJSONFields)
	if err != nil {
		return err
	}
	rawEntries, found := root["entries"]
	if !found {
		return nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(rawEntries, &entries); err != nil {
		return err
	}
	for index, rawEntry := range entries {
		if err := validateEntryJSONShape(rawEntry); err != nil {
			return fmt.Errorf("entry %d: %w", index, err)
		}
	}
	return nil
}

func validateEntryJSONShape(data []byte) error {
	entry, err := exactJSONObject(data, entryJSONFields)
	if err != nil {
		return err
	}
	if rates, found := entry["rates"]; found {
		if _, err := exactJSONObject(rates, ratesJSONFields); err != nil {
			return fmt.Errorf("rates: %w", err)
		}
	}
	rule, found := entry["longContext"]
	if found && !bytes.Equal(bytes.TrimSpace(rule), []byte("null")) {
		if _, err := exactJSONObject(rule, longContextJSONFields); err != nil {
			return fmt.Errorf("longContext: %w", err)
		}
	}
	return nil
}

func exactJSONObject(data []byte, allowed map[string]struct{}) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	for key := range object {
		if _, found := allowed[key]; !found {
			return nil, fmt.Errorf("non-canonical or unknown JSON field %q", key)
		}
	}
	return object, nil
}

func keySet(keys ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		result[key] = struct{}{}
	}
	return result
}
