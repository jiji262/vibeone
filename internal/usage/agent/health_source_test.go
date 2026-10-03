package agent

import (
	"encoding/json"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector/legacy"
)

// legacy 采集器的 source id 必须能穿过 agent 的严格校验。把它写死成字面量时，
// 常量一旦改名，legacy 的扫描事件会被整片静默判非法，界面上只表现为进度条不动。
func TestSanitizePersistedEventAcceptsLegacyCollectorSourceID(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"sourceId": legacy.SourceID, "status": usage.CollectStatusComplete,
		"discovered": 1, "completedCandidates": 1, "imported": 1, "deduplicated": 0, "skipped": 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sanitizePersistedEvent(PersistedEvent{
		Name: EventScanProgress, Payload: payload, CreatedAt: time.Unix(0, 0).UTC(),
	}); err != nil {
		t.Fatalf("agent 拒绝了 legacy 采集器的 source id %q: %v", legacy.SourceID, err)
	}
}
