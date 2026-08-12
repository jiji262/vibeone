package store

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestReadSnapshotPinsConcurrentIngest(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	started := make(chan struct{})
	written := make(chan error, 1)
	go ingestRequestAfterSignal(store, started, written)

	var before, after int
	err := store.withReadSnapshot(context.Background(), func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT COUNT(*) FROM logical_requests").Scan(&before); err != nil {
			return err
		}
		close(started)
		if err := <-written; err != nil {
			return err
		}
		return tx.QueryRow("SELECT COUNT(*) FROM logical_requests").Scan(&after)
	})
	if err != nil {
		t.Fatal(err)
	}
	if before != 1 || after != before {
		t.Fatalf("snapshot request counts = %d then %d", before, after)
	}
	if got := rowCount(t, store, "logical_requests"); got != 2 {
		t.Fatalf("committed request count = %d, want 2", got)
	}
}

func TestListRequestsKeepsOneSnapshotDuringConcurrentIngest(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	seedNewerRequest(t, store)
	projector := newBlockingProjector()
	result := make(chan listRequestsOutcome, 1)
	go func() {
		filter := queryTestFilter()
		filter.PricingMode = usage.PricingModeCurrent
		page, err := store.ListRequests(context.Background(), usage.ListRequestsQuery{
			Filter: filter, Limit: 20,
		}, projector)
		result <- listRequestsOutcome{page: page, err: err}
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
	if attempts := requestAttempts(outcome.page, "request-1"); attempts != 1 {
		t.Fatalf("request-1 attempts in pinned page = %d, want 1", attempts)
	}
	detail, err := store.GetRequest(context.Background(), "request-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary.Attempts != 2 {
		t.Fatalf("committed request attempts = %d, want 2", detail.Summary.Attempts)
	}
}

func TestSessionDetailSnapshotSurvivesConcurrentDelete(t *testing.T) {
	store := openTestStore(t)
	seedQueryFacts(t, store)
	runner := &pausingRunner{started: make(chan struct{}), resume: make(chan struct{}), pauseAt: 2}
	result := make(chan sessionDetailOutcome, 1)
	go func() {
		var detail usage.SessionDetail
		err := store.withReadSnapshot(context.Background(), func(tx *sql.Tx) error {
			runner.queryRunner = tx
			var readErr error
			detail, readErr = getSessionSnapshot(context.Background(), runner, "session-parent", nil)
			return readErr
		})
		result <- sessionDetailOutcome{detail: detail, err: err}
	}()

	<-runner.started
	_, err := store.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"session:session-parent"},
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
	if outcome.detail.Summary.Session.ID != "session-parent" || len(outcome.detail.Requests) != 1 {
		t.Fatalf("detail escaped delete snapshot: %#v", outcome.detail)
	}
	if _, err := store.GetSession(context.Background(), "session-parent", nil); err == nil {
		t.Fatal("deleted session remained visible after snapshot closed")
	}
}

type listRequestsOutcome struct {
	page usage.ListRequestsResult
	err  error
}

type sessionDetailOutcome struct {
	detail usage.SessionDetail
	err    error
}

type pausingRunner struct {
	queryRunner
	calls   int
	pauseAt int
	started chan struct{}
	resume  chan struct{}
}

func (runner *pausingRunner) beforeQuery() {
	runner.calls++
	if runner.calls == runner.pauseAt {
		close(runner.started)
		<-runner.resume
	}
}

func (runner *pausingRunner) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	runner.beforeQuery()
	return runner.queryRunner.QueryContext(ctx, query, args...)
}

func (runner *pausingRunner) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	runner.beforeQuery()
	return runner.queryRunner.QueryRowContext(ctx, query, args...)
}

type blockingProjector struct {
	once    sync.Once
	started chan struct{}
	resume  chan struct{}
}

func newBlockingProjector() *blockingProjector {
	return &blockingProjector{started: make(chan struct{}), resume: make(chan struct{})}
}

func (projector *blockingProjector) ProjectAttempt(_ context.Context, attempt usage.NetworkAttempt) (*int64, bool, error) {
	projector.once.Do(func() {
		close(projector.started)
		<-projector.resume
	})
	return attempt.CostMicroUSD, attempt.CostCovered, nil
}

func ingestRequestAfterSignal(store *Store, started <-chan struct{}, result chan<- error) {
	<-started
	at := queryTestFilter().FromUTC.Add(3 * time.Hour)
	request := usage.LogicalRequest{ID: "request-concurrent", SourceID: usage.SourceCodex,
		NativeID: "concurrent", Model: "gpt-5", Device: usage.DeviceIdentity{ID: "laptop"},
		Terminal: usage.TerminalIdentity{ID: "zsh"}, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at, EndedAt: at.Add(time.Second)}
	result <- store.Ingest(context.Background(), usage.IngestBatch{
		Status: usage.CollectStatusComplete, Requests: []usage.LogicalRequest{request},
	})
}

func seedNewerRequest(t *testing.T, store *Store) {
	t.Helper()
	at := queryTestFilter().FromUTC.Add(9 * time.Hour)
	request := usage.LogicalRequest{ID: "request-newer", SessionID: "session-parent",
		SourceID: usage.SourceCodex, NativeID: "newer", Provider: "openai", Model: "gpt-5",
		Device: usage.DeviceIdentity{ID: "laptop"}, Terminal: usage.TerminalIdentity{ID: "zsh"},
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second)}
	attempt := usage.NetworkAttempt{ID: "attempt-newer", RequestID: request.ID,
		SourceID: usage.SourceCodex, Provider: "openai", Model: "gpt-5", Device: request.Device,
		Terminal: request.Terminal, AttemptNumber: 1, CaptureLevel: request.CaptureLevel,
		StartedAt: at, EndedAt: at.Add(time.Second), CostMicroUSD: usage.Int64(1), CostCovered: true}
	if err := store.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{request}, Attempts: []usage.NetworkAttempt{attempt}}); err != nil {
		t.Fatal(err)
	}
}

func ingestRetry(ctx context.Context, store *Store) error {
	at := queryTestFilter().FromUTC.Add(8*time.Hour + time.Minute)
	attempt := usage.NetworkAttempt{ID: "attempt-concurrent", RequestID: "request-1",
		SourceID: usage.SourceCodex, Provider: "openai", Model: "gpt-5",
		Device: usage.DeviceIdentity{ID: "laptop"}, Terminal: usage.TerminalIdentity{ID: "zsh"},
		AttemptNumber: 2, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at, EndedAt: at.Add(time.Second), CostMicroUSD: usage.Int64(2), CostCovered: true}
	if err := store.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
		Attempts: []usage.NetworkAttempt{attempt}}); err != nil {
		return fmt.Errorf("ingest concurrent retry: %w", err)
	}
	return nil
}

func requestAttempts(page usage.ListRequestsResult, id string) int64 {
	for _, item := range page.Items {
		if item.Request.ID == id {
			return item.Attempts
		}
	}
	return -1
}
