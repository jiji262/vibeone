package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func durableLine(at string, in, cached, out, reasoning, threadTotal int) string {
	return `{"timestamp":"` + at + `","type":"token_usage_record","payload":{"usage":{"input_tokens":` +
		itoa(in) + `,"cached_input_tokens":` + itoa(cached) + `,"output_tokens":` + itoa(out) +
		`,"reasoning_output_tokens":` + itoa(reasoning) + `},"thread_token_usage":{"input_tokens":` +
		itoa(in) + `,"cached_input_tokens":` + itoa(cached) + `,"output_tokens":` + itoa(out) +
		`,"reasoning_output_tokens":` + itoa(reasoning) + `,"total_tokens":` + itoa(threadTotal) + `},"secret_prompt":"redact-me"}}`
}

func uiMirrorLine(at string, in, cached, out, reasoning, uiTotal int) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":` +
		itoa(in) + `,"cached_input_tokens":` + itoa(cached) + `,"output_tokens":` + itoa(out) +
		`,"reasoning_output_tokens":` + itoa(reasoning) + `},"total_token_usage":{"total_tokens":` + itoa(uiTotal) + `}}}}`
}

func TestDurableUsageRecordsDeduplicateUIMirrorsWithDivergingTotals(t *testing.T) {
	content := strings.Join([]string{
		baseMeta("durable-mirror"),
		`{"timestamp":"2026-08-09T04:00:01Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-5.6-codex"}}}`,
		`{"timestamp":"2026-08-09T04:00:02Z","type":"turn_context","payload":{}}`,
		durableLine("2026-08-09T04:00:03Z", 120, 20, 30, 10, 150),
		// UI 镜像携带不同的累计 total_tokens(90)，仍应被 pendingUsageMirror 抑制。
		uiMirrorLine("2026-08-09T04:00:04Z", 120, 20, 30, 10, 90),
		// 第二轮只有传统 token_count，且其 UI total_tokens(150) 恰好等于上一轮 durable 的 thread total(150)：
		// 两条序列独立去重，不能被误判为重复。
		`{"timestamp":"2026-08-09T04:00:05Z","type":"turn_context","payload":{}}`,
		uiMirrorLine("2026-08-09T04:00:06Z", 60, 0, 0, 0, 150),
	}, "\n") + "\n"

	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	session := onlySession(t, batches)
	assertUsage(t, session.TokenUsage, 160, 20, 20, 10)
	if len(batches[0].Requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(batches[0].Requests))
	}
	if batches[0].Requests[0].Model != "gpt-5.6-codex" {
		t.Fatalf("model from thread_settings_applied = %q, want gpt-5.6-codex", batches[0].Requests[0].Model)
	}
}

