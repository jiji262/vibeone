package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

var callAt = time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)

// inferredCallBatch 是采集器最常见的一批:一个会话、一次请求、一条由请求推导出来的 attempt,
// 编号都是生产里的 sha256 形态。
func inferredCallBatch(tokens int64) usage.IngestBatch {
	batch := mergeEvidenceBatch(callAt)
	session, request := usage.CanonicalSessionID(usage.SourceClaude, "s"), usage.ComputeArtifactID([]byte("call:1"))
	batch.Sessions[0].ID = session
	batch.Requests[0].ID, batch.Requests[0].SessionID, batch.Requests[0].NativeID = request, session, "call:1"
	batch.Requests[0].CaptureLevel = usage.CaptureLevelRequestReported
	batch.Requests[0].TokenUsage = usage.TokenUsage{InputNonCached: usage.Int64(tokens), OutputNonReasoning: usage.Int64(1)}
	batch.Requests[0].EndedAt = callAt.Add(time.Duration(tokens) * time.Second)
	attempt := &batch.Attempts[0]
	attempt.ID, attempt.RequestID = usage.RequestInferredAttemptID(request), request
	attempt.CaptureLevel = usage.CaptureLevelRequestInferred
	attempt.TokenUsage, attempt.EndedAt = batch.Requests[0].TokenUsage, batch.Requests[0].EndedAt
	return batch
}

