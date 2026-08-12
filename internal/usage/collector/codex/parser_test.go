package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

type goldenSession struct {
	NativeID           string `json:"nativeId"`
	ParentNativeID     string `json:"parentNativeId"`
	Project            string `json:"project"`
	Requests           int    `json:"requests"`
	InputNonCached     int64  `json:"inputNonCached"`
	InputCacheRead     int64  `json:"inputCacheRead"`
	OutputNonReasoning int64  `json:"outputNonReasoning"`
	OutputReasoning    int64  `json:"outputReasoning"`
}

func TestFixtureMatchesGoldenReplayAndEvidence(t *testing.T) {
	root := testdataRoot(t)
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "empty"))
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{
		filepath.Join(root, "live"), filepath.Join(root, "fork"), filepath.Join(root, "subagent"),
	}
	batches, _ := discoverAndScan(t, New(), settings, nil)
	got := summarizeBatches(batches)
	wantBytes, err := os.ReadFile(filepath.Join(root, "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want []goldenSession
	if err := json.Unmarshal(wantBytes, &want); err != nil {
		t.Fatal(err)
	}
	if encoded(got) != encoded(want) {
		t.Fatalf("golden summary\n got: %s\nwant: %s", encoded(got), encoded(want))
	}
	for _, batch := range batches {
		if len(batch.Artifacts) != 1 || len(batch.Observations) != len(batch.Requests)+1 {
			t.Fatalf("raw evidence counts = %d/%d", len(batch.Artifacts), len(batch.Observations))
		}
		artifact := batch.Artifacts[0]
		if artifact.MediaType != "application/x-ndjson" || artifact.ID != usage.ComputeArtifactID(artifact.Content) || artifact.SizeBytes != int64(len(artifact.Content)) {
			t.Fatalf("artifact metadata = %#v", artifact)
		}
		if batch.Observations[0].ArtifactID != artifact.ID || batch.Observations[0].Kind != "raw_jsonl" {
			t.Fatalf("observation = %#v", batch.Observations[0])
		}
		assertRawLinks(t, batch)
	}
}

func TestArchiveDuplicateSelectsMostCompleteAndIgnoresRepeatedCumulative(t *testing.T) {
	root := filepath.Join(testdataRoot(t), "duplicate")
	t.Setenv("CODEX_HOME", root)
	batches, candidates := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if len(candidates) != 1 || !containsPath(candidates[0].Path, "archived_sessions") {
		t.Fatalf("candidates = %#v, want most complete archive copy", candidates)
	}
	session := onlySession(t, batches)
	assertUsage(t, session.TokenUsage, 20, 0, 8, 0)
	if len(batches[0].Requests) != 2 {
		t.Fatalf("request count = %d, want 2 increasing cumulative records", len(batches[0].Requests))
	}
}

func TestAppendTailAdvancesOnlyAfterCompleteValidLines(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("append-session"))
	t.Setenv("CODEX_HOME", home)
	c := New()
	first, _ := discoverAndScan(t, c, usage.DefaultSettings(), nil)
	cursor := *first[0].Checkpoint
	appendFile(t, path, turnAndUsage("2026-08-09T04:01:00Z", 20, 4, 2))
	second, _ := discoverAndScan(t, c, usage.DefaultSettings(), map[string]collector.Cursor{cursor.Scope: cursor})
	if second[0].Status != usage.CollectStatusComplete || second[0].Checkpoint == nil {
		t.Fatalf("complete append batch = %#v", second[0])
	}
	if len(second[0].Requests) != 1 {
		t.Fatalf("appended requests = %d, want 1", len(second[0].Requests))
	}
	assertUsage(t, second[0].Sessions[0].TokenUsage, 30, 0, 6, 0)
	stable := *second[0].Checkpoint
	appendFile(t, path, `{"timestamp":"2026-08-09T04:02:00Z","type":"event_msg"`)
	partial, _ := discoverAndScan(t, c, usage.DefaultSettings(), map[string]collector.Cursor{stable.Scope: stable})
	if partial[0].Status != usage.CollectStatusPartial || partial[0].Checkpoint != nil {
		t.Fatalf("partial append must not checkpoint: %#v", partial[0])
	}
}

