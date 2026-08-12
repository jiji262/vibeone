package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestListSessionsKeepsOneSnapshotDuringConcurrentIngest(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	seedChildRequest(t, store)
	projector := newBlockingProjector()
	result := make(chan listSessionsOutcome, 1)
	go func() {
		filter := queryTestFilter()
		filter.PricingMode = usage.PricingModeCurrent
		page, err := store.ListSessions(context.Background(), usage.ListSessionsQuery{
			Filter: filter, Limit: 20,
		}, projector)
		result <- listSessionsOutcome{page: page, err: err}
	}()

	<-projector.started
	if err := ingestRetry(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	close(projector.resume)
	outcome := <-result
	if outcome.err != nil {
		t.Fatal(outcome.err)
	}
	if attempts := sessionAttempts(outcome.page, "session-parent"); attempts != 1 {
		t.Fatalf("session-parent attempts in pinned page = %d, want 1", attempts)
	}
	detail, err := store.GetSession(context.Background(), "session-parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.Attempts != 2 {
		t.Fatalf("committed session attempts = %d, want 2", detail.Summary.Attempts)
	}
}

func TestRequestDetailSnapshotSurvivesConcurrentDelete(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	runner := &pausingRunner{started: make(chan struct{}), resume: make(chan struct{}), pauseAt: 2}
	result := make(chan requestDetailOutcome, 1)
	go func() {
		var detail usage.RequestDetail
		err := store.withReadSnapshot(context.Background(), func(tx *sql.Tx) error {
			runner.queryRunner = tx
			var readErr error
			detail, readErr = getRequestSnapshot(context.Background(), runner, "request-1", nil)
			return readErr
		})
		result <- requestDetailOutcome{detail: detail, err: err}
	}()

	<-runner.started
	_, err := store.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{Rebuild: func(context.Context) error { return nil },
		GarbageCollect: func(context.Context, *sql.DB) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	close(runner.resume)
	outcome := <-result
	if outcome.err != nil {
		t.Fatal(outcome.err)
	}
	if outcome.detail.Summary.Request.ID != "request-1" || len(outcome.detail.Attempts) != 1 {
		t.Fatalf("request detail escaped delete snapshot: %#v", outcome.detail)
	}
	if _, err := store.GetRequest(context.Background(), "request-1", nil); err == nil {
		t.Fatal("deleted request remained visible after snapshot closed")
	}
}

type listSessionsOutcome struct {
	page usage.ListSessionsResult
	err  error
}

type requestDetailOutcome struct {
	detail usage.RequestDetail
	err    error
}

func seedChildRequest(t *testing.T, store *Store) {
	t.Helper()
	at := queryTestFilter().FromUTC.Add(9*time.Hour + 30*time.Minute)
	request := usage.LogicalRequest{ID: "request-child", SessionID: "session-child",
		SourceID: usage.SourceCodex, NativeID: "child-request", Provider: "openai", Model: "gpt-5",
		Device: usage.DeviceIdentity{ID: "laptop"}, Terminal: usage.TerminalIdentity{ID: "zsh"},
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second)}
	attempt := usage.NetworkAttempt{ID: "attempt-child", RequestID: request.ID,
		SourceID: usage.SourceCodex, Provider: "openai", Model: "gpt-5", Device: request.Device,
		Terminal: request.Terminal, AttemptNumber: 1, CaptureLevel: request.CaptureLevel,
		StartedAt: at, EndedAt: at.Add(time.Second), CostMicroUSD: usage.Int64(1), CostCovered: true}
	if err := store.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{request}, Attempts: []usage.NetworkAttempt{attempt}}); err != nil {
		t.Fatal(err)
	}
}

func sessionAttempts(page usage.ListSessionsResult, id string) int64 {
	for _, item := range page.Items {
		if item.Session.ID == id {
			return item.Attempts
		}
	}
	return -1
}
