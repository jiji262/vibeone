package overlay

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// 用户 config.toml 的各种合法写法(真机 codex 0.154 接受的)都要能启用、能停用,停用后不留本机 token。

// composeModelEdit 改一个非接管字段,绕开「文件等于上次输出」的指纹快路径,让停用真正走 restoreCodex。
func composeModelEdit(t *testing.T, manager *Manager) {
	t.Helper()
	requireNoError(t, manager.Compose(Codex, func(data []byte) ([]byte, error) {
		return bytes.Replace(data, []byte(`model = "gpt"`), []byte(`model = "gpt-5"`), 1), nil
	}))
}

func assertNoLocalExporter(t *testing.T, data []byte) {
	t.Helper()
	if bytes.Contains(data, []byte(testToken)) || bytes.Contains(data, []byte("127.0.0.1:18082")) {
		t.Fatalf("本机 exporter / token 残留:\n%s", data)
	}
}

func requireContainsAll(t *testing.T, data []byte, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("缺 %q:\n%s", want, data)
		}
	}
}

// 1a:表头带行尾注释时,exactCodexRoot 曾认不出 [otel] 表,停用「成功」却把 token 留在文件里。
func TestCodexHeaderCommentDuringActiveRestoresWithoutToken(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n[otel]\nlog_user_prompt = true\n"))
	mustEnable(t, manager, Codex)
	data := readCodexConfig(t, paths.CodexConfig)
	writeTestFile(t, paths.CodexConfig, bytes.Replace(data, []byte("[otel]\n"), []byte("[otel] # mine\n"), 1))

	restored := disableAndReadCodex(t, manager, paths)
	if want := "model = \"gpt\"\n[otel] # mine\nlog_user_prompt = true\n"; string(restored) != want {
		t.Fatalf("恢复结果:\n%q\n期望(保留用户的表头注释、还原原值):\n%q", restored, want)
	}
	assertCodexOverlayCleared(t, paths.CodexManifest)
}

// 原文件本身表头带注释:以前 Enable 直接拒绝,现在能启用,稳态停用逐字节还原,改过文件后停用也干净。
func TestCodexHeaderCommentOriginalRoundTrips(t *testing.T) {
	original := []byte("model = \"gpt\"\n\n[otel] # mine\nlog_user_prompt = true\n")
	t.Run("steady state", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, original)
		mustEnable(t, manager, Codex)
		requireNoError(t, manager.Disable(Codex))
		assertFileBytes(t, paths.CodexConfig, original)
	})
	t.Run("after edit", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, original)
		mustEnable(t, manager, Codex)
		composeModelEdit(t, manager)
		restored := disableAndReadCodex(t, manager, paths)
		requireContainsAll(t, restored, `model = "gpt-5"`, "[otel] # mine\n", "\nlog_user_prompt = true")
	})
}

// rewriteActiveTableAsDotted 把生效期间的 [otel] 表整张改写成根级点号键(值不变或按 edits 改)。
func rewriteActiveTableAsDotted(t *testing.T, path string, edits map[string]string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	target, root := exactCodexRoot(data)
	fields, err := codexRootAssignments(root)
	requireNoError(t, err)
	var dotted strings.Builder
	for _, field := range fields {
		value := string(field.value)
		if edited, ok := edits[field.key]; ok {
			value = edited
		}
		dotted.WriteString("otel." + field.key + " = " + value + "\n")
	}
	rest := append(append([]byte(nil), data[:target.start]...), data[target.end:]...)
	index := len(rest)
	if headers := collectTOMLHeaders(rest); len(headers) > 0 {
		index = headers[0].start
	}
	result := append(append(append([]byte(nil), rest[:index]...), dotted.String()...), rest[index:]...)
	writeTestFile(t, path, result)
}

