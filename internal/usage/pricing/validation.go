package pricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
)

// ParseCatalog strictly decodes and validates a downloaded catalog.
func ParseCatalog(data []byte) (Catalog, error) {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return Catalog{}, fmt.Errorf("decode price catalog: %w", err)
	}
	if err := validateCatalogJSONShape(data); err != nil {
		return Catalog{}, fmt.Errorf("decode price catalog: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var catalog Catalog
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, fmt.Errorf("decode price catalog: %w", err)
	}
	if err := ensureJSONEnd(decoder); err != nil {
		return Catalog{}, err
	}
	if err := validateCatalog(catalog); err != nil {
		return Catalog{}, err
	}
	return catalog, nil
}

func ensureJSONEnd(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("price catalog contains trailing JSON")
		}
		return fmt.Errorf("decode trailing price catalog data: %w", err)
	}
	return nil
}

func validateCatalog(catalog Catalog) error {
	if len(catalog.Entries) == 0 {
		return fmt.Errorf("price catalog version and entries are required")
	}
	if err := validateCatalogVersion(catalog.Version); err != nil {
		return err
	}
	for index, entry := range catalog.Entries {
		if err := validateEntry(entry); err != nil {
			return fmt.Errorf("price catalog entry %d: %w", index, err)
		}
	}
	return validateEntryConflicts(catalog.Entries)
}

func validateCatalogVersion(version string) error {
	parsed, err := time.Parse("2006-01-02", version)
	if err != nil || parsed.Format("2006-01-02") != version {
		return fmt.Errorf("price catalog version must use YYYY-MM-DD")
	}
	return nil
}

func validateEntry(entry Entry) error {
	if err := validateEntryIdentity(entry); err != nil {
		return err
	}
	if err := validateEntryBilling(entry); err != nil {
		return err
	}
	if err := validateIdentifiers(entry); err != nil {
		return err
	}
	return validateEntryRulesAndSources(entry)
}

func validateEntryIdentity(entry Entry) error {
	if entry.Provider == "" || entry.BillingSurface == "" || entry.CanonicalModel == "" {
		return fmt.Errorf("provider, billing surface, and model are required")
	}
	if entry.Family == "" || entry.EffectiveFrom.IsZero() || entry.SourceURL == "" {
		return fmt.Errorf("family, effective date, and source URL are required")
	}
	if entry.EffectiveTo != nil && !entry.EffectiveTo.After(entry.EffectiveFrom) {
		return fmt.Errorf("effectiveTo must be after effectiveFrom")
	}
	return nil
}

func validateEntryBilling(entry Entry) error {
	if entry.Currency != "USD" || entry.Unit != "USD/MTok" || entry.ToolUnit != "USD/call" {
		return fmt.Errorf("unsupported currency/unit %s/%s/%s", entry.Currency, entry.Unit, entry.ToolUnit)
	}
	if !hasOfficialRate(entry.Rates) {
		return fmt.Errorf("at least one official rate is required")
	}
	if err := validateRates(entry.Rates); err != nil {
		return err
	}
	return nil
}

func validateRates(rates Rates) error {
	for _, value := range ratePointers(rates) {
		if value != nil {
			if _, err := parseNanoRate(*value); err != nil {
				return err
			}
		}
	}
	if rates.Tool != nil {
		if _, err := parseNanoToolRate(*rates.Tool); err != nil {
			return err
		}
	}
	return nil
}

func validateIdentifiers(entry Entry) error {
	seen := map[string]bool{entry.CanonicalModel: true}
	for _, alias := range entry.Aliases {
		if alias == "" || seen[alias] {
			return fmt.Errorf("duplicate or conflicting model identifier %q", alias)
		}
		seen[alias] = true
	}
	return nil
}

func validateEntryRulesAndSources(entry Entry) error {
	if err := validateLongContext(entry.LongContext); err != nil {
		return err
	}
	urls := append([]string{entry.SourceURL}, entry.SourceURLs...)
	for _, source := range urls {
		if err := validateOfficialURL(entry.Provider, source); err != nil {
			return err
		}
	}
	return nil
}

func validateLongContext(rule *LongContextRule) error {
	if rule == nil {
		return nil
	}
	if rule.Scope != "request" && rule.Scope != "session" {
		return fmt.Errorf("invalid long-context scope %q", rule.Scope)
	}
	if rule.ThresholdTokens <= 0 || rule.Status == "" {
		return fmt.Errorf("long-context threshold and status are required")
	}
	if _, err := parseMultiplier(rule.InputMultiplier); err != nil {
		return err
	}
	_, err := parseMultiplier(rule.OutputMultiplier)
	return err
}

func validateOfficialURL(provider, source string) error {
	parsed, err := url.Parse(source)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return fmt.Errorf("invalid official source URL %q", source)
	}
	allowed := officialHosts(provider)
	if !allowed[strings.ToLower(parsed.Hostname())] {
		return fmt.Errorf("source host %q is not official for %s", parsed.Hostname(), provider)
	}
	return nil
}

func officialHosts(provider string) map[string]bool {
	switch provider {
	case "openai":
		return map[string]bool{"developers.openai.com": true, "platform.openai.com": true}
	case "anthropic":
		return map[string]bool{
			"platform.claude.com": true, "anthropic.com": true, "www.anthropic.com": true,
		}
	default:
		return map[string]bool{}
	}
}

func validateEntryConflicts(entries []Entry) error {
	for left := 0; left < len(entries); left++ {
		for right := left + 1; right < len(entries); right++ {
			if entriesConflict(entries[left], entries[right]) {
				return fmt.Errorf("overlapping price entries conflict: %s and %s", entries[left].CanonicalModel, entries[right].CanonicalModel)
			}
		}
	}
	return nil
}

func entriesConflict(left, right Entry) bool {
	if left.Provider != right.Provider || left.BillingSurface != right.BillingSurface {
		return false
	}
	if !matchesRoute(left, right.Region, right.Tier) || !intervalsOverlap(left, right) {
		return false
	}
	leftIDs := entryIdentifiers(left)
	for identifier := range entryIdentifiers(right) {
		if leftIDs[identifier] {
			return true
		}
	}
	return false
}

func intervalsOverlap(left, right Entry) bool {
	return (left.EffectiveTo == nil || right.EffectiveFrom.Before(*left.EffectiveTo)) &&
		(right.EffectiveTo == nil || left.EffectiveFrom.Before(*right.EffectiveTo))
}

func entryIdentifiers(entry Entry) map[string]bool {
	identifiers := map[string]bool{entry.CanonicalModel: true}
	for _, alias := range entry.Aliases {
		identifiers[alias] = true
	}
	return identifiers
}
