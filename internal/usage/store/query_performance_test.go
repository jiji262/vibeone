package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestPageSQLCountDoesNotGrowWithLimit(t *testing.T) {
	store := openTestStore(t)
	seedPageFacts(t, store, 30)
	filter := queryTestFilter()
	for _, limit := range []int{1, 20} {
		sessions, requests := countPageQueries(t, store, filter, limit)
		if sessions != 3 || requests != 2 {
			t.Fatalf("limit %d SQL counts sessions/requests = %d/%d, want 3/2", limit, sessions, requests)
		}
	}
}

func countPageQueries(t *testing.T, store *Store, filter usage.DashboardFilter, limit int) (int, int) {
	t.Helper()
	var sessionQueries, requestQueries int
	err := store.withReadSnapshot(context.Background(), func(tx *sql.Tx) error {
		sessions := &countingRunner{queryRunner: tx}
		if _, err := listSessionsSnapshot(context.Background(), sessions, filter, pageCursor{}, limit, nil); err != nil {
			return err
		}
		requests := &countingRunner{queryRunner: tx}
		query := usage.ListRequestsQuery{Filter: filter, Limit: limit}
		if _, err := listRequestsSnapshot(context.Background(), requests, query, pageCursor{}, limit, nil); err != nil {
			return err
		}
		sessionQueries, requestQueries = sessions.queries, requests.queries
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sessionQueries, requestQueries
}

type countingRunner struct {
	queryRunner
	queries int
}

func (runner *countingRunner) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	runner.queries++
	return runner.queryRunner.QueryContext(ctx, query, args...)
}

func (runner *countingRunner) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	runner.queries++
	return runner.queryRunner.QueryRowContext(ctx, query, args...)
}

func BenchmarkListSessionsPage(b *testing.B) {
	store := openBenchmarkStore(b)
	seedPageFacts(b, store, 200)
	filter := queryTestFilter()
	for _, limit := range []int{20, 100} {
		b.Run(fmt.Sprintf("limit_%d", limit), func(b *testing.B) {
			for b.Loop() {
				if _, err := store.ListSessions(context.Background(), usage.ListSessionsQuery{
					Filter: filter, Limit: limit,
				}, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkListRequestsPage(b *testing.B) {
	store := openBenchmarkStore(b)
	seedPageFacts(b, store, 200)
	filter := queryTestFilter()
	for _, limit := range []int{20, 100} {
		b.Run(fmt.Sprintf("limit_%d", limit), func(b *testing.B) {
			for b.Loop() {
				if _, err := store.ListRequests(context.Background(), usage.ListRequestsQuery{
					Filter: filter, Limit: limit,
				}, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func openBenchmarkStore(b *testing.B) *Store {
	b.Helper()
	store, err := Open(context.Background(), filepath.Join(b.TempDir(), "usage.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	return store
}

func seedPageFacts(tb testing.TB, store *Store, count int) {
	tb.Helper()
	at := queryTestFilter().FromUTC.Add(time.Hour)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete}
	for index := range count {
		sessionID := fmt.Sprintf("page-session-%03d", index)
		requestID := fmt.Sprintf("page-request-%03d", index)
		started := at.Add(time.Duration(index) * time.Minute)
		device := usage.DeviceIdentity{ID: "laptop"}
		terminal := usage.TerminalIdentity{ID: "zsh"}
		batch.Sessions = append(batch.Sessions, usage.Session{ID: sessionID, SourceID: usage.SourceCodex,
			NativeID: sessionID, Project: "cursorhub", Device: device, Terminal: terminal,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: started, EndedAt: started.Add(time.Minute)})
		batch.Requests = append(batch.Requests, usage.LogicalRequest{ID: requestID, SessionID: sessionID,
			SourceID: usage.SourceCodex, NativeID: requestID, Provider: "openai", Model: "gpt-5",
			Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: started, EndedAt: started.Add(time.Second)})
		batch.Attempts = append(batch.Attempts, usage.NetworkAttempt{ID: "attempt-" + requestID,
			RequestID: requestID, SourceID: usage.SourceCodex, Provider: "openai", Model: "gpt-5",
			Device: device, Terminal: terminal, AttemptNumber: 1,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: started,
			EndedAt: started.Add(time.Second), CostMicroUSD: usage.Int64(1), CostCovered: true})
	}
	if err := store.Ingest(context.Background(), batch); err != nil {
		tb.Fatal(err)
	}
}
