package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

const requestUpsert = `INSERT INTO logical_requests
	(id, canonical_id, session_id, source_tool, native_id, provider, model,
	 device_id, device_name, device_os, terminal_id, terminal_device_id, terminal_name, terminal_kind,
	 status, capture_level, started_at, ended_at, input_non_cached, input_cache_read, input_cache_write,
	 input_cache_write_5m, input_cache_write_1h, input_cache_write_unknown, output_non_reasoning, output_reasoning)
	VALUES (` + placeholders26 + `)
	ON CONFLICT(id) DO UPDATE SET
	canonical_id=excluded.canonical_id, session_id=excluded.session_id, source_tool=excluded.source_tool,
	native_id=excluded.native_id, provider=excluded.provider, model=excluded.model,
	device_id=excluded.device_id, device_name=excluded.device_name, device_os=excluded.device_os,
	terminal_id=excluded.terminal_id, terminal_device_id=excluded.terminal_device_id,
	terminal_name=excluded.terminal_name, terminal_kind=excluded.terminal_kind,
	status=excluded.status, capture_level=excluded.capture_level, started_at=excluded.started_at, ended_at=excluded.ended_at,
	input_non_cached=excluded.input_non_cached, input_cache_read=excluded.input_cache_read,
	input_cache_write=excluded.input_cache_write, input_cache_write_5m=excluded.input_cache_write_5m,
	input_cache_write_1h=excluded.input_cache_write_1h, input_cache_write_unknown=excluded.input_cache_write_unknown,
	output_non_reasoning=excluded.output_non_reasoning, output_reasoning=excluded.output_reasoning`

func ingestRequests(ctx context.Context, tx *sql.Tx, items []usage.LogicalRequest) error {
	for _, item := range items {
		if err := upsertRequest(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func upsertRequest(ctx context.Context, tx *sql.Tx, item usage.LogicalRequest) error {
	item, err := mergeStoredRequest(ctx, tx, item)
	if err != nil {
		return fmt.Errorf("merge logical request %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge logical request tokens %s: %w", item.ID, err)
	}
	args := []any{item.ID, item.ID, nullableText(item.SessionID), item.SourceID, item.NativeID, item.Provider, item.Model}
	args = append(args, deviceTerminalArgs(item.Device, item.Terminal)...)
	args = append(args, item.Status, item.CaptureLevel, timestamp(item.StartedAt), timestamp(item.EndedAt))
	args = append(args, tokenArgs(item.TokenUsage)...)
	if _, err = tx.ExecContext(ctx, requestUpsert, args...); err != nil {
		return fmt.Errorf("upsert logical request %s: %w", item.ID, err)
	}
	return nil
}
