package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

const attemptUpsert = `INSERT INTO network_attempts
	(id, canonical_id, request_id, source_tool, provider, model, billing_surface, region, tier,
	 device_id, device_name, device_os, terminal_id, terminal_device_id, terminal_name, terminal_kind,
	 attempt_number, tool_calls, status, http_status, error, capture_level, started_at, ended_at,
	 input_non_cached, input_cache_read, input_cache_write, input_cache_write_5m, input_cache_write_1h,
	 input_cache_write_unknown, output_non_reasoning, output_reasoning, cost_micro_usd, cost_covered,
	 cost_formula, cost_unknown_reason, pricing_snapshot_id, cost_source)
	VALUES (` + placeholders38 + `)
	ON CONFLICT(id) DO UPDATE SET
	canonical_id=excluded.canonical_id, request_id=excluded.request_id, source_tool=excluded.source_tool,
	provider=excluded.provider, model=excluded.model,
	billing_surface=excluded.billing_surface, region=excluded.region, tier=excluded.tier,
	device_id=excluded.device_id, device_name=excluded.device_name,
	device_os=excluded.device_os, terminal_id=excluded.terminal_id, terminal_device_id=excluded.terminal_device_id,
	terminal_name=excluded.terminal_name, terminal_kind=excluded.terminal_kind, attempt_number=excluded.attempt_number,
	tool_calls=excluded.tool_calls,
	status=excluded.status, http_status=excluded.http_status, error=excluded.error, capture_level=excluded.capture_level,
	started_at=excluded.started_at, ended_at=excluded.ended_at,
	input_non_cached=excluded.input_non_cached, input_cache_read=excluded.input_cache_read,
	input_cache_write=excluded.input_cache_write,
	input_cache_write_5m=excluded.input_cache_write_5m,
	input_cache_write_1h=excluded.input_cache_write_1h,
	input_cache_write_unknown=excluded.input_cache_write_unknown,
	output_non_reasoning=excluded.output_non_reasoning,
	output_reasoning=excluded.output_reasoning, cost_micro_usd=excluded.cost_micro_usd,
	cost_covered=excluded.cost_covered, cost_formula=excluded.cost_formula,
	cost_unknown_reason=excluded.cost_unknown_reason,
	pricing_snapshot_id=excluded.pricing_snapshot_id, cost_source=excluded.cost_source`

func ingestAttempts(ctx context.Context, tx *sql.Tx, items []usage.NetworkAttempt) error {
	for _, item := range items {
		if err := upsertAttempt(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func upsertAttempt(ctx context.Context, tx *sql.Tx, item usage.NetworkAttempt) error {
	item, err := mergeStoredAttempt(ctx, tx, item)
	if err != nil {
		return fmt.Errorf("merge network attempt %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge network attempt tokens %s: %w", item.ID, err)
	}
	args := []any{item.ID, item.ID, item.RequestID, item.SourceID, item.Provider, item.Model, item.BillingSurface, item.Region, item.Tier}
	args = append(args, deviceTerminalArgs(item.Device, item.Terminal)...)
	args = append(args, item.AttemptNumber, item.ToolCalls, item.Status, item.HTTPStatus, item.Error, item.CaptureLevel)
	args = append(args, timestamp(item.StartedAt), timestamp(item.EndedAt))
	args = append(args, tokenArgs(item.TokenUsage)...)
	args = append(args, nullableInt(item.CostMicroUSD), boolInt(item.CostCovered), item.CostFormula,
		item.CostUnknownReason, nullableText(item.PricingSnapshotID), item.CostSource)
	if _, err = tx.ExecContext(ctx, attemptUpsert, args...); err != nil {
		return fmt.Errorf("upsert network attempt %s: %w", item.ID, err)
	}
	return nil
}