func TestArchiveMoveKeepsCanonicalScopeAndDoesNotReimport(t *testing.T) {
	home, live := writeHomeSession(t, baseRollout("moved-session"))
	t.Setenv("CODEX_HOME", home)
	c := New()
	first, candidates := discoverAndScan(t, c, usage.DefaultSettings(), nil)
	cursor := *first[0].Checkpoint
	archive := filepath.Join(home, "archived_sessions", filepath.Base(live))
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(live, archive); err != nil {
		t.Fatal(err)
	}
	second, moved := discoverAndScan(t, c, usage.DefaultSettings(), map[string]collector.Cursor{cursor.Scope: cursor})
	if len(moved) != 1 || moved[0].Scope != candidates[0].Scope || moved[0].Path != archive {
		t.Fatalf("moved candidate = %#v", moved)
	}
	if len(second[0].Sessions) != 0 || len(second[0].Requests) != 0 || second[0].Checkpoint == nil {
		t.Fatalf("archive move batch = %#v", second[0])
	}
}

func TestMissingMetaAndCorruptTailArePartialWithoutCheckpoint(t *testing.T) {
	home, path := writeHomeSession(t, `{"timestamp":"2026-08-09T05:00:00Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`+"\n")
	t.Setenv("CODEX_HOME", home)
	batches, candidates := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if len(candidates) != 1 || batches[0].Status != usage.CollectStatusPartial || batches[0].Checkpoint != nil {
		t.Fatalf("missing meta result = %#v / %#v", candidates, batches)
	}
	appendFile(t, path, "{corrupt}\n")
	batches, _ = discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if batches[0].Status != usage.CollectStatusPartial || batches[0].Checkpoint != nil {
		t.Fatalf("corrupt tail result = %#v", batches[0])
	}
}

func TestScanUsesDiscoverySnapshotWhenFileGrows(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("race-session"))
	t.Setenv("CODEX_HOME", home)
	c := New()
	candidates, err := c.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 1 {
		t.Fatalf("discover = %#v, %v", candidates, err)
	}
	oldSize := candidates[0].Size
	appendFile(t, path, turnAndUsage("2026-08-09T06:01:00Z", 7, 3, 1))
	batch, _, err := c.Scan(context.Background(), candidates[0], collector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Checkpoint == nil || batch.Checkpoint.Offset != oldSize || len(batch.Requests) != 1 {
		t.Fatalf("bounded race batch = %#v", batch)
	}
}

func TestScanRejectsSnapshotReplacedAfterDiscovery(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("replace-session"))
	t.Setenv("CODEX_HOME", home)
	c := New()
	candidates, err := c.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 1 {
		t.Fatalf("discover = %#v, %v", candidates, err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte(`"input_tokens":10`), []byte(`"input_tokens":20`), 2)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Scan(context.Background(), candidates[0], collector.Cursor{}); err == nil {
		t.Fatal("replaced discovery snapshot must retry instead of mixing parser passes")
	}
}

