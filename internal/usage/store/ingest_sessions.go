package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"cursor/internal/usage"
)

const sessionUpsert = `INSERT INTO sessions
	(id, canonical_id, source_tool, native_id, parent_id, project, working_dir,
	 device_id, device_name, device_os, terminal_id, terminal_device_id, terminal_name, terminal_kind,
	 message_count, user_message_count, active_seconds, primary_model, models_json, status, capture_level,
	 started_at, ended_at, input_non_cached, input_cache_read, input_cache_write, input_cache_write_5m,
	 input_cache_write_1h, input_cache_write_unknown, output_non_reasoning, output_reasoning)
	VALUES (` + placeholders31 + `)
	ON CONFLICT(id) DO UPDATE SET
	canonical_id=excluded.canonical_id, source_tool=excluded.source_tool, native_id=excluded.native_id,
	parent_id=excluded.parent_id, project=excluded.project, working_dir=excluded.working_dir,
	device_id=excluded.device_id, device_name=excluded.device_name, device_os=excluded.device_os,
	terminal_id=excluded.terminal_id, terminal_device_id=excluded.terminal_device_id,
	terminal_name=excluded.terminal_name, terminal_kind=excluded.terminal_kind,
	message_count=excluded.message_count, user_message_count=excluded.user_message_count,
	active_seconds=excluded.active_seconds, primary_model=excluded.primary_model, models_json=excluded.models_json,
	status=excluded.status, capture_level=excluded.capture_level, started_at=excluded.started_at, ended_at=excluded.ended_at,
	input_non_cached=excluded.input_non_cached, input_cache_read=excluded.input_cache_read,
	input_cache_write=excluded.input_cache_write, input_cache_write_5m=excluded.input_cache_write_5m,
	input_cache_write_1h=excluded.input_cache_write_1h, input_cache_write_unknown=excluded.input_cache_write_unknown,
	output_non_reasoning=excluded.output_non_reasoning, output_reasoning=excluded.output_reasoning`

func ingestSessions(ctx context.Context, tx *sql.Tx, items []usage.Session) error {
	for _, item := range items {
		if err := upsertSession(ctx, tx, item); err != nil {
			return err
		}
	}
	for _, item := range items {
		if err := syncSessionEdge(ctx, tx, item); err != nil {
			return err
		}
	}
	return backfillSessionEdges(ctx, tx, items)
}

func backfillSessionEdges(ctx context.Context, tx *sql.Tx, items []usage.Session) error {
	ids := uniqueSessionIDs(items)
	if len(ids) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO session_edges(parent_id,child_id,relation)
		SELECT parent.id, child.id, 'parent' FROM sessions child
		JOIN sessions parent ON parent.id=child.parent_id
		WHERE parent.id IN (`+marks+`)`, ids...)
	if err != nil {
		return fmt.Errorf("backfill session parent edges: %w", err)
	}
	return nil
}

func uniqueSessionIDs(items []usage.Session) []any {
	seen := make(map[string]struct{}, len(items))
	ids := make([]any, 0, len(items))
	for _, item := range items {
		if _, exists := seen[item.ID]; !exists {
			seen[item.ID] = struct{}{}
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func upsertSession(ctx context.Context, tx *sql.Tx, item usage.Session) error {
	item, err := mergeStoredSession(ctx, tx, item)
	if err != nil {
		return fmt.Errorf("merge session %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge session tokens %s: %w", item.ID, err)
	}
	models, err := json.Marshal(item.Models)
	if err != nil {
		return fmt.Errorf("encode session models %s: %w", item.ID, err)
	}
	args := []any{item.ID, item.ID, item.SourceID, item.NativeID, nullableText(item.ParentID), item.Project, item.WorkingDir}
	args = append(args, deviceTerminalArgs(item.Device, item.Terminal)...)
	args = append(args, item.MessageCount, item.UserMessageCount, item.ActiveSeconds, item.PrimaryModel, string(models), item.Status, item.CaptureLevel)
	args = append(args, timestamp(item.StartedAt), timestamp(item.EndedAt))
	args = append(args, tokenArgs(item.TokenUsage)...)
	if _, err := tx.ExecContext(ctx, sessionUpsert, args...); err != nil {
		return fmt.Errorf("upsert session %s: %w", item.ID, err)
	}
	return nil
}

func syncSessionEdge(ctx context.Context, tx *sql.Tx, item usage.Session) error {
	var parentID sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT parent_id FROM sessions WHERE id=?", item.ID).Scan(&parentID); err != nil {
		return fmt.Errorf("query session edge %s: %w", item.ID, err)
	}
	if !parentID.Valid {
		return nil
	}
	const query = `INSERT OR IGNORE INTO session_edges(parent_id, child_id, relation)
		SELECT ?, ?, 'parent' WHERE EXISTS(SELECT 1 FROM sessions WHERE id=?)`
	if _, err := tx.ExecContext(ctx, query, parentID.String, item.ID, parentID.String); err != nil {
		return fmt.Errorf("insert session edge %s: %w", item.ID, err)
	}
	return nil
}
