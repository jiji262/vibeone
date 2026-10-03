package overlay

import (
	"reflect"
	"strings"
	"testing"
)

// 对抗式:原配置用根级点号键(otel.x = …)时,冲突恢复在各种 TOML 边界写法下必须合法且语义正确。
// go.mod 无第三方 TOML 库:语义校验用包内解析器(advOTelTree);`go test -v` 的 RESTORED 行可交给 python3 tomllib 复核。
// 每个场景:写原文件 → Enable → 生效期间改接管字段制造冲突 → Disable。

const (
	advUserExporter = `{ otlp-http = { endpoint = "https://user.example/v1/logs", protocol = "json" } }`
	advUserGRPC     = `{ otlp-grpc = { endpoint = "https://grpc.example:4317" } }`
	advSubtable     = "\n[otel.trace_exporter.otlp-http]\nendpoint = \"https://mine\"\nprotocol = \"json\"\n"
)

type advEdit struct{ key, value string } // value 为空 = 删掉这一行

type advCase struct {
	original  string
	edits     []advEdit
	appendix  string            // 生效期间用户追加到文件末尾的内容
	want      map[string]string // 恢复后 otel 子树的全部赋值:路径 → 值(比较前规范化)
	contains  []string
	conflicts []string
}

var advTraceEdit = []advEdit{{"trace_exporter", `"none"`}}

func advTrace(extra map[string]string) map[string]string {
	extra["trace_exporter"] = `"none"`
	return extra
}

// advOTelTree 收集 otel.* 的全部赋值:根级点号键 + [otel] / [otel.*] 表内;同一路径出现两次即失败。
func advOTelTree(t *testing.T, data []byte) map[string]string {
	t.Helper()
	tree := map[string]string{}
	add := func(prefix, parts []string, value []byte) {
		path := strings.Join(append(append([]string{}, prefix...), parts...), ".")
		if _, duplicate := tree[path]; duplicate {
			t.Fatalf("otel.%s 重复定义:\n%s", path, data)
		}
		tree[path] = string(canonicalTOMLValue(value))
	}
	headers := collectTOMLHeaders(data)
	limit := len(data)
	if len(headers) > 0 {
		limit = headers[0].start
	}
	root, err := scanTOMLAssignments(data, 0, limit)
	requireNoError(t, err)
	for _, field := range root {
		if len(field.parts) >= 2 && field.parts[0] == "otel" {
			add(nil, field.parts[1:], field.value)
		}
	}
	for index, header := range headers {
		if !header.otel || header.array {
			continue
		}
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		fields, err := codexRootAssignments(data[header.start:end])
		requireNoError(t, err)
		for _, field := range fields {
			add(header.parts[1:], field.parts, field.value)
		}
	}
	return tree
}

// runAdvRound 跑一轮 Enable → 改动 → Disable(不写原文件),返回恢复结果。
func runAdvRound(t *testing.T, manager *Manager, paths Paths, tc advCase) []byte {
	t.Helper()
	mustEnable(t, manager, Codex)
	active := readCodexConfig(t, paths.CodexConfig)
	requireNoError(t, validateCodex(active))
	activeTree := advOTelTree(t, active)
	for _, key := range codexOwnedFields {
		if !strings.Contains(activeTree[key], "127.0.0.1:18082") && key != "log_user_prompt" {
			t.Fatalf("生效期间 otel.%s 不是本机 exporter:\n%s", key, active)
		}
	}
	for _, edit := range tc.edits {
		editActiveCodexField(t, paths.CodexConfig, edit.key, edit.value)
	}
	if tc.appendix != "" {
		writeTestFile(t, paths.CodexConfig, append(readCodexConfig(t, paths.CodexConfig), tc.appendix...))
	}
	data := disableAndReadCodex(t, manager, paths)
	t.Logf("RESTORED %q", data)
	if strings.Contains(string(data), "127.0.0.1:18082") {
		t.Fatalf("本机 exporter 残留:\n%s", data)
	}
	for _, want := range append([]string{`model = "gpt"`}, tc.contains...) {
		if !strings.Contains(string(data), want) {
			t.Fatalf("缺 %q:\n%s", want, data)
		}
	}
	want := make(map[string]string, len(tc.want))
	for path, value := range tc.want {
		want[path] = string(canonicalTOMLValue([]byte(value)))
	}
	if got := advOTelTree(t, data); !reflect.DeepEqual(got, want) {
		t.Fatalf("otel 子树 = %v\nwant %v:\n%s", got, want, data)
	}
	state := readCodexManifest(t, paths)
	if state.Active || strings.Join(state.Conflicts, ",") != strings.Join(tc.conflicts, ",") {
		t.Fatalf("manifest active=%v conflicts=%v, want %v", state.Active, state.Conflicts, tc.conflicts)
	}
	return data
}

