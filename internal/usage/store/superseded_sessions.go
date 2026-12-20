package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
)

// 归并时条数、时长和结束时刻只取较大值,旧解析留下的要先退回起点,才不会盖过重算的结果。
const resetSessionTotals = `UPDATE session_rows SET message_count=0,user_message_count=0,active_seconds=0,
	ended_at=started_at WHERE uid=?`

// removeSupersededCalls 在落库前撤下旧编号的 Codex 调用(见 ledger/003_collection.sql),不撤就会同一次调用记两遍。
// 旧调用可能是仅有的一份,所以等到本批真带来这个会话的新调用才撤:重读会半路失败,日志也可能只剩开头。
// 返回撤下的调用时刻,桶缓存要跟着重建。
func removeSupersededCalls(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) ([]time.Time, error) {
	var instants []time.Time
	for id, renumbered := range rescannedCodexSessions(batch) {
		superseded, err := deleteRows(ctx, tx, "DELETE FROM superseded_sessions WHERE session=?", []any{idArg(id)})
		if err != nil {
			return nil, err
		}
		if superseded == 0 || !renumbered {
			continue
		}
		removed, err := removeCodexCalls(ctx, tx, id)
		if err != nil {
			return nil, fmt.Errorf("remove superseded calls of session %s: %w", id, err)
		}
		instants = append(instants, removed...)
		if _, err := tx.ExecContext(ctx, resetSessionTotals, idArg(id)); err != nil {
			return nil, fmt.Errorf("reset session %s: %w", id, err)
		}
	}
	return instants, nil
}

// rescannedCodexSessions 列出本批涉及的 Codex 会话,值表示本批有没有带来它的调用。带进度的那页说明日志已经
// 读完:到那时还没有调用,旧的就不会再被取代,之后追加的是另外的调用。
func rescannedCodexSessions(batch usage.IngestBatch) map[string]bool {
	sessions := make(map[string]bool)
	for _, session := range batch.Sessions {
		if batch.Checkpoint != nil && session.SourceID == usage.SourceCodex {
			sessions[session.ID] = false
		}
	}
	for _, request := range batch.Requests {
		if request.SourceID == usage.SourceCodex {
			sessions[request.SessionID] = true
		}
	}
	return sessions
}

// removeCodexCalls 按会话行记着的时间区间定位调用,会话再长也不用逐个列出编号;别的来源写进同一会话的调用留着。
func removeCodexCalls(ctx context.Context, tx *sql.Tx, sessionID string) ([]time.Time, error) {
	rows, err := tx.QueryContext(ctx, `DELETE FROM calls WHERE uid IN (SELECT c.uid FROM session_rows s
		JOIN calls c ON c.session=s.n AND c.started_at BETWEEN s.calls_from AND s.calls_to
		JOIN request_dims d ON d.id=c.dim
		WHERE s.uid=? AND d.source_tool='`+usage.SourceCodex+`') RETURNING started_at`, idArg(sessionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var instants []time.Time
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		instants = append(instants, timeFromMicros(at))
	}
	return instants, rows.Err()
}
