package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

// codexCall 是一份 Codex 日志里的一次调用。采集器只用会话和它在文件里的序号给它编号。
type codexCall struct {
	ordinal int
	hour    int
	tokens  int64
}

func (call codexCall) at() time.Time { return time.Date(2026, 8, 9, call.hour, 0, 0, 0, time.UTC) }

func codexBatch(calls ...codexCall) usage.IngestBatch {
	session := usage.CanonicalSessionID(usage.SourceCodex, "resumed")
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete}
	for _, call := range calls {
		at, native := call.at(), fmt.Sprintf("resumed:token:%d", call.ordinal)
		tokens := usage.TokenUsage{InputNonCached: usage.Int64(call.tokens)}
		request := usage.LogicalRequest{ID: usage.ComputeArtifactID([]byte(native)), SessionID: session,
			SourceID: usage.SourceCodex, NativeID: native, Provider: "openai", Model: "gpt-5.6", Status: "completed",
			CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: at, EndedAt: at, TokenUsage: tokens}
		batch.Sessions = []usage.Session{{ID: session, SourceID: usage.SourceCodex, NativeID: "resumed",
			Status: "completed", CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: at, EndedAt: at, MessageCount: 1}}
		batch.Requests = append(batch.Requests, request)
		batch.Attempts = append(batch.Attempts, usage.NetworkAttempt{ID: usage.RequestInferredAttemptID(request.ID),
			RequestID: request.ID, SourceID: usage.SourceCodex, Provider: "openai", BillingSurface: "api",
			Model: "gpt-5.6", AttemptNumber: 1, CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: at, EndedAt: at,
			TokenUsage: tokens, CostMicroUSD: usage.Int64(call.tokens * 10), CostCovered: true})
	}
	return batch
}

