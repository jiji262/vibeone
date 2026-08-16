package claude

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	usagecollector "cursor/internal/usage/collector"
)

// 跳过路径的写入契约:存量 checkpoint 里还是旧的逐行 SHA 指纹(sha256:)时,
// skip 必须回写一次以升级成聚合格式;升级完成后(agg1: 且一致)skip 零写入。
func TestSkipUpgradesLegacyWinnerDigestThenGoesWriteFree(t *testing.T) {
	instance, candidate := largeStreamingFixture(t, "skip-upgrade")
	first, _, err := instance.Scan(context.Background(), candidate, usagecollector.Cursor{})
	if err != nil || first.Checkpoint == nil {
		t.Fatalf("initial scan checkpoint/error = %#v/%v", first.Checkpoint, err)
	}

	legacy := *first.Checkpoint
	var state checkpointState
	if err := json.Unmarshal([]byte(legacy.Cursor), &state); err != nil {
		t.Fatal(err)
	}
	state.WinnerDigest = "sha256:legacy-per-row-digest"
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Cursor = string(encoded)

	upgraded, report, err := instance.Scan(context.Background(), candidate, legacy)
	if err != nil || report.Skipped != 1 {
		t.Fatalf("legacy skip = %#v/%v", report, err)
	}
	if upgraded.Checkpoint == nil {
		t.Fatal("legacy-format skip must write back the upgraded checkpoint")
	}
	var upgradedState checkpointState
	if err := json.Unmarshal([]byte(upgraded.Checkpoint.Cursor), &upgradedState); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(upgradedState.WinnerDigest, "agg1:") {
		t.Fatalf("winner digest = %q, want agg1: prefix", upgradedState.WinnerDigest)
	}

	clean, report, err := instance.Scan(context.Background(), candidate, *upgraded.Checkpoint)
	if err != nil || report.Skipped != 1 || clean.Checkpoint != nil {
		t.Fatalf("post-upgrade skip = %#v/%#v/%v, want write-free", clean.Checkpoint, report, err)
	}
}
