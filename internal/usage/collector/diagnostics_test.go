package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestCoordinatorStopsCancellationWithoutRecordingDataGap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := newRecordingStore()
	scans := 0
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{
		{Path: "a", Scope: "a", Identity: testIdentity("a"), Size: 10},
		{Path: "b", Scope: "b", Identity: testIdentity("b"), Size: 10},
	}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		cancel()
		return usage.IngestBatch{}, usage.CollectReport{}, ctx.Err()
	}
	_, err := NewCoordinator(store, source).Run(ctx, usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context canceled", err)
	}
	if scans != 1 {
		t.Fatalf("scan count = %d, want stop after cancellation", scans)
	}
	if gaps := store.allGaps(); len(gaps) != 0 {
		t.Fatalf("cancellation gaps = %#v, want none", gaps)
	}
}

func TestCoordinatorDoesNotRecordDiscoverCancellationAsGap(t *testing.T) {
	for _, discoverErr := range []error{context.Canceled, context.DeadlineExceeded} {
		store := newRecordingStore()
		source := fakeCollector{id: usage.SourceCodex, discover: discoverErr}
		_, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
		if !errors.Is(err, discoverErr) {
			t.Fatalf("discover error = %v, want %v", err, discoverErr)
		}
		if gaps := store.allGaps(); len(gaps) != 0 {
			t.Fatalf("discover cancellation gaps = %#v", gaps)
		}
	}
}

func TestCoordinatorStopsLaterCollectorsAfterCancellation(t *testing.T) {
	secondDiscoveries := 0
	first := fakeCollector{id: "first", discover: context.Canceled}
	second := fakeCollector{id: "second", discoverFn: func(context.Context) error {
		secondDiscoveries++
		return nil
	}}
	reports, err := NewCoordinator(newRecordingStore(), first, second).Run(context.Background(), usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context canceled", err)
	}
	if secondDiscoveries != 0 || len(reports) != 1 {
		t.Fatalf("second discoveries/reports = %d/%d, want 0/1", secondDiscoveries, len(reports))
	}
}

func TestCoordinatorRecordsEmptyDiscoveryAsSuccessfulScan(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	coordinator := NewCoordinator(store, fakeCollector{id: usage.SourceCodex})
	coordinator.now = func() time.Time { return now }
	reports, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err != nil || len(reports) != 1 || reports[0].Status != usage.CollectStatusComplete {
		t.Fatalf("empty discovery reports = %#v, error %v", reports, err)
	}
	if len(store.outcomes) != 1 || !store.outcomes[0].health.LastSuccessAt.Equal(now) {
		t.Fatalf("empty discovery outcome = %#v", store.outcomes)
	}
}

func TestGapReasonHasSingleClassificationPrefix(t *testing.T) {
	store := newRecordingStore()
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{Path: "bad", Scope: "bad", Identity: testIdentity("bad")}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		return usage.IngestBatch{}, usage.CollectReport{}, &GapError{Reason: GapReasonParse, Err: errors.New("malformed JSON")}
	}
	_, _ = NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	gaps := store.allGaps()
	if len(gaps) != 1 || strings.Count(gaps[0].Reason, GapReasonParse) != 1 {
		t.Fatalf("gap reason = %#v", gaps)
	}
}

func TestCoordinatorSanitizesInvalidGapRanges(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{Path: "bad", Identity: testIdentity("bad")}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		return usage.IngestBatch{}, usage.CollectReport{}, &GapError{
			Reason: GapReasonParse, From: now, To: now.Add(-time.Minute), SequenceStart: 10, SequenceEnd: 8,
		}
	}
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	_, _ = coordinator.Run(context.Background(), usage.DefaultSettings())
	gap := store.allGaps()[0]
	if gap.To.Before(gap.From) || gap.SequenceStart != 0 || gap.SequenceEnd != 0 {
		t.Fatalf("invalid gap range persisted: %#v", gap)
	}
}