// 1b:生效期间把 [otel] 表改写成根级点号键,恢复曾只看 [otel] 表,四个键全当「缺失」,token 留在根部。
func TestCodexDottedRewriteDuringActiveRestoresWithoutToken(t *testing.T) {
	t.Run("values unchanged", func(t *testing.T) {
		original := []byte("model = \"gpt\"\notel.log_user_prompt = true\n")
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, original)
		mustEnable(t, manager, Codex)
		rewriteActiveTableAsDotted(t, paths.CodexConfig, nil)

		restored := disableAndReadCodex(t, manager, paths)
		if !bytes.Equal(restored, original) {
			t.Fatalf("恢复结果:\n%q\n期望与原文件逐字节一致:\n%q", restored, original)
		}
		assertCodexOverlayCleared(t, paths.CodexManifest)
	})
	t.Run("user changed one value", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
		mustEnable(t, manager, Codex)
		rewriteActiveTableAsDotted(t, paths.CodexConfig, map[string]string{"trace_exporter": `"none"`})

		restored := disableAndReadCodex(t, manager, paths)
		assertNoLocalExporter(t, restored)
		requireContainsAll(t, restored, `trace_exporter = "none"`)
		assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
	})
}

// 2:校验器按 TOML 1.0 判定点号键所建的表——可以作表头前缀(子表),不能被表头重新定义。
// 预期与真机 codex 0.154 一致(dotted+subtable 接受、dotted+[otel] 拒绝)。
func TestCodexValidatorFollowsTOMLDottedTableRules(t *testing.T) {
	cases := map[string]struct {
		doc   string
		valid bool
	}{
		"dotted then subtable header":      {"otel.log_user_prompt = true\n[otel.trace_exporter.otlp-http]\nendpoint = \"x\"\n", true},
		"dotted then array of tables":      {"otel.log_user_prompt = true\n[[otel.extra]]\nname = \"a\"\n", true},
		"nested dotted then subtable":      {"[fruit]\napple.color = \"red\"\n[fruit.apple.texture]\nsmooth = true\n", true},
		"dotted then redefine header":      {"otel.log_user_prompt = true\n[otel]\nexporter = \"none\"\n", false},
		"nested dotted then redefine":      {"[fruit]\napple.color = \"red\"\n[fruit.apple]\nsize = 1\n", false},
		"dotted leaf then table at leaf":   {"otel.exporter.endpoint = \"x\"\n[otel.exporter]\nprotocol = \"json\"\n", false},
		"scalar then subtable under it":    {"otel = 1\n[otel.x]\na = 1\n", false},
		"header comment is still a header": {"[otel] # mine\nexporter = \"none\"\n", true},
		"dotted then array of dotted":      {"otel.a.b = 1\n[[otel.a]]\nx = 1\n", false},
		"subtable then dotted extends it":  {"[otel.r.b]\nk = 1\n[otel]\nr.a = 1\n", false},
		"dotted leaf used as prefix":       {"otel.a.b = 1\n[otel.a.b.c]\nd = 1\n", false},
		// TOML 1.0 不允许原样的控制字符(Tab 除外)与 DEL,CR 只能出现在 CRLF 里;codex 0.154 同样拒绝。
		"control byte in comment": {"a = 1 # x\x01y\n", false},
		"DEL in string":           {"a = \"x\x7fy\"\n", false},
		"bare carriage return":    {"a =\r 1\n", false},
		"CRLF line endings":       {"a = 1\r\n[otel]\r\nb = 2\r\n", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateCodex([]byte(tc.doc))
			if (err == nil) != tc.valid {
				t.Fatalf("validateCodex() err = %v, want valid=%v\n%s", err, tc.valid, tc.doc)
			}
		})
	}
}

