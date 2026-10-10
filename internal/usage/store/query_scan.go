package store

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"cursor/internal/usage"
)

type rowScanner interface {
	Scan(...any) error
}

type nullableTokens struct {
	input, read, write, write5m, write1h, writeUnknown sql.NullInt64
	output, reasoning                                  sql.NullInt64
}

func (tokens *nullableTokens) destinations() []any {
	return []any{&tokens.input, &tokens.read, &tokens.write, &tokens.write5m,
		&tokens.write1h, &tokens.writeUnknown, &tokens.output, &tokens.reasoning}
}

func (tokens nullableTokens) usage() usage.TokenUsage {
	return usage.TokenUsage{
		InputNonCached: optionalInt(tokens.input), InputCacheRead: optionalInt(tokens.read),
		InputCacheWrite: optionalInt(tokens.write), InputCacheWrite5m: optionalInt(tokens.write5m),
		InputCacheWrite1h: optionalInt(tokens.write1h), InputCacheWriteUnknown: optionalInt(tokens.writeUnknown),
		OutputNonReasoning: optionalInt(tokens.output), OutputReasoning: optionalInt(tokens.reasoning),
	}
}

func optionalInt(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	result := value.Int64
	return &result
}

const sessionColumns = `s.id,s.source_tool,s.native_id,COALESCE(s.parent_id,''),s.project,s.working_dir,
	s.device_id,s.device_name,s.device_os,s.terminal_id,s.terminal_device_id,s.terminal_name,s.terminal_kind,
	s.message_count,s.user_message_count,s.active_seconds,s.primary_model,s.models_json,s.status,s.capture_level,
	s.started_at,s.ended_at,s.input_non_cached,s.input_cache_read,s.input_cache_write,s.input_cache_write_5m,
	s.input_cache_write_1h,s.input_cache_write_unknown,s.output_non_reasoning,s.output_reasoning`

func scanSession(scanner rowScanner) (usage.Session, error) {
	return scanSessionFrom(scanner, nil)
}

func scanSessionFrom(scanner rowScanner, extra []any) (usage.Session, error) {
	var item usage.Session
	var parent, models, capture string
	var started, ended int64
	var tokens nullableTokens
	destinations := []any{&item.ID, &item.SourceID, &item.NativeID, &parent, &item.Project, &item.WorkingDir,
		&item.Device.ID, &item.Device.Name, &item.Device.OS, &item.Terminal.ID, &item.Terminal.DeviceID,
		&item.Terminal.Name, &item.Terminal.Kind, &item.MessageCount, &item.UserMessageCount,
		&item.ActiveSeconds, &item.PrimaryModel, &models, &item.Status, &capture, &started, &ended}
	destinations = append(destinations, tokens.destinations()...)
	destinations = append(destinations, extra...)
	if err := scanner.Scan(destinations...); err != nil {
		return item, err
	}
	item.ParentID, item.CaptureLevel = parent, usage.CaptureLevel(capture)
	item.StartedAt, item.EndedAt, item.TokenUsage = timeFromMicros(started), timeFromMicros(ended), tokens.usage()
	if err := json.Unmarshal([]byte(models), &item.Models); err != nil {
		return item, fmt.Errorf("decode session models %s: %w", item.ID, err)
	}
	return item, nil
}

const requestColumns = `r.id,r.session_id,r.source_tool,r.native_id,r.provider,r.model,
	r.device_id,r.device_name,r.device_os,r.terminal_id,r.terminal_device_id,r.terminal_name,r.terminal_kind,
	r.status,r.capture_level,r.started_at,r.ended_at,r.input_non_cached,r.input_cache_read,r.input_cache_write,
	r.input_cache_write_5m,r.input_cache_write_1h,r.input_cache_write_unknown,r.output_non_reasoning,r.output_reasoning`

func scanRequest(scanner rowScanner) (usage.LogicalRequest, error) {
	var item usage.LogicalRequest
	var session sql.NullString
	var capture string
	var started, ended int64
	var tokens nullableTokens
	destinations := []any{&item.ID, &session, &item.SourceID, &item.NativeID, &item.Provider, &item.Model,
		&item.Device.ID, &item.Device.Name, &item.Device.OS, &item.Terminal.ID, &item.Terminal.DeviceID,
		&item.Terminal.Name, &item.Terminal.Kind, &item.Status, &capture, &started, &ended}
	destinations = append(destinations, tokens.destinations()...)
	if err := scanner.Scan(destinations...); err != nil {
		return item, err
	}
	item.SessionID, item.CaptureLevel = session.String, usage.CaptureLevel(capture)
	item.StartedAt, item.EndedAt, item.TokenUsage = timeFromMicros(started), timeFromMicros(ended), tokens.usage()
	return item, nil
}

