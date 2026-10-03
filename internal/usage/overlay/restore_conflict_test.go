package overlay

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestDisablePreservesClaudeOwnedUserEditAndRecordsConflict(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0","KEEP":"yes"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	current, _ := os.ReadFile(paths.ClaudeSettings)
	edited, err := setClaudeEnv("OTEL_LOG_USER_PROMPTS", "user-choice")(current)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeSettings, edited)

	if err := manager.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertClaudeEnv(t, paths.ClaudeSettings, "OTEL_LOG_USER_PROMPTS", "user-choice")
	assertClaudeEnv(t, paths.ClaudeSettings, "CLAUDE_CODE_ENABLE_TELEMETRY", "0")
	assertClaudeEnvMissing(t, paths.ClaudeSettings, "OTEL_LOGS_EXPORTER")
	assertConflictState(t, paths.ClaudeManifest, "OTEL_LOG_USER_PROMPTS")
	enabled, err := manager.IsEnabled(Claude)
	if err != nil || enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
}

func TestClaudeOwnedDriftBlocksComposeWithoutOverwrite(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	mustEnable(t, manager, Claude)
	current, _ := os.ReadFile(paths.ClaudeSettings)
	edited, _ := setClaudeEnv("OTEL_LOG_USER_PROMPTS", "user-choice")(current)
	writeTestFile(t, paths.ClaudeSettings, edited)
	before, _ := os.ReadFile(paths.ClaudeSettings)
	err := manager.Compose(Claude, setClaudeEnv("ANTHROPIC_BASE_URL", "http://relay"))
	var drift *DriftError
	if !errors.As(err, &drift) {
		t.Fatalf("compose error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, before)
	if err := manager.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertClaudeEnv(t, paths.ClaudeSettings, "OTEL_LOG_USER_PROMPTS", "user-choice")
}

func TestCodexOwnedDriftBlocksComposeButUnownedFieldComposes(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := strings.Replace(string(current), "log_user_prompt = false", "log_user_prompt = \"user-choice\"", 1)
	writeTestFile(t, paths.CodexConfig, []byte(edited))
	before, _ := os.ReadFile(paths.CodexConfig)
	err := manager.Compose(Codex, appendBytes("\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n"))
	var drift *DriftError
	if !errors.As(err, &drift) {
		t.Fatalf("compose error = %v", err)
	}
	assertFileBytes(t, paths.CodexConfig, before)

	writeTestFile(t, paths.CodexConfig, current)
	withUnknown := strings.Replace(string(current), "log_user_prompt = false", "custom = \"keep\"\nlog_user_prompt = false", 1)
	writeTestFile(t, paths.CodexConfig, []byte(withUnknown))
	if err := manager.Compose(Codex, appendBytes("\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n")); err != nil {
		t.Fatal(err)
	}
	assertContainsFile(t, paths.CodexConfig, `custom = "keep"`)
	assertContainsFile(t, paths.CodexConfig, `[projects."/work"]`)
}

func TestCodexNestedOTelSurvivesRelayToggleAndDisable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n\n[otel]\n# root comment\nenvironment = \"prod\"\nexporter = \"none\"\n\n[otel.tls]\n# tls comment\nca = \"/tmp/ca.pem\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	assertContainsFile(t, paths.CodexConfig, "[otel.tls]")
	assertContainsFile(t, paths.CodexConfig, "# tls comment")
	suffix := "\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n"
	if err := manager.Compose(Codex, appendBytes(suffix)); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.CodexConfig, append(original, suffix...))
}

func TestCodexOwnedSubtableRestoresAfterUnrelatedEdit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n\n[otel]\nlog_user_prompt = false\n\n[otel.exporter]\n# exporter comment\nendpoint = \"https://collector.example\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	data, _ := os.ReadFile(paths.CodexConfig)
	if strings.Contains(string(data), "[otel.exporter]") {
		t.Fatal("owned exporter subtable conflicts with applied scalar")
	}
	suffix := "\n[other]\nvalue = \"keep\"\n"
	if err := manager.Compose(Codex, appendBytes(suffix)); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.CodexConfig, append(original, suffix...))
}

func TestDisablePreservesCodexUnownedRootFormattingEdit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n\n[otel]\nenvironment = \"prod\"\nexporter = \"none\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := bytes.Replace(current, []byte("environment = \"prod\""), []byte("environment=\"prod\" # user note"), 1)
	writeTestFile(t, paths.CodexConfig, edited)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	if !bytes.Contains(data, []byte("environment=\"prod\" # user note")) {
		t.Fatalf("unowned root formatting edit lost:\n%s", data)
	}
	if bytes.Contains(data, []byte(testToken)) || !bytes.Contains(data, []byte(`exporter = "none"`)) {
		t.Fatalf("owned fields not restored:\n%s", data)
	}
}

