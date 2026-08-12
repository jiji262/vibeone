package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

func discoverAndScan(t *testing.T, c *Collector, settings usage.Settings, cursors map[string]collector.Cursor) ([]usage.IngestBatch, []collector.Candidate) {
	t.Helper()
	candidates, err := c.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	batches := make([]usage.IngestBatch, 0, len(candidates))
	selected := make([]collector.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		prepared, err := c.PrepareScan(context.Background(), candidate)
		if err != nil {
			t.Fatal(err)
		}
		batch, _, err := c.Scan(context.Background(), prepared, cursors[prepared.Scope])
		if err != nil {
			t.Fatal(err)
		}
		if batch.Status == usage.CollectStatusSkipped {
			continue
		}
		if err := usage.ValidateIngestBatch(batch); err != nil {
			t.Fatalf("invalid ingest batch for %s: %v", prepared.Path, err)
		}
		batches = append(batches, batch)
		selected = append(selected, prepared)
	}
	return batches, selected
}

func summarizeBatches(batches []usage.IngestBatch) []goldenSession {
	parentNative := map[string]string{}
	requests := map[string]int{}
	for _, batch := range batches {
		for _, session := range batch.Sessions {
			parentNative[session.ID] = session.NativeID
		}
		for _, request := range batch.Requests {
			requests[request.SessionID]++
		}
	}
	var result []goldenSession
	for _, batch := range batches {
		for _, session := range batch.Sessions {
			result = append(result, goldenSession{
				NativeID: session.NativeID, ParentNativeID: parentNative[session.ParentID], Project: session.Project,
				Requests: requests[session.ID], InputNonCached: value(session.TokenUsage.InputNonCached),
				InputCacheRead: value(session.TokenUsage.InputCacheRead), OutputNonReasoning: value(session.TokenUsage.OutputNonReasoning),
				OutputReasoning: value(session.TokenUsage.OutputReasoning),
			})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].NativeID < result[j].NativeID })
	return result
}

func assertUsage(t *testing.T, got usage.TokenUsage, input, cache, output, reasoning int64) {
	t.Helper()
	if value(got.InputNonCached) != input || value(got.InputCacheRead) != cache ||
		value(got.OutputNonReasoning) != output || value(got.OutputReasoning) != reasoning {
		t.Fatalf("usage = %d/%d/%d/%d, want %d/%d/%d/%d", value(got.InputNonCached),
			value(got.InputCacheRead), value(got.OutputNonReasoning), value(got.OutputReasoning),
			input, cache, output, reasoning)
	}
}

func onlySession(t *testing.T, batches []usage.IngestBatch) usage.Session {
	t.Helper()
	if len(batches) != 1 || len(batches[0].Sessions) != 1 {
		t.Fatalf("batches = %#v", batches)
	}
	return batches[0].Sessions[0]
}

func testdataRoot(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "testdata", "codex"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func writeHomeSession(t *testing.T, content string) (string, string) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "2026", "08", "09", "rollout-test.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func appendFile(t *testing.T, path, content string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func baseRollout(id string) string {
	return baseMeta(id) + "\n" + turnAndUsage("2026-08-09T04:00:01Z", 10, 2, 1)
}

func baseMeta(id string) string {
	return `{"timestamp":"2026-08-09T04:00:00Z","type":"session_meta","payload":{"id":"` + id + `","timestamp":"2026-08-09T04:00:00Z","cwd":"/workspace/test"}}`
}

func turnAndUsage(at string, input, output, total int) string {
	return `{"timestamp":"` + at + `","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n" +
		`{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(input) + `,"output_tokens":` + itoa(output) + `,"total_tokens":` + itoa(total) + `},"last_token_usage":{"input_tokens":` + itoa(input) + `,"output_tokens":` + itoa(output) + `},"model":"gpt-5.6"}}}` + "\n"
}

func cumulativeLine(at string, input, cached, output, reasoning int) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + itoa(input) + `,"cached_input_tokens":` + itoa(cached) + `,"output_tokens":` + itoa(output) + `,"reasoning_output_tokens":` + itoa(reasoning) + `}}}}`
}

func value(item *int64) int64 {
	if item == nil {
		return 0
	}
	return *item
}
func encoded(value any) string               { data, _ := json.Marshal(value); return string(data) }
func containsPath(path, element string) bool { return filepath.Base(filepath.Dir(path)) == element }
func itoa(value int) string                  { return strconv.Itoa(value) }
func itoa64(value int64) string              { return strconv.FormatInt(value, 10) }
