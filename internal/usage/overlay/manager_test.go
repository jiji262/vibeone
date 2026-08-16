package overlay

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	testClaudeToken = "claude-local-secret-token"
	testToken       = "codex-local-secret-token"
)

func TestOriginalOverlayTakeoverRestoreDisableIsByteExact(t *testing.T) {
	t.Run("claude", testClaudeRoundTrip)
	t.Run("codex", testCodexRoundTrip)
}

func testClaudeRoundTrip(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("{\n  \"env\": {\"KEEP\": \"yes\"},\n  \"hooks\": {\"PostToolUse\": []}\n}\n")
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	assertClaudeOverlay(t, paths.ClaudeSettings)
	assertManifestHidesToken(t, paths.ClaudeManifest)
	if err := manager.Compose(Claude, setClaudeEnv("ANTHROPIC_BASE_URL", "http://relay")); err != nil {
		t.Fatalf("compose takeover: %v", err)
	}
	assertClaudeEnv(t, paths.ClaudeSettings, "ANTHROPIC_BASE_URL", "http://relay")
	if err := manager.Compose(Claude, func([]byte) ([]byte, error) { return original, nil }); err != nil {
		t.Fatalf("restore takeover: %v", err)
	}
	assertClaudeOverlay(t, paths.ClaudeSettings)
	assertClaudeEnvMissing(t, paths.ClaudeSettings, "ANTHROPIC_BASE_URL")
	if err := manager.Disable(Claude); err != nil {
		t.Fatalf("disable: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}

func testCodexRoundTrip(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("# user comment\nmodel = \"gpt\"\n\n[otel]\n# keep original exporter\nenvironment = \"prod\"\nexporter = \"none\"\n\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	assertSingleCodexOTel(t, paths.CodexConfig)
	assertContainsFile(t, paths.CodexConfig, "[projects.\"/work\"]")
	assertManifestHidesToken(t, paths.CodexManifest)
	if err := manager.Compose(Codex, appendBytes("\n[model_providers.relay]\nname = \"CursorHub\"\n")); err != nil {
		t.Fatalf("compose takeover: %v", err)
	}
	assertContainsFile(t, paths.CodexConfig, "[model_providers.relay]")
	if err := manager.Compose(Codex, func([]byte) ([]byte, error) { return original, nil }); err != nil {
		t.Fatalf("restore takeover: %v", err)
	}
	assertSingleCodexOTel(t, paths.CodexConfig)
	if err := manager.Disable(Codex); err != nil {
		t.Fatalf("disable: %v", err)
	}
	assertFileBytes(t, paths.CodexConfig, original)
}

func TestClaudeOverlayOwnsEnhancedTelemetryAndAbsoluteRawRoot(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"UNKNOWN":"kept"},"statusLine":{"type":"command"}}`))
	mustEnable(t, manager, Claude)

	settings := readJSONObject(t, paths.ClaudeSettings)
	env := settings["env"].(map[string]any)
	want := map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":        "1",
		"CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": "1",
		"OTEL_METRICS_EXPORTER":               "otlp",
		"OTEL_LOGS_EXPORTER":                  "otlp",
		"OTEL_TRACES_EXPORTER":                "otlp",
		"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL": "http/protobuf",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":    "http/protobuf",
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL":  "http/protobuf",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "http://127.0.0.1:18082/v1/metrics",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":    "http://127.0.0.1:18082/v1/logs",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":  "http://127.0.0.1:18082/v1/traces",
		"OTEL_EXPORTER_OTLP_METRICS_HEADERS":  "X-CursorHub-Usage-Token=" + testClaudeToken,
		"OTEL_EXPORTER_OTLP_LOGS_HEADERS":     "X-CursorHub-Usage-Token=" + testClaudeToken,
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS":   "X-CursorHub-Usage-Token=" + testClaudeToken,
		"OTEL_LOG_TOOL_DETAILS":               "1",
	}
	for key, expected := range want {
		if env[key] != expected {
			t.Fatalf("env[%s] = %#v, want %q", key, env[key], expected)
		}
	}
	if env["UNKNOWN"] != "kept" || settings["statusLine"] == nil {
		t.Fatal("unknown Claude settings were not preserved")
	}
	if env["OTEL_EXPORTER_OTLP_HEADERS"] != "X-CursorHub-Usage-Token="+testClaudeToken {
		t.Fatal("local receiver token header missing")
	}
	// facts-only:内容型采集 env 一律不注入,存量残留也要被 apply 清掉。
	for _, key := range []string{"OTEL_LOG_ASSISTANT_RESPONSES", "OTEL_LOG_USER_PROMPTS", "OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_RAW_API_BODIES"} {
		if _, exists := env[key]; exists {
			t.Fatalf("Claude overlay contains content-capture env %s", key)
		}
	}
}

// 老版本注入过的内容型 env(prompt 原文/工具内容/完整 API body)必须在 apply 时
// 被清除,否则升级后 Claude Code 仍按残留配置往本机落原文——raw-bodies 曾因此
// 积到 11GB。
func TestClaudeOverlayRemovesLegacyContentCaptureEnv(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{
		"OTEL_LOG_USER_PROMPTS":"1",
		"OTEL_LOG_TOOL_CONTENT":"1",
		"OTEL_LOG_RAW_API_BODIES":"file:/tmp/legacy-raw-bodies",
		"UNKNOWN":"kept"}}`))
	mustEnable(t, manager, Claude)

	settings := readJSONObject(t, paths.ClaudeSettings)
	env := settings["env"].(map[string]any)
	for _, key := range []string{"OTEL_LOG_USER_PROMPTS", "OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_RAW_API_BODIES"} {
		if _, exists := env[key]; exists {
			t.Fatalf("legacy env %s survived apply", key)
		}
	}
	if env["UNKNOWN"] != "kept" || env["OTEL_LOG_TOOL_DETAILS"] != "1" {
		t.Fatalf("apply mangled unrelated env: %#v", env)
	}
}

