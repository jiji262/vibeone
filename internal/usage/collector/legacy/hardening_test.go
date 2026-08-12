package legacy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cursor/internal/usage"
)

func TestDiscoverRejectsSymlinkAndDirectory(t *testing.T) {
	directory := t.TempDir()
	if candidates, err := New(directory).Discover(context.Background(), usage.DefaultSettings()); err != nil || len(candidates) != 0 {
		t.Fatalf("directory candidates/error = %#v/%v", candidates, err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.Symlink(filepath.Join(t.TempDir(), "target.json"), path); err != nil {
		t.Fatal(err)
	}
	if candidates, err := New(path).Discover(context.Background(), usage.DefaultSettings()); err != nil || len(candidates) != 0 {
		t.Fatalf("symlink candidates/error = %#v/%v", candidates, err)
	}
}

func TestScanRejectsCandidateSwappedToSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	path, _ := copyFixture(t, "usage-v2.json")
	source := New(path)
	candidate := onlyCandidate(t, source)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "target.json"), path); err != nil {
		t.Fatal(err)
	}
	batch, _, err := source.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
	if err == nil || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
		t.Fatalf("swapped candidate result = %#v/%v", batch, err)
	}
}

func TestScanMakesGrowingOrMismatchedCandidatePartialWithoutCursor(t *testing.T) {
	path, _ := copyFixture(t, "usage-v2.json")
	source := New(path)
	candidate := onlyCandidate(t, source)
	if err := os.WriteFile(path, append(mustRead(t, path), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	batch, report, err := source.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
		t.Fatalf("changed candidate result = %#v/%#v/%v", batch, report, err)
	}
}

func TestScanOversizeIsPartialWithoutCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", int(maxLegacyUsageBytes+1))), 0o600); err != nil {
		t.Fatal(err)
	}
	source := New(path)
	batch, report, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
		t.Fatalf("oversize result = %#v/%#v/%v", batch, report, err)
	}
}

