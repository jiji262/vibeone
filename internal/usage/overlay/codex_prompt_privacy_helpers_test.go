package overlay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
)

// 对抗式迁移验证的夹具与断言辅助。

type adversarialOriginal struct {
	data string
	// edited=false:慢路径恢复会把点号行挪到空行之后(与本次修复无关的既有行为),只跑未改动的流程。
	edited bool
}

var adversarialOriginals = map[string]adversarialOriginal{
	"dotted true":             {"model = \"gpt\"\notel.log_user_prompt = true\n", true},
	"dotted false":            {"model = \"gpt\"\notel.log_user_prompt = false\n", true},
	"dotted quoted spaced":    {"model = \"gpt\"\notel . \"log_user_prompt\" = true # mine\n", true},
	"dotted then table":       {"model = \"gpt\"\notel.log_user_prompt = true\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n", true},
	"dotted blank then table": {"model = \"gpt\"\notel.log_user_prompt = true\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n", false},
	"comments":                {"model = \"gpt\"\n\n[otel]\n# lead\nenvironment = \"prod\"  # env\nlog_user_prompt = true # keep\n# tail\n", true},
	"odd spacing":             {"model = \"gpt\"\n\n[ otel ]\n\tlog_user_prompt\t=\t true  \n  environment =  \"prod\"\n\n\n", true},
	"quoted key":              {"model = \"gpt\"\n\n['otel']\n\"log_user_prompt\" = false\n", true},
	"crlf":                    {"model = \"gpt\"\r\n\r\n[otel]\r\nlog_user_prompt = true\r\nenvironment = \"prod\"\r\n", true},
	"after subtable":          {"model = \"gpt\"\n\n[otel.exporter.otlp-http]\nendpoint = \"https://mine.example/v1/logs\"\nprotocol = \"json\"\n\n[otel]\nlog_user_prompt = true\n", true},
	"dotted exporter":         {"model = \"gpt\"\n\n[otel]\nexporter.otlp-http.endpoint = \"https://mine.example\"\nexporter.otlp-http.protocol = \"json\"\nlog_user_prompt = true\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n", true},
	"decoys":                  {"model = \"gpt\"\nnote = \"\"\"\nlog_user_prompt = true\n[otel]\n\"\"\"\n\n[otel]\nlog_user_prompt = false\n\n[profiles.work]\nlog_user_prompt = true\n", true},
}

type promptStep struct {
	name string
	run  func(*Manager, Paths, *fakeCodexTakeover) error
}

var promptSteps = []promptStep{
	{"enable", func(m *Manager, _ Paths, _ *fakeCodexTakeover) error { return m.Enable(Codex) }},
	{"compose", func(m *Manager, _ Paths, _ *fakeCodexTakeover) error { return m.Compose(Codex, renameCodexModel) }},
	{"takeover", func(m *Manager, p Paths, tk *fakeCodexTakeover) error { return tk.enable(m, p.CodexConfig) }},
	{"disable", func(m *Manager, _ Paths, _ *fakeCodexTakeover) error { return m.Disable(Codex) }},
}

// writeLegacyCodexState 落盘旧版本 Enable 的产物:applyCodex 的同一算法只换写入表,
// manifest 按 Enable 新建状态的同一规则计算。返回旧版本写出的 config。
func writeLegacyCodexState(t *testing.T, manager *Manager, paths Paths, original []byte, exists bool) []byte {
	t.Helper()
	rootRanges, err := codexRootOwnedRanges(original)
	requireNoError(t, err)
	withoutRoot := replaceCodexRanges(original, rootRanges, nil)
	ranges, removed := codexOTelRanges(withoutRoot), codexOwnedSectionRanges(withoutRoot)
	owned, err := json.Marshal(codexOwnership{
		Table: collectRanges(withoutRoot, ranges), RemovedSections: collectRanges(withoutRoot, removed),
		RootOwnedAssignments: collectRanges(original, rootRanges),
		SeparatorAdded:       len(ranges) == 0 && len(withoutRoot) > 0 && !bytes.HasSuffix(withoutRoot, []byte("\n\n")),
	})
	requireNoError(t, err)
	current := codexOverlayTable(manager.options)
	table := bytes.Replace(current, []byte("log_user_prompt = false\n"), []byte("log_user_prompt = true\n"), 1)
	if bytes.Equal(table, current) {
		t.Fatal("测试前提不成立:当前写入表里没有 log_user_prompt = false")
	}
	legacy, err := applyCodexRoot(replaceCodexRanges(withoutRoot, removed, nil), table)
	requireNoError(t, err)
	requireNoError(t, validateCodex(legacy))
	state := newManifest(Codex, fileSnapshot{Exists: exists, Data: original}, owned)
	state.OriginalOwnedFingerprint, err = ownedFingerprints(Codex, original)
	requireNoError(t, err)
	state.OverlayFingerprint = fingerprint(legacy)
	state.LastAppliedOwned, err = ownedFingerprints(Codex, legacy)
	requireNoError(t, err)
	writeCodexManifest(t, paths, state)
	writeTestFile(t, paths.CodexConfig, legacy)
	return legacy
}