func runAdvCases(t *testing.T, cases map[string]advCase) {
	t.Helper()
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(tc.original))
			runAdvRound(t, manager, paths, tc)
		})
	}
}

var traceOnly = []string{"otel.trace_exporter"}

// 场景 1:首段带引号、空白、tab、转义、缩进。
func TestDottedAdversarialFirstSegmentForms(t *testing.T) {
	runAdvCases(t, advCases{
		"double quoted": {original: "model = \"gpt\"\n\"otel\".exporter = \"none\"\n"},
		"spaced dot":    {original: "model = \"gpt\"\notel . exporter = \"none\"\n"},
		"literal+tab":   {original: "model = \"gpt\"\n'otel'\t.\t\"exporter\" = \"none\"\n"},
		"escaped":       {original: "model = \"gpt\"\n\"ot\\u0065l\".exporter = \"none\"\n"},
		"indented":      {original: "model = \"gpt\"\n  otel.exporter = \"none\"\n"},
	}.withTrace(map[string]string{"exporter": `"none"`}))
}

// 场景 2:第二段及更深键段带引号、键内含点、值内含点。
func TestDottedAdversarialQuotedInnerSegments(t *testing.T) {
	runAdvCases(t, advCases{
		"quoted second": {original: "model = \"gpt\"\notel.\"exporter\" = \"none\"\n",
			want: advTrace(map[string]string{"exporter": `"none"`})},
		"quoted nested": {original: "model = \"gpt\"\notel.exporter.\"otlp-http\".endpoint = \"https://a.b/c\"\notel.exporter.\"otlp-http\".protocol = \"json\"\n",
			want: advTrace(map[string]string{"exporter.otlp-http.endpoint": `"https://a.b/c"`, "exporter.otlp-http.protocol": `"json"`})},
		"dot inside quoted key": {original: "model = \"gpt\"\notel.exporter.otlp-http.headers.\"x.trace.id\" = \"v.1\"\notel.\"log_user_prompt\" = true\n",
			want: advTrace(map[string]string{"exporter.otlp-http.headers.x.trace.id": `"v.1"`, "log_user_prompt": "true"})},
		"probe: non-owned sibling": {original: "model = \"gpt\"\notel.environment = \"prod\"\notel.exporter = \"none\"\n",
			want: advTrace(map[string]string{"environment": `"prod"`, "exporter": `"none"`})},
	}.withTrace(nil))
}

// 场景 3:内联表与跨行值(跨行数组字段是合成值,Codex 本身没有数组型接管字段)。
func TestDottedAdversarialMultilineValues(t *testing.T) {
	inline := `{ otlp-http = { endpoint = "https://x/#frag", protocol = "binary" } }`
	array := "[\n  [\"[otel]\"],\n  \"b\", # c\n]"
	runAdvCases(t, advCases{
		"inline table": {original: "model = \"gpt\"\notel.exporter = " + inline + " # c\n",
			want: advTrace(map[string]string{"exporter": inline})},
		"multiline basic string": {original: "model = \"gpt\"\notel.exporter = \"\"\"\nnone\"\"\"\n",
			want: advTrace(map[string]string{"exporter": "\"\"\"\nnone\"\"\""})},
		"multiline literal string": {original: "model = \"gpt\"\notel.exporter = '''\nnone'''\n",
			want: advTrace(map[string]string{"exporter": "'''\nnone'''"})},
		"multiline array (synthetic)": {original: "model = \"gpt\"\notel.exporter.otlp-http.endpoint = \"https://x\"\notel.exporter.otlp-http.extra = " + array + "\n",
			want: advTrace(map[string]string{"exporter.otlp-http.endpoint": `"https://x"`, "exporter.otlp-http.extra": array})},
	}.withTrace(nil))
}

