package overlay

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// 原配置用根级点号键(otel.x = …)时,apply 把它们收进 RootOwnedAssignments、另起一张 [otel] 表。
// 停用时只要有字段记了冲突,[otel] 表就会留下来;此时再把根级 otel.* 原样插回去,
// TOML 视为重复定义同一张表,Disable 永久失败、本机 token 留在 config.toml 里。

// editActiveCodexField 把生效期间文件里某个接管字段整行换成用户的值;value 为空表示删掉这一行。
func editActiveCodexField(t *testing.T, path, key, value string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	result := make([]string, 0, len(lines))
	found := false
	for _, line := range lines {
		if strings.HasPrefix(line, key+" = ") {
			found = true
			if value == "" {
				continue
			}
			line = key + " = " + value
		}
		result = append(result, line)
	}
	if !found {
		t.Fatalf("生效期间的文件里没有 %s:\n%s", key, data)
	}
	writeTestFile(t, path, []byte(strings.Join(result, "\n")))
}

func disableAndReadCodex(t *testing.T, manager *Manager, paths Paths) []byte {
	t.Helper()
	requireNoError(t, manager.Disable(Codex))
	data := readCodexConfig(t, paths.CodexConfig)
	if err := validateCodex(data); err != nil {
		t.Fatalf("恢复结果不是合法 TOML: %v\n%s", err, data)
	}
	if bytes.Contains(data, []byte(testToken)) {
		t.Fatalf("本机 token 残留:\n%s", data)
	}
	return data
}

// 与提示词无关的原文件也会触发:这是恢复路径本身的缺陷,不是升级专属。
func TestCodexDottedOriginalWithConflictRestoresValidTOML(t *testing.T) {
	originals := map[string]struct{ config, restored string }{
		"single dotted key": {
			config:   "model = \"gpt\"\notel.exporter = \"none\"\n",
			restored: `exporter = "none"`,
		},
		"quoted first segment": {
			config:   "model = \"gpt\"\n\"otel\" . exporter = \"none\" # 用户注释\n",
			restored: `exporter = "none" # 用户注释`,
		},
		"multi-level dotted key": {
			config:   "model = \"gpt\"\notel.exporter.otlp-http.endpoint = \"https://collector.example/v1/logs\"\n",
			restored: `exporter.otlp-http.endpoint = "https://collector.example/v1/logs"`,
		},
		"dotted key before a table": {
			config:   "model = \"gpt\"\notel.exporter = \"none\"\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n",
			restored: `exporter = "none"`,
		},
	}
	for name, tc := range originals {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(tc.config))
			mustEnable(t, manager, Codex)
			editActiveCodexField(t, paths.CodexConfig, "trace_exporter", `"none"`)

			data := disableAndReadCodex(t, manager, paths)
			// 锚定行首:`exporter = "none"` 本身是 `trace_exporter = "none"` 的子串。
			for _, want := range []string{"\n" + `trace_exporter = "none"`, "\n" + tc.restored} {
				if !bytes.Contains(data, []byte(want)) {
					t.Fatalf("缺 %q(用户改动或原值没有还原):\n%s", want, data)
				}
			}
			if bytes.Contains(data, []byte("127.0.0.1:18082")) {
				t.Fatalf("本机 exporter 残留:\n%s", data)
			}
			if strings.Contains(tc.config, "trust_level") && !bytes.Contains(data, []byte("trust_level = \"trusted\"")) {
				t.Fatalf("无关的表被弄丢:\n%s", data)
			}
			if bytes.HasSuffix(data, []byte("\n\n")) {
				t.Fatalf("写进 [otel] 表后末尾多了空行:\n%q", data)
			}
			assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
		})
	}
}

// 没有冲突、只是用户往 [otel] 表里加了非接管键时,表同样会留下来,原值要写进这张表而不是插回根部。
func TestCodexDottedOriginalWithUserAddedKeyWritesIntoTable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.exporter = \"none\"\n"))
	mustEnable(t, manager, Codex)
	data := readCodexConfig(t, paths.CodexConfig)
	writeTestFile(t, paths.CodexConfig, bytes.Replace(data, []byte("[otel]\n"), []byte("[otel]\nenvironment = \"dev\"\n"), 1))

	restored := disableAndReadCodex(t, manager, paths)
	for _, want := range []string{"[otel]\n", "\nenvironment = \"dev\"", "\n" + `exporter = "none"`} {
		if !bytes.Contains(restored, []byte(want)) {
			t.Fatalf("缺 %q:\n%s", want, restored)
		}
	}
	if bytes.Contains(restored, []byte("otel.exporter")) {
		t.Fatalf("[otel] 表还在时不能把根级点号键插回去:\n%s", restored)
	}
}

// 记了冲突的字段保留用户当前的样子(含「删掉了」),不能再把原值插回去——与 RemovedSections 的规则一致。
func TestCodexDottedOriginalKeepsUserDeletionOnConflict(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.log_user_prompt = true\notel.exporter = \"none\"\n"))
	mustEnable(t, manager, Codex)
	editActiveCodexField(t, paths.CodexConfig, "log_user_prompt", "")

	data := disableAndReadCodex(t, manager, paths)
	if bytes.Contains(data, []byte("log_user_prompt")) {
		t.Fatalf("用户删掉的 log_user_prompt 被插了回去:\n%s", data)
	}
	// [otel] 表已经不在了,原值按原文件的点号写法回到根部。
	if !bytes.Contains(data, []byte("\n"+`otel.exporter = "none"`)) || bytes.Contains(data, []byte("[otel]")) {
		t.Fatalf("没有冲突的原值 exporter 没有按原写法还原:\n%s", data)
	}
	assertConflictState(t, paths.CodexManifest, "otel.log_user_prompt")
}

