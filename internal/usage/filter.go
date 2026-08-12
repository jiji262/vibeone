package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// NormalizeDashboardFilterUTC normalizes direct callers and supplies snapshot pricing.
func NormalizeDashboardFilterUTC(filter *DashboardFilter) {
	filter.FromUTC = filter.FromUTC.UTC()
	filter.ToUTC = filter.ToUTC.UTC()
	if filter.PricingMode == "" {
		filter.PricingMode = PricingModeSnapshot
	}
}

// ValidateDashboardFilter rejects incomplete windows and unsupported pricing views.
func ValidateDashboardFilter(filter DashboardFilter) error {
	if filter.FromUTC.IsZero() || filter.ToUTC.IsZero() || filter.Timezone == "" || !filter.FromUTC.Before(filter.ToUTC) {
		return fmt.Errorf("dashboard filter requires ordered UTC bounds and timezone")
	}
	if _, err := time.LoadLocation(filter.Timezone); err != nil {
		return fmt.Errorf("invalid dashboard timezone: %w", err)
	}
	if filter.PricingMode != PricingModeSnapshot && filter.PricingMode != PricingModeCurrent {
		return fmt.Errorf("invalid pricing mode %q", filter.PricingMode)
	}
	return nil
}

// UnmarshalJSON rejects null, typoed, and incomplete dashboard filter payloads.
func (filter *DashboardFilter) UnmarshalJSON(data []byte) error {
	fields, err := strictJSONObject(data, "fromUTC", "toUTC", "timezone", "pricingMode", "tools", "provenanceSources", "models", "projects", "devices", "terminals", "captureLevels")
	if err != nil {
		return err
	}
	if isJSONNull(fields["timezone"]) || isJSONNull(fields["pricingMode"]) {
		return fmt.Errorf("dashboard filter timezone and pricingMode must not be null")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var wire struct {
		FromUTC           *time.Time     `json:"fromUTC"`
		ToUTC             *time.Time     `json:"toUTC"`
		Timezone          *string        `json:"timezone"`
		PricingMode       *PricingMode   `json:"pricingMode"`
		Tools             []string       `json:"tools"`
		ProvenanceSources []string       `json:"provenanceSources"`
		Models            []string       `json:"models"`
		Projects          []string       `json:"projects"`
		Devices           []string       `json:"devices"`
		Terminals         []string       `json:"terminals"`
		CaptureLevels     []CaptureLevel `json:"captureLevels"`
	}
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return err
	}
	if wire.FromUTC == nil || wire.ToUTC == nil {
		return fmt.Errorf("dashboard filter requires fromUTC and toUTC")
	}
	timezone := "UTC"
	if wire.Timezone != nil {
		timezone = *wire.Timezone
	}
	pricingMode := PricingModeSnapshot
	if wire.PricingMode != nil {
		pricingMode = *wire.PricingMode
	}
	result := DashboardFilter{FromUTC: wire.FromUTC.UTC(), ToUTC: wire.ToUTC.UTC(), Timezone: timezone, PricingMode: pricingMode, Tools: wire.Tools, ProvenanceSources: wire.ProvenanceSources, Models: wire.Models, Projects: wire.Projects, Devices: wire.Devices, Terminals: wire.Terminals, CaptureLevels: wire.CaptureLevels}
	if err := ValidateDashboardFilter(result); err != nil {
		return err
	}
	*filter = result
	return nil
}

// UnmarshalJSON rejects null, unknown, and incomplete scan control payloads.
func (request *ScanRequest) UnmarshalJSON(data []byte) error {
	if _, err := strictJSONObject(data, "sourceIDs", "mode"); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var wire struct {
		SourceIDs *[]string `json:"sourceIDs"`
		Mode      *ScanMode `json:"mode"`
	}
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return err
	}
	if wire.SourceIDs == nil || wire.Mode == nil {
		return fmt.Errorf("scan request requires sourceIDs and mode")
	}
	result := ScanRequest{SourceIDs: *wire.SourceIDs, Mode: *wire.Mode}
	if err := ValidateScanRequest(result); err != nil {
		return err
	}
	*request = result
	return nil
}