func TestStaleCandidateAfterRediscoveryReturnsRetryError(t *testing.T) {
	home, path := writeHomeSession(t, baseRollout("stale-session"))
	t.Setenv("CODEX_HOME", home)
	c := New()
	oldCandidates, err := c.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(oldCandidates) != 1 {
		t.Fatalf("old discover = %#v, %v", oldCandidates, err)
	}
	appendFile(t, path, turnAndUsage("2026-08-09T04:01:00Z", 3, 1, 2))
	if _, err := c.Discover(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Scan(context.Background(), oldCandidates[0], collector.Cursor{}); err == nil {
		t.Fatal("stale candidate must retry rather than lose replay boundary")
	}
}

func TestScanDetectsMiddleReplacementWithRestoredMtime(t *testing.T) {
	padding := strings.Repeat("x", 70*1024)
	middle := `{"timestamp":"2026-08-09T04:00:02Z","type":"response_item","payload":{"text":"AAAA"}}` + "\n"
	content := baseMeta("middle-session") + "\n" +
		`{"timestamp":"2026-08-09T04:00:01Z","type":"response_item","payload":{"text":"` + padding + `"}}` + "\n" +
		middle + `{"timestamp":"2026-08-09T04:00:03Z","type":"response_item","payload":{"text":"` + padding + `"}}` + "\n"
	home, path := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	c := New()
	candidates, err := c.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 1 {
		t.Fatalf("discover = %#v, %v", candidates, err)
	}
	replaced := bytes.Replace([]byte(content), []byte(`"text":"AAAA"`), []byte(`"text":"BBBB"`), 1)
	if err := os.WriteFile(path, replaced, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, candidates[0].ModifiedAt, candidates[0].ModifiedAt); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Scan(context.Background(), candidates[0], collector.Cursor{}); err == nil {
		t.Fatal("middle replacement must not mix discovery and scan passes")
	}
}

func TestIncrementalScanRebuildsAfterMiddlePrefixReplacement(t *testing.T) {
	padding := `{"timestamp":"2026-08-09T04:00:01Z","type":"response_item","payload":{"text":"` +
		strings.Repeat("x", 70*1024) + `"}}` + "\n"
	usageLine := turnAndUsage("2026-08-09T04:00:02Z", 10, 2, 2)
	tail := strings.Replace(padding, "04:00:01Z", "04:00:03Z", 1)
	home, path := writeHomeSession(t, baseMeta("incremental-middle")+"\n"+padding+usageLine+tail)
	t.Setenv("CODEX_HOME", home)
	c := New()
	first, _ := discoverAndScan(t, c, usage.DefaultSettings(), nil)
	cursor := *first[0].Checkpoint
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte(`"input_tokens":10`), []byte(`"input_tokens":20`), -1)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, turnAndUsage("2026-08-09T04:01:00Z", 3, 1, 2))
	second, _ := discoverAndScan(t, c, usage.DefaultSettings(), map[string]collector.Cursor{cursor.Scope: cursor})
	assertUsage(t, onlySession(t, second).TokenUsage, 23, 0, 3, 0)
}

func TestAppendCacheRejectsChangedHeadWithStableTailGuard(t *testing.T) {
	padding := `{"timestamp":"2026-08-09T04:00:02Z","type":"response_item","payload":{"text":"` +
		strings.Repeat("x", 6000) + `"}}` + "\n"
	home, path := writeHomeSession(t, baseRollout("signature-session")+padding)
	t.Setenv("CODEX_HOME", home)
	c := New()
	first, _ := discoverAndScan(t, c, usage.DefaultSettings(), nil)
	cursor := *first[0].Checkpoint
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte(`"input_tokens":10`), []byte(`"input_tokens":20`), 2)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, turnAndUsage("2026-08-09T04:01:00Z", 10, 2, 2))
	second, _ := discoverAndScan(t, c, usage.DefaultSettings(), map[string]collector.Cursor{cursor.Scope: cursor})
	assertUsage(t, second[0].Sessions[0].TokenUsage, 30, 0, 4, 0)
}

func TestNegativeCumulativeDeltaUsesResetAsNewBaseline(t *testing.T) {
	content := baseMeta("cumulative-session") + "\n" + `{"timestamp":"2026-08-09T07:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n"
	content += cumulativeLine("2026-08-09T07:00:02Z", 10, 2, 3, 1) + "\n"
	content += cumulativeLine("2026-08-09T07:00:03Z", 20, 4, 6, 2) + "\n"
	content += cumulativeLine("2026-08-09T07:00:04Z", 20, 4, 6, 2) + "\n"
	content += cumulativeLine("2026-08-09T07:00:05Z", 5, 1, 2, 1) + "\n"
	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	assertUsage(t, onlySession(t, batches).TokenUsage, 16, 4, 4, 2)
	if len(batches[0].Requests) != 2 {
		t.Fatalf("fallback requests = %d, want first + positive delta", len(batches[0].Requests))
	}
}
