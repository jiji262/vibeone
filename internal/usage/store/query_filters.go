package store

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cursor/internal/usage"
)

const (
	defaultPageLimit          = 50
	maxPageLimit              = 200
	defaultAggregationVersion = "v3"
)

type queryFilter struct {
	clause string
	args   []any
}

type pageCursor struct {
	At int64  `json:"at"`
	ID string `json:"id"`
}

func normalizeQueryFilter(filter *usage.DashboardFilter) error {
	usage.NormalizeDashboardFilterUTC(filter)
	return usage.ValidateDashboardFilter(*filter)
}

func sessionFilter(filter usage.DashboardFilter) queryFilter {
	parts := []string{"s.started_at < ?", "s.ended_at >= ?"}
	args := []any{timestamp(filter.ToUTC), timestamp(filter.FromUTC)}
	parts, args = appendSharedFilters(parts, args, filter, factColumns{
		source: "s.source_tool", model: "s.primary_model", project: "s.project",
		device: "s.device_id", terminal: "s.terminal_id", capture: "s.capture_level",
	})
	parts, args = appendProvenanceFilter(parts, args, "s.source_tool", sessionProvenanceSQL, filter.ProvenanceSources)
	return queryFilter{strings.Join(parts, " AND "), args}
}

func requestFilter(filter usage.DashboardFilter) queryFilter {
	parts := []string{"r.started_at >= ?", "r.started_at < ?"}
	args := []any{timestamp(filter.FromUTC), timestamp(filter.ToUTC)}
	parts, args = appendSharedFilters(parts, args, filter, factColumns{
		source: "r.source_tool", model: "r.model", project: "COALESCE(s.project,'')",
		device: "r.device_id", terminal: "r.terminal_id", capture: "r.capture_level",
	})
	parts, args = appendProvenanceFilter(parts, args, "r.source_tool", requestProvenanceSQL, filter.ProvenanceSources)
	return queryFilter{strings.Join(parts, " AND "), args}
}

func searchFilter(filter usage.DashboardFilter) queryFilter {
	parts := []string{"d.occurred_at >= ?", "d.occurred_at < ?"}
	args := []any{timestamp(filter.FromUTC), timestamp(filter.ToUTC)}
	parts, args = appendSharedFilters(parts, args, filter, factColumns{
		source: "d.source_tool", model: "d.model", project: "d.project",
		device: "d.device_id", terminal: "d.terminal_id", capture: "d.capture_level",
	})
	parts, args = appendSearchProvenanceFilter(parts, args, filter.ProvenanceSources)
	return queryFilter{strings.Join(parts, " AND "), args}
}

type factColumns struct {
	source, model, project, device, terminal, capture string
}

func appendSharedFilters(parts []string, args []any, filter usage.DashboardFilter, columns factColumns) ([]string, []any) {
	parts, args = appendListFilter(parts, args, columns.source, filter.Tools)
	parts, args = appendListFilter(parts, args, columns.model, filter.Models)
	parts, args = appendListFilter(parts, args, columns.project, filter.Projects)
	parts, args = appendListFilter(parts, args, columns.device, filter.Devices)
	parts, args = appendListFilter(parts, args, columns.terminal, filter.Terminals)
	captures := make([]string, len(filter.CaptureLevels))
	for index, capture := range filter.CaptureLevels {
		captures[index] = string(capture)
	}
	return appendListFilter(parts, args, columns.capture, captures)
}

const sessionProvenanceSQL = `EXISTS(SELECT 1 FROM observations o WHERE
	((o.subject_type='session' AND o.subject_id=s.id) OR
	 (o.subject_type='request' AND o.subject_id IN (SELECT id FROM logical_requests WHERE session_id=s.id)) OR
	 (o.subject_type='attempt' AND o.subject_id IN (SELECT a.id FROM network_attempts a
	  JOIN logical_requests r2 ON r2.id=a.request_id WHERE r2.session_id=s.id)))
	AND (o.source_tool IN (%s) OR o.kind IN (%s)))`

