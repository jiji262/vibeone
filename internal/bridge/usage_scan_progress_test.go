package bridge

import (
	"encoding/json"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector/legacy"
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

// legacy 采集器的 source id 必须能穿过 bridge 的严格校验。把它写死成字面量时，
// 常量一旦改名，legacy 的扫描进度事件会被整片静默判非法——用户只看到进度条不动。
func TestBridgeAcceptsLegacyCollectorSourceID(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"sourceId": legacy.SourceID, "status": usage.CollectStatusComplete,
		"discovered": 1, "completedCandidates": 1, "imported": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bridgeScanEvent(agent.UsageEvent{
		Name: agent.EventScanProgress, Payload: payload, Cursor: "1"}); err != nil {
		t.Fatalf("bridge 拒绝了 legacy 采集器的 source id %q: %v", legacy.SourceID, err)
	}
}

func TestBridgeForwardsPreparingPhaseAndPendingWorkAcrossStrictDecoder(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"sourceId": usage.SourceCodex, "status": usage.CollectStatusPartial,
		"discovered": 400, "completedCandidates": 0, "preparedCandidates": 120,
		"imported": 0, "deduplicated": 0, "skipped": 0,
		"pendingWork": true, "phase": "preparing",
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := bridgeScanEvent(agent.UsageEvent{
		Name: agent.EventScanProgress, Payload: payload, Cursor: "9"})
	if err != nil {
		t.Fatalf("bridge rejected preparing progress payload: %v", err)
	}
	if result.Phase != "preparing" || result.Prepared != 120 || !result.PendingWork || result.Completed != 0 || result.Total != 400 {
		t.Fatalf("unexpected preparing payload: %+v", result)
	}

	badPayload, _ := json.Marshal(map[string]any{
		"sourceId": usage.SourceCodex, "status": usage.CollectStatusPartial,
		"discovered": 10, "completedCandidates": 0, "phase": "invalid-phase",
	})
	if _, err := bridgeScanEvent(agent.UsageEvent{
		Name: agent.EventScanProgress, Payload: badPayload, Cursor: "10"}); err == nil {
		t.Fatal("bridge accepted unknown scan progress phase")
	}
}
