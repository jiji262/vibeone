package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

const legacyDailyUpsert = `INSERT INTO legacy_usage_daily
	(id, provenance_key, source_tool, usage_date, timezone, provider_calls, turns_total,
	 valid_turns_total, invalid_turns_total, input_non_cached, input_cache_read, input_cache_write,
	 input_cache_write_5m, input_cache_write_1h, input_cache_write_unknown,
	 output_non_reasoning, output_reasoning, total_tokens, artifact_id, imported_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(source_tool, usage_date, timezone) DO UPDATE SET id=excluded.id,
	provenance_key=excluded.provenance_key,
	provider_calls=excluded.provider_calls, turns_total=excluded.turns_total,
	valid_turns_total=excluded.valid_turns_total, invalid_turns_total=excluded.invalid_turns_total,
	input_non_cached=excluded.input_non_cached, input_cache_read=excluded.input_cache_read,
	input_cache_write=excluded.input_cache_write, input_cache_write_5m=excluded.input_cache_write_5m,
	input_cache_write_1h=excluded.input_cache_write_1h, input_cache_write_unknown=excluded.input_cache_write_unknown,
	output_non_reasoning=excluded.output_non_reasoning, output_reasoning=excluded.output_reasoning,
	total_tokens=excluded.total_tokens, artifact_id=excluded.artifact_id, imported_at=excluded.imported_at`

func ingestLegacyDaily(ctx context.Context, tx *sql.Tx, items []usage.LegacyDailyUsage) error {
	for _, item := range items {
		if err := upsertLegacyDaily(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func upsertLegacyDaily(ctx context.Context, tx *sql.Tx, item usage.LegacyDailyUsage) error {
	const deleteOldRef = `DELETE FROM artifact_refs WHERE entity_type='legacy_daily'
		AND entity_id IN (SELECT id FROM legacy_usage_daily
		WHERE source_tool=? AND usage_date=? AND timezone=? AND id<>?)`
	if _, err := tx.ExecContext(ctx, deleteOldRef, item.SourceID, item.Date, item.Timezone, item.ID); err != nil {
		return fmt.Errorf("delete old legacy daily ref %s: %w", item.ID, err)
	}
	args := []any{item.ID, item.ID, item.SourceID, item.Date, item.Timezone,
		item.ProviderCalls, item.TurnsTotal, item.ValidTurnsTotal, item.InvalidTurnsTotal}
	args = append(args, tokenArgs(item.TokenUsage)...)
	args = append(args, nullableInt(item.TotalTokens), nullableText(item.ArtifactID), timestamp(item.ImportedAt))
	if _, err := tx.ExecContext(ctx, legacyDailyUpsert, args...); err != nil {
		return fmt.Errorf("upsert legacy daily usage %s: %w", item.ID, err)
	}
	return nil
}
