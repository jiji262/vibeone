package overlay

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestCodexDottedOTelAssignmentsRoundTrip(t *testing.T) {
	fixtures := map[string]string{
		"top-level": "model = \"gpt\"\notel.exporter = \"none\"\notel.trace_exporter = \"none\"\n",
		"nested":    "[otel]\ntrace_exporter.otlp-http.endpoint = \"https://trace.example/v1/traces\"\ntrace_exporter.otlp-http.protocol = \"json\"\n",
	}
	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			original := []byte(fixture)
			writeTestFile(t, paths.CodexConfig, original)
			mustEnable(t, manager, Codex)
			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, original)
		})
	}
}

func TestCodexDisablePreservesUnownedSectionOrder(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("[otel]\nexporter = \"none\"\n\n[otel.alpha]\nx = 1\n\n[otel.beta]\ny = 2\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, err := os.ReadFile(paths.CodexConfig)
	if err != nil {
		t.Fatal(err)
	}
	alpha := bytes.Index(current, []byte("[otel.alpha]"))
	beta := bytes.Index(current, []byte("[otel.beta]"))
	edited := append(bytes.Clone(current[:alpha]), current[beta:]...)
	edited = append(edited, current[alpha:beta]...)
	writeTestFile(t, paths.CodexConfig, edited)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if bytes.Index(got, []byte("[otel.beta]")) > bytes.Index(got, []byte("[otel.alpha]")) {
		t.Fatalf("external section reorder lost:\n%s", got)
	}
}

func TestCodexDisablePreservesOwnedSignalComment(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	applied := "trace_exporter = " + codexLocalExporter(manager.options, "/v1/traces")
	edited := strings.Replace(string(current), applied, applied+" # external trace note", 1)
	writeTestFile(t, paths.CodexConfig, []byte(edited))
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if !bytes.Contains(got, []byte("# external trace note")) {
		t.Fatalf("external owned-line comment lost:\n%s", got)
	}
}

func TestCodexDisablePreservesSemanticArrayChildReorder(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("[otel]\nexporter = \"none\"\n\n[[otel.resource]]\nname = \"one\"\n\n" +
		"[otel.resource.alpha]\nvalue = 1\n\n[[otel.resource]]\nname = \"two\"\n\n[otel.resource.beta]\nvalue = 2\n")
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	alpha := bytes.Index(current, []byte("[otel.resource.alpha]"))
	second := bytes.LastIndex(current, []byte("[[otel.resource]]"))
	edited := append(bytes.Clone(current[:alpha]), current[second:]...)
	edited = append(edited, current[alpha:second]...)
	writeTestFile(t, paths.CodexConfig, edited)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	second = bytes.Index(got, []byte("[[otel.resource]]\nname = \"two\""))
	if second > bytes.Index(got, []byte("[otel.resource.alpha]")) {
		t.Fatalf("semantic child-table reassignment lost:\n%s", got)
	}
}

func TestCodexRemoteSignalDriftStripsLocalToken(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := bytes.Replace(current, []byte(defaultEndpoint+"/v1/traces"),
		[]byte("https://external.example/v1/traces"), 1)
	writeTestFile(t, paths.CodexConfig, edited)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if !bytes.Contains(got, []byte("https://external.example/v1/traces")) || bytes.Contains(got, []byte(testToken)) {
		t.Fatalf("remote drift lost or local token retained:\n%s", got)
	}
}

func TestCodexReformattedRemoteDriftPreservesEndpointWithoutToken(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := bytes.Replace(current, []byte(defaultEndpoint+"/v1/traces"),
		[]byte("https://external.example/v1/traces"), 1)
	generated := []byte(`headers = { "` + UsageTokenHeader + `" = "` + testToken + `" }`)
	reformatted := []byte(`headers={ "Third-Party" = "kept", "` + UsageTokenHeader + `"    =    "` + testToken + `" }`)
	edited = bytes.Replace(edited, generated, reformatted, 1)
	writeTestFile(t, paths.CodexConfig, edited)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if !bytes.Contains(got, []byte("https://external.example/v1/traces")) || bytes.Contains(got, []byte(testToken)) ||
		!bytes.Contains(got, []byte(`"Third-Party" = "kept"`)) {
		t.Fatalf("reformatted remote drift lost or local token retained:\n%s", got)
	}
}

func TestCodexReformattedRemoteDriftKeepsFollowingHeader(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := bytes.Replace(current, []byte(defaultEndpoint+"/v1/traces"),
		[]byte("https://external.example/v1/traces"), 1)
	generated := []byte(`headers = { "` + UsageTokenHeader + `" = "` + testToken + `" }`)
	reformatted := []byte(`headers={ "` + UsageTokenHeader + `" = "` + testToken + `", "Third-Party" = "kept" }`)
	writeTestFile(t, paths.CodexConfig, bytes.Replace(edited, generated, reformatted, 1))
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if bytes.Contains(got, []byte(testToken)) || !bytes.Contains(got, []byte(`"Third-Party" = "kept"`)) {
		t.Fatalf("following header lost or token retained:\n%s", got)
	}
}

// 剥离 usage token 头必须按 key 判定，不能比对值：token 轮换后用户 config.toml 里
// 残留的是旧值，按值匹配会一个字节都剥不掉，把我们注入的凭据永久留给第三方 exporter。
// 现有用例全部按当前 token 造样本，退回按值匹配照样绿——本用例专造陈旧 token。
func TestCodexDisableStripsStaleUsageTokenByKey(t *testing.T) {
	const staleToken = "rotated-away-9f2b-secret"
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	edited := bytes.Replace(current, []byte(defaultEndpoint+"/v1/traces"),
		[]byte("https://external.example/v1/traces"), 1)
	generated := []byte(`headers = { "` + UsageTokenHeader + `" = "` + testToken + `" }`)
	rotated := []byte(`headers = { "` + UsageTokenHeader + `" = "` + staleToken + `", "Third-Party" = "kept" }`)
	if !bytes.Contains(edited, generated) {
		t.Fatalf("测试前提不成立：未找到生成的 headers 行:\n%s", edited)
	}
	writeTestFile(t, paths.CodexConfig, bytes.Replace(edited, generated, rotated, 1))

	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.CodexConfig)
	if bytes.Contains(got, []byte(staleToken)) {
		t.Fatalf("陈旧 token 未被剥离:\n%s", got)
	}
	if !bytes.Contains(got, []byte(`"Third-Party" = "kept"`)) {
		t.Fatalf("第三方 header 被误删:\n%s", got)
	}
	if !bytes.Contains(got, []byte("https://external.example/v1/traces")) {
		t.Fatalf("用户自己改的 endpoint 丢失:\n%s", got)
	}
}
