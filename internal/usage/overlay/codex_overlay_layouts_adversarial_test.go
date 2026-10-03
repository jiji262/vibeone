package overlay

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// 对抗式:Codex overlay 在各种 TOML 写法下的启用/停用(计划 2026-10-03-codex-overlay-toml-layouts)。
// 外部判定器:python3 tomllib(TOML 1.0)与真机 codex 0.154(临时 CODEX_HOME + `codex mcp list`)。
// `go test -v -run LayoutsAdversarial` 打印的 LAYOUTS_OUT 行(JSON)交给二者复核停用结果。

// A. 校验器差分结论(go = validateCodex,py = tomllib,cx = codex):
//
//	点号表作前缀 [otel.b.c] / [[otel.arr]] / 引号与转义别名 / 多级嵌套 / 数组表条目内点号:三者皆接受。
//	点号表被 [otel] / ["otel"] / ["ot\u0065l"] 重定义、点号叶子(标量)再作前缀、内联表后再点号或子表:三者皆拒绝。
//	表头注释 `[otel]#x`、`[ otel ] # x`、`["otel"] # x`、CRLF 注释,跨行数组/字符串里的 "[otel]":三者皆接受。
//	go=拒 py=接 cx=拒:点号键扩展「表头建的隐式表」([a.b.c] 后 [a] b.d=1;[otel.r.b] 后 [otel] r.a=1)——go 与 codex 一致。
//	注释里的控制字符/DEL、字符串里的 DEL、裸 CR:三者皆拒绝(checkTOMLRawBytes 补上后;此前 go 曾接受)。
//	CRLF 跨行字符串、行尾反斜杠后跟空白或 CRLF:三者皆接受(此前 go 拒绝,已修)。
//	go=拒 py=接 cx=接(fail-closed,既有):跨行字符串收尾多带 1~2 个引号;
//	go=拒 py=拒 cx=接(codex 支持 TOML 1.1):跨行内联表、内联表尾逗号、\e / \x 转义、省略秒的时间。
func TestLayoutsAdversarialValidatorMatchesCodex(t *testing.T) {
	cases := []struct {
		name, doc string
		codexOK   bool
	}{
		{"dotted then subtable", "otel.a = 1\n[otel.b.c]\nd = 1\n", true},
		{"dotted then array table", "otel.a = 1\n[[otel.arr]]\nx = 1\n[otel.arr.s]\ny = 1\n", true},
		{"dotted then quoted alias", "otel.a.b = 1\n[\"otel\".\"\\u0061\".c]\nd = 1\n", true},
		{"array entry dotted then subtable", "[[t]]\na.b = 1\n[[t]]\na.b = 2\n[t.a.c]\nx = 1\n", true},
		{"dotted in table, later subtable", "[x]\na.b = 1\n[y]\nq = 1\n[x.a.c]\nd = 1\n", true},
		{"dotted, subtable, implicit made explicit", "a.b = 1\n[a.c.d]\n[a.c]\ne = 1\n", true},
		{"header comment forms", "[otel]#x\na = 1\n[ otel . b ] # x\nc = 1\n[\"otel\".c] # x\r\nd = 1\n", true},
		{"[otel] inside multiline values", "a = [\n[\"[otel]\"],\n]\nb = \"\"\"\n[otel]\n\"\"\"\n[otel]\nc = 1\n", true},
		{"dotted redefined by header", "otel.a = 1\n[otel]\nb = 1\n", false},
		{"dotted redefined via escape", "\"ot\\u0065l\".a = 1\n[\"otel\"]\nx = 1\n", false},
		{"deep dotted redefined", "otel.a.b = 1\n[otel.b]\n[otel.a]\nd = 1\n", false},
		{"dotted leaf used as prefix", "otel.a.b = 1\n[otel.a.b.c]\nd = 1\n", false},
		{"dotted then array of same", "otel.a.b = 1\n[[otel.a]]\nx = 1\n", false},
		{"inline then subtable", "otel = { a = 1 }\n[otel.b]\nx = 1\n", false},
		{"subtable then dotted extends implicit", "[otel.r.b]\nk = 1\n[otel]\nr.a = 1\n", false},
		{"ctrl char in comment", "a = 1 # x\x01y\n", false},
		{"DEL in comment", "a = 1 # x\x7fy\n", false},
		{"DEL in string", "a = \"x\x7fy\"\n", false},
		{"bare CR", "a =\r 1\n", false},
	}
	for _, tc := range cases {
		encoded, _ := json.Marshal(map[string]any{"name": tc.name, "doc": tc.doc, "codexOK": tc.codexOK})
		t.Logf("LAYOUTS_A %s", encoded) // 供 python 复核 codexOK 这一列
		if got := validateCodex([]byte(tc.doc)) == nil; got != tc.codexOK {
			t.Errorf("%s: validateCodex 接受=%v,codex 接受=%v\n%q", tc.name, got, tc.codexOK, tc.doc)
		}
	}
}

