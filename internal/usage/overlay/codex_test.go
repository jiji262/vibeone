package overlay

import (
	"os"
	"strings"
	"testing"
)

func TestCodexValidatorAcceptsRepeatedArrayTables(t *testing.T) {
	data := []byte("[[hooks]]\nname = \"one\"\n\n[[hooks]]\nname = \"two\"\n")
	if err := validateCodex(data); err != nil {
		t.Fatalf("valid repeated array table rejected: %v", err)
	}
}

func TestCodexValidatorRejectsSemanticDuplicateOTel(t *testing.T) {
	data := []byte("[otel]\nexporter = \"none\"\n\n[\"otel\"]\nenvironment = \"dev\"\n")
	if err := validateCodex(data); err == nil {
		t.Fatal("semantic duplicate [otel] should be rejected")
	}
}

func TestCodexValidatorRejectsMissingAndBareValues(t *testing.T) {
	for _, data := range []string{
		"model = # missing\n",
		"model = unquoted-text\n",
	} {
		if err := validateCodex([]byte(data)); err == nil {
			t.Fatalf("invalid TOML accepted: %q", data)
		}
	}
}

func TestCodexValidatorRejectsReviewProbes(t *testing.T) {
	probes := []string{
		"model = 1 2\n",
		"model = \"x\" trailing\n",
		"model = \"x\"\nmodel = \"y\"\n",
		"otel.log_user_prompt = false\n[otel]\nexporter = \"none\"\n",
		"[otel]\nexporter = \"none\"\n[otel.exporter]\nprotocol = \"binary\"\n",
		"a.b = 1\na.b = 2\n",
		"a = 1\n[a]\nb = 2\n",
		"value = { a = 1, a = 2 }\n",
		"value = [1 2]\n",
		"value = +0x1\n",
		"value = 2026-13-40\n",
		"value = 25:61:61\n",
		`value = "\uD800"` + "\n",
		`value = "\U00110000"` + "\n",
		"value = 9223372036854775808\n",
		"value = -9223372036854775809\n",
	}
	for _, probe := range probes {
		if err := validateCodex([]byte(probe)); err == nil {
			t.Fatalf("invalid TOML accepted: %q", probe)
		}
	}
}

func TestCodexOverlayDoesNotTreatMultilineArrayAsTableHeader(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("[otel]\ncustom = [\n  [1]\n]\n\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	if err := manager.Enable(Codex); err != nil {
		t.Fatal(err)
	}
	assertContainsFile(t, paths.CodexConfig, "custom = [\n  [1]\n]")
	assertContainsFile(t, paths.CodexConfig, "[projects.\"/work\"]")
}

func TestCodexOverlayDoesNotTreatMultilineStringAsTableHeader(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("instructions = \"\"\"\n[otel]\ncontent\n\"\"\"\nmodel = \"gpt\"\n")
	writeTestFile(t, paths.CodexConfig, original)
	if err := manager.Enable(Codex); err != nil {
		t.Fatal(err)
	}
	assertContainsFile(t, paths.CodexConfig, "instructions = \"\"\"\n[otel]\ncontent\n\"\"\"")
	data, _ := os.ReadFile(paths.CodexConfig)
	if ranges := codexOTelRanges(data); len(ranges) != 1 {
		t.Fatalf("semantic OTel range count = %d", len(ranges))
	}
}

func TestCodexValidatorAcceptsRealSyntaxFixtures(t *testing.T) {
	fixtures := []string{
		"model = \"gpt-5\"\nmodel_reasoning_effort = \"high\"\n[projects.\"/Users/me/work\"]\ntrust_level = \"trusted\"\n",
		"instructions = \"\"\"line one\nline two\"\"\"\nfeatures = [\"a\", \"b\",]\nvalue = { nested.key = \"ok\", count = 2 }\n",
		"[[hooks]]\nname = 'one'\n\n[[hooks]]\nname = 'two'\n[hooks.env]\nKEY = \"value\"\n",
		"[otel]\nexporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/logs\", protocol = \"binary\", headers = { \"X-CursorHub-Usage-Token\" = \"token\" } } }\nlog_user_prompt = true\n",
	}
	for index, fixture := range fixtures {
		if err := validateCodex([]byte(fixture)); err != nil {
			t.Fatalf("fixture %d rejected: %v\n%s", index, err, fixture)
		}
	}
}

func TestInvalidSemanticTOMLPerformsZeroWrites(t *testing.T) {
	var writes int
	manager, paths := newTestManager(t, func(path string, data []byte) error {
		writes++
		return AtomicWrite(path, data)
	})
	writeTestFile(t, paths.CodexConfig, []byte("otel.log_user_prompt = false\n[otel]\nexporter = \"none\"\n"))
	if err := manager.Enable(Codex); err == nil || !strings.Contains(err.Error(), "invalid TOML") {
		t.Fatalf("enable error = %v", err)
	}
	if writes != 0 {
		t.Fatalf("invalid TOML caused %d writes", writes)
	}
}