// 场景 4:行尾注释、CRLF、点号行之间夹注释、文件末尾无换行。
func TestDottedAdversarialCommentsAndLineEndings(t *testing.T) {
	both := advTrace(map[string]string{"exporter": `"none"`, "log_user_prompt": "true"})
	runAdvCases(t, advCases{
		"comments": {original: "model = \"gpt\"\notel.exporter = \"none\" # 行尾注释\n# 夹在中间\notel.log_user_prompt = true # 第二条\n",
			want: both, contains: []string{"# 行尾注释", "# 夹在中间", "# 第二条"}},
		"crlf": {original: "model = \"gpt\"\r\notel.exporter = \"none\"\r\n# mid\r\notel.log_user_prompt = true\r\n", want: both},
		"crlf before table": {original: "model = \"gpt\"\r\notel.exporter = \"none\"\r\notel.log_user_prompt = true\r\n\r\n[projects.\"/w\"]\r\ntrust_level = \"trusted\"\r\n",
			want: both, contains: []string{"trust_level = \"trusted\""}},
		"no trailing newline": {original: "model = \"gpt\"\notel.log_user_prompt = true\notel.exporter = \"none\" # eof", want: both},
	}.withTrace(nil))
}

// 场景 5:根级点号键与 [otel.*] 子表并存(原文件里并存,或生效期间用户改写成子表)。
// 根级 otel.x 后再出现 [otel.y.z] 是合法 TOML(规范:可用 [table] 定义点号键所建表的子表)。
func TestDottedAdversarialDottedWithSubtables(t *testing.T) {
	original := "model = \"gpt\"\notel.log_user_prompt = true\n" + advSubtable
	dotted := "model = \"gpt\"\notel.exporter = \"none\"\n"
	withSection := func(extra map[string]string) map[string]string {
		extra["trace_exporter.otlp-http.endpoint"], extra["trace_exporter.otlp-http.protocol"] = `"https://mine"`, `"json"`
		return extra
	}
	rewrite := []advEdit{{"trace_exporter", ""}}
	runAdvCases(t, map[string]advCase{
		"original subtable, conflict elsewhere": {original: original, edits: []advEdit{{"exporter", `"none"`}},
			want: withSection(map[string]string{"exporter": `"none"`, "log_user_prompt": "true"}), conflicts: []string{"otel.exporter"}},
		"original subtable, conflict on it": {original: original, edits: advTraceEdit,
			want: advTrace(map[string]string{"log_user_prompt": "true"}), conflicts: traceOnly},
		"user rewrites as subtable, otel dissolves": {original: dotted, edits: rewrite, appendix: advSubtable,
			want: withSection(map[string]string{"exporter": `"none"`}), conflicts: traceOnly},
		"control: user rewrites as subtable, otel kept": {original: dotted, appendix: advSubtable,
			edits:     append(rewrite, advEdit{"metrics_exporter", `"none"`}),
			want:      withSection(map[string]string{"exporter": `"none"`, "metrics_exporter": `"none"`}),
			conflicts: []string{"otel.trace_exporter", "otel.metrics_exporter"}},
	})
}