const requestProvenanceSQL = `EXISTS(SELECT 1 FROM observations o WHERE
	((o.subject_type='request' AND o.subject_id=r.id) OR
	 (o.subject_type='attempt' AND o.subject_id IN (SELECT id FROM network_attempts WHERE request_id=r.id)))
	AND (o.source_tool IN (%s) OR o.kind IN (%s)))`

func appendProvenanceFilter(parts []string, args []any, source, template string, values []string) ([]string, []any) {
	if len(values) == 0 {
		return parts, args
	}
	marks := placeholders(len(values))
	parts = append(parts, "("+source+" IN ("+marks+") OR "+fmt.Sprintf(template, marks, marks)+")")
	args = append(args, stringArgs(values)...)
	args = append(args, stringArgs(values)...)
	return parts, append(args, stringArgs(values)...)
}

const searchProvenanceSQL = `EXISTS(SELECT 1 FROM (
	SELECT d.source_tool value UNION ALL SELECT value FROM json_each(d.provenance_sources_json)
	UNION ALL SELECT o.source_tool FROM observations o WHERE %s
	UNION ALL SELECT o.kind FROM observations o WHERE %s
) provenance WHERE value IN (%s))`

const searchObservationAppliesSQL = `
	(d.entity_type='session' AND ((o.subject_type='session' AND o.subject_id=d.entity_id) OR
	 (o.subject_type='request' AND o.subject_id IN (SELECT id FROM logical_requests WHERE session_id=d.entity_id)) OR
	 (o.subject_type='attempt' AND o.subject_id IN (SELECT a.id FROM network_attempts a JOIN logical_requests r2
	  ON r2.id=a.request_id WHERE r2.session_id=d.entity_id)))) OR
	(d.entity_type='request' AND ((o.subject_type='request' AND o.subject_id=d.entity_id) OR
	 (o.subject_type='attempt' AND o.subject_id IN (SELECT id FROM network_attempts WHERE request_id=d.entity_id)))) OR
	(d.entity_type='attempt' AND o.subject_type='attempt' AND o.subject_id=d.entity_id) OR
	(d.entity_type='event' AND o.subject_type='event' AND o.subject_id=d.entity_id) OR
	(d.entity_type='artifact' AND o.artifact_id=d.entity_id) OR
	(d.entity_type='observation' AND o.id=d.entity_id)`

func appendSearchProvenanceFilter(parts []string, args []any, values []string) ([]string, []any) {
	if len(values) == 0 {
		return parts, args
	}
	parts = append(parts, fmt.Sprintf(searchProvenanceSQL, searchObservationAppliesSQL,
		searchObservationAppliesSQL, placeholders(len(values))))
	return parts, append(args, stringArgs(values)...)
}

func appendJSONListFilter(parts []string, args []any, column string, values []string) ([]string, []any) {
	if len(values) == 0 {
		return parts, args
	}
	parts = append(parts, `EXISTS(SELECT 1 FROM json_each(`+column+`) WHERE value IN (`+placeholders(len(values))+`))`)
	return parts, append(args, stringArgs(values)...)
}

func appendListFilter(parts []string, args []any, column string, values []string) ([]string, []any) {
	if len(values) == 0 {
		return parts, args
	}
	marks := make([]string, len(values))
	for index, value := range values {
		marks[index] = "?"
		args = append(args, value)
	}
	return append(parts, column+" IN ("+strings.Join(marks, ",")+")"), args
}

func pageLimit(value int) (int, error) {
	if value == 0 {
		return defaultPageLimit, nil
	}
	if value < 0 || value > maxPageLimit {
		return 0, fmt.Errorf("usage page limit must be between 1 and %d", maxPageLimit)
	}
	return value, nil
}

func encodePageCursor(at int64, id string) string {
	encoded, _ := json.Marshal(pageCursor{At: at, ID: id})
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func decodePageCursor(encoded string) (pageCursor, error) {
	if encoded == "" {
		return pageCursor{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return pageCursor{}, fmt.Errorf("decode usage cursor: %w", err)
	}
	var cursor pageCursor
	if err := json.Unmarshal(raw, &cursor); err != nil || cursor.ID == "" {
		return pageCursor{}, fmt.Errorf("invalid usage cursor")
	}
	return cursor, nil
}

func timeFromMicros(value int64) time.Time {
	return time.UnixMicro(value).UTC()
}
