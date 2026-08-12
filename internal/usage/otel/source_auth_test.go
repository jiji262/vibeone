package otel

import (
	"testing"

	"cursor/internal/usage/overlay"
)

func TestTrustedSourceTokensPreventServiceNameCrossRouting(t *testing.T) {
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: sourceSnapshot(t, "https://claude.example/v1/logs"),
		overlay.Codex:  sourceSnapshot(t, "https://codex.example/v1/logs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	appender := &recordingFanoutAppender{}
	running := startTrustedSourceReceiver(t, &recordingSink{},
		NewFanoutPlanner(combined, appender, FanoutPlannerOptions{}), &recordingDiagnosticSink{})
	postSourceLog(t, running.address, claudeSourceToken, sourceLogRequest("codex_exec"))
	exportSourceLogGRPC(t, running.address, codexSourceToken, sourceLogRequest("claude-code"))
	if len(appender.records) != 2 || appender.records[0].Endpoint != "https://claude.example/v1/logs" ||
		appender.records[1].Endpoint != "https://codex.example/v1/logs" {
		t.Fatalf("service.name crossed trusted token routing: %#v", appender.records)
	}
}

func TestReceiverRejectsDuplicateSourceTokens(t *testing.T) {
	_, err := NewReceiver(Config{
		SourceTokens: map[overlay.Source]string{overlay.Claude: "same", overlay.Codex: "same"},
		Sequencer:    &testSequencer{},
	}, &recordingSink{})
	if err == nil {
		t.Fatal("duplicate source credentials were accepted")
	}
}

func TestReceiverRequiresEveryMultiSourceToken(t *testing.T) {
	combined, err := NewSourceAwareOriginalExporterSnapshot(map[overlay.Source]OriginalExporterSnapshot{
		overlay.Claude: sourceSnapshot(t, "https://claude.example/v1/logs"),
		overlay.Codex:  sourceSnapshot(t, "https://codex.example/v1/logs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	planner := NewFanoutPlanner(combined, &recordingFanoutAppender{}, FanoutPlannerOptions{})
	for _, config := range []Config{
		{Token: testToken},
		{SourceTokens: map[overlay.Source]string{overlay.Claude: claudeSourceToken}},
	} {
		config.Sequencer = &testSequencer{}
		config.Fanout, config.Diagnostics = planner, &recordingDiagnosticSink{}
		if _, err := NewReceiver(config, &recordingSink{}); err == nil {
			t.Fatalf("incomplete multi-source credentials accepted: %#v", config.SourceTokens)
		}
	}
}

func startTrustedSourceReceiver(
	t *testing.T,
	sink *recordingSink,
	planner *FanoutPlanner,
	diagnostics FanoutDiagnosticSink,
) runningReceiver {
	return startConfiguredFanoutReceiver(t, sink, planner, diagnostics, Config{
		SourceTokens: map[overlay.Source]string{
			overlay.Claude: claudeSourceToken,
			overlay.Codex:  codexSourceToken,
		},
	})
}
