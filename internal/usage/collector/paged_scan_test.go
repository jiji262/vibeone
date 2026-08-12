package collector

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"cursor/internal/usage"
)

type pagedCollector struct {
	fakeCollector
	pages func(context.Context, Candidate, Cursor, ScanPageEmitter) error
}

func (source *pagedCollector) ScanPages(ctx context.Context, input ScanPageRequest, emit ScanPageEmitter) error {
	candidate, cursor := input.Candidate, input.Cursor
	return source.pages(ctx, candidate, cursor, emit)
}

func TestCoordinatorIngestsHundredThousandFactsInBoundedPages(t *testing.T) {
	store := newPagedStore()
	source := pagedSource(t, 100_000, 0)
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if store.maxPage > MaxScanPageFacts || store.ingests != 10 || len(store.sessions) != 100_000 {
		t.Fatalf("page max/ingests/unique = %d/%d/%d", store.maxPage, store.ingests, len(store.sessions))
	}
	if len(reports) != 1 || reports[0].Imported != 100_000 || reports[0].Status != usage.CollectStatusComplete {
		t.Fatalf("paged report = %#v", reports)
	}
	if checkpoint := store.checkpoints["paged"]; checkpoint.Offset != 100_000 {
		t.Fatalf("final checkpoint = %#v", checkpoint)
	}
}

func TestPagedScanFailureDoesNotAdvanceCheckpoint(t *testing.T) {
	store := newPagedStore()
	store.checkpoints["paged"] = usage.CollectorCheckpoint{CollectorID: usage.SourceClaude, Scope: "paged", Offset: 7}
	source := pagedSource(t, 30_000, 3)
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err == nil || !errors.Is(err, errPageThree) {
		t.Fatalf("paged Run() error = %v", err)
	}
	if checkpoint := store.checkpoints["paged"]; checkpoint.Offset != 7 {
		t.Fatalf("failed paged scan advanced checkpoint to %#v", checkpoint)
	}
	if len(store.sessions) != 20_000 || len(reports) != 1 || reports[0].Status != usage.CollectStatusFailed {
		t.Fatalf("failed paged unique/report = %d/%#v", len(store.sessions), reports)
	}
}

func TestPagedScanRestartReplayIsIdempotent(t *testing.T) {
	store := newPagedStore()
	if _, err := NewCoordinator(store, pagedSource(t, 30_000, 3)).Run(context.Background(), usage.DefaultSettings()); err == nil {
		t.Fatal("first paged scan unexpectedly succeeded")
	}
	reports, err := NewCoordinator(store, pagedSource(t, 30_000, 0)).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if len(store.sessions) != 30_000 || store.duplicates != 20_000 {
		t.Fatalf("restart unique/duplicates = %d/%d", len(store.sessions), store.duplicates)
	}
	if reports[0].Status != usage.CollectStatusComplete || store.checkpoints["paged"].Offset != 30_000 {
		t.Fatalf("restart report/checkpoint = %#v/%#v", reports[0], store.checkpoints["paged"])
	}
}

func TestPagedScanMergesPartialWarningsWithoutHealthyComplete(t *testing.T) {
	store := newPagedStore()
	candidate := Candidate{Path: "partial", Scope: "partial", Identity: testIdentity("partial"), Size: 2}
	source := &pagedCollector{fakeCollector: fakeCollector{id: usage.SourceClaude, candidates: []Candidate{candidate}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		t.Fatal("PagedScanner fell back to Scan")
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	source.pages = func(_ context.Context, _ Candidate, _ Cursor, emit ScanPageEmitter) error {
		if err := emit(usage.IngestBatch{Status: usage.CollectStatusPartial, Sessions: pageSessions(0, 1)},
			usage.CollectReport{Warnings: []string{"partial page"}, Imported: 1}); err != nil {
			return err
		}
		return emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: pageSessions(1, 2),
			Checkpoint: &usage.CollectorCheckpoint{Offset: 2}}, usage.CollectReport{Imported: 1})
	}
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if reports[0].Status != usage.CollectStatusPartial || len(reports[0].Warnings) != 1 {
		t.Fatalf("partial paged report = %#v", reports[0])
	}
	if len(store.outcomes) != 1 || !store.outcomes[0].health.LastSuccessAt.IsZero() {
		t.Fatalf("partial paged health = %#v", store.outcomes)
	}
	if _, found := store.checkpoints["partial"]; found {
		t.Fatal("partial paged scan advanced checkpoint")
	}
}

