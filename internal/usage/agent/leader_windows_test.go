//go:build windows

package agent

import (
	"strings"
	"testing"
)

func TestLeaderMutexSpansAllSessions(t *testing.T) {
	name := leaderMutexName("S-1-5-21-1234", `C:\Users\me\.cursorhub\data\usage\usage-agent.lock`)
	if !strings.HasPrefix(name, `Global\CursorHub-UsageAgent-`) {
		t.Fatalf("mutex name = %q", name)
	}
}

func TestWindowsSecurityDescriptorsRestrictToUserAndSystem(t *testing.T) {
	sid := "S-1-5-21-1234"
	if got := currentUserSDDL(sid); got != "D:P(A;;GA;;;"+sid+")" {
		t.Fatalf("pipe/mutex SDDL = %q", got)
	}
	wantTask := "D:P(A;;GA;;;SY)(A;;GA;;;" + sid + ")"
	if got := windowsTaskSDDL(sid); got != wantTask {
		t.Fatalf("task SDDL = %q", got)
	}
}