func TestScanRejectsMissingFieldsDuplicateKeysAndUnknownRootFields(t *testing.T) {
	cases := map[string]string{
		"null root":           `null`,
		"empty root":          `{}`,
		"null schema":         strings.Replace(validDocument(`[]`, `[]`), `"schema_version":2`, `"schema_version":null`, 1),
		"missing daily count": `{"schema_version":2,"totals":{},"daily":[{"date":"2026-08-09"}],"recent_events":[]}`,
		"duplicate date":      validDocument(`[{"date":"2026-08-09"},{"date":"2026-08-09"}]`, `[]`),
		"duplicate event":     validDocument(`[]`, `[{"event_id":"same","kind":"provider_call","at":"2026-08-09T00:00:00Z"},{"event_id":"same","kind":"provider_call","at":"2026-08-09T00:01:00Z"}]`),
		"unknown daily field": validDocument(`[{"date":"2026-08-09","extra":true}]`, `[]`),
		"unknown root":        validDocument(`[]`, `[]`)[:len(validDocument(`[]`, `[]`))-1] + `,"extra":true}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeLegacy(t, body)
			source := New(path)
			batch, report, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
			if err != nil || batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
				t.Fatalf("result = %#v/%#v/%v", batch, report, err)
			}
		})
	}
}

func TestScanPreservesUnknownEventAsExcludedObservation(t *testing.T) {
	path := writeLegacy(t, validDocument(`[]`, `[{"event_id":"event-1","kind":"new_kind","at":"2026-08-09T00:00:00Z"}]`))
	source := New(path)
	batch, _, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
	if err != nil || len(batch.Observations) != 1 || batch.Observations[0].Kind != "legacy_recent_unknown" || !batch.Observations[0].RollupExcluded {
		t.Fatalf("unknown event result = %#v/%v", batch, err)
	}
}

func TestScanCancelledContextProducesNoFacts(t *testing.T) {
	path, _ := copyFixture(t, "usage-v2.json")
	source := New(path)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	batch, _, _ := source.Scan(ctx, onlyCandidate(t, source), usage.CollectorCheckpoint{})
	if batch.Checkpoint != nil || len(batch.Artifacts) != 0 || len(batch.LegacyDaily) != 0 || len(batch.Observations) != 0 {
		t.Fatalf("cancelled batch = %#v", batch)
	}
}

func writeLegacy(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func validDocument(daily, events string) string {
	metrics := `"provider_calls":1,"turns_total":1,"valid_turns_total":1,"invalid_turns_total":0,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,"total_tokens":4`
	if daily != `[]` {
		daily = strings.ReplaceAll(daily, `"date":"2026-08-09"`, `"date":"2026-08-09",`+metrics)
	}
	return fmt.Sprintf(`{"schema_version":2,"updated_at":"2026-08-09T00:00:00Z","totals":{%s},"daily":%s,"recent_events":%s}`, metrics, daily, events)
}

func TestDailyRelationChecksRejectImpossibleValues(t *testing.T) {
	body := validDocument(`[{"date":"2026-08-09","provider_calls":1,"turns_total":3,"valid_turns_total":1,"invalid_turns_total":1,"input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_tokens":1,"total_tokens":4}]`, `[]`)
	path := writeLegacy(t, body)
	source := New(path)
	batch, _, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusPartial || batch.Checkpoint != nil {
		t.Fatalf("inconsistent daily = %#v/%v", batch, err)
	}
}

func TestScanRejectsDailyAndRecentCountsAboveLimits(t *testing.T) {
	tooManyDaily := "[" + strings.TrimSuffix(strings.Repeat("null,", maxLegacyDailyCount+1), ",") + "]"
	tooManyEvents := "[" + strings.TrimSuffix(strings.Repeat("null,", maxLegacyRecentEvents+1), ",") + "]"
	for name, body := range map[string]string{
		"daily":  validDocument(tooManyDaily, `[]`),
		"events": validDocument(`[]`, tooManyEvents),
	} {
		t.Run(name, func(t *testing.T) {
			path := writeLegacy(t, body)
			source := New(path)
			batch, report, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
			if err != nil || batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
				t.Fatalf("limit result = %#v/%#v/%v", batch, report, err)
			}
		})
	}
}

func TestScanRejectsDuplicateJSONKeysAtEveryLevel(t *testing.T) {
	cases := []string{
		validDocument(`[]`, `[]`)[:len(validDocument(`[]`, `[]`))-1] + `,"schema_version":2}`,
		strings.Replace(validDocument(`[]`, `[]`), `"provider_calls":1`, `"provider_calls":1,"provider_calls":1`, 1),
		validDocument(`[{"date":"2026-08-09","date":"2026-08-09"}]`, `[]`),
		validDocument(`[]`, `[{"event_id":"one","event_id":"one","kind":"provider_call","at":"2026-08-09T00:00:00Z"}]`),
	}
	for _, body := range cases {
		path := writeLegacy(t, body)
		source := New(path)
		batch, _, err := source.Scan(context.Background(), onlyCandidate(t, source), usage.CollectorCheckpoint{})
		if err != nil || batch.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
			t.Fatalf("duplicate key result = %#v/%v", batch, err)
		}
	}
}

func TestScanRejectsMiddleRewriteWithStableMetadata(t *testing.T) {
	events := make([]string, 0, 3000)
	for index := range 3000 {
		events = append(events, fmt.Sprintf(`{"event_id":"mid-%04d","kind":"provider_call","at":"2026-08-09T00:00:00Z"}`, index))
	}
	path := writeLegacy(t, validDocument(`[]`, "["+strings.Join(events, ",")+"]"))
	source := New(path)
	candidate := onlyCandidate(t, source)
	body := strings.Replace(string(mustRead(t, path)), `mid-1500`, `mid-x500`, 1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, candidate.ModifiedAt, candidate.ModifiedAt); err != nil {
		t.Fatal(err)
	}
	batch, report, err := source.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusPartial || report.Status != usage.CollectStatusPartial || batch.Checkpoint != nil || len(batch.Artifacts) != 0 {
		t.Fatalf("middle rewrite result = %#v/%#v/%v", batch, report, err)
	}
}

func TestDiscoverRejectsIntermediateSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires optional Windows privilege")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "usage.json")
	if err := os.WriteFile(filepath.Join(realDir, "usage.json"), []byte(validDocument(`[]`, `[]`)), 0o600); err != nil {
		t.Fatal(err)
	}
	candidates, err := New(path).Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) != 0 {
		t.Fatalf("intermediate symlink candidates/error = %#v/%v", candidates, err)
	}
}

func TestConcurrentDiscoverKeepsSnapshotForEarlierCandidate(t *testing.T) {
	path, original := copyFixture(t, "usage-v2.json")
	source := New(path)
	first := onlyCandidate(t, source)
	changed := strings.Replace(string(original), `"total_tokens": 240`, `"total_tokens": 241`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, first.ModifiedAt, first.ModifiedAt); err != nil {
		t.Fatal(err)
	}
	_ = onlyCandidate(t, source)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, first.ModifiedAt, first.ModifiedAt); err != nil {
		t.Fatal(err)
	}
	batch, _, err := source.Scan(context.Background(), first, usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("earlier candidate result = %#v/%v", batch, err)
	}
}

func TestDiscoverBDoesNotReplaceSameFingerprintSnapshotForCandidateA(t *testing.T) {
	events := make([]string, 0, 3000)
	for index := range 3000 {
		events = append(events, fmt.Sprintf(`{"event_id":"snap-%04d","kind":"provider_call","at":"2026-08-09T00:00:00Z"}`, index))
	}
	original := []byte(validDocument(`[]`, "["+strings.Join(events, ",")+"]"))
	path := writeLegacy(t, string(original))
	source := New(path)
	candidateA := onlyCandidate(t, source)
	changed := strings.Replace(string(original), `snap-1500`, `snap-x500`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, candidateA.ModifiedAt, candidateA.ModifiedAt); err != nil {
		t.Fatal(err)
	}
	_ = onlyCandidate(t, source)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, candidateA.ModifiedAt, candidateA.ModifiedAt); err != nil {
		t.Fatal(err)
	}
	batch, _, err := source.Scan(context.Background(), candidateA, usage.CollectorCheckpoint{})
	if err != nil || batch.Status != usage.CollectStatusComplete || batch.Checkpoint == nil {
		t.Fatalf("candidate A after B = %#v/%v", batch, err)
	}
}
