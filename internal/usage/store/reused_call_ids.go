package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"

	"cursor/internal/usage"
)

// Codex 日志里没有调用编号,采集器用「会话编号 + 文件内序号」代替。续写会话会另开文件、从头编号,
// 几次不同的调用就撞在同一个编号上。它们的时刻一定不同:编号相同、时刻不同的,就是另一次调用。
//
// 时刻直接取自日志行。以后要是改了取法,重读时每次调用都会被当成另一次,得先像 0.1.0 换编号那样撤下旧的
// (见 superseded_sessions.go)。原文证据里的编号不跟着换:生产只留事实,不带这些。

// callStartsPerQuery 是一条语句查多少个编号。SQLite 一条语句最多带 32,766 个参数。
const callStartsPerQuery = 10_000

type callKey struct {
	id    string
	start int64
}

// separateReusedIDs 给撞号的 Codex 调用换一个带时刻的编号,attempt 跟着换。已经入账的沿用入账时的编号,
// 重读日志不会多记。batch 必须是 compactBatch 给出的副本,这里直接改它。
func separateReusedIDs(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) error {
	var ids []string
	for _, item := range batch.Requests {
		if numberedByPosition(item) {
			ids = append(ids, item.ID, timedCallID(callKey{item.ID, timestamp(item.StartedAt)}))
		}
	}
	starts, err := storedCallStarts(ctx, tx, ids)
	if err != nil {
		return fmt.Errorf("look up reused call ids: %w", err)
	}
	renamed := make(map[callKey]string)
	for index := range batch.Requests {
		item := &batch.Requests[index]
		if !numberedByPosition(*item) {
			continue
		}
		key := callKey{item.ID, timestamp(item.StartedAt)}
		if starts.reused(key) {
			item.ID = timedCallID(key)
			renamed[key] = item.ID
		}
		starts[item.ID] = key.start
	}
	renameAttempts(batch.Attempts, renamed)
	return nil
}

func numberedByPosition(item usage.LogicalRequest) bool {
	return item.SourceID == usage.SourceCodex && item.CaptureLevel == usage.CaptureLevelRequestInferred
}

func timedCallID(key callKey) string {
	return usage.CompactID(usage.ComputeArtifactID([]byte(key.id + "@" + strconv.FormatInt(key.start, 10))))
}

// callStarts 记着已入账的编号各是什么时刻的调用。
type callStarts map[string]int64

// reused 判断这个编号是不是已经给了另一次调用;这次调用先前换过编号的,也照样换。
func (starts callStarts) reused(key callKey) bool {
	if _, stored := starts[timedCallID(key)]; stored {
		return true
	}
	start, taken := starts[key.id]
	return taken && start != key.start
}

func renameAttempts(attempts []usage.NetworkAttempt, renamed map[callKey]string) {
	for index := range attempts {
		item := &attempts[index]
		id, found := renamed[callKey{item.RequestID, timestamp(item.StartedAt)}]
		if !found {
			continue
		}
		item.RequestID = id
		if _, inferred := usage.InferredAttemptRequest(item.ID); inferred {
			item.ID = usage.RequestInferredAttemptID(id)
		}
	}
}

func storedCallStarts(ctx context.Context, tx *sql.Tx, ids []string) (callStarts, error) {
	starts := make(callStarts)
	for chunk := range slices.Chunk(ids, callStartsPerQuery) {
		if err := starts.load(ctx, tx, chunk); err != nil {
			return nil, err
		}
	}
	return starts, nil
}

func (starts callStarts) load(ctx context.Context, tx *sql.Tx, ids []string) error {
	rows, err := tx.QueryContext(ctx, "SELECT uid,started_at FROM calls WHERE ordinal=0 AND uid IN ("+
		placeholders(len(ids))+")", idArgs(ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var start int64
		if err := rows.Scan(&id, &start); err != nil {
			return err
		}
		starts[id] = start
	}
	return rows.Err()
}
