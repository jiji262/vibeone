package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"cursor/internal/usage"
)

const callSpanColumns = "started_at,duration," + tokenColumnList

// factWriter 把归并好的事实写进账本底表;读取一律走视图。缓存只在所属事务内有效。
type factWriter struct {
	tx        *sql.Tx
	dims      *dimInterner
	sessions  map[string]int64
	snapshots map[string]struct{}
}

func newFactWriter(tx *sql.Tx) *factWriter {
	return &factWriter{tx: tx, dims: newDimInterner(tx),
		sessions: make(map[string]int64), snapshots: make(map[string]struct{})}
}

var (
	sessionRowUpsert = `INSERT INTO session_rows(uid,dim,project,started_at,ended_at,` + tokenColumnList + `,
		native_id,parent_uid,message_count,user_message_count,active_seconds)
		VALUES (` + placeholders(sessionRowColumns) + `) ON CONFLICT(uid) DO UPDATE SET ` +
		assignExcluded("dim,project,started_at,ended_at,"+tokenColumnList+
			",native_id,parent_uid,message_count,user_message_count,active_seconds")
	requestRowUpsert = `INSERT INTO calls(ordinal,uid,session,dim,native_id,` + callSpanColumns + `)
		VALUES (0,` + placeholders(requestRowColumns) + `) ON CONFLICT(uid,ordinal) DO UPDATE SET ` +
		assignExcluded("session,dim,native_id,"+callSpanColumns)
	// 请求的时刻或用量变了,并在行里的 attempt 却要保住自己的:原行改归 attempt,请求随后另写一行。
	splitInlineAttempt = `UPDATE calls SET ordinal=(SELECT MAX(x.ordinal)+1 FROM calls x WHERE x.uid=calls.uid),
		dim=NULL,native_id=NULL WHERE uid=? AND ordinal=0 AND attempt_dim IS NOT NULL AND NOT (` + sameSpan + `)`
	inlineAttempt = `UPDATE calls SET attempt_dim=?,attempt_uid=?,cost_micro_usd=?
		WHERE uid=? AND ordinal=0 AND attempt_dim IS NULL AND ` + sameSpan
	separateAttempt = `INSERT INTO calls(uid,ordinal,session,attempt_dim,attempt_uid,cost_micro_usd,` + callSpanColumns + `)
		SELECT r.uid,(SELECT MAX(x.ordinal)+1 FROM calls x WHERE x.uid=r.uid),r.session,` +
		placeholders(attemptRowColumns) + ` FROM calls r WHERE r.uid=? AND r.ordinal=0`
)

// sameSpan 判断一行的时刻、时长与用量是否就是给定的那组;IS 把 NULL 当成相等的值来比。
var sameSpan = strings.ReplaceAll(callSpanColumns, ",", " IS ? AND ") + " IS ?"

const (
	sessionRowColumns = 18 // 编号、维度、项目,起止时刻加八个用量分量,其余五列
	requestRowColumns = 14 // 编号、会话、维度、原生编号,时刻与时长加八个用量分量
	attemptRowColumns = 13 // 维度、编号、费用,时刻与时长加八个用量分量
)

func assignExcluded(columns string) string {
	names := strings.Split(columns, ",")
	for index, name := range names {
		names[index] = name + "=excluded." + name
	}
	return strings.Join(names, ",")
}

func (writer *factWriter) putSession(ctx context.Context, item usage.Session, row factRow) error {
	project, err := writer.dims.intern(ctx, projectDims, row.rest[:len(projectDims.columns)])
	if err != nil {
		return err
	}
	dim, err := writer.dims.intern(ctx, sessionDims, row.dim)
	if err != nil {
		return err
	}
	args := append([]any{idArg(item.ID), dim, project}, row.span...)
	args = append(args, row.rest[len(projectDims.columns):]...)
	_, err = writer.tx.ExecContext(ctx, sessionRowUpsert, args...)
	return err
}

// putRequest 写请求行。stored 为空表示库里还没有这个请求。
func (writer *factWriter) putRequest(ctx context.Context, item usage.LogicalRequest, row factRow, stored *usage.LogicalRequest) error {
	session, err := writer.sessionRow(ctx, item.SessionID)
	if err != nil {
		return err
	}
	dim, err := writer.dims.intern(ctx, requestDims, row.dim)
	if err != nil {
		return err
	}
	uid := idArg(item.ID)
	if stored != nil {
		if _, err := writer.tx.ExecContext(ctx, splitInlineAttempt, append([]any{uid}, row.span...)...); err != nil {
			return fmt.Errorf("split inline attempt: %w", err)
		}
	}
	args := append([]any{uid, session, dim, nullableText(item.NativeID)}, row.span...)
	if _, err := writer.tx.ExecContext(ctx, requestRowUpsert, args...); err != nil {
		return err
	}
	if stored == nil || stored.SessionID == item.SessionID {
		return nil
	}
	// 另占行的 attempt 跟着请求换会话,按会话取调用才不会漏。
	_, err = writer.tx.ExecContext(ctx, "UPDATE calls SET session=? WHERE uid=? AND ordinal>0", session, uid)
	return err
}

