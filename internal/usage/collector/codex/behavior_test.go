package codex

import (
	"path/filepath"
	"testing"

	"cursor/internal/usage"
)

func TestTokenUsageWithoutTurnGroupStaysSessionOnly(t *testing.T) {
	content := baseMeta("session-only") + "\n" +
		`{"timestamp":"2026-08-09T08:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":9,"output_tokens":3}}}}` + "\n"
	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if len(batches[0].Requests) != 0 {
		t.Fatalf("session-only requests = %d, want 0", len(batches[0].Requests))
	}
	session := onlySession(t, batches)
	if session.CaptureLevel != usage.CaptureLevelSessionOnly {
		t.Fatalf("capture level = %q", session.CaptureLevel)
	}
	assertUsage(t, session.TokenUsage, 9, 0, 3, 0)
}

func TestValidSessionWithCorruptTailIsPartial(t *testing.T) {
	home, _ := writeHomeSession(t, baseRollout("corrupt-session")+"{corrupt}\n")
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if batches[0].Status != usage.CollectStatusPartial || batches[0].Checkpoint != nil {
		t.Fatalf("corrupt tail batch = %#v", batches[0])
	}
	if len(batches[0].Sessions) != 1 || len(batches[0].Requests) != 1 {
		t.Fatalf("valid prefix facts = %d/%d", len(batches[0].Sessions), len(batches[0].Requests))
	}
}

func TestFixtureExtractsDeviceTerminalAndWindowsProject(t *testing.T) {
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "empty"))
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Roots = []string{filepath.Join(testdataRoot(t), "fork")}
	batches, _ := discoverAndScan(t, New(), settings, nil)
	session := onlySession(t, batches)
	if session.Project != "demo" || session.Device.OS != "windows" || session.Terminal.Name != "Windows Terminal" {
		t.Fatalf("dimensions = project %q, device %#v, terminal %#v", session.Project, session.Device, session.Terminal)
	}
	if session.ParentID != usage.CanonicalSessionID(usage.SourceCodex, "parent-session") {
		t.Fatalf("parent edge = %q", session.ParentID)
	}
}

func TestSessionActiveTimeExcludesUserWait(t *testing.T) {
	content := baseMeta("active-session") + "\n" +
		`{"timestamp":"2026-08-09T04:00:10Z","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n" +
		`{"timestamp":"2026-08-09T04:00:20Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":9,"output_tokens":3}}}}` + "\n" +
		`{"timestamp":"2026-08-09T04:00:22Z","type":"response_item","payload":{"type":"message"}}` + "\n"
	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	if got := onlySession(t, batches).ActiveSeconds; got != 2 {
		t.Fatalf("active seconds = %d, want response work only", got)
	}
}
