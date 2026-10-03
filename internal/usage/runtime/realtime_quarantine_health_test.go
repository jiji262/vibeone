package runtime

import (
	"testing"
	"time"

	"cursor/internal/usage"
)

// 三个数值字段必须能穿过 Project 到达 AgentHealth。
func TestRuntimeHealthProjectsQuarantineFields(t *testing.T) {
	health := NewRuntimeHealth()
	health.setCaptureQuarantine(2, 4096)
	moment := time.Now().UTC().Truncate(time.Millisecond)
	health.setCaptureSpoolUnavailable(moment)
	projected := health.Project(usage.AgentHealth{})
	if projected.CaptureQuarantinedGroups != 2 || projected.CaptureQuarantinedBytes != 4096 {
		t.Fatalf("projected = %+v", projected)
	}
	if projected.CaptureSpoolUnavailableSince != moment.UnixMilli() {
		t.Fatalf("unavailable since = %d, want %d", projected.CaptureSpoolUnavailableSince, moment.UnixMilli())
	}
	health.clearCaptureSpoolUnavailable()
	if health.Project(usage.AgentHealth{}).CaptureSpoolUnavailableSince != 0 {
		t.Fatal("clear must reset the unavailable timestamp")
	}
}