func (writer *factWriter) sessionRow(ctx context.Context, id string) (any, error) {
	if id == "" {
		return nil, nil
	}
	if row, cached := writer.sessions[id]; cached {
		return row, nil
	}
	var row int64
	err := writer.tx.QueryRowContext(ctx, "SELECT n FROM session_rows WHERE uid=?", idArg(id)).Scan(&row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("usage session %s does not exist", id)
	}
	if err != nil {
		return nil, fmt.Errorf("locate usage session %s: %w", id, err)
	}
	writer.sessions[id] = row
	return row, nil
}

// attemptUID 是 attempt 行自己的编号;由请求推导出来的没有自己的编号。
func attemptUID(item usage.NetworkAttempt) any {
	if usage.IsRequestInferredAttempt(item) {
		return nil
	}
	return idArg(item.ID)
}

// putAttempt 写一条 attempt:与请求同时刻同用量就并进请求行,否则另占一行。
func (writer *factWriter) putAttempt(ctx context.Context, item usage.NetworkAttempt, row factRow, stored bool) error {
	dim, err := writer.attemptDim(ctx, item.PricingSnapshotID, row.dim)
	if err != nil {
		return err
	}
	request, own := idArg(item.RequestID), attemptUID(item)
	if stored {
		if err := writer.removeAttempt(ctx, request, own); err != nil {
			return err
		}
	}
	values := append([]any{dim, own}, row.rest...)
	placed, err := writer.changed(ctx, inlineAttempt, append(append(values, request), row.span...))
	if err != nil || placed {
		return err
	}
	placed, err = writer.changed(ctx, separateAttempt, append(append(values, row.span...), request))
	if err == nil && !placed {
		err = fmt.Errorf("usage request %s does not exist", item.RequestID)
	}
	return err
}

// removeAttempt 取下一条 attempt,请求行留着。own 为空表示由请求推导出来的那条。
func (writer *factWriter) removeAttempt(ctx context.Context, request, own any) error {
	for _, statement := range []string{
		`UPDATE calls SET attempt_dim=NULL,attempt_uid=NULL,cost_micro_usd=NULL
			WHERE uid=? AND ordinal=0 AND attempt_uid IS ?`,
		"DELETE FROM calls WHERE uid=? AND ordinal>0 AND attempt_uid IS ?",
	} {
		if _, err := writer.tx.ExecContext(ctx, statement, request, own); err != nil {
			return fmt.Errorf("remove usage attempt: %w", err)
		}
	}
	return nil
}

// repriceAttempt 只换计价相关的维度与费用,其余列保持库里现状。
func (writer *factWriter) repriceAttempt(ctx context.Context, item usage.NetworkAttempt) (bool, error) {
	row := attemptFactRow(item)
	dim, err := writer.attemptDim(ctx, item.PricingSnapshotID, row.dim)
	if err != nil {
		return false, err
	}
	return writer.changed(ctx, `UPDATE calls SET attempt_dim=?,cost_micro_usd=?
		WHERE uid=? AND attempt_uid IS ? AND attempt_dim IS NOT NULL`,
		[]any{dim, nullableInt(item.CostMicroUSD), idArg(item.RequestID), attemptUID(item)})
}

func (writer *factWriter) attemptDim(ctx context.Context, snapshotID string, values []any) (int64, error) {
	if _, known := writer.snapshots[snapshotID]; !known && snapshotID != "" {
		var exists bool
		if err := writer.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pricing_snapshots WHERE id=?)",
			snapshotID).Scan(&exists); err != nil {
			return 0, fmt.Errorf("locate pricing snapshot %s: %w", snapshotID, err)
		}
		if !exists {
			return 0, fmt.Errorf("pricing snapshot %s does not exist", snapshotID)
		}
		writer.snapshots[snapshotID] = struct{}{}
	}
	return writer.dims.intern(ctx, attemptDims, values)
}

func (writer *factWriter) changed(ctx context.Context, statement string, args []any) (bool, error) {
	result, err := writer.tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}
