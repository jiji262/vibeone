package client

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
)

type recordingClientOverlay struct {
	mu      sync.Mutex
	sources []overlay.Source
}

func TestClientOverlayRequiresExplicitProductionInjection(t *testing.T) {
	service := &ProxyService{}
	if _, err := service.getClientOverlayComposer(); err == nil || !strings.Contains(err.Error(), "未注入") {
		t.Fatalf("missing shared overlay composer error = %v", err)
	}
}

func (value *recordingClientOverlay) ComposeExternal(source overlay.Source, operation, _ func() error) error {
	value.mu.Lock()
	value.sources = append(value.sources, source)
	value.mu.Unlock()
	return operation()
}

func TestApplyRestoreAndLifecycleUseOneOverlayComposer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	writeLiveFile(t, filepath.Join(home, ".claude", "settings.json"), `{"env":{"KEEP":"yes"}}`)
	writeLiveFile(t, filepath.Join(home, ".codex", "auth.json"), `{"tokens":{"access_token":"secret"}}`)
	writeLiveFile(t, filepath.Join(home, ".codex", "config.toml"), "model = \"user\"\n")
	configPath, dir, store := newTestClientStore(t)
	saved := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	recorder := &recordingClientOverlay{}
	service := &ProxyService{
		configPath: configPath, logsRoot: dir, store: store,
		clientTakeoverLocks: newClientTakeoverLocks(),
	}
	AttachUsageOverlay(recorder)(service)
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}

	saved.Clients[serverconfig.ClientClaudeCode] = serverconfig.ClientBindingConfig{
		Enabled: true, PrimaryProviderID: saved.Providers[0].ID,
	}
	if _, err := store.Save(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	if err := service.applyEnabledClients(saved); err != nil {
		t.Fatal(err)
	}
	if err := service.restoreCapturedClients(saved, restoreCauseStop); err != nil {
		t.Fatal(err)
	}
	if service.clientOverlayState.composer != recorder {
		t.Fatal("client service did not retain the exact injected overlay composer")
	}
	if got := recorder.sources; len(got) != 4 {
		t.Fatalf("overlay composer sources = %v, want four Claude mutations", got)
	} else {
		for _, source := range got {
			if source != overlay.Claude {
				t.Fatalf("unexpected overlay source %q", source)
			}
		}
	}
}

func TestClaudeUsageAndTakeoverFourStatesRestoreBytes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeDir := filepath.Join(home, "custom-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	path := filepath.Join(claudeDir, "settings.json")
	original := []byte("{\n \"env\": {\"KEEP\":\"yes\"}, \"hooks\": {}\n}\n")
	writeLiveFile(t, path, string(original))
	configPath, dir, store := newTestClientStore(t)
	saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	manager := mustClientOverlayManager(t)
	service := &ProxyService{configPath: configPath, logsRoot: dir, store: store,
		clientTakeoverLocks: newClientTakeoverLocks(), clientOverlayState: clientOverlayState{composer: manager}}

	if err := manager.Enable(overlay.Claude); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, path, "CLAUDE_CODE_ENABLE_TELEMETRY", "KEEP")
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, path, "CLAUDE_CODE_ENABLE_TELEMETRY", "ANTHROPIC_BASE_URL")
	if err := manager.Disable(overlay.Claude); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, path, "ANTHROPIC_BASE_URL")
	assertNotContains(t, path, "CLAUDE_CODE_ENABLE_TELEMETRY")
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	assertFileEqual(t, path, original)
}

func TestClaudeUsageTakeoverPreservesThirdPartyEdit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	path := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, path, `{"env":{"KEEP":"yes"},"hooks":{}}`)
	configPath, dir, store := newTestClientStore(t)
	saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	manager := mustClientOverlayManager(t)
	service := &ProxyService{configPath: configPath, logsRoot: dir, store: store,
		clientTakeoverLocks: newClientTakeoverLocks(), clientOverlayState: clientOverlayState{composer: manager}}
	if err := manager.Enable(overlay.Claude); err != nil {
		t.Fatal(err)
	}
	current, _ := os.ReadFile(path)
	edited := bytes.Replace(current, []byte(`"hooks": {}`), []byte(`"hooks":{"external":true}`), 1)
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(overlay.Claude); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, path, "external", "KEEP")
	assertNotContains(t, path, "CLAUDE_CODE_ENABLE_TELEMETRY")
	assertNotContains(t, path, "ANTHROPIC_BASE_URL")
}

func TestCodexUsageAndTakeoverFourStatesRestoreOAuthAndBytes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	authPath := filepath.Join(home, ".codex", "auth.json")
	configPath := filepath.Join(home, ".codex", "config.toml")
	authOriginal := []byte("{\n \"tokens\": {\"access_token\": \"oauth-secret\"}, \"auth_mode\": \"chatgpt\"\n}\n")
	configOriginal := []byte("# user\nmodel = \"gpt-user\"\n\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n")
	writeLiveFile(t, authPath, string(authOriginal))
	writeLiveFile(t, configPath, string(configOriginal))
	storePath, dir, store := newTestClientStore(t)
	saveEnabledClientConfig(t, store, serverconfig.ClientCodex, nil)
	manager := mustClientOverlayManager(t)
	service := &ProxyService{configPath: storePath, logsRoot: dir, store: store,
		clientTakeoverLocks: newClientTakeoverLocks(), clientOverlayState: clientOverlayState{composer: manager}}

	if err := manager.Enable(overlay.Codex); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, configPath, "[otel]", "gpt-user")
	if _, err := service.ApplyClientTakeover(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, configPath, "[otel]", "model_provider = \"custom\"")
	if err := manager.Disable(overlay.Codex); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, configPath, "model_provider = \"custom\"")
	assertNotContains(t, configPath, "[otel]")
	if _, err := service.RestoreClientTakeover(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	assertFileEqual(t, authPath, authOriginal)
	assertFileEqual(t, configPath, configOriginal)
}

func mustClientOverlayManager(t *testing.T) *overlay.Manager {
	t.Helper()
	claudeSettings, codexConfig, err := clientsengine.OverlayConfigPaths()
	if err != nil {
		t.Fatal(err)
	}
	master, err := otel.GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := otel.DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	claudeManifest, _ := appdata.UsageOverlayStatePath(string(overlay.Claude))
	claudeLock, _ := appdata.UsageOverlayLockPath(string(overlay.Claude))
	codexManifest, _ := appdata.UsageOverlayStatePath(string(overlay.Codex))
	codexLock, _ := appdata.UsageOverlayLockPath(string(overlay.Codex))
	manager, err := overlay.NewManager(overlay.Paths{
		ClaudeSettings: claudeSettings, ClaudeManifest: claudeManifest, ClaudeLock: claudeLock,
		CodexConfig: codexConfig, CodexManifest: codexManifest, CodexLock: codexLock,
	}, overlay.Options{SourceTokens: tokens, RawBodyRoot: appdata.UsageRawRootPath()})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func assertContainsAll(t *testing.T, path string, expected ...string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range expected {
		if !bytes.Contains(data, []byte(value)) {
			t.Fatalf("%s does not contain %q:\n%s", path, value, data)
		}
	}
}

func assertNotContains(t *testing.T, path, value string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(value)) {
		t.Fatalf("%s unexpectedly contains %q: %v\n%s", path, value, err, data)
	}
}

func assertFileEqual(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("%s bytes differ:\nactual=%q\nwant=%q", path, actual, expected)
	}
}