// 没有冲突时恢复保持原文件的点号写法,不改成 [otel] 表。
// 点号键后面紧跟其他表时,慢路径对空行位置做不到逐字节(既有外观差异,与本缺陷无关),只断言语义。
func TestCodexDottedOriginalWithoutConflictKeepsDottedStyle(t *testing.T) {
	cases := map[string]struct {
		original []byte
		exact    bool
	}{
		"dotted keys at end": {original: []byte("model = \"gpt\"\notel.exporter = \"none\"\notel.log_user_prompt = true\n"), exact: true},
		"dotted keys before a table": {
			original: []byte("model = \"gpt\"\notel.exporter = \"none\"\notel.log_user_prompt = true\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n"),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, tc.original)
			mustEnable(t, manager, Codex)
			// 改一个非接管字段,绕开「文件等于上次输出」的指纹快路径,真正走到 restoreCodex。
			requireNoError(t, manager.Compose(Codex, func(data []byte) ([]byte, error) {
				return bytes.Replace(data, []byte(`model = "gpt"`), []byte(`model = "gpt-5"`), 1), nil
			}))
			data := disableAndReadCodex(t, manager, paths)
			want := bytes.Replace(tc.original, []byte(`model = "gpt"`), []byte(`model = "gpt-5"`), 1)
			if tc.exact && !bytes.Equal(data, want) {
				t.Fatalf("恢复结果与原文件不一致:\n--- got ---\n%s\n--- want ---\n%s", data, want)
			}
			for _, line := range []string{"otel.exporter = \"none\"", "otel.log_user_prompt = true", "model = \"gpt-5\""} {
				if !bytes.Contains(data, []byte(line)) {
					t.Fatalf("缺 %q:\n%s", line, data)
				}
			}
			if bytes.Contains(data, []byte("[otel]")) {
				t.Fatalf("没有冲突时不应把点号写法改成 [otel] 表:\n%s", data)
			}
			if !tc.exact && !bytes.Contains(data, []byte("trust_level = \"trusted\"")) {
				t.Fatalf("无关的表被弄丢:\n%s", data)
			}
		})
	}
}

// 写进已有 [otel] 表时,赋值接在表正文末尾,表后原有的空行原样留在后面(逐字节钉住换行处理)。
func TestCodexDottedOriginalAppendKeepsSpacingBeforeNextTable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.exporter = \"none\"\n"))
	mustEnable(t, manager, Codex)
	editActiveCodexField(t, paths.CodexConfig, "trace_exporter", `"none"`)
	data := readCodexConfig(t, paths.CodexConfig)
	writeTestFile(t, paths.CodexConfig, append(data, []byte("\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n")...))

	got := disableAndReadCodex(t, manager, paths)
	want := "model = \"gpt\"\n[otel]\ntrace_exporter = \"none\"\nexporter = \"none\"\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n"
	if string(got) != want {
		t.Fatalf("恢复结果:\n%q\n期望:\n%q", got, want)
	}
}

// [otel] 表被拆掉、只剩用户改写出的子表时,原值按点号写法回到根部(TOML 1.0 合法,真机 codex 接受),
// 行尾沿用原文件的 CRLF。
func TestCodexDottedOriginalBesideSubtableReturnsToRootWithCRLF(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\r\notel.exporter = \"none\"\r\n"))
	mustEnable(t, manager, Codex)
	editActiveCodexField(t, paths.CodexConfig, "trace_exporter", "")
	data := readCodexConfig(t, paths.CodexConfig)
	writeTestFile(t, paths.CodexConfig, append(data, []byte("[otel.trace_exporter.otlp-http]\r\nendpoint = \"https://mine\"\r\n")...))

	got := disableAndReadCodex(t, manager, paths)
	if !bytes.Contains(got, []byte("\notel.exporter = \"none\"\r\n")) || bytes.Contains(got, []byte("[otel]")) {
		t.Fatalf("原值没有按原写法与换行回到根部:\n%q", got)
	}
	if !bytes.Contains(got, []byte("[otel.trace_exporter.otlp-http]")) {
		t.Fatalf("用户改写出的子表丢了:\n%q", got)
	}
}

// 写入方(codexRootOwnedRanges)只收 otel.<接管键>;manifest 异常混进别的根级赋值时直接丢弃,不改写进 [otel]。
func TestUnconflictedCodexRootAssignmentsKeepsOnlyOwnedShapes(t *testing.T) {
	assignments := []byte("model = \"x\"\notel.environment = \"prod\"\notel.exporter = \"none\"\notel.trace_exporter = \"t\"\n")
	kept, err := unconflictedCodexRootAssignments(assignments, []string{"otel.trace_exporter"})
	requireNoError(t, err)
	if got := string(bytes.Join(kept, nil)); got != "otel.exporter = \"none\"\n" {
		t.Fatalf("kept = %q", got)
	}
}
