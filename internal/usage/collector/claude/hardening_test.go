package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

func TestCompleteMalformedJSONWarnsAndAdvancesCheckpoint(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "malformed.jsonl")
	writeJSONL(t, path, validUserLine, `{"type":`, validAppendLine)
	instance, candidates := discoverInstance(t, []string{root})
	batch, report, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("malformed complete line batch = %#v", batch)
	}
	if len(report.Warnings) != 1 || len(batch.Requests) != 1 {
		t.Fatalf("malformed warning/requests = %#v/%d", report.Warnings, len(batch.Requests))
	}
}

func TestAppendHigherDuplicateUUIDReplaysWithoutDoubleCounting(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "duplicate-append.jsonl")
	writeJSONL(t, path, usageLine("shared", 1))
	instance, candidates := discoverInstance(t, []string{root})
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, usageLine("shared", 100)+"\n")
	instance, candidates = discoverInstance(t, []string{root})
	second, _, err := instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Requests) != 1 || value(second.Sessions[0].TokenUsage.InputNonCached) != 100 {
		t.Fatalf("duplicate append batch = %#v", second)
	}
	if value(second.Requests[0].TokenUsage.InputNonCached) != 100 {
		t.Fatalf("duplicate append request = %#v", second.Requests[0])
	}
}

func TestSameSizePrefixRewriteWithUnchangedTailReplays(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "prefix.jsonl")
	tail := `{"type":"summary","content":"` + strings.Repeat("z", 70*1024) + `"}`
	writeJSONL(t, path, usageLine("prefix", 1), tail)
	instance, candidates := discoverInstance(t, []string{root})
	first, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte(`"input_tokens":1`), []byte(`"input_tokens":9`), 1)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	instance, candidates = discoverInstance(t, []string{root})
	second, _, err := instance.Scan(context.Background(), candidates[0], *first.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Sessions) != 1 || value(second.Sessions[0].TokenUsage.InputNonCached) != 9 {
		t.Fatalf("same-size prefix rewrite batch = %#v", second)
	}
}

func TestRawEvidenceContainsSensitiveTextButStructuredFactsDoNot(t *testing.T) {
	usagetest.WithRawEvidence(t)
	batches, _ := scanRoots(t, []string{fixturePath("sensitive")})
	batch := batches[0]
	raw := string(batch.Artifacts[0].Content)
	for _, secret := range []string{"PROMPT_SECRET", "RESPONSE_SECRET", "TOOL_SECRET"} {
		if !strings.Contains(raw, secret) {
			t.Fatalf("raw artifact missing %s", secret)
		}
	}
	structured, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(structured), "_SECRET") {
		t.Fatalf("structured facts leaked sensitive text: %s", structured)
	}
	assertRawObservations(t, batch)
}

func TestDiscoverRejectsSymlinkJSONL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "target.jsonl")
	writeJSONL(t, target, validUserLine)
	link := filepath.Join(root, "projects", "p", "linked.jsonl")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if candidates := discoverWithRoots(t, []string{root}); len(candidates) != 0 {
		t.Fatalf("symlink candidates = %#v, want none", candidates)
	}
}

func TestDiscoverIsolatesUnreadableJSONL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission fixture")
	}
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "good.jsonl"), validUserLine)
	bad := filepath.Join(root, "projects", "p", "bad.jsonl")
	writeJSONL(t, bad, validUserLine)
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bad, 0o600) })
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	candidates = prepareDiscoveredCandidates(t, instance, candidates)
	if len(candidates) != 1 || candidates[0].Scope != "good" {
		t.Fatalf("isolated discovery candidates = %#v", candidates)
	}
}

func TestScanRejectsCandidateSwappedToSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "swap.jsonl")
	writeJSONL(t, path, validUserLine)
	instance, candidates := discoverInstance(t, []string{root})
	target := filepath.Join(t.TempDir(), "target.jsonl")
	writeJSONL(t, target, validUserLine)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := instance.Scan(context.Background(), candidates[0], usagecollector.Cursor{}); err == nil {
		t.Fatal("Scan accepted candidate swapped to a symlink")
	}
}

