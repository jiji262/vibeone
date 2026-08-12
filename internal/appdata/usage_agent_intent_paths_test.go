package appdata

import (
	"path/filepath"
	"testing"
)

func TestUsageAgentIntentPathsAreDedicatedAndUnderUsageRoot(t *testing.T) {
	if got, want := UsageAgentIntentPath(), filepath.Join(UsageDataRootPath(), "agent-intent.json"); got != want {
		t.Fatalf("UsageAgentIntentPath() = %q, want %q", got, want)
	}
	if got, want := UsageAgentControlLockPath(), filepath.Join(UsageDataRootPath(), "agent-control.lock"); got != want {
		t.Fatalf("UsageAgentControlLockPath() = %q, want %q", got, want)
	}
	if UsageAgentControlLockPath() == UsageAgentLockPath() {
		t.Fatal("control transaction lock must differ from the agent leader lock")
	}
}
