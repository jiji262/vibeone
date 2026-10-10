package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// SettingsUpdate is the only user-writable subset of Settings.
type SettingsUpdate struct {
	Sources                  ToolSources       `json:"sources"`
	ScanIntervalMinutes      int               `json:"scanIntervalMinutes"`
	BackfillDays             int               `json:"backfillDays"`
	ModelAliases             map[string]string `json:"modelAliases,omitempty"`
	CommunityPriceAutoUpdate *bool             `json:"communityPriceAutoUpdate,omitempty"`
}

// ValidateSettingsUpdate rejects invalid user-writable collection values.
func ValidateSettingsUpdate(update SettingsUpdate) error {
	if update.ScanIntervalMinutes < 0 || update.BackfillDays < 0 {
		return fmt.Errorf("usage scan intervals must not be negative")
	}
	if update.Sources.ClaudeCode.AutoRoots != nil || update.Sources.Codex.AutoRoots != nil {
		return fmt.Errorf("settings update must not write read-only auto roots")
	}
	return ValidateModelAliases(update.ModelAliases)
}

// UnmarshalJSON rejects null, omitted, Relay, and every unknown update field.
func (update *SettingsUpdate) UnmarshalJSON(data []byte) error {
	fields, err := strictJSONObject(data, "sources", "scanIntervalMinutes", "backfillDays", "modelAliases", "communityPriceAutoUpdate")
	if err != nil {
		return err
	}
	if sourceFields, ok := fields["sources"]; ok {
		if _, err := strictJSONObject(sourceFields, "claudeCode", "codex"); err != nil {
			return err
		}
		if err := validateUpdateSourceFields(sourceFields); err != nil {
			return err
		}
	}
	if err := rejectNullJSONFields(fields, "communityPriceAutoUpdate"); err != nil {
		return err
	}
	if aliases, ok := fields["modelAliases"]; ok {
		if isJSONNull(aliases) {
			return fmt.Errorf("settings update modelAliases must not be null")
		}
		if err := rejectDuplicateJSONKeys(aliases); err != nil {
			return err
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var wire struct {
		Sources                  *ToolSources      `json:"sources"`
		ScanIntervalMinutes      *int              `json:"scanIntervalMinutes"`
		BackfillDays             *int              `json:"backfillDays"`
		ModelAliases             map[string]string `json:"modelAliases"`
		CommunityPriceAutoUpdate *bool             `json:"communityPriceAutoUpdate"`
	}
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return err
	}
	if wire.Sources == nil || wire.ScanIntervalMinutes == nil || wire.BackfillDays == nil {
		return fmt.Errorf("settings update requires sources, scanIntervalMinutes, and backfillDays")
	}
	result := SettingsUpdate{Sources: *wire.Sources, ScanIntervalMinutes: *wire.ScanIntervalMinutes, BackfillDays: *wire.BackfillDays, ModelAliases: wire.ModelAliases, CommunityPriceAutoUpdate: wire.CommunityPriceAutoUpdate}
	if err := ValidateSettingsUpdate(result); err != nil {
		return err
	}
	*update = result
	return nil
}

func validateUpdateSourceFields(data json.RawMessage) error {
	sourceFields, err := strictJSONObject(data, "claudeCode", "codex")
	if err != nil {
		return err
	}
	for _, name := range []string{"claudeCode", "codex"} {
		if raw, ok := sourceFields[name]; ok {
			fields, err := strictJSONObject(raw, "enabled", "roots")
			if err != nil {
				return err
			}
			if isJSONNull(fields["enabled"]) || isJSONNull(fields["roots"]) {
				return fmt.Errorf("settings update source values must not be null")
			}
			if err := rejectNullJSONArrayElements(fields["roots"]); err != nil {
				return err
			}
		}
	}
	return nil
}
