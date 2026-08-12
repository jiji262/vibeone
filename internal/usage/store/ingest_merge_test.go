package store

import (
	"context"
	"math"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestIngestProviderFirstPreservesEvidenceAcrossLaterEnvelopes(t *testing.T) {
	db := openTestStore(t)
	base := mergeEvidenceBatch(time.Unix(100, 0).UTC())
	if err := db.Ingest(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	for _, update := range []usage.IngestBatch{
		blankMergeBatch(time.Unix(105, 0).UTC(), "in_progress", 0),
		blankMergeBatch(time.Unix(90, 0).UTC(), "in_progress", 0),
		blankMergeBatch(time.Unix(120, 0).UTC(), "", 429),
		blankMergeBatch(time.Unix(110, 0).UTC(), "in_progress", 0),
	} {
		if err := db.Ingest(context.Background(), update); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := db.GetRequest(context.Background(), "request-merge", nil)
	if err != nil {
		t.Fatal(err)
	}
	request, attempt := detail.Summary.Request, detail.Attempts[0]
	assertProviderEvidence(t, providerEvidenceAssertion{request.Provider, request.Model, request.Status, request.TokenUsage})
	assertProviderEvidence(t, providerEvidenceAssertion{attempt.Provider, attempt.Model, attempt.Status, attempt.TokenUsage})
	if !request.StartedAt.Equal(time.Unix(90, 0)) || !request.EndedAt.Equal(time.Unix(120, 0)) {
		t.Fatalf("request range = %v..%v", request.StartedAt, request.EndedAt)
	}
	if !attempt.StartedAt.Equal(time.Unix(90, 0)) || !attempt.EndedAt.Equal(time.Unix(120, 0)) || attempt.HTTPStatus != 429 {
		t.Fatalf("attempt range/status = %v..%v/%d", attempt.StartedAt, attempt.EndedAt, attempt.HTTPStatus)
	}
	session, err := db.GetSession(context.Background(), "session-merge", nil)
	if err != nil {
		t.Fatal(err)
	}
	stored := session.Summary.Session
	if stored.PrimaryModel != "claude-opus" || stored.Status != "completed" ||
		tokenValue(stored.TokenUsage.InputNonCached) != 5 ||
		!stored.StartedAt.Equal(time.Unix(90, 0)) || !stored.EndedAt.Equal(time.Unix(120, 0)) {
		t.Fatalf("session evidence = %#v", stored)
	}
}

func TestIngestHigherCaptureReplacesInferredWithoutLowerRegression(t *testing.T) {
	db := openTestStore(t)
	at := time.Unix(200, 0).UTC()
	initial := mergeEvidenceBatch(at)
	initial.Requests[0].CaptureLevel = usage.CaptureLevelRequestInferred
	initial.Requests[0].Provider, initial.Requests[0].Model = "inferred", "inferred-model"
	initial.Requests[0].TokenUsage = usage.TokenUsage{
		InputNonCached: usage.Int64(9), InputCacheWrite: usage.Int64(3), OutputNonReasoning: usage.Int64(1),
	}
	initial.Attempts = nil
	if err := db.Ingest(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	higher := initial
	higher.Requests = append([]usage.LogicalRequest(nil), initial.Requests...)
	higher.Requests[0].CaptureLevel = usage.CaptureLevelRequestReported
	higher.Requests[0].Provider, higher.Requests[0].Model = "anthropic", "claude-opus"
	higher.Requests[0].TokenUsage = usage.TokenUsage{
		InputNonCached: usage.Int64(0), InputCacheWrite5m: usage.Int64(2), OutputNonReasoning: usage.Int64(4),
	}
	if err := db.Ingest(context.Background(), higher); err != nil {
		t.Fatal(err)
	}
	lower := initial
	lower.Requests = append([]usage.LogicalRequest(nil), initial.Requests...)
	lower.Requests[0].Provider, lower.Requests[0].Model = "regressed", "regressed-model"
	lower.Requests[0].TokenUsage.InputNonCached = usage.Int64(99)
	if err := db.Ingest(context.Background(), lower); err != nil {
		t.Fatal(err)
	}
	detail, err := db.GetRequest(context.Background(), "request-merge", nil)
	if err != nil {
		t.Fatal(err)
	}
	request := detail.Summary.Request
	if request.Provider != "anthropic" || request.Model != "claude-opus" ||
		request.CaptureLevel != usage.CaptureLevelRequestReported {
		t.Fatalf("request evidence regressed = %#v", request)
	}
	if tokenValue(request.TokenUsage.InputNonCached) != 0 || request.TokenUsage.InputCacheWrite != nil ||
		tokenValue(request.TokenUsage.InputCacheWrite5m) != 2 || tokenValue(request.TokenUsage.OutputNonReasoning) != 4 {
		t.Fatalf("request token merge = %#v", request.TokenUsage)
	}
}

func TestIngestDoesNotMoveFactRelations(t *testing.T) {
	db := openTestStore(t)
	at := time.Unix(300, 0).UTC()
	first := mergeEvidenceBatch(at)
	secondSession := first.Sessions[0]
	secondSession.ID, secondSession.NativeID = "session-other", "session-other"
	secondRequest := first.Requests[0]
	secondRequest.ID, secondRequest.NativeID, secondRequest.SessionID = "request-other", "request-other", secondSession.ID
	parentOne, parentTwo := first.Sessions[0], first.Sessions[0]
	parentOne.ID, parentOne.NativeID = "parent-one", "parent-one"
	parentTwo.ID, parentTwo.NativeID = "parent-two", "parent-two"
	first.Sessions[0].ParentID = parentOne.ID
	first.Sessions = append([]usage.Session{parentOne, parentTwo, secondSession}, first.Sessions...)
	first.Requests = append(first.Requests, secondRequest)
	if err := db.Ingest(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	moved := mergeEvidenceBatch(at.Add(time.Second))
	moved.Sessions[0].ParentID = parentTwo.ID
	moved.Requests[0].SessionID = secondSession.ID
	moved.Attempts[0].RequestID = secondRequest.ID
	if err := db.Ingest(context.Background(), moved); err != nil {
		t.Fatal(err)
	}
	var parentID, sessionID, requestID string
	if err := db.db.QueryRow("SELECT parent_id FROM sessions WHERE id='session-merge'").Scan(&parentID); err != nil {
		t.Fatal(err)
	}
	if err := db.db.QueryRow("SELECT session_id FROM logical_requests WHERE id='request-merge'").Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	if err := db.db.QueryRow("SELECT request_id FROM network_attempts WHERE id='attempt-merge'").Scan(&requestID); err != nil {
		t.Fatal(err)
	}
	if parentID != parentOne.ID || sessionID != "session-merge" || requestID != "request-merge" {
		t.Fatalf("relations moved to %q/%q/%q", parentID, sessionID, requestID)
	}
}

func TestIngestRejectsInvalidTokensAtomically(t *testing.T) {
	cases := map[string]usage.TokenUsage{
		"negative": {InputNonCached: usage.Int64(-1)},
		"overflow": {InputNonCached: usage.Int64(math.MaxInt64), OutputNonReasoning: usage.Int64(1)},
	}
	for name, tokens := range cases {
		t.Run(name, func(t *testing.T) {
			db := openTestStore(t)
			batch := mergeEvidenceBatch(time.Unix(400, 0).UTC())
			batch.Requests[0].TokenUsage = tokens
			if err := db.Ingest(context.Background(), batch); err == nil {
				t.Fatal("invalid token batch succeeded")
			}
			for _, table := range []string{"sessions", "logical_requests", "network_attempts"} {
				if got := rowCount(t, db, table); got != 0 {
					t.Fatalf("%s retained %d rows after rejected batch", table, got)
				}
			}
		})
	}
}

func TestIngestRejectsMergedTokenOverflowAtomically(t *testing.T) {
	db := openTestStore(t)
	initial := mergeEvidenceBatch(time.Unix(450, 0).UTC())
	initial.Requests[0].TokenUsage = usage.TokenUsage{InputNonCached: usage.Int64(math.MaxInt64)}
	initial.Attempts = nil
	if err := db.Ingest(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	update := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "must-roll-back", SourceID: usage.SourceRelay, NativeID: "must-roll-back",
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: time.Unix(451, 0).UTC(), EndedAt: time.Unix(451, 0).UTC()}},
		Requests: []usage.LogicalRequest{{ID: "request-merge", SessionID: "session-merge", SourceID: usage.SourceRelay,
			NativeID: "request-merge", CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: time.Unix(451, 0).UTC(), EndedAt: time.Unix(451, 0).UTC(),
			TokenUsage: usage.TokenUsage{OutputNonReasoning: usage.Int64(1)}}},
	}
	if err := db.Ingest(context.Background(), update); err == nil {
		t.Fatal("cross-envelope token overflow succeeded")
	}
	if got := rowCount(t, db, "sessions"); got != 1 {
		t.Fatalf("overflowing transaction retained new session: count=%d", got)
	}
	detail, err := db.GetRequest(context.Background(), "request-merge", nil)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.Request.TokenUsage.OutputNonReasoning != nil {
		t.Fatalf("overflowing transaction changed request = %#v", detail.Summary.Request.TokenUsage)
	}
}

func mergeEvidenceBatch(at time.Time) usage.IngestBatch {
	tokens := usage.TokenUsage{InputNonCached: usage.Int64(5), InputCacheWrite5m: usage.Int64(2),
		OutputNonReasoning: usage.Int64(7)}
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session-merge", SourceID: usage.SourceRelay, NativeID: "session-merge",
			PrimaryModel: "claude-opus", Models: []string{"claude-opus"}, Status: "completed",
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at, TokenUsage: tokens}},
		Requests: []usage.LogicalRequest{{ID: "request-merge", SessionID: "session-merge", SourceID: usage.SourceRelay,
			NativeID: "request-merge", Provider: "anthropic", Model: "claude-opus", Status: "completed",
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at, TokenUsage: tokens}},
		Attempts: []usage.NetworkAttempt{{ID: "attempt-merge", RequestID: "request-merge", SourceID: usage.SourceRelay,
			Provider: "anthropic", Model: "claude-opus", BillingSurface: "api", AttemptNumber: 1, Status: "completed",
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at, TokenUsage: tokens}},
	}
}

