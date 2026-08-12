package codex

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/usage"
)

func TestRawFixtureStoresExactArtifactAndLinksFactsWithoutContent(t *testing.T) {
	root := filepath.Join(testdataRoot(t), "raw")
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "empty"))
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{root}
	batches, candidates := discoverAndScan(t, New(), settings, nil)
	batch, candidate := batches[0], candidates[0]
	wantContent, err := os.ReadFile(candidate.Path)
	if err != nil {
		t.Fatal(err)
	}
	assertRawArtifact(t, batch, wantContent)
	assertRawLinks(t, batch)
	structured, err := json.Marshal(struct {
		Sessions     []usage.Session
		Requests     []usage.LogicalRequest
		Events       []usage.Event
		Observations []usage.Observation
	}{batch.Sessions, batch.Requests, batch.Events, batch.Observations})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(structured, []byte("PROMPT_SECRET")) || bytes.Contains(structured, []byte("TOOL_SECRET")) {
		t.Fatalf("structured facts leaked transcript content: %s", structured)
	}
}

func assertRawArtifact(t *testing.T, batch usage.IngestBatch, want []byte) {
	t.Helper()
	if len(batch.Artifacts) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(batch.Artifacts))
	}
	artifact := batch.Artifacts[0]
	if !bytes.Equal(artifact.Content, want) || artifact.SizeBytes != int64(len(want)) {
		t.Fatalf("artifact content/size mismatch: %d/%d", len(artifact.Content), artifact.SizeBytes)
	}
	if artifact.ID != usage.ComputeArtifactID(want) {
		t.Fatalf("artifact ID = %q, want content hash", artifact.ID)
	}
}

func assertRawLinks(t *testing.T, batch usage.IngestBatch) {
	t.Helper()
	want := len(batch.Requests) + 1
	if len(batch.Observations) != want || len(batch.Events) != want {
		t.Fatalf("raw links observations/events = %d/%d, want %d/%d", len(batch.Observations), len(batch.Events), want, want)
	}
	artifactID := batch.Artifacts[0].ID
	for _, item := range batch.Observations {
		if item.Kind != "raw_jsonl" || item.ArtifactID != artifactID {
			t.Fatalf("observation link = %#v", item)
		}
	}
	for _, item := range batch.Events {
		if item.Type != "raw_jsonl" || item.ArtifactID != artifactID {
			t.Fatalf("event link = %#v", item)
		}
	}
}