// layoutsDisable 停用并按规则 5 判定:要么拒绝且零写入,要么成功且无本机 token / exporter。
// 成功时打印 LAYOUTS_OUT 供 tomllib / codex 复核;返回 nil 表示被拒绝。
func layoutsDisable(t *testing.T, manager *Manager, paths Paths) []byte {
	t.Helper()
	before := readCodexConfig(t, paths.CodexConfig)
	if err := manager.Disable(Codex); err != nil {
		assertFileBytes(t, paths.CodexConfig, before)
		t.Logf("Disable 拒绝(零写入): %v", err)
		return nil
	}
	after := readCodexConfig(t, paths.CodexConfig)
	layoutsLog(t, "LAYOUTS_OUT", after)
	if err := validateCodex(after); err != nil {
		t.Fatalf("停用结果不合法: %v\n%s", err, after)
	}
	assertNoLocalExporter(t, after)
	return after
}

func layoutsLog(t *testing.T, tag string, data []byte) {
	encoded, _ := json.Marshal(map[string]string{"name": t.Name(), "doc": string(data)})
	t.Logf("%s %s", tag, encoded)
}

func layoutsEnable(t *testing.T, original string) (*Manager, Paths) {
	t.Helper()
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte(original))
	if err := manager.Enable(Codex); err != nil {
		assertFileBytes(t, paths.CodexConfig, []byte(original))
		t.Fatalf("codex 可读的原文件被 Enable 拒绝(零写入): %v", err)
	}
	active := readCodexConfig(t, paths.CodexConfig)
	if err := validateCodex(active); err != nil || bytes.Count(active, []byte(testToken)) != 3 {
		t.Fatalf("生效文件异常 (%v):\n%s", err, active)
	}
	return manager, paths
}

// layoutsRoundTrips:稳态停用逐字节还原;Compose 后停用与冲突停用都保留用户值、无 token。
func layoutsRoundTrips(t *testing.T, original string, wants ...string) {
	t.Run("steady", func(t *testing.T) {
		manager, paths := layoutsEnable(t, original)
		requireNoError(t, manager.Disable(Codex))
		assertFileBytes(t, paths.CodexConfig, []byte(original))
	})
	t.Run("compose", func(t *testing.T) {
		manager, paths := layoutsEnable(t, original)
		composeModelEdit(t, manager)
		restored := layoutsDisable(t, manager, paths)
		requireContainsAll(t, restored, append([]string{`model = "gpt-5"`}, wants...)...)
	})
	t.Run("conflict", func(t *testing.T) {
		manager, paths := layoutsEnable(t, original)
		editActiveCodexField(t, paths.CodexConfig, "trace_exporter", `"none"`)
		restored := layoutsDisable(t, manager, paths)
		requireContainsAll(t, restored, append([]string{`trace_exporter = "none"`}, wants...)...)
		assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
	})
}

var layoutsHeaders = []string{"[otel]#x", "[ otel ] # x", `["otel"] # x`, "[\t'otel'\t]\t#\tx"}

// 场景 1:表头注释各种写法,作原文件与生效期间编辑。
func TestLayoutsAdversarialHeaderComments(t *testing.T) {
	for _, header := range layoutsHeaders {
		t.Run("original "+header, func(t *testing.T) {
			layoutsRoundTrips(t, "model = \"gpt\"\n\n"+header+"\nlog_user_prompt = true\n", header+"\n", "log_user_prompt = true")
		})
		t.Run("active "+header, func(t *testing.T) {
			manager, paths := layoutsEnable(t, "model = \"gpt\"\n[otel]\nlog_user_prompt = true\n")
			data := readCodexConfig(t, paths.CodexConfig)
			writeTestFile(t, paths.CodexConfig, bytes.Replace(data, []byte("[otel]\n"), []byte(header+"\n"), 1))
			requireContainsAll(t, layoutsDisable(t, manager, paths), header+"\n", "log_user_prompt = true")
		})
	}
}