// 2 + 3:以前 Enable 直接拒绝的合法写法,现在能启用;稳态停用逐字节还原,改过文件后停用值不丢、无 token。
func TestCodexPreviouslyRejectedLayoutsRoundTrip(t *testing.T) {
	cases := map[string]struct {
		original string
		wants    []string
	}{
		"dotted with owned subtable": {
			original: "model = \"gpt\"\notel.log_user_prompt = true\n[otel.trace_exporter.otlp-http]\nendpoint = \"https://mine\"\n",
			wants:    []string{"otel.log_user_prompt = true", "[otel.trace_exporter.otlp-http]", `endpoint = "https://mine"`},
		},
		"dotted with unowned subtable": {
			original: "model = \"gpt\"\notel.exporter = \"none\"\n[otel.span_attributes]\nteam = \"core\"\n",
			wants:    []string{`exporter = "none"`, "[otel.span_attributes]", `team = "core"`},
		},
		"dotted mixed with unowned key": {
			original: "model = \"gpt\"\notel.environment = \"prod\"\notel.exporter = \"none\"\n",
			wants:    []string{`environment = "prod"`, `exporter = "none"`},
		},
		// 新建的 [otel] 必须放在第一个表头之前:排在 [otel.resource.attrs] 之后,resource.service 就成了
		// 扩展由表头隐式建出的表,codex 与校验器都拒绝。
		"unowned dotted prefix with subtable": {
			original: "model = \"gpt\"\notel.exporter = \"none\"\notel.resource.service = \"a\"\n[otel.resource.attrs]\nk = \"v\"\n",
			wants:    []string{`exporter = "none"`, `resource.service = "a"`, "[otel.resource.attrs]", `k = "v"`},
		},
	}
	for name, tc := range cases {
		t.Run(name+"/steady state", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(tc.original))
			mustEnable(t, manager, Codex)
			if err := validateCodex(readCodexConfig(t, paths.CodexConfig)); err != nil {
				t.Fatalf("生效后的文件不合法: %v", err)
			}
			requireNoError(t, manager.Disable(Codex))
			assertFileBytes(t, paths.CodexConfig, []byte(tc.original))
		})
		t.Run(name+"/after edit", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(tc.original))
			mustEnable(t, manager, Codex)
			composeModelEdit(t, manager)
			restored := disableAndReadCodex(t, manager, paths)
			assertNoLocalExporter(t, restored)
			requireContainsAll(t, restored, append([]string{`model = "gpt-5"`}, tc.wants...)...)
		})
	}
}

// 只有非接管点号键的原文件:改过文件后停用,点号写法会变成 [otel] 表(语义不变,已记入 spec 的残留外观差异)。
// 稳态停用走指纹快路径,仍逐字节还原。
func TestCodexUnownedOnlyDottedOriginalAfterEditBecomesTable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.environment = \"prod\"\n"))
	mustEnable(t, manager, Codex)
	composeModelEdit(t, manager)
	restored := disableAndReadCodex(t, manager, paths)
	if want := "model = \"gpt-5\"\n\n[otel]\nenvironment = \"prod\"\n"; string(restored) != want {
		t.Fatalf("恢复结果:\n%q\n期望:\n%q", restored, want)
	}
}

// 最常见的 Codex 配置:根部之后紧跟表头、中间没有空行。生效期间改写成点号键后,规整出的 [otel] 紧贴上一行,
// 撤分隔空行时曾把上一行的换行吃掉,两行粘在一起导致停用被拒(LF 与 CRLF 都要覆盖)。
func TestCodexDottedRewriteBeforeAdjacentHeaderRestores(t *testing.T) {
	for name, original := range map[string]string{
		"LF":   "model = \"gpt\"\n[mcp_servers.x]\ncommand = \"y\"\n",
		"CRLF": "model = \"gpt\"\r\n[mcp_servers.x]\r\ncommand = \"y\"\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			mustEnable(t, manager, Codex)
			rewriteActiveTableAsDotted(t, paths.CodexConfig, nil)
			restored := disableAndReadCodex(t, manager, paths)
			requireContainsAll(t, restored, "model = \"gpt\"", "[mcp_servers.x]", "command = \"y\"")
			if bytes.Contains(restored, []byte("[otel]")) || bytes.Contains(restored, []byte("otel.")) {
				t.Fatalf("原文件没有 otel,恢复后也不应有:\n%q", restored)
			}
		})
	}
}

// Windows 下常见:多行字符串里的 CRLF、行尾反斜杠后跟空白或 CRLF——TOML 1.0 合法,codex 0.154 接受。
func TestCodexValidatorAcceptsCRLFMultilineStrings(t *testing.T) {
	for name, doc := range map[string]string{
		"basic multiline CRLF":             "a = \"\"\"x\r\ny\"\"\"\r\n",
		"literal multiline CRLF":           "a = '''x\r\ny'''\r\n",
		"line ending backslash then CRLF":  "a = \"\"\"x \\\r\n  y\"\"\"\r\n",
		"line ending backslash then space": "a = \"\"\"x \\   \n  y\"\"\"\n",
	} {
		if err := validateCodex([]byte(doc)); err != nil {
			t.Errorf("%s: 应接受,实际 %v\n%q", name, err, doc)
		}
	}
	if err := validateCodex([]byte("a = \"\"\"x \\ y\"\"\"\n")); err == nil {
		t.Errorf("反斜杠后跟非空白内容不是合法转义,应拒绝")
	}
}
