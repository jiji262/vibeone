package claude

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// wipedCounts 是 Claude Code 压缩历史时留下的副本:主计数全部清零,有时漏掉缓存写入的细分没清。
const wipedCounts = `{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0,` +
	`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":855}}`

// 清零的副本没有用量可记:得分为 0,采集时跳过。有一项主计数大于 0 就是真的调用。
func TestWipedCopyHasNoUsage(t *testing.T) {
	score := func(counts string) int64 {
		tokens, err := normalizeUsage(json.RawMessage(counts))
		if err != nil {
			t.Fatal(err)
		}
		total, err := usageScore(tokens)
		if err != nil {
			t.Fatal(err)
		}
		return total
	}
	if got := score(wipedCounts); got != 0 {
		t.Fatalf("wiped copy has %d tokens", got)
	}
	for _, key := range []string{"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "output_tokens"} {
		if got := score(strings.Replace(wipedCounts, `"`+key+`":0`, `"`+key+`":5`, 1)); got < 855 {
			t.Errorf("call with %s=5 has %d tokens, want its cache write counted", key, got)
		}
	}
}

// 日志里只剩清零的副本时不记这次调用:已经入账的不能被它改写,没入账的也说不出用了多少。
func TestWipedCopyIsNotACall(t *testing.T) {
	line := func(id, counts string) string {
		return `{"type":"assistant","timestamp":"2026-09-16T01:00:00Z","uuid":"` + id + `","requestId":"req_` + id +
			`","message":{"id":"msg_` + id + `","model":"claude-test","usage":` + counts + `}}` + "\n"
	}
	root := t.TempDir()
	writeClaudeFile(t, filepath.Join(root, "projects", "p", "compacted.jsonl"),
		line("copy", wipedCounts)+line("next", `{"input_tokens":3,"output_tokens":4}`))
	instance, candidate := pagedClaudeCollector(t, root)
	var requests []usage.LogicalRequest
	for _, page := range captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate}) {
		requests = append(requests, page.batch.Requests...)
	}
	if len(requests) != 1 || *requests[0].TokenUsage.OutputNonReasoning != 4 {
		t.Fatalf("calls in a compacted log = %#v, want only the new one", requests)
	}
}