// layoutsRewrite 把生效期间的 [otel] 表整张改写成根级键,line 决定每个字段的写法。
func layoutsRewrite(t *testing.T, path string, line func(key, value string) string) {
	t.Helper()
	data := readCodexConfig(t, path)
	target, root := exactCodexRoot(data)
	fields, err := codexRootAssignments(root)
	requireNoError(t, err)
	var dotted strings.Builder
	for _, field := range fields {
		dotted.WriteString(line(field.key, string(field.value)))
	}
	rest := append(bytes.Clone(data[:target.start]), data[target.end:]...)
	index := len(rest)
	if headers := collectTOMLHeaders(rest); len(headers) > 0 {
		index = headers[0].start
	}
	writeTestFile(t, path, append(append(bytes.Clone(rest[:index]), dotted.String()...), rest[index:]...))
}

func layoutsLine(format string) func(key, value string) string {
	return func(key, value string) string { return strings.ReplaceAll(format, "KEY", key) + " = " + value + "\n" }
}

// layoutsExpanded 把本机 exporter 的内联表展开成多级点号键(prefix 为空 = 写在 [otel] 表内)。
func layoutsExpanded(prefix string) func(key, value string) string {
	return func(key, value string) string {
		if !strings.Contains(value, "otlp-http") {
			return prefix + key + " = " + value + "\n"
		}
		path := map[string]string{"exporter": "/v1/logs", "trace_exporter": "/v1/traces", "metrics_exporter": "/v1/metrics"}[key]
		base := prefix + key + ".otlp-http."
		return base + "endpoint = \"http://127.0.0.1:18082" + path + "\"\n" + base + "protocol = \"binary\"\n" +
			base + "headers.\"" + UsageTokenHeader + "\" = \"" + testToken + "\"\n"
	}
}

// 场景 2:生效期间改写成点号键的变体。
func TestLayoutsAdversarialDottedRewriteVariants(t *testing.T) {
	cases := map[string]struct {
		line      func(key, value string) string
		wants     []string
		conflicts string // 非空:改写后再把 otel.trace_exporter 改成 "none"
	}{
		"quoted first segment":       {line: layoutsLine(`"otel" . KEY`)},
		"literal second segment":     {line: layoutsLine(`otel.'KEY'`)},
		"tabs around dot":            {line: layoutsLine("otel\t.\tKEY")},
		"comments between":           {line: func(k, v string) string { return "# c\notel." + k + " = " + v + " # t\n" }, wants: []string{"# c"}},
		"user changed value":         {line: layoutsLine("otel.KEY"), wants: []string{`trace_exporter = "none"`}, conflicts: "otel.trace_exporter"},
		"multi-level dotted at root": {line: layoutsExpanded("otel.")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			manager, paths := layoutsEnable(t, "model = \"gpt\"\n[otel]\nlog_user_prompt = true\n")
			layoutsRewrite(t, paths.CodexConfig, tc.line)
			if tc.conflicts != "" {
				editActiveCodexField(t, paths.CodexConfig, tc.conflicts, `"none"`)
			}
			layoutsLog(t, "LAYOUTS_ACTIVE", readCodexConfig(t, paths.CodexConfig))
			restored := layoutsDisable(t, manager, paths)
			if restored == nil {
				return
			}
			requireContainsAll(t, restored, append([]string{"log_user_prompt = true"}, tc.wants...)...)
			if tc.conflicts != "" {
				assertConflictState(t, paths.CodexManifest, tc.conflicts)
			}
		})
	}
}

const (
	layoutsCombo = "model = \"gpt\"\notel.exporter = \"none\" # mine\notel.environment = \"prod\"\n\n" +
		"[otel.span_attributes]\nteam = \"core\"\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n"
	layoutsOwnedSub = "model = \"gpt\"\notel.exporter.otlp-http.endpoint = \"https://mine\"\n" +
		"otel.exporter.otlp-http.protocol = \"json\"\n[otel.exporter.otlp-http.headers]\nk = \"v\"\n"
	layoutsDottedPrefix = "model = \"gpt\"\notel.exporter = \"none\"\notel.resource.service = \"a\"\n" +
		"[otel.resource.attrs]\nk = \"v\"\n"
)

// 场景 3:点号接管键 + 非接管点号键 + [otel.子表] + 非 otel 表。
func TestLayoutsAdversarialMixedOriginals(t *testing.T) {
	t.Run("combo", func(t *testing.T) {
		layoutsRoundTrips(t, layoutsCombo, `exporter = "none" # mine`, `environment = "prod"`, `team = "core"`, `trust_level = "trusted"`)
	})
	t.Run("owned subtable", func(t *testing.T) {
		layoutsRoundTrips(t, layoutsOwnedSub, `endpoint = "https://mine"`, "[otel.exporter.otlp-http.headers]", `k = "v"`)
	})
	t.Run("non-owned dotted prefix", func(t *testing.T) {
		layoutsRoundTrips(t, layoutsDottedPrefix, `service = "a"`, "[otel.resource.attrs]", `k = "v"`)
	})
}

