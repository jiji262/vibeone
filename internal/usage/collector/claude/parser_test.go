package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

type goldenSession struct {
	NativeID          string             `json:"nativeId"`
	Project           string             `json:"project"`
	WorkingDir        string             `json:"workingDir"`
	MessageCount      int64              `json:"messageCount"`
	UserMessageCount  int64              `json:"userMessageCount"`
	ActiveSeconds     int64              `json:"activeSeconds"`
	PrimaryModel      string             `json:"primaryModel"`
	CaptureLevel      usage.CaptureLevel `json:"captureLevel"`
	StartedAt         time.Time          `json:"startedAt"`
	EndedAt           time.Time          `json:"endedAt"`
	TokenUsage        usage.TokenUsage   `json:"tokenUsage"`
	RequestCount      int                `json:"requestCount"`
	ArtifactMediaType string             `json:"artifactMediaType"`
	DeviceID          string             `json:"deviceId"`
	TerminalID        string             `json:"terminalId"`
}

func TestFixtureMatchesVibeSemantics(t *testing.T) {
	usagetest.WithRawEvidence(t)
	root := fixturePath("projects")
	batches, reports := scanRoots(t, []string{root})
	if len(batches) != 1 || len(reports) != 1 {
		t.Fatalf("batches/reports = %d/%d, want 1/1", len(batches), len(reports))
	}
	batch := batches[0]
	if err := usage.ValidateIngestBatch(batch); err != nil {
		t.Fatal(err)
	}
	got := goldenFromBatch(t, batch)
	var want goldenSession
	readJSON(t, filepath.Join(root, "want.json"), &want)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("fixture mismatch\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
	if batch.Artifacts[0].Filename != batches[0].Checkpoint.Path {
		t.Fatalf("raw artifact filename = %q, want checkpoint path", batch.Artifacts[0].Filename)
	}
	if batch.Artifacts[0].CaptureLevel != usage.CaptureLevelSessionOnly ||
		batch.Observations[0].CaptureLevel != usage.CaptureLevelSessionOnly {
		t.Fatalf("raw evidence capture = %q/%q, want session-only provenance",
			batch.Artifacts[0].CaptureLevel, batch.Observations[0].CaptureLevel)
	}
}

func TestDuplicateAssistantUUIDUsesOnlyHighestUsageScore(t *testing.T) {
	roots := []string{fixturePath("duplicate", "root-a"), fixturePath("duplicate", "root-b")}
	batches, reports := scanRoots(t, roots)
	if len(batches) != 2 {
		t.Fatalf("batch count = %d, want 2", len(batches))
	}
	sort.Slice(batches, func(i, j int) bool { return batches[i].Sessions[0].NativeID < batches[j].Sessions[0].NativeID })
	low, high := batches[1], batches[0]
	if low.Sessions[0].NativeID != "session-low" {
		low, high = high, low
	}
	if value(low.Sessions[0].TokenUsage.InputNonCached) != 0 || len(low.Requests) != 0 {
		t.Fatalf("lower duplicate retained usage: %#v", low)
	}
	if value(high.Sessions[0].TokenUsage.InputNonCached) != 100 || len(high.Requests) != 1 {
		t.Fatalf("higher duplicate missing usage: %#v", high)
	}
	if reports[0].Deduplicated+reports[1].Deduplicated != 1 {
		t.Fatalf("deduplicated reports = %#v", reports)
	}
}

func TestTranscriptOnlyCreatesSessionOnlyWithoutRequest(t *testing.T) {
	batches, _ := scanRoots(t, []string{fixturePath("transcripts")})
	batch := batches[0]
	session := batch.Sessions[0]
	if session.CaptureLevel != usage.CaptureLevelSessionOnly || len(batch.Requests) != 0 {
		t.Fatalf("transcript capture/request = %q/%d", session.CaptureLevel, len(batch.Requests))
	}
	if session.Project != "solo" || session.WorkingDir != `C:\work\solo` {
		t.Fatalf("project/cwd = %q/%q", session.Project, session.WorkingDir)
	}
	if session.Device.ID != "dev-flat" || session.Terminal.ID != "term-flat" {
		t.Fatalf("device/terminal = %#v/%#v", session.Device, session.Terminal)
	}
}

func TestScanUsesDiscoveredLengthAndPartialAppendHasNoCheckpoint(t *testing.T) {
	root := copyFixtureRoot(t, fixturePath("partial"))
	instance, candidates := discoverInstance(t, []string{root})
	candidate := candidates[0]
	completeAppend := validAppendLine + "\n"
	appendFile(t, candidate.Path, completeAppend)
	batch, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != usage.CollectStatusComplete || batch.Checkpoint.Offset != candidate.Size {
		t.Fatalf("fixed snapshot status/checkpoint = %q/%#v", batch.Status, batch.Checkpoint)
	}
	appendFile(t, candidate.Path, `{"type":"assistant"`)
	instance, candidates = discoverInstance(t, []string{root})
	candidate = candidates[0]
	partial, report, err := instance.Scan(context.Background(), candidate, *batch.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if partial.Status != usage.CollectStatusPartial || partial.Checkpoint != nil {
		t.Fatalf("partial batch = %#v", partial)
	}
	if report.Status != usage.CollectStatusPartial || len(partial.Requests) != 1 {
		t.Fatalf("partial report/complete appended records = %#v/%d", report, len(partial.Requests))
	}
}

func TestChangedPrefixInvalidatesIncrementalCursor(t *testing.T) {
	root := copyFixtureRoot(t, fixturePath("partial"))
	instance, candidates := discoverInstance(t, []string{root})
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	rewritten := validUserLine + "\n" + replacementLine + "\n" + validAppendLine + "\n"
	if err := os.WriteFile(candidates[0].Path, []byte(rewritten), 0o600); err != nil {
		t.Fatal(err)
	}
	instance, candidates = discoverInstance(t, []string{root})
	batch, _, err := instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 2 || value(batch.Sessions[0].TokenUsage.InputNonCached) != 11 {
		t.Fatalf("rewritten file retained stale cursor state: %#v", batch)
	}
}

func TestRequestCacheNormalizationPreservesGenericAndTTLDetails(t *testing.T) {
	batches, _ := scanRoots(t, []string{fixturePath("projects")})
	requests := batches[0].Requests
	find := func(native string) usage.TokenUsage {
		for _, request := range requests {
			if request.NativeID == native {
				return request.TokenUsage
			}
		}
		t.Fatalf("request %q missing", native)
		return usage.TokenUsage{}
	}
	generic := find("generic-cache")
	if value(generic.InputCacheWrite) != 8 || generic.InputCacheWrite5m != nil {
		t.Fatalf("generic cache write = %#v", generic)
	}
	gap := find("cache-gap")
	if value(gap.InputCacheWrite5m) != 4 || value(gap.InputCacheWrite1h) != 6 || value(gap.InputCacheWriteUnknown) != 10 {
		t.Fatalf("TTL cache breakdown = %#v", gap)
	}
}

func scanRoots(t *testing.T, roots []string) ([]usage.IngestBatch, []usage.CollectReport) {
	t.Helper()
	instance, candidates := discoverInstance(t, roots)
	batches := make([]usage.IngestBatch, 0, len(candidates))
	reports := make([]usage.CollectReport, 0, len(candidates))
	for _, candidate := range candidates {
		batch, report, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, batch)
		reports = append(reports, report)
	}
	return batches, reports
}

func discoverInstance(t *testing.T, roots []string) (*Collector, []usagecollector.Candidate) {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = roots
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}, Now: func() time.Time { return testTime(9) }})
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	return instance, candidates
}

