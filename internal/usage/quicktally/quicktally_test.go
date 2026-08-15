package quicktally

import (
	"strings"
	"testing"
	"time"
)

// 结构取自真机文件实测:claude 顶层 type/timestamp/cwd + message.usage;
// codex 的 model 在 turn_context 行,token_count 行只有计数。
func TestClaudeQuickParseAggregatesAssistantUsage(t *testing.T) {
	lines := strings.Join([]string{
		`{"type":"user","cwd":"/Users/x/codes/demo","timestamp":"2026-08-15T10:00:00.000Z"}`,
		`{"type":"assistant","timestamp":"2026-08-15T10:05:00.000Z","message":{"model":"claude-opus-5","usage":{"input_tokens":10,"cache_creation_input_tokens":700,"cache_read_input_tokens":300,"output_tokens":50}}}`,
		`{"type":"assistant","timestamp":"2026-08-15T10:20:00.000Z","message":{"model":"claude-opus-5","usage":{"input_tokens":5,"cache_read_input_tokens":100,"output_tokens":20}}}`,
		`not json at all`,
	}, "\n")
	rows := parseClaudeFile("/tmp/s.jsonl", strings.NewReader(lines))
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1 (同模型同 30 分钟桶聚合)", len(rows))
	}
	row := rows[0]
	if row.Model != "claude-opus-5" || row.Project != "demo" || row.SourceTool != "claude-code" {
		t.Fatalf("row identity = %+v", row)
	}
	if row.InputTokens != 15 || row.CacheReadTokens != 400 || row.CacheWriteTokens != 700 || row.OutputTokens != 70 {
		t.Fatalf("row counts = %+v", row)
	}
	if !row.BucketStart.Equal(time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("bucket = %v", row.BucketStart)
	}
}

func TestCodexQuickParseTracksModelFromTurnContext(t *testing.T) {
	lines := strings.Join([]string{
		`{"timestamp":"2026-08-15T10:00:00.000Z","type":"session_meta","payload":{"type":"session_meta","cwd":"/Users/x/codes/copilot"}}`,
		`{"timestamp":"2026-08-15T10:01:00.000Z","type":"turn_context","payload":{"type":"turn_context","model":"gpt-5.6-sol"}}`,
		`{"timestamp":"2026-08-15T10:02:00.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000,"cached_input_tokens":800,"output_tokens":100,"reasoning_output_tokens":30}}}}`,
		`{"timestamp":"2026-08-15T10:40:00.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":200,"cached_input_tokens":0,"output_tokens":50,"reasoning_output_tokens":0}}}}`,
	}, "\n")
	rows := parseCodexFile("/tmp/r.jsonl", strings.NewReader(lines))
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (两个 30 分钟桶)", len(rows))
	}
	for _, row := range rows {
		if row.Model != "gpt-5.6-sol" || row.Project != "copilot" || row.SourceTool != "codex" {
			t.Fatalf("row identity = %+v", row)
		}
	}
	var first = rows[0]
	if rows[1].BucketStart.Before(rows[0].BucketStart) {
		first = rows[1]
	}
	if first.InputTokens != 200 || first.CacheReadTokens != 800 || first.OutputTokens != 70 || first.ReasoningTokens != 30 {
		t.Fatalf("first bucket = %+v", first)
	}
}

func TestQuickParseSurvivesGarbageAndEmptyFiles(t *testing.T) {
	if rows := parseClaudeFile("/tmp/e.jsonl", strings.NewReader("")); len(rows) != 0 {
		t.Fatalf("empty file rows = %d", len(rows))
	}
	if rows := parseCodexFile("/tmp/g.jsonl", strings.NewReader("garbage\n{}\n")); len(rows) != 0 {
		t.Fatalf("garbage rows = %d", len(rows))
	}
}