func TestCoordinatorPersistsDiscoveryDiagnosticsBeforeTombstonedCandidate(t *testing.T) {
	store := newRecordingStore()
	deleted := testIdentity("deleted")
	store.tombstones[string(deleted)] = true
	source := &fakeCollector{id: usage.SourceClaude, candidates: []Candidate{
		{Path: "a-deleted", Identity: deleted, Size: 10},
		{Path: "b-healthy", Identity: testIdentity("healthy"), Size: 10},
	}, diagnostics: []DiscoveryDiagnostic{{
		Candidate: Candidate{Path: "broken-index", Scope: "broken-index"},
		Err:       errors.New("inspect broken-index: malformed JSON"),
	}}}
	scans := 0
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		checkpoint := usage.CollectorCheckpoint{Offset: 10}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint},
			usage.CollectReport{Imported: 1}, nil
	}
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if scans != 1 || len(store.ingested) != 1 || len(store.outcomes) != 1 {
		t.Fatalf("scans/ingests/outcomes = %d/%d/%d, want 1/1/1", scans, len(store.ingested), len(store.outcomes))
	}
	if len(store.outcomes[0].gaps) != 1 || store.outcomes[0].gaps[0].Reason == "" {
		t.Fatalf("first atomic outcome lost discovery gap: %#v", store.outcomes[0])
	}
	if len(store.outcomes[0].report.Warnings) != 1 || store.outcomes[0].health.LastError == "" {
		t.Fatalf("first atomic outcome lost discovery warning: %#v", store.outcomes[0])
	}
	report := reports[0]
	if report.Status != usage.CollectStatusPartial || report.Imported != 1 || report.Skipped != 1 {
		t.Fatalf("partial discovery report = %#v", report)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "broken-index") {
		t.Fatalf("discovery warnings = %#v", report.Warnings)
	}
}

func TestCoordinatorKeepsDiscoveryGapWhenCanceledBeforeFirstCandidate(t *testing.T) {
	store := newRecordingStore()
	source := &fakeCollector{id: usage.SourceClaude,
		candidates:  []Candidate{{Path: "healthy", Identity: testIdentity("healthy")}},
		diagnostics: []DiscoveryDiagnostic{{Candidate: Candidate{Path: "broken"}, Err: errors.New("broken index")}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewCoordinator(store, source).Run(ctx, usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want canceled", err)
	}
	if gaps := store.allGaps(); len(gaps) != 1 {
		t.Fatalf("canceled pre-scan lost discovery gap: %#v", gaps)
	}
	if !strings.Contains(store.outcomes[0].health.LastError, context.Canceled.Error()) {
		t.Fatalf("cancellation missing from health: %#v", store.outcomes[0].health)
	}
}

func TestCoordinatorIgnoresContextDiscoveryDiagnostic(t *testing.T) {
	store := newRecordingStore()
	source := &fakeCollector{id: usage.SourceClaude, diagnostics: []DiscoveryDiagnostic{{Err: context.Canceled}}}
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || reports[0].Status != usage.CollectStatusComplete || len(reports[0].Warnings) != 0 {
		t.Fatalf("context diagnostic changed report: %#v", reports)
	}
	if gaps := store.allGaps(); len(gaps) != 0 {
		t.Fatalf("context diagnostic gaps = %#v", gaps)
	}
}

func TestCoordinatorPersistsDiagnosticWhenDiscoverCancelsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := newRecordingStore()
	source := &fakeCollector{id: usage.SourceClaude,
		discoverFn:  func(context.Context) error { cancel(); return nil },
		diagnostics: []DiscoveryDiagnostic{{Candidate: Candidate{Path: "broken"}, Err: errors.New("broken index")}},
	}
	_, err := NewCoordinator(store, source).Run(ctx, usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want canceled", err)
	}
	if gaps := store.allGaps(); len(gaps) != 1 {
		t.Fatalf("discover cancellation lost pending gap: %#v", gaps)
	}
	if len(store.outcomes) != 1 {
		t.Fatalf("discover cancellation outcomes = %#v", store.outcomes)
	}
	outcome := store.outcomes[0]
	if outcome.report.Status != usage.CollectStatusFailed || !outcome.health.LastSuccessAt.IsZero() {
		t.Fatalf("discover cancellation recorded success: %#v", outcome)
	}
	if !strings.Contains(outcome.health.LastError, context.Canceled.Error()) {
		t.Fatalf("discover cancellation missing health error: %#v", outcome.health)
	}
}

func TestCoordinatorPersistsDiagnosticWhenScanCancelsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := newRecordingStore()
	source := &fakeCollector{id: usage.SourceClaude,
		candidates:  []Candidate{{Path: "healthy", Identity: testIdentity("healthy")}},
		diagnostics: []DiscoveryDiagnostic{{Candidate: Candidate{Path: "broken"}, Err: errors.New("broken index")}},
	}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		cancel()
		return usage.IngestBatch{}, usage.CollectReport{}, ctx.Err()
	}
	_, err := NewCoordinator(store, source).Run(ctx, usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want canceled", err)
	}
	if gaps := store.allGaps(); len(gaps) != 1 {
		t.Fatalf("scan cancellation lost pending gap: %#v", gaps)
	}
}
