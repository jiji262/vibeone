package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"cursor/internal/usage"
)

// nothingReplaced 是 superseded_sessions.replaced_from 的初值:这个会话还没有一次旧调用换成新编号。
const nothingReplaced = math.MaxInt64

// resetSessionTotals 在整个会话重读时执行:归并时条数、时长和结束时刻只取较大值,旧解析留下的要先退回起点,
// 才不会盖过重算的结果。还留着更早的旧调用时不退。
const resetSessionTotals = `UPDATE session_rows SET message_count=0,user_message_count=0,active_seconds=0,
	ended_at=started_at WHERE uid=? AND calls_from>=?`

// codexSpan 是一个会话里 [from, until) 这段时间,单位是微秒。
type codexSpan struct {
	session     string
	from, until int64
}

// overwrittenCalls 找出 0.1.0 记混的调用:从日志推导的调用起止是同一刻,跨到了后面的,就是被后面的日志改写过。
// 参数是 from、from 和会话编号。
const overwrittenCalls = `SELECT c.uid FROM session_rows s
	JOIN calls c ON c.session=s.n AND c.ordinal=0 AND c.started_at>=s.calls_from AND c.started_at<?
		AND c.started_at+c.duration>=?
	JOIN request_dims d ON d.id=c.dim WHERE s.uid=? AND d.source_tool='` + usage.SourceCodex + `'`

// removeSupersededCalls 在落库前撤下旧编号的 Codex 调用(见 ledger/003_collection.sql),不撤就会同一次调用记两遍。
// 旧调用可能是仅有的一份:重读会半路失败,续写过的会话还有好几份日志,前面的可能已经不在。所以只撤本批最早那次调用
// 往后的,更早的留着。反过来,前面的日志还在、后面的已经不在时留不住:一页里看不出这份日志到哪里为止。
// 返回撤下和还原的调用时刻,桶缓存要跟着重建。
func removeSupersededCalls(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) ([]time.Time, error) {
	var instants []time.Time
	for id, from := range earliestCodexCalls(batch) {
		removed, err := replaceCodexCalls(ctx, tx, codexSpan{session: id, from: from})
		if err != nil {
			return nil, fmt.Errorf("remove superseded calls of session %s: %w", id, err)
		}
		instants = append(instants, removed...)
	}
	return instants, nil
}

// earliestCodexCalls 列出本批带来调用的 Codex 会话,以及其中最早一次调用的时刻。
func earliestCodexCalls(batch usage.IngestBatch) map[string]int64 {
	sessions := make(map[string]int64)
	for _, request := range batch.Requests {
		if request.SourceID != usage.SourceCodex {
			continue
		}
		start := timestamp(request.StartedAt)
		if earliest, found := sessions[request.SessionID]; !found || start < earliest {
			sessions[request.SessionID] = start
		}
	}
	return sessions
}

// replaceCodexCalls 撤下从 span.from 起还没换过编号的旧调用,并记下换到了哪里:同一份日志的后几页、之后的增量,
// 以及更晚的日志都不再撤。更早的旧调用属于前面的日志,读到那份时再换,被本批这份改写过的先还原。
func replaceCodexCalls(ctx context.Context, tx *sql.Tx, span codexSpan) ([]time.Time, error) {
	err := tx.QueryRowContext(ctx, `SELECT replaced_from FROM superseded_sessions WHERE session=? AND replaced_from>?`,
		idArg(span.session), span.from).Scan(&span.until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE superseded_sessions SET replaced_from=? WHERE session=?",
		span.from, idArg(span.session)); err != nil {
		return nil, err
	}
	removed, err := removeCodexCalls(ctx, tx, span)
	if err != nil {
		return nil, err
	}
	restored, err := restoreOverwrittenCalls(ctx, tx, span)
	if err == nil && span.until == nothingReplaced {
		_, err = tx.ExecContext(ctx, resetSessionTotals, idArg(span.session), span.from)
	}
	return append(removed, restored...), err
}

// removeCodexCalls 按会话行记着的时间区间定位调用,会话再长也不用逐个列出编号;别的来源写进同一会话的调用留着。
func removeCodexCalls(ctx context.Context, tx *sql.Tx, span codexSpan) ([]time.Time, error) {
	rows, err := tx.QueryContext(ctx, `DELETE FROM calls WHERE uid IN (SELECT c.uid FROM session_rows s
		JOIN calls c ON c.session=s.n AND c.started_at>=max(s.calls_from,?) AND c.started_at<=min(s.calls_to,?)
		JOIN request_dims d ON d.id=c.dim
		WHERE s.uid=? AND d.source_tool='`+usage.SourceCodex+`') RETURNING started_at`,
		span.from, span.until-1, idArg(span.session))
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

func restoreOverwrittenCalls(ctx context.Context, tx *sql.Tx, span codexSpan) ([]time.Time, error) {
	ids, err := relatedIDsArgs(ctx, tx, overwrittenCalls, []any{span.from, span.from, idArg(span.session)})
	if err != nil {
		return nil, err
	}
	writer := newFactWriter(tx)
	instants := make([]time.Time, len(ids))
	for index, id := range ids {
		if instants[index], err = restoreOverwrittenCall(ctx, writer, id); err != nil {
			return nil, fmt.Errorf("restore overwritten call %s: %w", id, err)
		}
	}
	return instants, nil
}

// restoreOverwrittenCall 把记混的一行还给前一份日志。0.1.0 只按编号认调用,续写文件里的同号调用盖掉了请求的用量和模型,
// 前一次的还冻结在 attempt 里。后一次马上重新入账,不还就记了两遍;attempt 也没有的,这一行只剩后一次的内容,撤掉。
func restoreOverwrittenCall(ctx context.Context, writer *factWriter, id string) (time.Time, error) {
	mixed, err := queryRequest(ctx, writer.tx, id)
	if err != nil {
		return time.Time{}, err
	}
	attempt, err := queryAttempt(ctx, writer.tx, usage.RequestInferredAttemptID(id))
	if errors.Is(err, sql.ErrNoRows) {
		_, err = writer.tx.ExecContext(ctx, "DELETE FROM calls WHERE uid=?", idArg(id))
		return mixed.StartedAt, err
	}
	if err != nil {
		return time.Time{}, err
	}
	request := mixed
	request.Model, request.TokenUsage = attempt.Model, attempt.TokenUsage
	request.EndedAt, attempt.EndedAt = request.StartedAt, attempt.StartedAt
	if err := writer.putRequest(ctx, request, requestFactRow(request), &mixed); err != nil {
		return time.Time{}, err
	}
	return request.StartedAt, writer.putAttempt(ctx, attempt, attemptFactRow(attempt), true)
}
