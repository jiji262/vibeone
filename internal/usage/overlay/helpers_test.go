package overlay

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestManager(t *testing.T, writer AtomicWriteFunc) (*Manager, Paths) {
	t.Helper()
	root := t.TempDir()
	paths := Paths{
		ClaudeSettings: filepath.Join(root, "claude", "settings.json"),
		ClaudeManifest: filepath.Join(root, "state", "claude.json"),
		ClaudeLock:     filepath.Join(root, "state", "claude.lock"),
		CodexConfig:    filepath.Join(root, "codex", "config.toml"),
		CodexManifest:  filepath.Join(root, "state", "codex.json"),
		CodexLock:      filepath.Join(root, "state", "codex.lock"),
	}
	return newManagerForPaths(t, paths, writer), paths
}

func newManagerForPaths(t *testing.T, paths Paths, writer AtomicWriteFunc) *Manager {
	t.Helper()
	rawRoot := filepath.Join(filepath.Dir(paths.ClaudeLock), "raw")
	manager, err := NewManager(paths, Options{
		SourceTokens:   testSourceTokens(),
		RawBodyRoot:    rawRoot,
		AtomicWrite:    writer,
		allowTestPaths: true,
	})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	return manager
}

func testSourceTokens() map[Source]string {
	return map[Source]string{Claude: testClaudeToken, Codex: testToken}
}

func mustEnable(t *testing.T, manager *Manager, source Source) {
	t.Helper()
	if err := manager.Enable(source); err != nil {
		t.Fatalf("enable %s: %v", source, err)
	}
}

func setClaudeEnv(key, value string) Mutation {
	return func(current []byte) ([]byte, error) {
		var settings map[string]any
		if err := json.Unmarshal(current, &settings); err != nil {
			return nil, err
		}
		env, _ := settings["env"].(map[string]any)
		if env == nil {
			env = map[string]any{}
		}
		env[key] = value
		settings["env"] = env
		return json.MarshalIndent(settings, "", "  ")
	}
}

func appendBytes(suffix string) Mutation {
	return func(current []byte) ([]byte, error) {
		return append(append([]byte(nil), current...), suffix...), nil
	}
}

func assertClaudeOverlay(t *testing.T, path string) {
	t.Helper()
	assertClaudeEnv(t, path, "CLAUDE_CODE_ENABLE_TELEMETRY", "1")
	// facts-only:内容型采集 env 不注入且残留必须被清除。
	assertClaudeEnvMissing(t, path, "OTEL_LOG_RAW_API_BODIES")
}

func assertClaudeEnv(t *testing.T, path, key, expected string) {
	t.Helper()
	env := readJSONObject(t, path)["env"].(map[string]any)
	if env[key] != expected {
		t.Fatalf("env[%s] = %#v, want %q", key, env[key], expected)
	}
}

func assertClaudeEnvMissing(t *testing.T, path, key string) {
	t.Helper()
	env := readJSONObject(t, path)["env"].(map[string]any)
	if _, exists := env[key]; exists {
		t.Fatalf("env[%s] should be absent", key)
	}
}

func readJSONObject(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return value
}

func assertSingleCodexOTel(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(data), "[otel]"); count != 1 {
		t.Fatalf("[otel] count = %d:\n%s", count, data)
	}
}

func assertManifestHidesToken(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if bytes.Contains(data, []byte(testToken)) || bytes.Contains(data, []byte(testClaudeToken)) {
		t.Fatal("manifest exposed receiver token")
	}
}

func assertContainsFile(t *testing.T, path, substring string) {
	t.Helper()
	data, _ := os.ReadFile(path)
	if !bytes.Contains(data, []byte(substring)) {
		t.Fatalf("%s missing %q", path, substring)
	}
}

func assertFileBytes(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("bytes differ:\nactual: %q\nexpected: %q", actual, expected)
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