func TestDurableUsageRecordIncrementalCheckpointSuppressesAppendedUIMirror(t *testing.T) {
	initial := strings.Join([]string{
		baseMeta("durable-checkpoint"),
		`{"timestamp":"2026-08-09T04:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		durableLine("2026-08-09T04:00:02Z", 100, 40, 25, 5, 125),
	}, "\n") + "\n"
	home, path := writeHomeSession(t, initial)
	t.Setenv("CODEX_HOME", home)
	collector := New()
	firstBatches, _ := discoverAndScan(t, collector, usage.DefaultSettings(), nil)
	firstSession := onlySession(t, firstBatches)
	assertUsage(t, firstSession.TokenUsage, 60, 40, 20, 5)
	if firstBatches[0].Checkpoint == nil {
		t.Fatal("expected complete checkpoint after first scan")
	}

	// 追加滞后写入的 UI 镜像行：从 checkpoint 续扫必须识别 pendingUsageMirror 而不双计。
	appendFile(t, path, uiMirrorLine("2026-08-09T04:00:03Z", 100, 40, 25, 5, 80)+"\n")
	cursors := map[string]base.Cursor{firstBatches[0].Checkpoint.Scope: *firstBatches[0].Checkpoint}
	secondBatches, _ := discoverAndScan(t, collector, usage.DefaultSettings(), cursors)
	secondSession := onlySession(t, secondBatches)
	assertUsage(t, secondSession.TokenUsage, 60, 40, 20, 5)
	if len(secondBatches[0].Requests) != 0 {
		t.Fatalf("incremental mirror append emitted %d extra requests, want 0", len(secondBatches[0].Requests))
	}
}

func TestDurableUsageRecordAdvancesCumulativeFallbackAndRejectsMalformedRecords(t *testing.T) {
	content := strings.Join([]string{
		baseMeta("durable-malformed-and-delta"),
		`{"timestamp":"2026-08-09T04:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		// 第一条合法 durable 记录: in=100, out=50, total=150
		durableLine("2026-08-09T04:00:02Z", 100, 0, 50, 0, 150),
		// 中间插入一条负数损坏的 durable 记录：必须拒绝入账，同时清掉上一条留下的镜像等待，
		// 这样后面同样 100/50 的真实传统调用才不会被当成第一条的滞后镜像吞掉。
		`{"timestamp":"2026-08-09T04:00:03Z","type":"token_usage_record","payload":{"usage":{"input_tokens":-5,"output_tokens":10},"thread_token_usage":{"total_tokens":160}}}`,
		uiMirrorLine("2026-08-09T04:00:04Z", 100, 0, 50, 0, 200),
		// 再来一条仅含累计值的旧式 token_count(无 last_token_usage)：基线已推进到 200(in=0? total_token_usage 见下)
		`{"timestamp":"2026-08-09T04:00:05Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		durableLine("2026-08-09T04:00:06Z", 200, 0, 80, 0, 280),
		`{"timestamp":"2026-08-09T04:00:07Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		`{"timestamp":"2026-08-09T04:00:08Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":230,"output_tokens":95,"total_tokens":325}}}}`,
	}, "\n") + "\n"

	home, _ := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	session := onlySession(t, batches)
	// 100/50 + 100/50 + 200/80 + delta(230-200=30, 95-80=15) = 430 / 195
	assertUsage(t, session.TokenUsage, 430, 0, 195, 0)
}

func TestDurableUsageRecordsRespectForkReplayBoundaryAndStripPrivateFields(t *testing.T) {
	normalized := normalizeRolloutRecord(rolloutRecord{
		Timestamp: "2026-08-09T04:00:02Z",
		Type:      "token_usage_record",
		Payload:   []byte(`{"usage":{"input_tokens":50,"output_tokens":10},"thread_token_usage":{"total_tokens":60},"prompt":"top-secret"}`),
	})
	if strings.Contains(string(normalized.Payload), "top-secret") {
		t.Fatalf("normalized payload leaked private field: %s", string(normalized.Payload))
	}

	home := t.TempDir()
	parentPath := filepath.Join(home, "sessions", "2026", "08", "09", "rollout-parent.jsonl")
	childPath := filepath.Join(home, "sessions", "2026", "08", "09", "rollout-child.jsonl")
	if err := os.MkdirAll(filepath.Dir(parentPath), 0o700); err != nil {
		t.Fatal(err)
	}
	parentPrefix := strings.Join([]string{
		`{"timestamp":"2026-08-09T04:00:00Z","type":"session_meta","payload":{"id":"parent-s","timestamp":"2026-08-09T04:00:00Z","cwd":"C:\\work\\demo\\"}}`,
		`{"timestamp":"2026-08-09T04:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		durableLine("2026-08-09T04:00:02Z", 80, 0, 20, 0, 100),
	}, "\n") + "\n"
	childContent := strings.Join([]string{
		`{"timestamp":"2026-08-09T04:05:00Z","type":"session_meta","payload":{"id":"child-s","forked_from_id":"parent-s","timestamp":"2026-08-09T04:05:00Z","cwd":"C:\\"}}`,
		`{"timestamp":"2026-08-09T04:00:01Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		durableLine("2026-08-09T04:00:02Z", 80, 0, 20, 0, 100),
		`{"timestamp":"2026-08-09T04:05:01Z","type":"event_msg","payload":{"type":"task_started","started_at":1786248301000}}`,
		`{"timestamp":"2026-08-09T04:05:02Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`,
		durableLine("2026-08-09T04:05:03Z", 30, 0, 10, 0, 140),
	}, "\n") + "\n"
	if err := os.WriteFile(parentPath, []byte(parentPrefix), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childPath, []byte(childContent), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	collector := New()
	candidates, err := collector.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if err := collector.PrepareScanRun(context.Background(), candidates); err != nil {
		t.Fatal(err)
	}
	var batches []usage.IngestBatch
	for _, candidate := range candidates {
		prepared, err := collector.PrepareScan(context.Background(), candidate)
		if err != nil {
			t.Fatal(err)
		}
		batch, _, err := collector.Scan(context.Background(), prepared, base.Cursor{})
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, batch)
	}
	summary := summarizeBatches(batches)
	if len(summary) != 2 {
		t.Fatalf("summary = %#v", summary)
	}
	// child-s 排在前面: 应只计分叉后的 30/10，且裸盘符 C:\ 归一为 unknown；parent-s 计 80/20，C:\work\demo\ 归一为 demo。
	if summary[0].NativeID != "child-s" || summary[0].InputNonCached != 30 || summary[0].OutputNonReasoning != 10 || summary[0].Project != "unknown" {
		t.Fatalf("child summary = %#v", summary[0])
	}
	if summary[1].NativeID != "parent-s" || summary[1].InputNonCached != 80 || summary[1].OutputNonReasoning != 20 || summary[1].Project != "demo" {
		t.Fatalf("parent summary = %#v", summary[1])
	}
}
