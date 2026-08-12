package integration_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	claudecollector "cursor/internal/usage/collector/claude"
	codexcollector "cursor/internal/usage/collector/codex"
	"cursor/internal/usage/store"
)

const (
	performanceEvidenceSchema = 2
	performanceSamples        = 5
	coldImportLimitMillis     = int64(15 * 60 * 1000)
	warmScanLimitMillis       = int64(10 * 1000)
	dashboardP95LimitMillis   = int64(100)
	sessionListP95LimitMillis = int64(150)
	ftsP95LimitMillis         = int64(300)
)

type performanceEvidence struct {
	SchemaVersion    int                  `json:"schemaVersion"`
	Fixture          performanceFixture   `json:"fixture"`
	Hardware         performanceHardware  `json:"hardware"`
	Resources        performanceResources `json:"resources"`
	ColdImportMillis int64                `json:"coldImportMillis"`
	Samples          []performanceSample  `json:"samples"`
	GeneratedAt      time.Time            `json:"generatedAt"`
}

type performanceFixture struct {
	ChecksumSHA256 string `json:"checksumSha256"`
	Sessions       int    `json:"sessions"`
	Events         int    `json:"events"`
	Candidates     int    `json:"candidates"`
	SourceBytes    int64  `json:"sourceBytes"`
}

type performanceHardware struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	LogicalCPUs  int    `json:"logicalCpus"`
}

type performanceResources struct {
	PeakCPUPercent float64 `json:"peakCpuPercent"`
	PeakRSSBytes   int64   `json:"peakRssBytes"`
	DiskBytes      int64   `json:"diskBytes"`
}

type performanceSample struct {
	WarmScanMillis    int64   `json:"warmScanMillis"`
	DashboardMillis   int64   `json:"dashboardMillis"`
	SessionListMillis int64   `json:"sessionListMillis"`
	FTSMillis         int64   `json:"ftsMillis"`
	Candidates        int     `json:"candidates"`
	Sessions          int     `json:"sessions"`
	CPUPercent        float64 `json:"cpuPercent"`
	RSSBytes          int64   `json:"rssBytes"`
	DiskBytes         int64   `json:"diskBytes"`
}