func scanRequestProjectMetrics(scanner rowScanner) (usage.LogicalRequest, string, *int64, bool, usage.PriceCoverage, int64, error) {
	var item usage.LogicalRequest
	var session sql.NullString
	var capture, project string
	var started, ended int64
	var tokens nullableTokens
	var cost sql.NullInt64
	var covered int
	var coverage usage.PriceCoverage
	var errors int64
	destinations := []any{&item.ID, &session, &item.SourceID, &item.NativeID, &item.Provider, &item.Model,
		&item.Device.ID, &item.Device.Name, &item.Device.OS, &item.Terminal.ID, &item.Terminal.DeviceID,
		&item.Terminal.Name, &item.Terminal.Kind, &item.Status, &capture, &started, &ended}
	destinations = append(destinations, tokens.destinations()...)
	destinations = append(destinations, &project, &cost, &covered, &coverage.PricedAttempts,
		&coverage.TotalAttempts, &coverage.PricedTokens, &coverage.TotalTokens,
		&coverage.ApproximateAttempts, &coverage.ApproximateCostMicroUSD, &errors)
	if err := scanner.Scan(destinations...); err != nil {
		return item, "", nil, false, coverage, 0, err
	}
	item.SessionID, item.CaptureLevel = session.String, usage.CaptureLevel(capture)
	item.StartedAt, item.EndedAt, item.TokenUsage = timeFromMicros(started), timeFromMicros(ended), tokens.usage()
	return item, project, optionalInt(cost), covered != 0, coverage, errors, nil
}

func scanSessionWithExtra(scanner rowScanner, extra ...any) (usage.Session, error) {
	return scanSessionFrom(scanner, extra)
}

func scanRequestProject(scanner rowScanner) (usage.LogicalRequest, string, error) {
	var item usage.LogicalRequest
	var session sql.NullString
	var capture, project string
	var started, ended int64
	var tokens nullableTokens
	destinations := []any{&item.ID, &session, &item.SourceID, &item.NativeID, &item.Provider, &item.Model,
		&item.Device.ID, &item.Device.Name, &item.Device.OS, &item.Terminal.ID, &item.Terminal.DeviceID,
		&item.Terminal.Name, &item.Terminal.Kind, &item.Status, &capture, &started, &ended}
	destinations = append(destinations, tokens.destinations()...)
	destinations = append(destinations, &project)
	if err := scanner.Scan(destinations...); err != nil {
		return item, "", err
	}
	item.SessionID, item.CaptureLevel = session.String, usage.CaptureLevel(capture)
	item.StartedAt, item.EndedAt, item.TokenUsage = timeFromMicros(started), timeFromMicros(ended), tokens.usage()
	return item, project, nil
}

const attemptColumns = `a.id,a.request_id,a.source_tool,a.provider,a.model,a.billing_surface,a.region,a.tier,
	a.device_id,a.device_name,a.device_os,a.terminal_id,a.terminal_device_id,a.terminal_name,a.terminal_kind,
	a.attempt_number,a.tool_calls,a.status,a.http_status,a.error,a.capture_level,a.started_at,a.ended_at,
	a.input_non_cached,a.input_cache_read,a.input_cache_write,a.input_cache_write_5m,a.input_cache_write_1h,
	a.input_cache_write_unknown,a.output_non_reasoning,a.output_reasoning,a.cost_micro_usd,a.cost_covered,
	a.cost_formula,a.cost_unknown_reason,COALESCE(a.pricing_snapshot_id,''),a.cost_source`

func scanAttempt(scanner rowScanner) (usage.NetworkAttempt, error) {
	return scanAttemptFrom(scanner, nil)
}

func scanAttemptFrom(scanner rowScanner, extra []any) (usage.NetworkAttempt, error) {
	var item usage.NetworkAttempt
	var capture string
	var started, ended int64
	var cost sql.NullInt64
	var covered int
	var tokens nullableTokens
	destinations := []any{&item.ID, &item.RequestID, &item.SourceID, &item.Provider, &item.Model,
		&item.BillingSurface, &item.Region, &item.Tier, &item.Device.ID, &item.Device.Name, &item.Device.OS,
		&item.Terminal.ID, &item.Terminal.DeviceID, &item.Terminal.Name, &item.Terminal.Kind,
		&item.AttemptNumber, &item.ToolCalls, &item.Status, &item.HTTPStatus, &item.Error, &capture, &started, &ended}
	destinations = append(destinations, tokens.destinations()...)
	destinations = append(destinations, &cost, &covered, &item.CostFormula, &item.CostUnknownReason,
		&item.PricingSnapshotID, &item.CostSource)
	destinations = append(destinations, extra...)
	if err := scanner.Scan(destinations...); err != nil {
		return item, err
	}
	item.CaptureLevel = usage.CaptureLevel(capture)
	item.StartedAt, item.EndedAt, item.TokenUsage = timeFromMicros(started), timeFromMicros(ended), tokens.usage()
	item.CostMicroUSD, item.CostCovered = optionalInt(cost), covered != 0
	return item, nil
}

func tokenTotal(tokens usage.TokenUsage) int64 {
	var total int64
	for _, value := range []*int64{tokens.InputNonCached, tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown,
		tokens.OutputNonReasoning, tokens.OutputReasoning} {
		if value != nil && *value > 0 {
			total = saturatingAdd(total, *value)
		}
	}
	return total
}
