package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 补价候选按所属请求的时间分页:每页只落在一小段时间里,逐页提交时增量重建的桶也只有这一段。
// attempt id 是内容哈希,按 id 分页会让每页散布整个历史,每页都要重建几乎全部的桶,
// 整轮成本变成「页数 × 全量」。CROSS JOIN 固定以请求为外层,顺着调用表的时间主键
// 走,不对全部候选排序;候选稀疏时一页走完全表,稠密时每页只读到凑满一页为止。
const (
	repriceCandidateFrom   = " FROM logical_requests r CROSS JOIN network_attempts a ON a.request_id=r.id"
	repriceCandidateOrder  = " ORDER BY r.started_at,r.id,a.id LIMIT ?"
	repriceCursorCondition = "r.started_at>=? AND (r.started_at,r.id,a.id)>(?,?,?) AND "
	repriceCursorQuery     = `SELECT r.started_at,r.id FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id WHERE `
)

// repriceCursor 是分页次序 (请求时间, 请求 id, attempt id) 上的位置;零值表示从头开始。
type repriceCursor struct {
	startedAt int64
	requestID string
	attemptID string
}

// repriceCursorAfter 查出上一页最后一条所在的位置。那条已被删掉(用户在补价途中删了数据)时报错,
// 本轮停在这里,剩下的行下次启动再补;不从头重来,也不跳过。
func (store *Store) repriceCursorAfter(ctx context.Context, afterID string) (repriceCursor, error) {
	if afterID == "" {
		return repriceCursor{}, nil
	}
	cursor := repriceCursor{attemptID: afterID}
	where, arg := attemptByID(afterID)
	err := store.db.QueryRowContext(ctx, repriceCursorQuery+where, arg).Scan(&cursor.startedAt, &cursor.requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return repriceCursor{}, fmt.Errorf("reprice cursor attempt %s no longer exists", afterID)
	}
	if err != nil {
		return repriceCursor{}, fmt.Errorf("locate reprice cursor: %w", err)
	}
	return cursor, nil
}

// repriceCandidateQuery 拼出一页候选的语句;单列的 r.started_at>=? 让游标能落到索引区间上。
func repriceCandidateQuery(condition string, args []any, cursor repriceCursor, limit int) (string, []any) {
	where := " WHERE "
	statementArgs := make([]any, 0, len(args)+5)
	if cursor.attemptID != "" {
		where += repriceCursorCondition
		statementArgs = append(statementArgs, cursor.startedAt, cursor.startedAt,
			idArg(cursor.requestID), idArg(cursor.attemptID))
	}
	statementArgs = append(append(statementArgs, args...), limit)
	return "SELECT " + attemptColumns + repriceCandidateFrom + where + "(" + condition + ")" + repriceCandidateOrder,
		statementArgs
}
