package runtime

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/usage/overlay"
)

const productionSourceTokenBytes = 32

// ResolveProductionOverlayPaths maps the live Claude/Codex configuration files
// to CursorHub-owned per-source state and lock files.
func ResolveProductionOverlayPaths() (overlay.Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return overlay.Paths{}, fmt.Errorf("resolve user home for usage overlays: %w", err)
	}
	if strings.TrimSpace(home) == "" {
		return overlay.Paths{}, fmt.Errorf("resolve user home for usage overlays: home is empty")
	}
	home, err = filepath.Abs(filepath.Clean(home))
	if err != nil {
		return overlay.Paths{}, fmt.Errorf("resolve absolute user home: %w", err)
	}
	claudeDir, err := resolveClaudeConfigDir(home)
	if err != nil {
		return overlay.Paths{}, err
	}
	claudeState, err := appdata.UsageOverlayStatePath(string(overlay.Claude))
	if err != nil {
		return overlay.Paths{}, err
	}
	claudeLock, err := appdata.UsageOverlayLockPath(string(overlay.Claude))
	if err != nil {
		return overlay.Paths{}, err
	}
	codexState, err := appdata.UsageOverlayStatePath(string(overlay.Codex))
	if err != nil {
		return overlay.Paths{}, err
	}
	codexLock, err := appdata.UsageOverlayLockPath(string(overlay.Codex))
	if err != nil {
		return overlay.Paths{}, err
	}
	return overlay.Paths{
		ClaudeSettings: filepath.Join(claudeDir, "settings.json"),
		ClaudeManifest: claudeState,
		ClaudeLock:     claudeLock,
		CodexConfig:    filepath.Join(home, ".codex", "config.toml"),
		CodexManifest:  codexState,
		CodexLock:      codexLock,
	}, nil
}

func resolveClaudeConfigDir(home string) (string, error) {
	directory := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if directory == "" {
		return filepath.Join(home, ".claude"), nil
	}
	if directory == "~" {
		directory = home
	} else if strings.HasPrefix(directory, "~/") || strings.HasPrefix(directory, `~\`) {
		relative := strings.ReplaceAll(directory[2:], `\`, "/")
		directory = filepath.Join(home, filepath.FromSlash(relative))
	}
	absolute, err := filepath.Abs(filepath.Clean(directory))
	if err != nil {
		return "", fmt.Errorf("resolve CLAUDE_CONFIG_DIR: %w", err)
	}
	return absolute, nil
}

// NewProductionOverlayControl creates one manager for Relay, receiver, and
// OTel lifecycle consumers to share during this process lifecycle.
func NewProductionOverlayControl(sourceTokens map[overlay.Source]string) (*OverlayControl, error) {
	tokens, err := cloneProductionSourceTokens(sourceTokens)
	if err != nil {
		return nil, err
	}
	paths, err := ResolveProductionOverlayPaths()
	if err != nil {
		return nil, err
	}
	manager, err := overlay.NewManager(paths, overlay.Options{
		SourceTokens: tokens, RawBodyRoot: appdata.UsageRawRootPath(),
	})
	if err != nil {
		return nil, fmt.Errorf("create production usage overlay manager: %w", err)
	}
	control, err := NewOverlayControl(manager)
	if err != nil {
		return nil, err
	}
	control.sourceTokens = tokens
	return control, nil
}

func cloneProductionSourceTokens(tokens map[overlay.Source]string) (map[overlay.Source]string, error) {
	claude, hasClaude := tokens[overlay.Claude]
	codex, hasCodex := tokens[overlay.Codex]
	if len(tokens) != 2 || !hasClaude || !hasCodex || claude == codex ||
		!validProductionSourceToken(claude) || !validProductionSourceToken(codex) {
		return nil, fmt.Errorf("distinct Claude and Codex OTLP source tokens are required")
	}
	return map[overlay.Source]string{overlay.Claude: claude, overlay.Codex: codex}, nil
}

func validProductionSourceToken(token string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(decoded) == productionSourceTokenBytes &&
		base64.RawURLEncoding.EncodeToString(decoded) == token
}
