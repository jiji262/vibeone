package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	usageService "cursor/internal/usage/service"
)

func TestScannerFiltersSourcesAndRecentCandidates(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -91)
	recent := now.AddDate(0, 0, -2)
	coordinator := &recordingCoordinator{}
	scanner := mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: usage.DefaultSettings()}, Coordinator: coordinator,
		Collectors: []collector.Collector{
			&candidateCollector{id: usage.SourceClaude, candidates: candidates("claude-old", old, "claude-new", recent)},
			&candidateCollector{id: usage.SourceCodex, candidates: candidates("codex-new", recent)},
			&candidateCollector{id: "cursorhub-legacy", candidates: candidates("legacy", recent)},
		},
		IndexRebuilder: &recordingRebuilder{}, Now: func() time.Time { return now },
	})

	reports, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request:  usage.ScanRequest{Mode: usage.ScanModeScan, SourceIDs: []string{usage.SourceClaude}},
		Metadata: agent.ScanMetadata{Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := coordinator.paths, []string{"claude-new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recent candidate paths = %v, want %v", got, want)
	}
	if len(reports) != 1 || reports[0].SourceID != usage.SourceClaude {
		t.Fatalf("reports = %#v", reports)
	}
}

func TestScannerBackfillKeepsOldAndUnknownModifiedCandidates(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	coordinator := &recordingCoordinator{}
	scanner := mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: usage.DefaultSettings()}, Coordinator: coordinator,
		Collectors: []collector.Collector{&candidateCollector{id: usage.SourceCodex, candidates: candidates(
			"unknown", time.Time{}, "old", now.AddDate(0, 0, -100), "recent", now.Add(-time.Hour),
		)}},
		IndexRebuilder: &recordingRebuilder{}, Now: func() time.Time { return now },
	})

	_, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request:  usage.ScanRequest{Mode: usage.ScanModeScan},
		Metadata: agent.ScanMetadata{Trigger: agent.TriggerScheduled, History: agent.HistoryBackfill, BackfillDays: 90},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := coordinator.paths, []string{"unknown", "old"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("backfill candidate paths = %v, want %v", got, want)
	}
}

func TestScannerRebuildUsesInjectedIndexRebuilderOnly(t *testing.T) {
	rebuilder := &recordingRebuilder{}
	settings := &fixedSettings{err: errors.New("must not load")}
	scanner := mustScanner(t, ScannerConfig{
		Settings: settings, Coordinator: &recordingCoordinator{}, Collectors: []collector.Collector{
			&candidateCollector{id: usage.SourceCodex},
		}, IndexRebuilder: rebuilder,
	})

	reports, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request:  usage.ScanRequest{Mode: usage.ScanModeRebuildIndex},
		Metadata: agent.ScanMetadata{Trigger: agent.TriggerManual},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reports != nil || rebuilder.calls != 1 || settings.calls != 0 {
		t.Fatalf("reports=%#v rebuild calls=%d settings calls=%d", reports, rebuilder.calls, settings.calls)
	}
}

