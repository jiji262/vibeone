package claude

import (
	"path/filepath"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// 真机事故(2026-08-16):Claude Code 把一次 API 调用按 content block 拆成多行 JSONL,
// 每行 uuid 不同却带同一份(或流式中途快照的)usage——按行入库把同一次调用的
// 输入/缓存重复累加,30 天实测虚高约 2 倍(23.5B vs 去重后 11.9B)。
// 契约:同一 (message.id, requestId) 只产出一条请求,且取 usage 最完整的那条。
func TestSameAPICallAcrossLinesCountsOnce(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "one-call.jsonl")
	// 三行同属一次调用:输入/缓存一致,输出从流式中途的 5 递增到最终的 90。
	line := func(uuid string, output int) string {
		return `{"type":"assistant","timestamp":"2026-08-12T01:00:0` + string(rune('0'+output%10)) +
			`Z","uuid":"` + uuid + `","requestId":"req_same","message":{"id":"msg_same",` +
			`"model":"claude-test","usage":{"input_tokens":2,"cache_read_input_tokens":45958,` +
			`"cache_creation_input_tokens":2975,"output_tokens":` + stringInt(output) + `}}}`
	}
	writeClaudeFile(t, path, line("uuid-a", 5)+"\n"+line("uuid-b", 7)+"\n"+line("uuid-c", 9)+"\n")
	instance, candidate := pagedClaudeCollector(t, root)

	pages := captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate})

	var requests []usage.LogicalRequest
	for _, page := range pages {
		requests = append(requests, page.batch.Requests...)
	}
	if len(requests) != 1 {
		t.Fatalf("同一次调用产出 %d 条请求,应为 1 条", len(requests))
	}
	tokens := requests[0].TokenUsage
	if tokens.InputNonCached == nil || *tokens.InputNonCached != 2 {
		t.Fatalf("输入被重复累加: %#v", tokens.InputNonCached)
	}
	if tokens.InputCacheRead == nil || *tokens.InputCacheRead != 45958 {
		t.Fatalf("缓存读被重复累加: %#v", tokens.InputCacheRead)
	}
	// 胜者按 usage 总量选,最终那条(output 最大)应当入库。
	if tokens.OutputNonReasoning == nil || *tokens.OutputNonReasoning != 9 {
		t.Fatalf("输出 = %#v, 应取最完整的那条(9)", tokens.OutputNonReasoning)
	}
}

// 缺 message.id / requestId 的老日志退化为按行语义,不能因此丢数据。
func TestLinesWithoutCallIdentityStillCountPerLine(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "legacy.jsonl")
	writeClaudeFile(t, path, usageLine("legacy-a", 11)+"\n"+usageLine("legacy-b", 13)+"\n")
	instance, candidate := pagedClaudeCollector(t, root)

	pages := captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate})

	total := int64(0)
	count := 0
	for _, page := range pages {
		for _, request := range page.batch.Requests {
			count++
			if request.TokenUsage.InputNonCached != nil {
				total += *request.TokenUsage.InputNonCached
			}
		}
	}
	if count != 2 || total != 24 {
		t.Fatalf("无调用身份的行 = %d 条 / 输入合计 %d, 应为 2 条 / 24", count, total)
	}
}

func TestUsageKeyPrefersCallIdentityOverLineUUID(t *testing.T) {
	withCall := rawRecord{UUID: "line-1", RequestID: "req-1"}
	withCall.Message.ID = "msg-1"
	sameCall := rawRecord{UUID: "line-2", RequestID: "req-1"}
	sameCall.Message.ID = "msg-1"
	if withCall.usageKey() != sameCall.usageKey() {
		t.Fatal("同一次调用的两行应得到相同的 key")
	}
	onlyRequest := rawRecord{UUID: "line-3", RequestID: "req-2"}
	if onlyRequest.usageKey() == "line-3" {
		t.Fatal("有 requestId 时不应退回行 uuid")
	}
	bare := rawRecord{UUID: "line-4"}
	if bare.usageKey() != "line-4" {
		t.Fatalf("无调用身份时应退回行 uuid, 得到 %q", bare.usageKey())
	}
	if (rawRecord{}).usageKey() != "" {
		t.Fatal("完全没有身份的记录应给出空 key(调用方据此跳过)")
	}
}