// 场景 4:反复 Enable/Compose/Disable 与重复 Enable,结果稳定、无 token。
func TestLayoutsAdversarialRepeatedCycles(t *testing.T) {
	originals := map[string]string{"combo": layoutsCombo, "owned subtable": layoutsOwnedSub,
		"header comment": "model = \"gpt\"\n\n[ otel ] # x\nlog_user_prompt = true\n"}
	for name, original := range originals {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			var previous []byte
			for round := 0; round < 3; round++ {
				mustEnable(t, manager, Codex)
				active := readCodexConfig(t, paths.CodexConfig)
				mustEnable(t, manager, Codex)
				assertFileBytes(t, paths.CodexConfig, active)
				composeModelEdit(t, manager)
				restored := layoutsDisable(t, manager, paths)
				mustEnable(t, manager, Codex)
				requireNoError(t, manager.Disable(Codex))
				assertFileBytes(t, paths.CodexConfig, restored)
				if previous != nil && !bytes.Equal(previous, restored) {
					t.Fatalf("第 %d 轮结果漂移:\n%q\n%q", round, previous, restored)
				}
				previous = restored
				writeTestFile(t, paths.CodexConfig, bytes.Replace(restored, []byte("gpt-5"), []byte("gpt"), 1))
			}
		})
	}
}

// 场景 5:生效期间改成 codex 能读、但恢复逻辑不认识的形态。只允许「拒绝且零写入」或「成功且无 token」。
func TestLayoutsAdversarialUnsupportedActiveForms(t *testing.T) {
	replace := func(old, new string) func(t *testing.T, path string) {
		return func(t *testing.T, path string) {
			writeTestFile(t, path, bytes.ReplaceAll(readCodexConfig(t, path), []byte(old), []byte(new)))
		}
	}
	cases := map[string]func(t *testing.T, path string){
		"inline otel table at root": func(t *testing.T, path string) {
			var entries []string
			layoutsRewrite(t, path, func(k, v string) string { entries = append(entries, k+" = "+v); return "" })
			writeTestFile(t, path, append([]byte("otel = { "+strings.Join(entries, ", ")+" }\n"), readCodexConfig(t, path)...))
		},
		"exporter as subtables": func(t *testing.T, path string) {
			editActiveCodexField(t, path, "exporter", "")
			writeTestFile(t, path, append(readCodexConfig(t, path), "\n[otel.exporter.otlp-http]\nendpoint = \"http://127.0.0.1:18082/v1/logs\"\n"+
				"protocol = \"binary\"\n[otel.exporter.otlp-http.headers]\n\""+UsageTokenHeader+"\" = \""+testToken+"\"\n"...))
		},
		"exporter dotted in table": func(t *testing.T, path string) {
			layoutsRewrite(t, path, layoutsExpanded(""))
			replace("model = \"gpt\"\n", "model = \"gpt\"\n[otel]\n")(t, path)
		},
		"dotted rewrite + dotted-prefix subtable": func(t *testing.T, path string) {
			layoutsRewrite(t, path, layoutsLine("otel.KEY"))
			writeTestFile(t, path, append(readCodexConfig(t, path), "otel.resource.service = \"a\"\n[otel.resource.attrs]\nk = \"v\"\n"...))
		},
		"dotted beside [otel] (invalid)": replace("model = \"gpt\"\n", "model = \"gpt\"\notel.environment = \"x\"\n"),
		"header line deleted":            replace("[otel]\n", ""),
		"exporter commented out":         replace("\nexporter = ", "\n# exporter = "),
		"multiline inline (TOML 1.1)":    replace("\ntrace_exporter = { otlp-http = {", "\ntrace_exporter = {\n otlp-http = {"),
		"whole file CRLF":                replace("\n", "\r\n"),
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			manager, paths := layoutsEnable(t, "model = \"gpt\"\n[otel]\nlog_user_prompt = true\n")
			mutate(t, paths.CodexConfig)
			layoutsLog(t, "LAYOUTS_ACTIVE", readCodexConfig(t, paths.CodexConfig))
			layoutsDisable(t, manager, paths)
		})
	}
}