func TestScannerWrapperPreservesFrozenPhaseAndDiscoveryDiagnostics(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		history  agent.HistoryPhase
		backfill bool
	}{{agent.HistoryRecent, false}, {agent.HistoryBackfill, true}} {
		coordinator := &recordingCoordinator{}
		source := &diagnosticCollector{candidateCollector: candidateCollector{
			id: usage.SourceCodex, candidates: candidates("candidate", phaseTime(now, test.history)),
		}, diagnostics: []collector.DiscoveryDiagnostic{{Err: errors.New("discovery warning")}}}
		scanner := mustScanner(t, ScannerConfig{
			Settings: &fixedSettings{settings: usage.DefaultSettings()}, Coordinator: coordinator,
			Collectors: []collector.Collector{source}, IndexRebuilder: &recordingRebuilder{},
			Now: func() time.Time { return now },
		})
		_, err := scanner.Scan(context.Background(), agent.ScanJob{
			Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
				Trigger: agent.TriggerScheduled, History: test.history, BackfillDays: 90,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(coordinator.backfill, []bool{test.backfill}) || coordinator.diagnostics != 1 {
			t.Fatalf("history=%q backfill=%v diagnostics=%d", test.history, coordinator.backfill, coordinator.diagnostics)
		}
	}
}

func TestScannerPropagatesCancellationBeforeDependencies(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	settings := &fixedSettings{settings: usage.DefaultSettings()}
	rebuilder := &recordingRebuilder{}
	scanner := mustScanner(t, ScannerConfig{
		Settings: settings, Coordinator: &recordingCoordinator{},
		Collectors: []collector.Collector{&candidateCollector{id: usage.SourceCodex}}, IndexRebuilder: rebuilder,
	})
	_, err := scanner.Scan(ctx, agent.ScanJob{Request: usage.ScanRequest{Mode: usage.ScanModeScan}})
	if !errors.Is(err, context.Canceled) || settings.calls != 0 || rebuilder.calls != 0 {
		t.Fatalf("Scan() error=%v settings=%d rebuild=%d", err, settings.calls, rebuilder.calls)
	}
}

func mustScanner(t *testing.T, config ScannerConfig) *Scanner {
	t.Helper()
	scanner, err := NewScanner(config)
	if err != nil {
		t.Fatal(err)
	}
	return scanner
}

type fixedSettings struct {
	settings usage.Settings
	err      error
	calls    int
}

func (settings *fixedSettings) Load(context.Context) (usageService.SettingsSnapshot, error) {
	settings.calls++
	return usageService.SettingsSnapshot{Settings: settings.settings, Exists: true}, settings.err
}

type recordingCoordinator struct {
	paths       []string
	backfill    []bool
	diagnostics int
}

func (coordinator *recordingCoordinator) Run(ctx context.Context, settings usage.Settings, sources []collector.Collector) ([]usage.CollectReport, error) {
	reports := make([]usage.CollectReport, 0, len(sources))
	for _, source := range sources {
		items, err := source.Discover(ctx, settings)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			coordinator.paths = append(coordinator.paths, item.Path)
			if provider, ok := source.(collector.BackfillCandidateProvider); ok {
				coordinator.backfill = append(coordinator.backfill, provider.IsBackfillCandidate(item))
			}
		}
		if provider, ok := source.(collector.DiscoveryDiagnosticsProvider); ok {
			coordinator.diagnostics += len(provider.TakeDiscoveryDiagnostics())
		}
		reports = append(reports, usage.CollectReport{SourceID: source.ID()})
	}
	return reports, nil
}

type recordingRebuilder struct{ calls int }

func (rebuilder *recordingRebuilder) RebuildIndex(context.Context) error {
	rebuilder.calls++
	return nil
}

type candidateCollector struct {
	id         string
	candidates []collector.Candidate
}

type diagnosticCollector struct {
	candidateCollector
	diagnostics []collector.DiscoveryDiagnostic
}

func (source *diagnosticCollector) TakeDiscoveryDiagnostics() []collector.DiscoveryDiagnostic {
	diagnostics := append([]collector.DiscoveryDiagnostic(nil), source.diagnostics...)
	source.diagnostics = nil
	return diagnostics
}

func (source *candidateCollector) ID() string { return source.id }
func (source *candidateCollector) Discover(context.Context, usage.Settings) ([]collector.Candidate, error) {
	return append([]collector.Candidate(nil), source.candidates...), nil
}
func (source *candidateCollector) Scan(context.Context, collector.Candidate, collector.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	panic("unexpected Scan call")
}

func candidates(values ...any) []collector.Candidate {
	result := make([]collector.Candidate, 0, len(values)/2)
	for index := 0; index < len(values); index += 2 {
		result = append(result, collector.Candidate{Path: values[index].(string), ModifiedAt: values[index+1].(time.Time)})
	}
	return result
}

func phaseTime(now time.Time, history agent.HistoryPhase) time.Time {
	if history == agent.HistoryBackfill {
		return now.AddDate(0, 0, -100)
	}
	return now.Add(-time.Hour)
}
