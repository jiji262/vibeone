package overlay

import (
	"bytes"
	"testing"
)

// rejectLeftoverCodexToken 的守护用例:停用结果里不能多出本机 usage token;原文件本就有的照常还原。

// 兜底:生效期间接管字段被改成恢复逻辑认不出的写法(这里是多段点号键)时,停用必须拒绝且零写入,
// 而不是「成功」却把本机 token 留在文件里;改回来之后可以正常停用。
func TestCodexUnrecognizedActiveLayoutRefusesInsteadOfLeavingToken(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	mustEnable(t, manager, Codex)
	active := readCodexConfig(t, paths.CodexConfig)
	expanded := bytes.Replace(active, []byte("exporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/logs\", protocol = \"binary\", headers = { \""+UsageTokenHeader+"\" = \""+testToken+"\" } } }\n"),
		[]byte("exporter.otlp-http.endpoint = \"http://127.0.0.1:18082/v1/logs\"\nexporter.otlp-http.protocol = \"binary\"\nexporter.otlp-http.headers.\""+UsageTokenHeader+"\" = \""+testToken+"\"\n"), 1)
	if bytes.Equal(expanded, active) {
		t.Fatalf("没能构造多段点号写法:\n%s", active)
	}
	writeTestFile(t, paths.CodexConfig, expanded)

	if err := manager.Disable(Codex); err == nil {
		t.Fatalf("应拒绝停用,结果:\n%s", readCodexConfig(t, paths.CodexConfig))
	}
	assertFileBytes(t, paths.CodexConfig, expanded)
	writeTestFile(t, paths.CodexConfig, active)
	assertNoLocalExporter(t, disableAndReadCodex(t, manager, paths))
}

// 兜底不误伤:原文件自己就含这串 token(例如早年残留)时,还原原值不应被当成泄漏拒绝。
func TestCodexTokenGuardAllowsTokenFromOriginal(t *testing.T) {
	original := "model = \"gpt\"\n[otel]\nexporter = { otlp-http = { endpoint = \"https://mine\", headers = { \"" + UsageTokenHeader + "\" = \"" + testToken + "\" } } }\n"
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte(original))
	mustEnable(t, manager, Codex)
	editActiveCodexField(t, paths.CodexConfig, "trace_exporter", `"none"`)
	requireNoError(t, manager.Disable(Codex))
	requireContainsAll(t, readCodexConfig(t, paths.CodexConfig), "https://mine", `trace_exporter = "none"`)
}

// 兜底的豁免按来源各钉一条:原文件的根级点号键(RootOwnedAssignments)、被收走的接管子表(RemovedSections)里本就带 token。
func TestCodexTokenGuardExemptsOriginalDottedAndSubtables(t *testing.T) {
	header := "\"" + UsageTokenHeader + "\" = \"" + testToken + "\""
	for name, original := range map[string]string{
		"root dotted":      "model = \"gpt\"\notel.exporter = { otlp-http = { endpoint = \"https://mine\", headers = { " + header + " } } }\n",
		"removed sections": "model = \"gpt\"\n[otel]\nlog_user_prompt = true\n[otel.exporter.otlp-http]\nendpoint = \"https://mine\"\n[otel.exporter.otlp-http.headers]\n" + header + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			mustEnable(t, manager, Codex)
			editActiveCodexField(t, paths.CodexConfig, "trace_exporter", `"none"`)
			requireNoError(t, manager.Disable(Codex))
			requireContainsAll(t, readCodexConfig(t, paths.CodexConfig), "https://mine", `trace_exporter = "none"`)
		})
	}
}

// 原文件里本就有一份 token(这里在注释里)时,豁免按次数算:多出来的那份照样要拒绝。
func TestCodexTokenGuardCountsOccurrences(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n[otel]\n# old "+testToken+"\nlog_user_prompt = true\n"))
	mustEnable(t, manager, Codex)
	active := readCodexConfig(t, paths.CodexConfig)
	leaked := bytes.Replace(active, []byte("exporter = { otlp-http = { endpoint = \"http://127.0.0.1:18082/v1/logs\", protocol = \"binary\", headers = { \""+UsageTokenHeader+"\" = \""+testToken+"\" } } }\n"),
		[]byte("exporter.otlp-http.endpoint = \"http://127.0.0.1:18082/v1/logs\"\nexporter.otlp-http.headers.\""+UsageTokenHeader+"\" = \""+testToken+"\"\n"), 1)
	if bytes.Equal(leaked, active) {
		t.Fatalf("没能构造多段点号写法:\n%s", active)
	}
	writeTestFile(t, paths.CodexConfig, leaked)
	if err := manager.Disable(Codex); err == nil {
		t.Fatalf("多出来的 token 没被拦下:\n%s", readCodexConfig(t, paths.CodexConfig))
	}
	assertFileBytes(t, paths.CodexConfig, leaked)
}