func TestPagedScanRejectsOversizedPageBeforeIngest(t *testing.T) {
	store := newPagedStore()
	candidate := Candidate{Path: "oversized", Scope: "oversized", Identity: testIdentity("oversized"), Size: 1}
	source := &pagedCollector{fakeCollector: fakeCollector{id: usage.SourceClaude, candidates: []Candidate{candidate}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	source.pages = func(_ context.Context, _ Candidate, _ Cursor, emit ScanPageEmitter) error {
		return emit(usage.IngestBatch{Status: usage.CollectStatusComplete,
			Sessions: pageSessions(0, MaxScanPageFacts+1)}, usage.CollectReport{})
	}
	if _, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings()); err == nil {
		t.Fatal("oversized page scan succeeded")
	}
	if store.ingests != 0 || len(store.checkpoints) != 0 {
		t.Fatalf("oversized page ingests/checkpoints = %d/%#v", store.ingests, store.checkpoints)
	}
}

func TestPagedFinalPageTakesOwnershipBeforeScannerReturns(t *testing.T) {
	store := newPagedStore()
	candidate := Candidate{Path: "owned", Scope: "owned", Identity: testIdentity("owned"), Size: 1}
	source := &pagedCollector{fakeCollector: fakeCollector{id: usage.SourceClaude, candidates: []Candidate{candidate}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	source.pages = func(_ context.Context, _ Candidate, _ Cursor, emit ScanPageEmitter) error {
		sessions := []usage.Session{{ID: "stable", Models: []string{"model-stable"}}}
		checkpoint := &usage.CollectorCheckpoint{Offset: 1}
		warnings := []string{"stable warning"}
		if err := emit(usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: sessions,
			Checkpoint: checkpoint}, usage.CollectReport{Status: usage.CollectStatusComplete,
			Imported: 1, Warnings: warnings}); err != nil {
			return err
		}
		sessions[0].ID, sessions[0].Models[0] = "mutated", "model-mutated"
		checkpoint.Offset, warnings[0] = 0, "mutated warning"
		return nil
	}
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, found := store.sessions["stable"]; !found || store.checkpoints["owned"].Offset != 1 {
		t.Fatalf("owned final facts/checkpoint = %#v/%#v", store.sessions, store.checkpoints["owned"])
	}
	if reports[0].Warnings[0] != "stable warning" {
		t.Fatalf("owned final warnings = %v", reports[0].Warnings)
	}
}

func TestScanPageFactLimitCountsArtifactManifests(t *testing.T) {
	atLimit := usage.IngestBatch{Sessions: make([]usage.Session, MaxScanPageFacts-1),
		ArtifactManifests: make([]usage.ArtifactManifest, 1)}
	if err := validateScanPageSize(atLimit); err != nil {
		t.Fatalf("exact page limit rejected: %v", err)
	}
	overLimit := atLimit
	overLimit.ArtifactManifests = make([]usage.ArtifactManifest, 2)
	if err := validateScanPageSize(overLimit); err == nil {
		t.Fatal("page limit ignored artifact manifests")
	}
}

var errPageThree = errors.New("page three failed")

func pagedSource(t *testing.T, total, failPage int) *pagedCollector {
	t.Helper()
	candidate := Candidate{Path: "paged", Scope: "paged", Identity: testIdentity("paged"), Size: int64(total)}
	source := &pagedCollector{fakeCollector: fakeCollector{id: usage.SourceClaude, candidates: []Candidate{candidate}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		t.Fatal("PagedScanner fell back to Scan")
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	source.pages = func(ctx context.Context, _ Candidate, _ Cursor, emit ScanPageEmitter) error {
		for start, page := 0, 1; start < total; start, page = start+MaxScanPageFacts, page+1 {
			end := min(start+MaxScanPageFacts, total)
			batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: pageSessions(start, end)}
			if end == total {
				batch.Checkpoint = &usage.CollectorCheckpoint{Offset: int64(total)}
			}
			if err := emit(batch, usage.CollectReport{Status: usage.CollectStatusComplete, Imported: end - start}); err != nil {
				return err
			}
			if page == failPage {
				return errPageThree
			}
		}
		return ctx.Err()
	}
	return source
}

func pageSessions(start, end int) []usage.Session {
	items := make([]usage.Session, 0, end-start)
	for index := start; index < end; index++ {
		items = append(items, usage.Session{ID: fmt.Sprintf("session-%d", index)})
	}
	return items
}

type pagedStore struct {
	*recordingStore
	sessions   map[string]struct{}
	ingests    int
	maxPage    int
	duplicates int
}

func newPagedStore() *pagedStore {
	return &pagedStore{recordingStore: newRecordingStore(), sessions: make(map[string]struct{})}
}

func (store *pagedStore) Ingest(_ context.Context, batch usage.IngestBatch) error {
	store.ingests++
	store.maxPage = max(store.maxPage, len(batch.Sessions))
	for _, session := range batch.Sessions {
		if _, found := store.sessions[session.ID]; found {
			store.duplicates++
		}
		store.sessions[session.ID] = struct{}{}
	}
	if batch.Checkpoint != nil {
		store.checkpoints[batch.Checkpoint.Scope] = *batch.Checkpoint
	}
	return nil
}
