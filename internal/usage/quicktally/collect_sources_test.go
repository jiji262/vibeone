package quicktally

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"cursor/internal/usage"
)

func writeQuickFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// quickFixtureHome 在临时 home 里各放一份 Claude Code 与 Codex 的会话文件。
func quickFixtureHome(t *testing.T) string {
	t.Helper()
	t.Setenv("CODEX_HOME", "")
	home := t.TempDir()
	writeQuickFixture(t, filepath.Join(home, ".claude", "projects", "demo", "s.jsonl"),
		`{"type":"assistant","timestamp":"2026-08-15T10:05:00.000Z","message":{"model":"claude-opus-5","usage":{"input_tokens":10,"output_tokens":5}}}`+"\n")
	writeQuickFixture(t, filepath.Join(home, ".codex", "sessions", "2026", "08", "15", "r.jsonl"),
		`{"timestamp":"2026-08-15T10:01:00.000Z","type":"turn_context","payload":{"type":"turn_context","model":"gpt-5.6-sol"}}`+"\n"+
			`{"timestamp":"2026-08-15T10:02:00.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":10}}}}`+"\n")
	return home
}

func collectedTools(rows []usage.QuickTallyRow) []string {
	tools := make([]string, 0, len(rows))
	for _, row := range rows {
		tools = append(tools, row.SourceTool)
	}
	sort.Strings(tools)
	return tools
}

// 只轻扫开启的来源:关闭的来源一个文件都不读;两个都开启时与改动前一样两边都扫。
func TestCollectReadsOnlyRequestedSources(t *testing.T) {
	home := quickFixtureHome(t)
	both := map[string]bool{usage.SourceClaude: true, usage.SourceCodex: true}
	cases := []struct {
		sources map[string]bool
		want    []string
	}{
		{both, []string{usage.SourceClaude, usage.SourceCodex}},
		{map[string]bool{usage.SourceClaude: true, usage.SourceCodex: false}, []string{usage.SourceClaude}},
		{map[string]bool{usage.SourceCodex: true}, []string{usage.SourceCodex}},
		{map[string]bool{}, []string{}},
	}
	for _, test := range cases {
		got := collectedTools(Collect(context.Background(), home, nil, test.sources))
		if !reflect.DeepEqual(got, test.want) {
			t.Fatalf("sources=%v 轻扫出 %v, 想要 %v", test.sources, got, test.want)
		}
	}
}