// assertEnableDowngradesLegacyPrompt 前提:旧版已生效、用户改了 trace_exporter。漂移拦下 Enable 时
// 只把旧版写入的 true 改成 false,其余字节(含用户漂移)不动;manifest 只刷新提示词这一个键,
// 不把漂移吸收成「我们的」。第二轮 Enable 不再写入,漂移照常报告。
func assertEnableDowngradesLegacyPrompt(t *testing.T, manager *Manager, paths Paths) {
	t.Helper()
	wantConfig := replaceCodexRootField(t, readCodexConfig(t, paths.CodexConfig), "log_user_prompt", "log_user_prompt = false\n")
	wantState := readCodexManifest(t, paths)
	wantState.LastAppliedOwned["otel.log_user_prompt"] = ownedValueFingerprint([]byte("false"))
	for round := 0; round < 2; round++ {
		var drift *DriftError
		if err := manager.Enable(Codex); !errors.As(err, &drift) || strings.Join(drift.Fields, ",") != "otel.trace_exporter" {
			t.Fatalf("round %d: enable error = %v, 只应报 otel.trace_exporter 漂移", round, err)
		}
		assertFileBytes(t, paths.CodexConfig, wantConfig)
		if got := readCodexManifest(t, paths); !reflect.DeepEqual(got, wantState) {
			t.Fatalf("round %d: manifest = %+v, want %+v", round, got, wantState)
		}
	}
}

// codexPromptValues 按 TOML 语义取 otel.log_user_prompt 的全部赋值(根级点号键 + [otel] 表内),值已规范化。
func codexPromptValues(t *testing.T, data []byte) []string {
	t.Helper()
	requireNoError(t, validateCodex(data))
	limit := len(data)
	if headers := collectTOMLHeaders(data); len(headers) > 0 {
		limit = headers[0].start
	}
	rootFields, err := scanTOMLAssignments(data, 0, limit)
	requireNoError(t, err)
	_, table := exactCodexRoot(data)
	tableFields, err := codexRootAssignments(table)
	requireNoError(t, err)
	values := make([]string, 0)
	for _, field := range rootFields {
		if tomlKeyPathEquals(field.parts, "otel", "log_user_prompt") {
			values = append(values, string(canonicalTOMLValue(field.value)))
		}
	}
	for _, field := range tableFields {
		if tomlKeyPathEquals(field.parts, "log_user_prompt") {
			values = append(values, string(canonicalTOMLValue(field.value)))
		}
	}
	return values
}

func assertPromptValues(t *testing.T, data []byte, want ...string) {
	t.Helper()
	if got := codexPromptValues(t, data); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("otel.log_user_prompt = %v, want %v:\n%s", got, want, data)
	}
}

func assertNoPromptTrue(t *testing.T, step string, data []byte) {
	t.Helper()
	for _, value := range codexPromptValues(t, data) {
		if value == "true" {
			t.Fatalf("%s 之后出现 log_user_prompt = true:\n%s", step, data)
		}
	}
}

func replaceCodexRootField(t *testing.T, data []byte, key, line string) []byte {
	t.Helper()
	target, root := exactCodexRoot(data)
	fields, err := directTOMLFields(root)
	requireNoError(t, err)
	field, present := fields[key]
	if !present {
		t.Fatalf("测试前提不成立:[otel] 里没有 %s:\n%s", key, data)
	}
	result := append(bytes.Clone(data[:target.start+field.start]), line...)
	return append(result, data[target.start+field.end:]...)
}

func readCodexConfig(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return data
}

func readCodexManifest(t *testing.T, paths Paths) *manifest {
	t.Helper()
	data, err := os.ReadFile(paths.CodexManifest)
	requireNoError(t, err)
	var state manifest
	requireNoError(t, json.Unmarshal(data, &state))
	return &state
}

func writeCodexManifest(t *testing.T, paths Paths, state *manifest) {
	t.Helper()
	encoded, err := encodeManifest(state)
	requireNoError(t, err)
	writeTestFile(t, paths.CodexManifest, encoded)
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