func blankMergeBatch(at time.Time, status string, httpStatus int) usage.IngestBatch {
	result := mergeEvidenceBatch(at)
	result.Sessions[0].PrimaryModel, result.Sessions[0].Models = "", nil
	result.Requests[0].Provider, result.Requests[0].Model = "", ""
	result.Attempts[0].Provider, result.Attempts[0].Model, result.Attempts[0].BillingSurface = "", "", ""
	result.Sessions[0].Status, result.Requests[0].Status, result.Attempts[0].Status = status, status, status
	result.Sessions[0].TokenUsage, result.Requests[0].TokenUsage = usage.TokenUsage{}, usage.TokenUsage{}
	result.Attempts[0].TokenUsage, result.Attempts[0].HTTPStatus = usage.TokenUsage{}, httpStatus
	return result
}

type providerEvidenceAssertion struct {
	provider, model, status string
	tokens                  usage.TokenUsage
}

func assertProviderEvidence(t *testing.T, value providerEvidenceAssertion) {
	t.Helper()
	if value.provider != "anthropic" || value.model != "claude-opus" || value.status != "completed" ||
		tokenValue(value.tokens.InputNonCached) != 5 || tokenValue(value.tokens.InputCacheWrite5m) != 2 ||
		tokenValue(value.tokens.OutputNonReasoning) != 7 {
		t.Fatalf("provider evidence = %q/%q/%q/%#v", value.provider, value.model, value.status, value.tokens)
	}
}

func tokenValue(value *int64) int64 {
	if value == nil {
		return -1
	}
	return *value
}