func goldenFromBatch(t *testing.T, batch usage.IngestBatch) goldenSession {
	t.Helper()
	if len(batch.Sessions) != 1 || len(batch.Artifacts) != 1 {
		t.Fatalf("session/artifact counts = %d/%d", len(batch.Sessions), len(batch.Artifacts))
	}
	session := batch.Sessions[0]
	return goldenSession{
		NativeID: session.NativeID, Project: session.Project, WorkingDir: session.WorkingDir,
		MessageCount: session.MessageCount, UserMessageCount: session.UserMessageCount,
		ActiveSeconds: session.ActiveSeconds, PrimaryModel: session.PrimaryModel,
		CaptureLevel: session.CaptureLevel, StartedAt: session.StartedAt, EndedAt: session.EndedAt,
		TokenUsage: session.TokenUsage, RequestCount: len(batch.Requests),
		ArtifactMediaType: batch.Artifacts[0].MediaType, DeviceID: session.Device.ID,
		TerminalID: session.Terminal.ID,
	}
}

func fixturePath(parts ...string) string {
	values := append([]string{"..", "..", "testdata", "claude"}, parts...)
	return filepath.Join(values...)
}

func readJSON(t *testing.T, path string, target any) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		t.Fatal(err)
	}
}

func value(input *int64) int64 {
	if input == nil {
		return 0
	}
	return *input
}

func testTime(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

const validAppendLine = `{"type":"assistant","timestamp":"2026-07-23T01:00:02.000Z","uuid":"append","message":{"model":"claude-test","usage":{"input_tokens":2,"output_tokens":3}}}`
const replacementLine = `{"type":"assistant","timestamp":"2026-07-23T01:00:01.000Z","uuid":"replacement","message":{"model":"claude-test","usage":{"input_tokens":9,"output_tokens":1}}}`
