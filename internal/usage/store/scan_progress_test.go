package store

import (
	"context"
	"strings"
	"testing"

	"cursor/internal/usage"
)

func TestRecordScanProgressAppendsAPartialScanEvent(t *testing.T) {
	db := openTestStore(t)
	report := usage.CollectReport{SourceID: "claude-code", Status: usage.CollectStatusPartial,
		Discovered: 5893, Imported: 41, Deduplicated: 7, Skipped: 2}
	if err := db.RecordScanProgress(context.Background(), report); err != nil {
		t.Fatal(err)
	}
	var name, payload string
	err := db.db.QueryRow(`SELECT name, payload_json FROM usage_event_journal ORDER BY rowid DESC LIMIT 1`).
		Scan(&name, &payload)
	if err != nil {
		t.Fatal(err)
	}
	if name != "usage:scan-progress" {
		t.Fatalf("event name = %q", name)
	}
	for _, needle := range []string{`"discovered":5893`, `"imported":41`, `"sourceId":"claude-code"`} {
		if !strings.Contains(payload, needle) {
			t.Fatalf("payload %s missing %s", payload, needle)
		}
	}
}