// storedCalls 按时间列出账本里的调用,每次写成「小时=请求用量/attempt 用量/花费」。
func storedCalls(t *testing.T, db *Store) string {
	t.Helper()
	rows, err := db.db.Query(`SELECT r.started_at,r.input_non_cached,a.input_non_cached,a.cost_micro_usd
		FROM logical_requests r JOIN network_attempts a ON a.request_id=r.id ORDER BY r.started_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var calls []string
	for rows.Next() {
		var at, request, attempt, cost int64
		if err := rows.Scan(&at, &request, &attempt, &cost); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, fmt.Sprintf("%d=%d/%d/%d", timeFromMicros(at).Hour(), request, attempt, cost))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(calls, " ")
}

func requireStoredCalls(t *testing.T, db *Store, want string) {
	t.Helper()
	if got := storedCalls(t, db); got != want {
		t.Fatalf("stored calls = %q, want %q", got, want)
	}
	if calls := strings.Count(want, "="); rowCount(t, db, "logical_requests") != calls || rowCount(t, db, "calls") != calls {
		t.Fatalf("stored rows = %d calls in %d rows, want %d", rowCount(t, db, "logical_requests"), rowCount(t, db, "calls"), calls)
	}
}

// 续写的会话有好几个文件,每个都从头编号。编号相同、时刻不同就是另一次调用:不管先读到哪个文件,
// 谁也不能盖掉谁;重读多少遍都不多记。
func TestSameNumberAtAnotherTimeIsAnotherCall(t *testing.T) {
	first, second, third := codexCall{1, 10, 100}, codexCall{1, 11, 7}, codexCall{1, 12, 30}
	const want = "10=100/100/1000 11=7/7/70 12=30/30/300"
	for name, order := range map[string][]codexCall{
		"oldest file first":    {first, second, third},
		"newest file first":    {third, second, first},
		"read again":           {first, second, third, first, second, third},
		"read again, reversed": {third, first, second, second, first, third},
	} {
		t.Run(name, func(t *testing.T) {
			db := openTestStore(t)
			for _, call := range order {
				ingestForTest(t, db, codexBatch(call))
			}
			requireStoredCalls(t, db, want)
		})
	}
	t.Run("in one batch", func(t *testing.T) {
		db := openTestStore(t)
		ingestForTest(t, db, codexBatch(first, second, third), codexBatch(third, first, second))
		requireStoredCalls(t, db, want)
	})
}

// 日志还在长时,每次都从头重读:没撞号的调用沿用原来的编号,只多出新的那几次。
func TestGrowingLogKeepsItsNumbers(t *testing.T) {
	db := openTestStore(t)
	ingestForTest(t, db, codexBatch(codexCall{1, 10, 100}, codexCall{2, 11, 7}))
	before := requestForTest(t, db, codexBatch(codexCall{1, 10, 100}).Requests[0].ID)
	ingestForTest(t, db, codexBatch(codexCall{1, 10, 100}, codexCall{2, 11, 7}, codexCall{3, 12, 30}))
	requireStoredCalls(t, db, "10=100/100/1000 11=7/7/70 12=30/30/300")
	if after := requestForTest(t, db, before.Summary.Request.ID); len(after.Attempts) != 1 {
		t.Fatalf("first call lost its id: %#v", after)
	}
}

func TestReusedNumbersReachTheCachedStatistics(t *testing.T) {
	db := openTestStore(t)
	totals := func() usage.DashboardKPIs {
		dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return dashboard.Totals
	}
	ingestForTest(t, db, codexBatch(codexCall{1, 10, 100}))
	if got := totals(); got.Requests != 1 || tokenValue(got.TokenUsage.InputNonCached) != 100 {
		t.Fatalf("totals after the first file = %+v", got)
	}
	ingestForTest(t, db, codexBatch(codexCall{1, 11, 7}), codexBatch(codexCall{1, 10, 100}))
	if got := totals(); got.Requests != 2 || got.Attempts != 2 || tokenValue(got.TokenUsage.InputNonCached) != 107 {
		t.Fatalf("totals after both files = %d calls, %d attempts, %d tokens, want 2/2/107",
			got.Requests, got.Attempts, tokenValue(got.TokenUsage.InputNonCached))
	}
}

// 0.1.0 的会话换新编号时,前一份日志的调用可能变少、空出编号。后一份日志里换过编号的那次要继续用换过的,
// 不能因为原来的编号空出来又记一遍。
func TestTimedNumberSurvivesTheOriginalCall(t *testing.T) {
	db := openTestStore(t)
	second := codexBatch(codexCall{2, 11, 7})
	ingestForTest(t, db, codexBatch(codexCall{1, 9, 100}, codexCall{2, 10, 100}))
	if _, err := db.db.Exec("INSERT INTO superseded_sessions(session) SELECT uid FROM session_rows"); err != nil {
		t.Fatal(err)
	}
	ingestForTest(t, db, second)
	requireStoredCalls(t, db, "9=100/100/1000 10=100/100/1000 11=7/7/70")
	ingestForTest(t, db, codexBatch(codexCall{1, 9, 100}), second)
	requireStoredCalls(t, db, "9=100/100/1000 11=7/7/70")
}

// 用户删掉的那次调用,重读日志后不能换个编号又回来;同编号的另一次不受牵连。
func TestDeletedCallWithAReusedNumberStaysDeleted(t *testing.T) {
	first, second := codexBatch(codexCall{1, 10, 100}), codexBatch(codexCall{1, 11, 7})
	for hour, want := range map[int]string{10: "11=7/7/70", 11: "10=100/100/1000"} {
		db := openTestStore(t)
		ingestForTest(t, db, first, second)
		var id string
		if err := db.db.QueryRow("SELECT id FROM logical_requests WHERE started_at=?",
			timestamp(codexCall{hour: hour}.at())).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
			Identities: []string{"request:" + id}}}, DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		ingestForTest(t, db, second, first)
		requireStoredCalls(t, db, want)
	}
}

// 按时刻区分只适用于 Codex 日志里按序号编出来的编号。别的来源有真正的调用编号:
// Claude 复制历史、遥测补报时时刻可能不同,仍是同一次调用。
func TestRealCallNumbersAreNotSplitByTime(t *testing.T) {
	for name, change := range map[string]func(*usage.IngestBatch){
		"claude log": func(batch *usage.IngestBatch) {
			batch.Sessions[0].SourceID, batch.Requests[0].SourceID = usage.SourceClaude, usage.SourceClaude
			batch.Attempts[0].SourceID = usage.SourceClaude
		},
		"codex telemetry": func(batch *usage.IngestBatch) {
			batch.Requests[0].CaptureLevel = usage.CaptureLevelRequestReported
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := openTestStore(t)
			for _, call := range []codexCall{{1, 10, 100}, {1, 11, 100}} {
				batch := codexBatch(call)
				change(&batch)
				ingestForTest(t, db, batch)
			}
			if calls := rowCount(t, db, "logical_requests"); calls != 1 {
				t.Fatalf("stored calls = %d, want 1", calls)
			}
		})
	}
}

// 编号多到一条语句放不下时分批查,最后一批也要查到。
func TestStoredStartsAreFoundBeyondOneStatement(t *testing.T) {
	db := openTestStore(t)
	batch := codexBatch(codexCall{1, 10, 100})
	ingestForTest(t, db, batch)
	ids := make([]string, callStartsPerQuery, callStartsPerQuery+1)
	for index := range ids {
		ids[index] = fmt.Sprint(index + 1)
	}
	stored := usage.CompactID(batch.Requests[0].ID)
	err := db.withReadSnapshot(context.Background(), func(tx *sql.Tx) error {
		starts, err := storedCallStarts(context.Background(), tx, append(ids, stored))
		if len(starts) != 1 || starts[stored] != timestamp(codexCall{hour: 10}.at()) {
			t.Errorf("stored starts = %v", starts)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