func TestCodexOverlayPreservesCommentsAndUnknownTablesWithoutDuplicateOTel(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("# header\nmodel = \"gpt\" # inline\n\n[otel]\nenvironment = \"old\"\n\n[unknown]\nvalue = { nested = [1, 2] } # keep\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)

	data, _ := os.ReadFile(paths.CodexConfig)
	text := string(data)
	for _, preserved := range []string{"# header", `model = "gpt" # inline`, "[unknown]", "# keep"} {
		if !strings.Contains(text, preserved) {
			t.Fatalf("missing preserved text %q in:\n%s", preserved, text)
		}
	}
	assertSingleCodexOTel(t, paths.CodexConfig)
	for _, owned := range []string{"log_user_prompt = true", "exporter = { otlp-http",
		"trace_exporter = { otlp-http", "metrics_exporter = { otlp-http"} {
		if !strings.Contains(text, owned) {
			t.Fatalf("missing %q in:\n%s", owned, text)
		}
	}
	if !strings.Contains(text, `environment = "old"`) {
		t.Fatalf("unowned Codex OTel field was removed:\n%s", text)
	}
}

func TestCodexOverlayMatchesReceiverGolden(t *testing.T) {
	options := Options{SourceTokens: map[Source]string{Claude: strings.Repeat("B", 43), Codex: strings.Repeat("A", 43)}, Endpoint: defaultEndpoint}
	want := "[otel]\n" +
		"exporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/logs\", protocol = \"binary\", headers = { \"X-CursorHub-Usage-Token\" = \"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\" } } }\n" +
		"trace_exporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/traces\", protocol = \"binary\", headers = { \"X-CursorHub-Usage-Token\" = \"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\" } } }\n" +
		"metrics_exporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/metrics\", protocol = \"binary\", headers = { \"X-CursorHub-Usage-Token\" = \"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\" } } }\n" +
		"log_user_prompt = true\n"
	if got := string(codexOverlayTable(options)); got != want {
		t.Fatalf("Codex overlay:\n%s\nwant:\n%s", got, want)
	}
}

func TestNewManagerRejectsNonLoopbackEndpointWithToken(t *testing.T) {
	_, paths := newTestManager(t, nil)
	_, err := NewManager(paths, Options{
		Endpoint:       "https://collector.example.test",
		SourceTokens:   testSourceTokens(),
		RawBodyRoot:    filepath.Join(filepath.Dir(paths.ClaudeLock), "raw"),
		allowTestPaths: true,
	})
	if err == nil {
		t.Fatal("non-loopback endpoint accepted with production token")
	}
}

func TestInvalidJSONAndTOMLPerformZeroWrites(t *testing.T) {
	var writes atomic.Int32
	writer := func(path string, data []byte) error {
		writes.Add(1)
		return AtomicWrite(path, data)
	}
	manager, paths := newTestManager(t, writer)

	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":`))
	if err := manager.Enable(Claude); err == nil {
		t.Fatal("invalid JSON should fail")
	}
	writeTestFile(t, paths.CodexConfig, []byte("[otel\nexporter = { broken\n"))
	if err := manager.Enable(Codex); err == nil {
		t.Fatal("invalid TOML should fail")
	}
	if writes.Load() != 0 {
		t.Fatalf("invalid configs caused %d writes", writes.Load())
	}
}

func TestConcurrentManagersSerializeWithoutLostUpdate(t *testing.T) {
	managerA, paths := newTestManager(t, nil)
	managerB := newManagerForPaths(t, paths, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	mustEnable(t, managerA, Claude)

	var wait sync.WaitGroup
	wait.Add(2)
	for _, operation := range []Mutation{
		setClaudeEnv("EXTERNAL_A", "one"),
		setClaudeEnv("EXTERNAL_B", "two"),
	} {
		operation := operation
		go func() {
			defer wait.Done()
			if err := managerB.Compose(Claude, operation); err != nil {
				t.Errorf("compose: %v", err)
			}
		}()
	}
	wait.Wait()
	assertClaudeEnv(t, paths.ClaudeSettings, "EXTERNAL_A", "one")
	assertClaudeEnv(t, paths.ClaudeSettings, "EXTERNAL_B", "two")
}

func TestSourceEnableDisableIsIndependent(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	claudeOriginal := []byte(`{"env":{"C":"1"}}`)
	codexOriginal := []byte("model = \"gpt\"\n")
	writeTestFile(t, paths.ClaudeSettings, claudeOriginal)
	writeTestFile(t, paths.CodexConfig, codexOriginal)
	mustEnable(t, manager, Claude)
	mustEnable(t, manager, Codex)

	if err := manager.Disable(Claude); err != nil {
		t.Fatalf("disable Claude: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, claudeOriginal)
	assertSingleCodexOTel(t, paths.CodexConfig)
	if err := manager.Disable(Codex); err != nil {
		t.Fatalf("disable Codex: %v", err)
	}
	assertFileBytes(t, paths.CodexConfig, codexOriginal)
}

func TestDisablePreservesActiveRelayTakeover(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
		mustEnable(t, manager, Claude)
		if err := manager.Compose(Claude, setClaudeEnv("ANTHROPIC_BASE_URL", "http://relay")); err != nil {
			t.Fatal(err)
		}
		if err := manager.Disable(Claude); err != nil {
			t.Fatal(err)
		}
		assertClaudeEnv(t, paths.ClaudeSettings, "ANTHROPIC_BASE_URL", "http://relay")
		assertClaudeEnvMissing(t, paths.ClaudeSettings, "CLAUDE_CODE_ENABLE_TELEMETRY")
	})

	t.Run("codex", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
		mustEnable(t, manager, Codex)
		if err := manager.Compose(Codex, appendBytes("\n[model_providers.relay]\nname = \"CursorHub\"\n")); err != nil {
			t.Fatal(err)
		}
		if err := manager.Disable(Codex); err != nil {
			t.Fatal(err)
		}
		assertContainsFile(t, paths.CodexConfig, "[model_providers.relay]")
		data, _ := os.ReadFile(paths.CodexConfig)
		if strings.Contains(string(data), "[otel]") {
			t.Fatal("Codex OTel table remained after disable")
		}
	})
}
