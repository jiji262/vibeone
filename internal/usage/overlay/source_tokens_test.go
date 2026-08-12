package overlay

import "testing"

func TestNewManagerRequiresDistinctSourceTokens(t *testing.T) {
	_, paths := newTestManager(t, nil)
	base := Options{RawBodyRoot: paths.ClaudeLock, allowTestPaths: true}
	fixtures := []map[Source]string{
		{Claude: "claude"},
		{Codex: "codex"},
		{Claude: "shared", Codex: "shared"},
	}
	for _, tokens := range fixtures {
		options := base
		options.SourceTokens = tokens
		if _, err := NewManager(paths, options); err == nil {
			t.Fatalf("invalid source tokens accepted: %#v", tokens)
		}
	}
}

func TestNewManagerClonesSourceTokens(t *testing.T) {
	_, paths := newTestManager(t, nil)
	tokens := testSourceTokens()
	manager, err := NewManager(paths, Options{
		SourceTokens: tokens, RawBodyRoot: paths.ClaudeLock, allowTestPaths: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens[Claude] = "mutated"
	tokens[Codex] = "mutated"
	if manager.options.sourceToken(Claude) != testClaudeToken || manager.options.sourceToken(Codex) != testToken {
		t.Fatalf("manager retained mutable source token map: %#v", manager.options.SourceTokens)
	}
}
