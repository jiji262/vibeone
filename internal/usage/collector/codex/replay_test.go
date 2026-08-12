package codex

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplayPrefixRequiresParentSuffix(t *testing.T) {
	parent := []string{"a", "b", "c", "d"}
	if got := longestReplayPrefix([]string{"c", "d", "e"}, parent); got != 2 {
		t.Fatalf("suffix replay = %d, want 2", got)
	}
	if got := longestReplayPrefix([]string{"b", "c", "x"}, parent); got != 0 {
		t.Fatalf("interior overlap = %d, want 0", got)
	}
}

func TestPartialReplayPrefixFindsSubagentInteriorCopy(t *testing.T) {
	parent := []string{"a", "b", "c", "d"}
	if got := longestPartialReplayPrefix([]string{"b", "c", "x"}, parent); got != 2 {
		t.Fatalf("partial replay = %d, want 2", got)
	}
}

func TestIndexPlacesInvalidTokenAtNextValidTimestamp(t *testing.T) {
	content := baseMeta("timestamp-session") + "\n" +
		`{"timestamp":"not-a-time","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1}}}}` + "\n" +
		`{"timestamp":"2026-08-09T04:00:03Z","type":"response_item","payload":{}}` + "\n"
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	index, err := indexSessionFile(path, int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 8, 9, 4, 0, 3, 0, time.UTC).UnixMilli()
	if len(index.TokenTimes) != 1 || index.TokenTimes[0] != want {
		t.Fatalf("token times = %v, want next valid timestamp %d", index.TokenTimes, want)
	}
}
