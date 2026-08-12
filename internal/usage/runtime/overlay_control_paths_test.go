package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage/overlay"
)

func TestResolveProductionOverlayPathsUsesRealToolAndAppdataPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, "ignored-codex-home"))

	paths, err := ResolveProductionOverlayPaths()
	if err != nil {
		t.Fatal(err)
	}
	claudeState, _ := appdata.UsageOverlayStatePath(string(overlay.Claude))
	claudeLock, _ := appdata.UsageOverlayLockPath(string(overlay.Claude))
	codexState, _ := appdata.UsageOverlayStatePath(string(overlay.Codex))
	codexLock, _ := appdata.UsageOverlayLockPath(string(overlay.Codex))
	want := overlay.Paths{
		ClaudeSettings: filepath.Join(home, ".claude", "settings.json"),
		ClaudeManifest: claudeState,
		ClaudeLock:     claudeLock,
		CodexConfig:    filepath.Join(home, ".codex", "config.toml"),
		CodexManifest:  codexState,
		CodexLock:      codexLock,
	}
	if paths != want {
		t.Fatalf("paths = %#v, want %#v", paths, want)
	}
}

func TestResolveProductionOverlayPathsHonorsClaudeConfigDir(t *testing.T) {
	home, configured := t.TempDir(), filepath.Join(t.TempDir(), "claude-profile")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", configured)

	paths, err := ResolveProductionOverlayPaths()
	if err != nil {
		t.Fatal(err)
	}
	if paths.ClaudeSettings != filepath.Join(configured, "settings.json") {
		t.Fatalf("ClaudeSettings = %q", paths.ClaudeSettings)
	}
	if paths.CodexConfig != filepath.Join(home, ".codex", "config.toml") {
		t.Fatalf("CodexConfig = %q", paths.CodexConfig)
	}
}

func TestResolveClaudeConfigDirExpandsPortableHomePrefixes(t *testing.T) {
	home := t.TempDir()
	for _, configured := range []string{"~/claude-profile", `~\claude-profile`} {
		t.Setenv("CLAUDE_CONFIG_DIR", configured)
		resolved, err := resolveClaudeConfigDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(home, "claude-profile"); resolved != want {
			t.Fatalf("CLAUDE_CONFIG_DIR %q resolved to %q, want %q", configured, resolved, want)
		}
	}
}

func TestNewProductionOverlayControlKeepsIndependentSourceTokens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude-profile"))
	tokens := productionSourceTokens()
	wantClaude, wantCodex := tokens[overlay.Claude], tokens[overlay.Codex]

	control, err := NewProductionOverlayControl(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if control.Manager() == nil || control.Manager() != control.Manager() {
		t.Fatal("production control did not retain one shared overlay manager")
	}
	tokens[overlay.Claude] = "mutated-input"
	exposed := control.SourceTokens()
	if exposed[overlay.Claude] != wantClaude || exposed[overlay.Codex] != wantCodex {
		t.Fatalf("SourceTokens() = %#v", exposed)
	}
	exposed[overlay.Codex] = "mutated-output"
	if control.SourceTokens()[overlay.Codex] != wantCodex {
		t.Fatal("SourceTokens returned mutable internal state")
	}
	if _, err := os.Stat(appdata.UsageOTelTokenPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("production control unexpectedly owns master token: %v", err)
	}

	if err := control.ApplyOTel(context.Background()); err != nil {
		t.Fatal(err)
	}
	paths, _ := ResolveProductionOverlayPaths()
	claude, err := os.ReadFile(paths.ClaudeSettings)
	if err != nil {
		t.Fatal(err)
	}
	codex, err := os.ReadFile(paths.CodexConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(claude), wantClaude) || strings.Contains(string(claude), wantCodex) {
		t.Fatal("Claude overlay did not receive only the Claude token")
	}
	if !strings.Contains(string(codex), wantCodex) || strings.Contains(string(codex), wantClaude) {
		t.Fatal("Codex overlay did not receive only the Codex token")
	}
}

func TestNewProductionOverlayControlRequiresExactSourceTokenSet(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	valid := productionSourceTokens()
	tests := []map[overlay.Source]string{
		nil,
		{overlay.Claude: valid[overlay.Claude]},
		{overlay.Claude: valid[overlay.Claude], overlay.Codex: valid[overlay.Claude]},
		{overlay.Claude: valid[overlay.Claude], overlay.Codex: valid[overlay.Codex], "other": strings.Repeat("E", 43)},
		{overlay.Claude: "short", overlay.Codex: valid[overlay.Codex]},
	}
	for index, tokens := range tests {
		if _, err := NewProductionOverlayControl(tokens); err == nil {
			t.Fatalf("case %d accepted tokens %#v", index, tokens)
		}
	}
}

func productionSourceTokens() map[overlay.Source]string {
	return map[overlay.Source]string{
		overlay.Claude: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32)),
		overlay.Codex:  base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32)),
	}
}