// 场景 6:冲突恰好落在原值以点号写的那个字段本身——原值不能插回,用户值(含删除)保留。
func TestDottedAdversarialConflictOnDottedField(t *testing.T) {
	original := "model = \"gpt\"\notel.exporter = \"none\"\notel.log_user_prompt = true\n"
	exporterOnly := []string{"otel.exporter"}
	runAdvCases(t, map[string]advCase{
		"user changed": {original: original, edits: []advEdit{{"exporter", advUserExporter}},
			want: map[string]string{"exporter": advUserExporter, "log_user_prompt": "true"}, conflicts: exporterOnly},
		"user deleted": {original: original, edits: []advEdit{{"exporter", ""}},
			want: map[string]string{"log_user_prompt": "true"}, conflicts: exporterOnly},
		"nested original, user changed": {
			original: "model = \"gpt\"\notel.exporter.otlp-http.endpoint = \"https://a\"\notel.exporter.otlp-http.protocol = \"json\"\n",
			edits:    []advEdit{{"exporter", `"none"`}}, want: map[string]string{"exporter": `"none"`}, conflicts: exporterOnly},
	})
}

// 场景 7:多字段同时冲突,随后在冲突 manifest 之上再 Enable/Disable 两轮。
func TestDottedAdversarialReenableAfterConflict(t *testing.T) {
	t.Run("table kept", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.exporter = \"none\"\notel.trace_exporter = \"none\" # t\notel.log_user_prompt = true\n"))
		runAdvRound(t, manager, paths, advCase{
			edits:     []advEdit{{"exporter", advUserExporter}, {"metrics_exporter", ""}},
			want:      map[string]string{"exporter": advUserExporter, "trace_exporter": `"none"`, "log_user_prompt": "true"},
			contains:  []string{"# t"},
			conflicts: []string{"otel.exporter", "otel.metrics_exporter"},
		})
		second := runAdvRound(t, manager, paths, advCase{
			edits:     []advEdit{{"trace_exporter", advUserGRPC}},
			want:      map[string]string{"exporter": advUserExporter, "trace_exporter": advUserGRPC, "log_user_prompt": "true"},
			conflicts: traceOnly,
		})
		mustEnable(t, manager, Codex)
		requireNoError(t, manager.Disable(Codex))
		assertFileBytes(t, paths.CodexConfig, second)
	})
	t.Run("table dissolved", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.exporter = \"none\"\notel.log_user_prompt = true\n"))
		runAdvRound(t, manager, paths, advCase{
			edits:     []advEdit{{"trace_exporter", ""}, {"metrics_exporter", ""}},
			want:      map[string]string{"exporter": `"none"`, "log_user_prompt": "true"},
			conflicts: []string{"otel.trace_exporter", "otel.metrics_exporter"},
		})
		runAdvRound(t, manager, paths, advCase{
			edits:     advTraceEdit,
			want:      advTrace(map[string]string{"exporter": `"none"`, "log_user_prompt": "true"}),
			conflicts: traceOnly,
		})
	})
}

type advCases map[string]advCase

// withTrace 给未显式设定的用例补上默认冲突:生效期间把 trace_exporter 改成 "none"。
func (cases advCases) withTrace(want map[string]string) map[string]advCase {
	for name, tc := range cases {
		tc.edits, tc.conflicts = advTraceEdit, traceOnly
		if tc.want == nil {
			tc.want = advTrace(copyAdvMap(want))
		}
		cases[name] = tc
	}
	return cases
}

func copyAdvMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// 场景 5 补充:上一条失败时 Disable 是否可重试成功、token 是否残留(用于判定是不是「永久失败」)。
func TestDottedAdversarialSubtableRewriteDisableIsRetryable(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\notel.exporter = \"none\"\n"))
	mustEnable(t, manager, Codex)
	editActiveCodexField(t, paths.CodexConfig, "trace_exporter", "")
	writeTestFile(t, paths.CodexConfig, append(readCodexConfig(t, paths.CodexConfig), advSubtable...))
	for attempt := 1; attempt <= 2; attempt++ {
		if err := manager.Disable(Codex); err != nil {
			leaked := strings.Contains(string(readCodexConfig(t, paths.CodexConfig)), testToken)
			t.Errorf("第 %d 次 Disable 失败(本机 token 仍在 config.toml: %v): %v", attempt, leaked, err)
		}
	}
}
