package bridge

import (
	"encoding/json"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
)

// The scan-progress payload crosses two strict decoders (agent
// sanitizePersistedEvent and bridgeScanEvent, both DisallowUnknownFields), so a
// new field breaks the whole event stream unless every hop declares it.
// Completed must come from CompletedCandidates — candidate units — not from
// Imported+Deduplicated+Skipped, which are fact counts and produced 16610/7110.
func TestScanProgressUsesCandidateUnitsAcrossTheStrictChain(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"sourceId": usage.SourceClaude, "status": usage.CollectStatusPartial,
		"discovered": 7110, "completedCandidates": 320,
		"imported": 16610, "deduplicated": 12, "skipped": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := bridgeScanEvent(agent.UsageEvent{
		Name: agent.EventScanProgress, Payload: payload, Cursor: "7"})
	if err != nil {
		t.Fatalf("bridge rejected the scan payload: %v", err)
	}
	if result.Completed != 320 || result.Total != 7110 {
		t.Fatalf("progress = %d/%d, want 320/7110", result.Completed, result.Total)
	}
	if result.Imported != 16610 {
		t.Fatalf("Imported lost its fact-count meaning: %d", result.Imported)
	}
	if result.Completed > result.Total {
		t.Fatalf("progress exceeds total: %d/%d", result.Completed, result.Total)
	}
}
