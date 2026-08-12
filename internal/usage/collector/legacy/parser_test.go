package legacy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	collectorpkg "cursor/internal/usage/collector"
)

func TestCollectorImportsV2DailyAndExcludedRecentObservations(t *testing.T) {
	path, original := copyFixture(t, "usage-v2.json")
	collector := New(path)
	candidate := onlyCandidate(t, collector)
	batch, report, err := collector.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	assertV2Import(t, path, original, candidate, batch, report)
}

func assertV2Import(t *testing.T, path string, original []byte, candidate collectorpkg.Candidate, batch usage.IngestBatch, report usage.CollectReport) {
	t.Helper()
	if batch.Status != usage.CollectStatusComplete || report.Status != usage.CollectStatusComplete {
		t.Fatalf("batch/report status = %q/%q", batch.Status, report.Status)
	}
	wantHash := exactSHA256(original)
	wantIdentity, err := collectorpkg.NewCandidateIdentity(SourceID, "usage-file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Identity != wantIdentity || batch.Checkpoint == nil || batch.Checkpoint.Cursor != wantHash {
		t.Fatalf("candidate/checkpoint identity/provenance = %q/%#v, want %q/%q", candidate.Identity, batch.Checkpoint, wantIdentity, wantHash)
	}
	if batch.Checkpoint.Path != path {
		t.Fatalf("checkpoint path = %q, want %q", batch.Checkpoint.Path, path)
	}
	if len(batch.LegacyDaily) != 2 {
		t.Fatalf("daily aggregates = %#v", batch.LegacyDaily)
	}
	first := batch.LegacyDaily[0]
	if first.SourceID != SourceID || first.Date != "2026-08-08" || first.Timezone != "UTC" {
		t.Fatalf("first daily aggregate = %#v", first)
	}
	if want := exactLegacyDailyID(first.Date, first.Timezone); first.ID != want {
		t.Fatalf("first daily ID = %q, want %q", first.ID, want)
	}
	if first.TokenUsage.InputNonCached == nil || *first.TokenUsage.InputNonCached != 80 || first.TokenUsage.OutputNonReasoning == nil || *first.TokenUsage.OutputNonReasoning != 25 || first.TokenUsage.InputCacheRead == nil || *first.TokenUsage.InputCacheRead != 35 || first.TokenUsage.InputCacheWrite == nil || *first.TokenUsage.InputCacheWrite != 10 || first.TotalTokens == nil || *first.TotalTokens != 150 {
		t.Fatalf("first daily tokens = %#v", first)
	}
	if len(batch.Requests) != 0 || len(batch.Attempts) != 0 {
		t.Fatalf("legacy import must not synthesize requests or attempts: %#v", batch)
	}
	if len(batch.Observations) != 2 {
		t.Fatalf("recent observations = %#v", batch.Observations)
	}
	for _, observation := range batch.Observations {
		if observation.SourceID != SourceID || !observation.RollupExcluded || observation.ArtifactID != wantHash {
			t.Fatalf("recent observation = %#v", observation)
		}
	}
	if len(batch.Artifacts) != 1 || batch.Artifacts[0].ID != wantHash || batch.Artifacts[0].SizeBytes != int64(len(original)) || batch.Artifacts[0].MediaType != "application/json" || string(batch.Artifacts[0].Content) != string(original) {
		t.Fatalf("raw JSON artifact metadata = %#v", batch.Artifacts)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(original) {
		t.Fatalf("source changed after scan: err=%v bytes=%q", err, after)
	}

}

func TestCollectorImportsSchemaV1(t *testing.T) {
	path, _ := copyFixture(t, "usage-v1.json")
	collector := New(path)
	batch, _, err := collector.Scan(context.Background(), onlyCandidate(t, collector), usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.LegacyDaily) != 1 || batch.LegacyDaily[0].Date != "2026-08-01" {
		t.Fatalf("v1 daily aggregates = %#v", batch.LegacyDaily)
	}
	if len(batch.Observations) != 1 || batch.Observations[0].Kind != "legacy_recent_provider_call" {
		t.Fatalf("v1 observations = %#v", batch.Observations)
	}
}

func TestCollectorDeduplicatesSameHashWithoutNewFacts(t *testing.T) {
	path, _ := copyFixture(t, "usage-v2.json")
	collector := New(path)
	candidate := onlyCandidate(t, collector)
	first, _, err := collector.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	second, report, err := collector.Scan(context.Background(), candidate, *first.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if second.Checkpoint != nil || len(second.LegacyDaily) != 0 || len(second.Observations) != 0 || len(second.Artifacts) != 0 {
		t.Fatalf("same hash reimported facts: %#v", second)
	}
	if report.Deduplicated != 1 || report.Imported != 0 {
		t.Fatalf("dedupe report = %#v", report)
	}
}

func TestCollectorReturnsPartialWithoutCursorForMalformedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte(`{"daily":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	collector := New(path)
	batch, report, err := collector.Scan(context.Background(), onlyCandidate(t, collector), usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil {
		t.Fatalf("malformed file result = batch:%#v report:%#v", batch, report)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("malformed file must report a warning")
	}
}

func onlyCandidate(t *testing.T, collector *Collector) collectorpkg.Candidate {
	t.Helper()
	candidates, err := collector.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %#v", candidates)
	}
	return candidates[0]
}

func copyFixture(t *testing.T, name string) (string, []byte) {
	t.Helper()
	original, err := os.ReadFile(filepath.Join("..", "..", "testdata", "legacy", name))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, original
}

func exactSHA256(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestCollectorPreservesUTCEventTime(t *testing.T) {
	path, _ := copyFixture(t, "usage-v1.json")
	collector := New(path)
	batch, _, err := collector.Scan(context.Background(), onlyCandidate(t, collector), usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := batch.Observations[0].ObservedAt, time.Date(2026, 8, 1, 5, 0, 0, 0, time.UTC); !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("observed at = %s (%s), want %s UTC", got, got.Location(), want)
	}
}

func exactLegacyDailyID(date, timezone string) string {
	sum := sha256.Sum256([]byte("legacy-daily\x00" + SourceID + "\x00" + date + "\x00" + timezone))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestCollectorImportsSchemaV1WithoutUpdatedAt(t *testing.T) {
	path, original := copyFixture(t, "usage-v1-no-updated.json")
	source := New(path)
	batch, report, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != usage.CollectStatusComplete || report.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("v1 result = %#v/%#v", batch, report)
	}
	if len(batch.LegacyDaily) != 1 || len(batch.Observations) != 1 || !batch.Observations[0].RollupExcluded || len(batch.Artifacts) != 1 || string(batch.Artifacts[0].Content) != string(original) {
		t.Fatalf("v1 facts = %#v", batch)
	}
	if want := exactSHA256(original); batch.Artifacts[0].ID != want || batch.Checkpoint.Cursor != want {
		t.Fatalf("v1 artifact/cursor = %q/%q, want %q", batch.Artifacts[0].ID, batch.Checkpoint.Cursor, want)
	}
}