func ingestForTest(t *testing.T, db *Store, batches ...usage.IngestBatch) {
	t.Helper()
	for _, batch := range batches {
		if err := db.Ingest(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
}

func requestForTest(t *testing.T, db *Store, id string) usage.RequestDetail {
	t.Helper()
	detail, err := db.GetRequest(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestInferredAttemptSharesTheRequestRow(t *testing.T) {
	db := openTestStore(t)
	batch := inferredCallBatch(10)
	ingestForTest(t, db, batch)
	if rows := rowCount(t, db, "calls"); rows != 1 {
		t.Fatalf("stored rows = %d, want 1", rows)
	}
	detail := requestForTest(t, db, batch.Requests[0].ID)
	request := detail.Summary.Request
	if request.ID != usage.CompactID(batch.Requests[0].ID) || request.SessionID != usage.CompactID(batch.Sessions[0].ID) ||
		request.NativeID != "" || !request.EndedAt.Equal(batch.Requests[0].EndedAt) {
		t.Fatalf("request = %#v", request)
	}
	if len(detail.Attempts) != 1 || !usage.IsRequestInferredAttempt(detail.Attempts[0]) ||
		tokenValue(detail.Attempts[0].TokenUsage.InputNonCached) != 10 {
		t.Fatalf("attempts = %#v", detail.Attempts)
	}
}

// 流式日志后来补全了用量:请求跟着变,冻结过的 attempt 保住自己的用量,两者从此各占一行。
func TestRequestUpdateLeavesFrozenAttemptBehind(t *testing.T) {
	db := openTestStore(t)
	first, grown := inferredCallBatch(10), inferredCallBatch(30)
	ingestForTest(t, db, first, grown)
	detail := requestForTest(t, db, first.Requests[0].ID)
	if got := tokenValue(detail.Summary.Request.TokenUsage.InputNonCached); got != 30 {
		t.Fatalf("request tokens = %d, want 30", got)
	}
	if len(detail.Attempts) != 1 || tokenValue(detail.Attempts[0].TokenUsage.InputNonCached) != 10 ||
		!detail.Attempts[0].EndedAt.Equal(grown.Attempts[0].EndedAt) {
		t.Fatalf("attempts = %#v", detail.Attempts)
	}
	if rows := rowCount(t, db, "calls"); rows != 2 {
		t.Fatalf("stored rows = %d, want 2", rows)
	}
}

func TestRealAttemptTakesOverTheInferredSlot(t *testing.T) {
	db := openTestStore(t)
	batch := inferredCallBatch(10)
	ingestForTest(t, db, batch)
	real := batch.Attempts[0]
	real.ID, real.CaptureLevel = "attempt-real", usage.CaptureLevelTransportFull
	retry := real
	retry.ID, retry.AttemptNumber, retry.StartedAt = "attempt-retry", 2, callAt.Add(time.Second)
	ingestForTest(t, db, usage.IngestBatch{Status: usage.CollectStatusComplete, Attempts: []usage.NetworkAttempt{real, retry}},
		// 之后再扫到同一请求,推导出来的 attempt 不能把真的顶掉。
		batch)
	attempts := requestForTest(t, db, batch.Requests[0].ID).Attempts
	if len(attempts) != 2 || attempts[0].ID != "attempt-real" || attempts[1].ID != "attempt-retry" ||
		!attempts[1].StartedAt.Equal(retry.StartedAt) {
		t.Fatalf("attempts = %#v", attempts)
	}
	if rows := rowCount(t, db, "calls"); rows != 2 {
		t.Fatalf("stored rows = %d, want the first attempt in the request row and the retry on its own", rows)
	}
}

// 真 attempt 与请求同名时不能被当成推导出来的那条。
func TestRealAttemptNamedLikeItsRequestStaysReal(t *testing.T) {
	db := openTestStore(t)
	batch := mergeEvidenceBatch(callAt)
	batch.Attempts[0].ID = batch.Requests[0].ID
	ingestForTest(t, db, batch, batch)
	attempts := requestForTest(t, db, batch.Requests[0].ID).Attempts
	if len(attempts) != 1 || usage.IsRequestInferredAttempt(attempts[0]) {
		t.Fatalf("attempts = %#v", attempts)
	}
}

// 请求后来才知道属于哪个会话:另占行的 attempt 一起换过去,会话的请求数与时间区间同步。
func TestLateSessionCarriesEveryCallRow(t *testing.T) {
	db := openTestStore(t)
	orphan, grown := inferredCallBatch(10), inferredCallBatch(30)
	session := orphan.Sessions[0].ID
	orphan.Sessions, orphan.Requests[0].SessionID, grown.Requests[0].SessionID = nil, "", ""
	ingestForTest(t, db, orphan, grown, inferredCallBatch(30))
	detail, err := db.GetSession(context.Background(), session, nil)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.Requests != 1 || detail.Summary.Attempts != 1 || len(detail.Requests) != 1 {
		t.Fatalf("session detail = %#v", detail.Summary)
	}
	if rows := rowCount(t, db, "calls WHERE session IS NULL"); rows != 0 {
		t.Fatalf("%d call rows stayed outside the session", rows)
	}
}

// 增量扫描会反复送来同样的事实;内容没变就一行都不写。
func TestUnchangedFactsWriteNothing(t *testing.T) {
	db := openTestStore(t)
	batch := inferredCallBatch(10)
	ingestForTest(t, db, batch)
	installFactWriteProbe(t, db)
	ingestForTest(t, db, batch)
	if rows := rowCount(t, db, "fact_write_probe"); rows != 0 {
		t.Fatalf("unchanged facts caused %d row writes", rows)
	}
	batch.Requests[0].Status = "failed"
	ingestForTest(t, db, batch)
	if rows := rowCount(t, db, "fact_write_probe"); rows == 0 {
		t.Fatal("probe did not see a changed request")
	}
}

func installFactWriteProbe(t *testing.T, db *Store) {
	t.Helper()
	statements := []string{"CREATE TABLE fact_write_probe (name TEXT NOT NULL)"}
	for _, table := range []string{"calls", "session_rows"} {
		for _, action := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := table + "_" + strings.ToLower(action)
			statements = append(statements, "CREATE TRIGGER probe_"+name+" AFTER "+action+" ON "+table+
				" BEGIN INSERT INTO fact_write_probe VALUES ('"+name+"'); END")
		}
	}
	for _, statement := range statements {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

// 引用不存在的会话、请求或定价快照说明上游送错了,整批回滚,不留半截事实。
func TestIngestRejectsDanglingReferences(t *testing.T) {
	cases := map[string]struct {
		damage func(*usage.IngestBatch)
		want   string
	}{
		"session":  {func(batch *usage.IngestBatch) { batch.Requests[0].SessionID = "nowhere" }, "usage session nowhere does not exist"},
		"request":  {func(batch *usage.IngestBatch) { batch.Attempts[0].RequestID = "nowhere" }, "usage request nowhere does not exist"},
		"snapshot": {func(batch *usage.IngestBatch) { batch.Attempts[0].PricingSnapshotID = "nowhere" }, "pricing snapshot nowhere does not exist"},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			db := openTestStore(t)
			batch := mergeEvidenceBatch(callAt)
			item.damage(&batch)
			if err := db.Ingest(context.Background(), batch); err == nil || !strings.Contains(err.Error(), item.want) {
				t.Fatalf("ingest error = %v, want %q", err, item.want)
			}
			assertUsageTablesEmpty(t, db, "session_rows", "calls", "attempt_dims")
		})
	}
}

// 删除后项目名、路径、报错文本都不该留在维度表里。
func TestDeleteRemovesDimensionText(t *testing.T) {
	db := openTestStore(t)
	doomed, kept := mergeEvidenceBatch(callAt), completeFactBatch()
	doomed.Sessions[0].Project, doomed.Sessions[0].WorkingDir = "secret-project", "/secret"
	doomed.Attempts[0].Error = "secret failure"
	kept.Events, kept.Observations, kept.Artifacts, kept.LegacyDaily = nil, nil, nil, nil
	ingestForTest(t, db, doomed, kept)
	if _, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	request := usage.DeleteRequest{Scope: usage.DeleteScope{Identities: []string{"session:session-merge"}}}
	result, err := db.Delete(context.Background(), request, DeleteOptions{})
	if err != nil || result.SessionsDeleted != 1 || result.RequestsDeleted != 1 || result.MaintenancePending {
		t.Fatalf("delete = %#v, %v", result, err)
	}
	for _, query := range []string{"projects WHERE project LIKE 'secret%'", "attempt_dims WHERE error LIKE 'secret%'",
		"bucket_dims WHERE project LIKE 'secret%'", "search_documents WHERE content LIKE 'secret%'"} {
		if rows := rowCount(t, db, query); rows != 0 {
			t.Errorf("%s still has %d rows", query, rows)
		}
	}
	if rowCount(t, db, "projects") != 1 || rowCount(t, db, "calls") != 1 {
		t.Fatal("delete removed facts of another session")
	}
}

// editStoredAttempt 直接改一条已落库的 attempt,造出摄入归并规则下改不出来的形态。
func editStoredAttempt(db *Store, id string, edit func(*usage.NetworkAttempt)) error {
	ctx := context.Background()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := queryAttempt(ctx, tx, id)
	if err != nil {
		return err
	}
	edit(&item)
	if err := newFactWriter(tx).putAttempt(ctx, item, attemptFactRow(item), true); err != nil {
		return err
	}
	return tx.Commit()
}