func TestInvalidTokenLineWarnsAndDoesNotBlockFollowingUsage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "overflow.jsonl")
	writeJSONL(t, path,
		`{"type":"assistant","timestamp":"2026-08-09T01:00:00Z","uuid":"bad","message":{"model":"claude-test","usage":{"input_tokens":9223372036854775808,"output_tokens":1}}}`,
		usageLine("good", 7),
	)
	batches, reports := scanRoots(t, []string{root})
	batch := batches[0]
	if batch.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("overflow batch status/checkpoint = %q/%#v", batch.Status, batch.Checkpoint)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].NativeID != "good" {
		t.Fatalf("overflow requests = %#v", batch.Requests)
	}
	if len(reports[0].Warnings) != 1 || value(batch.Sessions[0].TokenUsage.InputNonCached) != 7 {
		t.Fatalf("overflow warning/session = %#v/%#v", reports[0], batch.Sessions[0])
	}
}

func TestTerminalDeviceIDBackfillsWhenDeviceAppearsLater(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "identity.jsonl")
	writeJSONL(t, path,
		`{"type":"user","timestamp":"2026-08-09T01:00:00Z","terminal":{"id":"term-1"}}`,
		`{"type":"assistant","timestamp":"2026-08-09T01:00:01Z","uuid":"identity","device":{"id":"dev-1"},"message":{"model":"claude-test","usage":{"input_tokens":1,"output_tokens":1}}}`,
	)
	batches, _ := scanRoots(t, []string{root})
	request := batches[0].Requests[0]
	if request.Terminal.DeviceID != "dev-1" || request.Device.ID != "dev-1" {
		t.Fatalf("request identity = %#v/%#v", request.Device, request.Terminal)
	}
}

func TestIdentityFieldsMergeIndependentlyAcrossRecords(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "identity-merge.jsonl")
	writeJSONL(t, path,
		`{"type":"user","timestamp":"2026-08-09T01:00:00Z","device":{"name":"Laptop"},"terminal":{"name":"Terminal"}}`,
		`{"type":"assistant","timestamp":"2026-08-09T01:00:01Z","uuid":"identity-merge","device":{"id":"dev-2"},"terminal":{"id":"term-2"},"message":{"model":"claude-test","usage":{"input_tokens":1,"output_tokens":1}}}`,
	)
	batches, _ := scanRoots(t, []string{root})
	request := batches[0].Requests[0]
	if request.Device.ID != "dev-2" || request.Device.Name != "Laptop" {
		t.Fatalf("merged device = %#v", request.Device)
	}
	if request.Terminal.ID != "term-2" || request.Terminal.Name != "Terminal" || request.Terminal.DeviceID != "dev-2" {
		t.Fatalf("merged terminal = %#v", request.Terminal)
	}
}

func TestOversizedCompleteLineWarnsAndContinues(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "oversized.jsonl")
	oversized := `{"type":"summary","content":"` + strings.Repeat("x", maxClaudeLineBytes) + `"}`
	writeJSONL(t, path, oversized, usageLine("after-oversized", 5))
	batches, reports := scanRoots(t, []string{root})
	batch := batches[0]
	if batch.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("oversized batch = %#v", batch)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].NativeID != "after-oversized" {
		t.Fatalf("oversized following request = %#v", batch.Requests)
	}
	if len(reports[0].Warnings) != 1 || reports[0].Skipped != 1 {
		t.Fatalf("oversized report = %#v", reports[0])
	}
}

func assertRawObservations(t *testing.T, batch usage.IngestBatch) {
	t.Helper()
	if len(batch.Artifacts) != 1 || len(batch.Observations) != 2 {
		t.Fatalf("artifact/observation counts = %d/%d", len(batch.Artifacts), len(batch.Observations))
	}
	wantArtifact := batch.Artifacts[0].ID
	subjects := map[string]bool{}
	for _, observation := range batch.Observations {
		if observation.ArtifactID != wantArtifact || observation.Kind != "raw_jsonl" {
			t.Fatalf("raw observation = %#v", observation)
		}
		subjects[observation.SubjectType] = true
	}
	if !subjects["session"] || !subjects["request"] {
		t.Fatalf("raw observation subjects = %#v", subjects)
	}
}

func usageLine(uuid string, input int) string {
	return `{"type":"assistant","timestamp":"2026-08-09T01:00:01Z","uuid":"` + uuid +
		`","message":{"model":"claude-test","usage":{"input_tokens":` + stringInt(input) + `,"output_tokens":1}}}`
}

func stringInt(value int) string {
	return strconv.Itoa(value)
}