func TestDisablePreservesCodexUnownedDeletionAndNestedCommentBytes(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n\n[otel]\n# root comment\nenvironment = \"prod\"\nexporter = \"none\"\n\n[otel.tls]\n# tls comment\nca = \"/tmp/old.pem\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	current = bytes.Replace(current, []byte("environment = \"prod\"\n"), nil, 1)
	current = bytes.Replace(current,
		[]byte("# tls comment\nca = \"/tmp/old.pem\""),
		[]byte("# tls comment edited byte-for-byte\nca=\"/tmp/new.pem\" # keep spacing"), 1)
	writeTestFile(t, paths.CodexConfig, current)

	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	if bytes.Contains(data, []byte(`environment = "prod"`)) {
		t.Fatalf("deleted unowned field was restored:\n%s", data)
	}
	nested := []byte("# tls comment edited byte-for-byte\nca=\"/tmp/new.pem\" # keep spacing")
	if !bytes.Contains(data, nested) {
		t.Fatalf("nested comment bytes changed:\n%s", data)
	}
	if !bytes.Contains(data, []byte(`exporter = "none"`)) || bytes.Contains(data, []byte(testToken)) {
		t.Fatalf("owned exporter was not restored:\n%s", data)
	}
}

func TestDisablePreservesEditedRepeatedCodexOTelArraySection(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n\n[otel]\nexporter = \"none\"\n\n[[otel.resource]]\n# first\nname = \"one\"\n\n[[otel.resource]]\n# second\nname = \"two\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	current = bytes.Replace(current, []byte("# first\nname = \"one\""), []byte("# first edited\nname=\"changed\""), 1)
	writeTestFile(t, paths.CodexConfig, current)

	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	if !bytes.Contains(data, []byte("# first edited\nname=\"changed\"")) {
		t.Fatalf("edited repeated OTel array section was lost:\n%s", data)
	}
	if !bytes.Contains(data, []byte("# second\nname = \"two\"")) {
		t.Fatalf("unchanged repeated OTel array section changed:\n%s", data)
	}
}

func TestDisablePreservesInterleavedCodexSectionOrderAndComments(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("[otel]\nexporter = \"none\"\n\n[other]\nvalue = \"old\"\n\n# tls stays attached\n[otel.tls]\nca = \"/tmp/ca.pem\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	current = bytes.Replace(current, []byte(`value = "old"`), []byte(`value="new" # exact edit`), 1)
	writeTestFile(t, paths.CodexConfig, current)

	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	other := bytes.Index(data, []byte("[other]"))
	tlsComment := bytes.Index(data, []byte("# tls stays attached\n[otel.tls]"))
	if other < 0 || tlsComment < other || !bytes.Contains(data, []byte(`value="new" # exact edit`)) {
		t.Fatalf("interleaved section order/comment changed:\n%s", data)
	}
}

func TestDisablePreservesCodexOwnedUserEditAndRemovesUnchangedOverlay(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := strings.Replace(string(current), "log_user_prompt = false", "log_user_prompt = \"user-choice\"", 1)
	writeTestFile(t, paths.CodexConfig, []byte(edited))

	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(paths.CodexConfig)
	text := string(data)
	if !strings.Contains(text, `log_user_prompt = "user-choice"`) {
		t.Fatalf("user edit missing:\n%s", text)
	}
	if strings.Contains(text, "exporter =") || strings.Contains(text, testToken) {
		t.Fatalf("unchanged overlay remained:\n%s", text)
	}
	assertConflictState(t, paths.CodexManifest, "otel.log_user_prompt")
}

func TestDisableTreatsCodexOwnedFormattingAsSameAppliedValue(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("model = \"gpt\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	reformatted := strings.Replace(string(current), "exporter = { otlp-http", "exporter={otlp-http", 1)
	writeTestFile(t, paths.CodexConfig, []byte(reformatted))
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.CodexConfig, original)
}

func assertConflictState(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conflict state: %v", err)
	}
	var state manifest
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("decode conflict state: %v", err)
	}
	if state.Active || !containsString(state.Conflicts, expected) {
		t.Fatalf("conflict state = %+v", state)
	}
	if len(state.OriginalBytes) != 0 || strings.Contains(string(data), testToken) || strings.Contains(string(data), testClaudeToken) {
		t.Fatal("inactive conflict state retained sensitive overlay material")
	}
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