func TestPerformance(t *testing.T) {
	root := os.Getenv("CURSORHUB_USAGE_PERF_FIXTURE")
	if root == "" {
		t.Skip("set CURSORHUB_USAGE_PERF_FIXTURE to the frozen 8.87GB corpus")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := performanceFixtureFromEnvironment(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := requirePerformanceRoots(root); err != nil {
		t.Fatal(err)
	}
	evidence := performanceRun(t, root, fixture)
	if err := validatePerformanceEvidence(evidence); err != nil {
		t.Fatal(err)
	}
	writePerformanceEvidence(t, evidence)
}

func performanceFixtureFromEnvironment(root string) (performanceFixture, error) {
	checksum := strings.ToLower(strings.TrimSpace(os.Getenv("CURSORHUB_USAGE_PERF_FIXTURE_SHA256")))
	if len(checksum) != sha256.Size*2 || strings.Trim(checksum, "0123456789abcdef") != "" {
		return performanceFixture{}, fmt.Errorf("CURSORHUB_USAGE_PERF_FIXTURE_SHA256 must be a SHA-256 hex digest")
	}
	events, err := environmentPositiveInt("CURSORHUB_USAGE_PERF_EVENT_COUNT")
	if err != nil {
		return performanceFixture{}, err
	}
	sessions, err := environmentPositiveInt("CURSORHUB_USAGE_PERF_SESSION_COUNT")
	if err != nil {
		return performanceFixture{}, err
	}
	bytes, err := directoryBytes(root)
	if err != nil {
		return performanceFixture{}, err
	}
	return performanceFixture{ChecksumSHA256: checksum, Sessions: sessions, Events: events, SourceBytes: bytes}, nil
}

func environmentPositiveInt(name string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return value, nil
}

func performanceRun(t *testing.T, root string, fixture performanceFixture) performanceEvidence {
	t.Helper()
	settings, sources := performanceSources(t, root)
	storeHome := t.TempDir()
	t.Setenv("HOME", storeHome)
	database, err := store.Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	cursors := map[string]usage.CollectorCheckpoint{}
	started := time.Now()
	fixture.Candidates, fixture.Sessions = performanceScan(t, database, sources, settings, cursors)
	evidence := performanceEvidence{
		SchemaVersion: performanceEvidenceSchema, Fixture: fixture,
		Hardware:         performanceHardware{OS: runtime.GOOS, Architecture: runtime.GOARCH, LogicalCPUs: runtime.NumCPU()},
		ColdImportMillis: time.Since(started).Milliseconds(), GeneratedAt: time.Now().UTC(),
	}
	for range performanceSamples {
		evidence.Samples = append(evidence.Samples, performanceSampleRun(t, database, sources, settings, cursors, storeHome))
	}
	evidence.Resources = summarizePerformanceResources(evidence.Samples)
	return evidence
}

func performanceSources(t *testing.T, root string) (usage.Settings, []collector.Collector) {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{filepath.Join(root, "claude")}
	settings.Sources.Codex.Roots = []string{filepath.Join(root, "codex")}
	t.Setenv("CODEX_HOME", filepath.Join(root, "empty-codex-home"))
	sources := []collector.Collector{
		claudecollector.New(claudecollector.Options{HomeDir: filepath.Join(root, "empty-home"), Env: map[string]string{}, DesktopDataDirs: []string{}}),
		codexcollector.New(),
	}
	return settings, sources
}

func performanceSampleRun(t *testing.T, database *store.Store, sources []collector.Collector, settings usage.Settings, cursors map[string]usage.CollectorCheckpoint, storeHome string) performanceSample {
	t.Helper()
	before := processResources()
	started := time.Now()
	candidates, sessions := performanceScan(t, database, sources, settings, cursors)
	warm := time.Since(started).Milliseconds()
	dashboard := measureMillis(t, func() error {
		_, err := database.GetDashboard(context.Background(), usage.DashboardFilter{}, store.QueryOptions{})
		return err
	})
	list := measureMillis(t, func() error {
		_, err := database.ListSessions(context.Background(), usage.ListSessionsQuery{Limit: 50}, nil)
		return err
	})
	fts := measureMillis(t, func() error {
		_, err := database.Search(context.Background(), usage.SearchQuery{Text: "fixture", Limit: 50})
		return err
	})
	after := processResources()
	elapsed := time.Since(started)
	return performanceSample{WarmScanMillis: warm, DashboardMillis: dashboard, SessionListMillis: list, FTSMillis: fts,
		Candidates: candidates, Sessions: sessions, CPUPercent: cpuPercent(before, after, elapsed), RSSBytes: after.RSSBytes,
		DiskBytes: mustDirectoryBytes(t, filepath.Join(storeHome, ".cursorhub", "data", "usage"))}
}

func performanceScan(t *testing.T, database *store.Store, sources []collector.Collector, settings usage.Settings, cursors map[string]usage.CollectorCheckpoint) (int, int) {
	t.Helper()
	candidateCount, sessionCount := 0, 0
	seen := map[string]bool{}
	for _, source := range sources {
		candidates, err := source.Discover(context.Background(), settings)
		if err != nil {
			t.Fatal(err)
		}
		candidateCount += len(candidates)
		for _, candidate := range candidates {
			key := source.ID() + "\x00" + candidate.Scope
			batch, _, err := source.Scan(context.Background(), candidate, cursors[key])
			if err != nil {
				t.Fatal(err)
			}
			if err := database.Ingest(context.Background(), batch); err != nil {
				t.Fatal(err)
			}
			if batch.Checkpoint != nil {
				cursors[key] = *batch.Checkpoint
			}
			for _, session := range batch.Sessions {
				if !seen[session.ID] {
					seen[session.ID] = true
					sessionCount++
				}
			}
		}
	}
	return candidateCount, sessionCount
}

func measureMillis(t *testing.T, action func() error) int64 {
	t.Helper()
	started := time.Now()
	if err := action(); err != nil {
		t.Fatal(err)
	}
	return time.Since(started).Milliseconds()
}

func summarizePerformanceResources(samples []performanceSample) performanceResources {
	result := performanceResources{}
	for _, sample := range samples {
		result.PeakCPUPercent = max(result.PeakCPUPercent, sample.CPUPercent)
		result.PeakRSSBytes = max(result.PeakRSSBytes, sample.RSSBytes)
		result.DiskBytes = max(result.DiskBytes, sample.DiskBytes)
	}
	return result
}
