package forwarder

import (
	"strings"
	"testing"

	"cursor/internal/reqdiag"
)

func TestForwarderSummaryCarriesChannelIDAndClass(t *testing.T) {
	recorder := newArtifactRecorder(nil, nil, nil)
	diag := reqdiag.NewRecorder()
	recorder.diag = diag
	_, _ = recorder.RecordLLMRequest("req-1", "run-1", "call-1", map[string]any{
		"provider": "anthropic", "model": "claude-x", "resolved_channel_id": "chan-abc",
		"request_knobs": map[string]any{"cache_frontier": map[string]any{"endpoint": "/v1/messages"}},
	})
	_, _ = recorder.RecordLLMSummary("req-1", "run-1", "call-1", map[string]any{
		"provider": "anthropic", "model": "claude-x", "started_at": "2026-10-07T01:02:03Z",
		"error":         "anthropic adapter status=429 body=key sk-ant-api03-SECRETSECRET exhausted",
		"failure_class": "rate_limited", "http_status": 429, "ttft_ms": int64(0), "duration_ms": int64(1234),
	})
	recent := diag.Recent(reqdiag.ClientCursor)
	if len(recent) != 1 {
		t.Fatalf("Cursor 失败摘要应进入环形缓冲: %#v", recent)
	}
	got := recent[0]
	if got.ChannelID != "chan-abc" || got.Class != reqdiag.ClassRateLimited || got.Status != 429 ||
		got.Origin != reqdiag.OriginUpstream || got.TotalMs != 1234 || got.Model != "claude-x" ||
		got.RequestID != "req-1" || got.Route != "/v1/messages" || got.At.IsZero() {
		t.Fatalf("摘要字段不对: %#v", got)
	}
	if strings.Contains(got.Error, "SECRET") || !strings.Contains(got.Error, "status=429") {
		t.Fatalf("错误摘要应脱敏但保留状态: %q", got.Error)
	}
	_, _ = recorder.RecordLLMSummary("req-2", "run-2", "call-2", map[string]any{
		"model": "claude-x", "failure_class": "ok", "http_status": 200,
	})
	if len(diag.Recent(reqdiag.ClientCursor)) != 1 {
		t.Fatal("成功调用不进最近失败")
	}
}
