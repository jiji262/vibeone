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

func TestClaudeQuickParseDeduplicatesContentBlocksAndReadsTTLCacheSplit(t *testing.T) {
	lines := strings.Join([]string{
		`{"type":"user","cwd":"C:\\work\\vibeone\\","timestamp":"2026-08-15T10:00:00.000Z"}`,
		// 同一次调用 (msg_1, req_1) 拆成两行，取最完整的最终快照，不能双计。
		`{"type":"assistant","uuid":"u1","requestId":"req_1","timestamp":"2026-08-15T10:05:00.000Z","message":{"id":"msg_1","model":"claude-sonnet-4-6","usage":{"input_tokens":10,"cache_read_input_tokens":300,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":100}}}}`,
		`{"type":"assistant","uuid":"u2","requestId":"req_1","timestamp":"2026-08-15T10:05:02.000Z","message":{"id":"msg_1","model":"claude-sonnet-4-6","usage":{"input_tokens":10,"cache_read_input_tokens":300,"output_tokens":45,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":100}}}}`,
	}, "\n")
	rows := parseClaudeFile("/tmp/claude-dedup.jsonl", strings.NewReader(lines))
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Project != "vibeone" || row.InputTokens != 10 || row.CacheReadTokens != 300 || row.CacheWriteTokens != 300 || row.OutputTokens != 45 {
		t.Fatalf("unexpected row = %+v", row)
	}
}

func TestCodexQuickParseHandlesTopLevelTypesAndDurableUsageMirrors(t *testing.T) {
	lines := strings.Join([]string{
		`{"timestamp":"2026-08-15T10:00:00.000Z","type":"session_meta","payload":{"id":"s1","cwd":"C:\\","git":{"repository_url":"https://github.com/acme/widget.git"}}}`,
		`{"timestamp":"2026-08-15T10:00:05.000Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-5.6-codex"}}}`,
		`{"timestamp":"2026-08-15T10:01:00.000Z","type":"turn_context","payload":{}}`,
		`{"timestamp":"2026-08-15T10:02:00.000Z","type":"token_usage_record","payload":{"usage":{"input_tokens":500,"cached_input_tokens":200,"output_tokens":80,"reasoning_output_tokens":20},"thread_token_usage":{"total_tokens":580}}}`,
		`{"timestamp":"2026-08-15T10:02:01.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":500,"cached_input_tokens":200,"output_tokens":80,"reasoning_output_tokens":20},"total_token_usage":{"total_tokens":400}}}}`,
	}, "\n")
	rows := parseCodexFile("/tmp/codex-durable.jsonl", strings.NewReader(lines))
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Project != "acme/widget" || row.Model != "gpt-5.6-codex" {
		t.Fatalf("unexpected identity = %+v", row)
	}
	if row.InputTokens != 300 || row.CacheReadTokens != 200 || row.OutputTokens != 60 || row.ReasoningTokens != 20 {
		t.Fatalf("unexpected counts = %+v", row)
	}
}
