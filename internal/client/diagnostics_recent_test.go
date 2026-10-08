package client

import (
	"testing"
	"time"

	"cursor/internal/reqdiag"
)

func recordDiagnosticSummary(recorder *reqdiag.Recorder, client string, status int, at time.Time, requestID string) {
	class := reqdiag.ClassifyHTTPStatus(status)
	if status < 400 {
		class = reqdiag.ClassStreamInterrupted
	}
	recorder.Record(reqdiag.Summary{Client: client, Class: class, Status: status, At: at, RequestID: requestID})
}

// 状态筛选在后端的整个环形缓冲上做:最旧的那条 5xx 埋在 49 条 429 之下,照样要能筛出来
// (Silk 只筛当前页,翻不到的失败等于没有)。
func TestRecentRequestFilterScansWholeBuffer(t *testing.T) {
	recorder := reqdiag.NewRecorder()
	base := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	recordDiagnosticSummary(recorder, reqdiag.ClientCodex, 502, base, "codex-oldest-502")
	for index := 1; index < 50; index++ {
		recordDiagnosticSummary(recorder, reqdiag.ClientCodex, 429, base.Add(time.Duration(index)*time.Second), "")
	}
	recordDiagnosticSummary(recorder, reqdiag.ClientCursor, 503, base.Add(time.Minute), "cursor-503")
	recordDiagnosticSummary(recorder, reqdiag.ClientClaudeCode, 200, base.Add(2*time.Minute), "claude-stream")

	codex5xx := filterRecentSummaries(recorder, RecentRequestQuery{ClientID: reqdiag.ClientCodex, Status: "5xx"})
	if len(codex5xx) != 1 || codex5xx[0].RequestID != "codex-oldest-502" {
		t.Fatalf("应从整个缓冲里筛出最旧的 5xx: %+v", codex5xx)
	}
	all5xx := filterRecentSummaries(recorder, RecentRequestQuery{Status: "5xx"})
	if len(all5xx) != 2 || all5xx[0].RequestID != "cursor-503" || all5xx[1].RequestID != "codex-oldest-502" {
		t.Fatalf("不限客户端时合并三个工具并按时间新到旧: %+v", all5xx)
	}
	if got := filterRecentSummaries(recorder, RecentRequestQuery{Status: "4xx"}); len(got) != 49 {
		t.Fatalf("4xx 应有 49 条: %d", len(got))
	}
	other := filterRecentSummaries(recorder, RecentRequestQuery{Status: "other"})
	if len(other) != 1 || other[0].RequestID != "claude-stream" {
		t.Fatalf("其他状态(如开流后中断的 200)单独一组: %+v", other)
	}
	if got := filterRecentSummaries(recorder, RecentRequestQuery{}); len(got) != 52 {
		t.Fatalf("不筛选时返回全部 52 条: %d", len(got))
	}
}

func TestRecentRequestFilterRejectsUnknownValues(t *testing.T) {
	recorder := reqdiag.NewRecorder()
	recordDiagnosticSummary(recorder, reqdiag.ClientCodex, 502, time.Now(), "x")
	for _, query := range []RecentRequestQuery{{ClientID: "unknown"}, {Status: "6xx"}} {
		got := filterRecentSummaries(recorder, query)
		if got == nil || len(got) != 0 {
			t.Fatalf("未知取值返回空切片: %+v -> %+v", query, got)
		}
	}
}

// Wails 入口读进程级 Recorder,与「最近失败」区块同一个来源。
func TestListRecentRequestSummariesReadsProcessRecorder(t *testing.T) {
	requestID := "list-recent-" + time.Now().Format(time.RFC3339Nano)
	reqdiag.Default().Record(reqdiag.Summary{Client: reqdiag.ClientCodex, Class: reqdiag.ClassRateLimited,
		Status: 429, RequestID: requestID})
	found := false
	for _, item := range (&ProxyService{}).ListRecentRequestSummaries(RecentRequestQuery{ClientID: " codex ", Status: "4xx"}) {
		found = found || item.RequestID == requestID
	}
	if !found {
		t.Fatal("应能按客户端与状态读到进程级 Recorder 里的失败")
	}
}
