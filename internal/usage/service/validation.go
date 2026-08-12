package service

import (
	"fmt"
	"strings"
	"unicode"

	"cursor/internal/usage"
)

const (
	maxIdentityLength           = 512
	maxCursorLength             = 2048
	maxSearchLength             = 4096
	maxDeleteItems              = 1000
	MaxFilterValuesPerDimension = 128
	MaxFilterValueLength        = 512
	maxFilterValuesTotal        = 512
	MaxAggregationVersionLength = 128
)

func normalizedFilter(filter usage.DashboardFilter) (usage.DashboardFilter, error) {
	filter = cloneFilter(filter)
	if err := validateFilterDimensions(filter); err != nil {
		return usage.DashboardFilter{}, err
	}
	usage.NormalizeDashboardFilterUTC(&filter)
	if err := usage.ValidateDashboardFilter(filter); err != nil {
		return usage.DashboardFilter{}, err
	}
	return filter, nil
}

func validateFilterDimensions(filter usage.DashboardFilter) error {
	dimensions := [][]string{
		filter.Tools, filter.ProvenanceSources, filter.Models, filter.Projects,
		filter.Devices, filter.Terminals,
	}
	capture := make([]string, len(filter.CaptureLevels))
	for index, value := range filter.CaptureLevels {
		capture[index] = string(value)
	}
	dimensions = append(dimensions, capture)
	total := 0
	for _, values := range dimensions {
		if len(values) > MaxFilterValuesPerDimension {
			return fmt.Errorf("filter dimension has too many values")
		}
		total += len(values)
		for _, value := range values {
			if !validFilterValue(value) {
				return fmt.Errorf("filter dimension value is invalid")
			}
		}
	}
	if total > maxFilterValuesTotal {
		return fmt.Errorf("filter has too many values")
	}
	return nil
}

func validFilterValue(value string) bool {
	if strings.TrimSpace(value) == "" || len(value) > MaxFilterValueLength {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func normalizedLimit(limit int) (int, error) {
	if limit == 0 {
		return DefaultListLimit, nil
	}
	if limit < 1 || limit > MaxListLimit {
		return 0, fmt.Errorf("list limit must be between 1 and %d", MaxListLimit)
	}
	return limit, nil
}

func validateIdentity(id string) error {
	if strings.TrimSpace(id) == "" || len(id) > maxIdentityLength {
		return fmt.Errorf("usage identity is invalid")
	}
	for _, value := range id {
		if unicode.IsControl(value) {
			return fmt.Errorf("usage identity is invalid")
		}
	}
	return nil
}

func validateCursor(cursor string) error {
	if len(cursor) > maxCursorLength {
		return fmt.Errorf("usage cursor is too long")
	}
	return nil
}

func normalizedAggregationVersion(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) > MaxAggregationVersionLength {
		return "", fmt.Errorf("aggregation version is too long")
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return "", fmt.Errorf("aggregation version is invalid")
		}
	}
	return value, nil
}

func validateSearchText(text string) error {
	if strings.TrimSpace(text) == "" || len(text) > maxSearchLength {
		return fmt.Errorf("search text is invalid")
	}
	return nil
}

func cloneFilter(filter usage.DashboardFilter) usage.DashboardFilter {
	filter.Tools = append([]string(nil), filter.Tools...)
	filter.ProvenanceSources = append([]string(nil), filter.ProvenanceSources...)
	filter.Models = append([]string(nil), filter.Models...)
	filter.Projects = append([]string(nil), filter.Projects...)
	filter.Devices = append([]string(nil), filter.Devices...)
	filter.Terminals = append([]string(nil), filter.Terminals...)
	filter.CaptureLevels = append([]usage.CaptureLevel(nil), filter.CaptureLevels...)
	return filter
}

func sanitizeHealth(health usage.Health) usage.Health {
	health.Sources = append([]usage.SourceHealth(nil), health.Sources...)
	health.Gaps = append([]usage.DataGap(nil), health.Gaps...)
	if health.Agent.LastError != "" {
		health.Agent.LastError = "usage agent error"
	}
	health.Agent.Action = safeAction(health.Agent.Action)
	if health.Storage.Location != "" || health.Storage.DatabaseBytes > 0 || health.Storage.BlobBytes > 0 || health.Storage.FTSBytes > 0 {
		health.Storage.Location = usage.StorageLocation
	}
	for index := range health.Sources {
		if health.Sources[index].LastError != "" {
			health.Sources[index].LastError = "usage source error"
		}
		health.Sources[index].Action = safeAction(health.Sources[index].Action)
	}
	for index := range health.Gaps {
		health.Gaps[index].Reason = safeReason(health.Gaps[index].Reason)
		health.Gaps[index].Action = safeAction(health.Gaps[index].Action)
	}
	return health
}

func safeAction(value string) string {
	if unsafeDiagnostic(value) {
		return "check local usage settings"
	}
	return value
}

func safeReason(value string) string {
	if unsafeDiagnostic(value) {
		return "usage data gap"
	}
	return value
}

func unsafeDiagnostic(value string) bool {
	return len(value) > 512 || strings.ContainsAny(value, "\\/\r\n{}") || strings.Contains(strings.ToLower(value), "authorization")
}
