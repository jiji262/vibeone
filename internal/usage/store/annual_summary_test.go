package store

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

const (
	annualTestZone     = "Asia/Shanghai"
	annualTestProject  = "secret-project"
	annualTestTerminal = "secret-terminal"
	annualTestDevice   = "secret-device"
)

// annualCall 是一次带用量的调用;cost 为 nil 表示查不到价格。
type annualCall struct {
	id, tool, model string
	at              time.Time
	tokens          usage.TokenUsage
	cost            *int64
	costSource      string
}

func shanghai(t *testing.T, text string) time.Time {
	t.Helper()
	location, err := time.LoadLocation(annualTestZone)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", text, location)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func seedAnnualCalls(t *testing.T, db *Store, calls ...annualCall) {
	t.Helper()
	device, terminal := usage.DeviceIdentity{ID: annualTestDevice}, usage.TerminalIdentity{ID: annualTestTerminal}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete}
	for _, call := range calls {
		session := usage.Session{ID: "session-" + call.id, SourceID: call.tool, NativeID: "native-" + call.id,
			Project: annualTestProject, Device: device, Terminal: terminal,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: call.at, EndedAt: call.at.Add(time.Second)}
		request := usage.LogicalRequest{ID: "request-" + call.id, SessionID: session.ID, SourceID: call.tool,
			NativeID: "native-" + call.id, Model: call.model, Device: device, Terminal: terminal,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: call.at, EndedAt: call.at.Add(time.Second),
			TokenUsage: call.tokens}
		attempt := usage.NetworkAttempt{ID: "attempt-" + call.id, RequestID: request.ID, SourceID: call.tool,
			Provider: "secret-channel", Model: call.model, Device: device, Terminal: terminal, AttemptNumber: 1,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: call.at, EndedAt: call.at.Add(time.Second),
			TokenUsage: call.tokens, CostMicroUSD: call.cost, CostCovered: call.cost != nil, CostSource: call.costSource}
		batch.Sessions = append(batch.Sessions, session)
		batch.Requests = append(batch.Requests, request)
		batch.Attempts = append(batch.Attempts, attempt)
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func annualTokens(input, cacheRead, output int64) usage.TokenUsage {
	return usage.TokenUsage{InputNonCached: usage.Int64(input), InputCacheRead: usage.Int64(cacheRead),
		OutputNonReasoning: usage.Int64(output)}
}

func annualSummary(t *testing.T, db *Store, year int) usage.AnnualSummary {
	t.Helper()
	summary, err := db.GetAnnualSummary(context.Background(),
		usage.AnnualSummaryQuery{Year: year, Timezone: annualTestZone})
	if err != nil {
		t.Fatal(err)
	}
	return summary
}

func TestAnnualSummaryGroupsByLocalDayHourModelAndTool(t *testing.T) {
	db := openTestStore(t)
	seedAnnualCalls(t, db,
		annualCall{id: "a", tool: usage.SourceClaude, model: "claude-opus-5", at: shanghai(t, "2026-03-02 09:10"),
			tokens: usage.TokenUsage{InputNonCached: usage.Int64(1), InputCacheRead: usage.Int64(20),
				InputCacheWrite5m: usage.Int64(300), InputCacheWrite1h: usage.Int64(4000),
				OutputNonReasoning: usage.Int64(50000), OutputReasoning: usage.Int64(600000)}, cost: usage.Int64(70)},
		annualCall{id: "b", tool: usage.SourceClaude, model: "claude-opus-5", at: shanghai(t, "2026-03-02 23:50"),
			tokens: annualTokens(10, 0, 0), cost: usage.Int64(5)},
		annualCall{id: "c", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2026-05-10 00:05"),
			tokens: annualTokens(100, 0, 0), cost: usage.Int64(9)},
	)

	summary := annualSummary(t, db, 2026)

	wantDays := []usage.AnnualDay{
		{Date: "2026-03-02", Calls: 2, Tokens: usage.AnnualTokens{Input: 11, CacheRead: 20, CacheWrite: 4300, Output: 650000},
			Cost: usage.AnnualCost{KnownMicroUSD: 75, PricedCalls: 2, TotalCalls: 2}},
		{Date: "2026-05-10", Calls: 1, Tokens: usage.AnnualTokens{Input: 100},
			Cost: usage.AnnualCost{KnownMicroUSD: 9, PricedCalls: 1, TotalCalls: 1}},
	}
	if !reflect.DeepEqual(summary.Days, wantDays) {
		t.Fatalf("days = %+v, want %+v", summary.Days, wantDays)
	}
	// 2026-03-02 是周一,2026-05-10 是周日。
	if summary.WeekdayHours[0][9] != 654321 || summary.WeekdayHours[0][23] != 10 || summary.WeekdayHours[6][0] != 100 {
		t.Fatalf("weekday hours = %v", summary.WeekdayHours)
	}
	if len(summary.Models) != 2 || summary.Models[0].Key != "claude-opus-5" || summary.Models[1].Key != "gpt-5" {
		t.Fatalf("models = %+v, want token order", summary.Models)
	}
	opus := summary.Models[0]
	if opus.Cost.PricedCalls != 2 || opus.Cost.KnownMicroUSD != 75 || opus.MonthlyTokens[2] != 654331 {
		t.Fatalf("opus = %+v", opus)
	}
	if len(summary.Tools) != 2 || summary.Tools[0].Key != usage.SourceClaude || summary.Tools[1].MonthlyTokens[4] != 100 {
		t.Fatalf("tools = %+v", summary.Tools)
	}
}

// 年份按本地时区切:上海的元旦零点在 UTC 里还是前一天 16 点。
func TestAnnualSummaryCutsYearsAtLocalMidnight(t *testing.T) {
	db := openTestStore(t)
	seedAnnualCalls(t, db,
		annualCall{id: "last-year", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2025-12-31 23:59"), tokens: annualTokens(1, 0, 0)},
		annualCall{id: "first", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2026-01-01 00:00"), tokens: annualTokens(20, 0, 0)},
		annualCall{id: "last", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2026-12-31 23:59"), tokens: annualTokens(300, 0, 0)},
		annualCall{id: "next-year", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2027-01-01 00:00"), tokens: annualTokens(4000, 0, 0)},
	)

	summary := annualSummary(t, db, 2026)

	if len(summary.Days) != 2 || summary.Days[0].Date != "2026-01-01" || summary.Days[1].Date != "2026-12-31" {
		t.Fatalf("days = %+v", summary.Days)
	}
	if summary.Days[0].Tokens.Input != 20 || summary.Days[1].Tokens.Input != 300 {
		t.Fatalf("days = %+v", summary.Days)
	}
	if summary.FirstYear != 2025 || summary.LastYear != 2027 {
		t.Fatalf("years = %d..%d, want 2025..2027", summary.FirstYear, summary.LastYear)
	}
}

// 旧 usage.json 导入的 Cursor 行由前端直接读 usage.json 合并,这里再算就重复了。
// 用总览同时确认这些行真的在库里,免得夹具没写进去也算通过。
func TestAnnualSummaryLeavesOutImportedCursorHistory(t *testing.T) {
	db := openTestStore(t)
	at := shanghai(t, "2026-08-09 10:00")
	seedAnnualCalls(t, db, annualCall{id: "a", tool: usage.SourceCodex, model: "gpt-5", at: at, tokens: annualTokens(10, 0, 0)})
	legacy := usage.LegacyDailyUsage{ID: "legacy-day", SourceID: "vibeone-legacy", Date: "2026-08-09", Timezone: "UTC",
		ProviderCalls: 7, TurnsTotal: 7, ValidTurnsTotal: 7, TokenUsage: annualTokens(5000, 0, 0),
		TotalTokens: usage.Int64(5000), ImportedAt: at}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		LegacyDaily: []usage.LegacyDailyUsage{legacy}}); err != nil {
		t.Fatal(err)
	}

	if tokens := dashboardTokens(t, db); tokens != 5010 {
		t.Fatalf("dashboard tokens = %d, want the imported row to be present", tokens)
	}
	summary := annualSummary(t, db, 2026)
	if len(summary.Days) != 1 || summary.Days[0].Tokens.Input != 10 || summary.Days[0].Calls != 1 || len(summary.Tools) != 1 {
		t.Fatalf("summary counted imported Cursor history: %+v", summary)
	}
}

// 快速统计行是首扫期间的估计,而且可能与已入账的文件是同一份副本,年度回顾不算它。
func TestAnnualSummaryLeavesOutQuickTally(t *testing.T) {
	db := openTestStore(t)
	at := shanghai(t, "2026-08-09 10:00")
	seedAnnualCalls(t, db, annualCall{id: "a", tool: usage.SourceCodex, model: "gpt-5", at: at, tokens: annualTokens(10, 0, 0)})
	if err := db.ReplaceQuickTally(context.Background(), usage.SourceClaude, []usage.QuickTallyRow{
		quickRow("/home/.claude/projects/a/s1.jsonl", "claude-opus-5", at.UTC(), 1000)}); err != nil {
		t.Fatal(err)
	}

	if tokens := dashboardTokens(t, db); tokens <= 10 {
		t.Fatalf("dashboard tokens = %d, want the quick row to be present", tokens)
	}
	summary := annualSummary(t, db, 2026)
	if len(summary.Days) != 1 || summary.Days[0].Tokens.Input != 10 || len(summary.Tools) != 1 {
		t.Fatalf("summary counted quick tally rows: %+v", summary)
	}
}

// 遥测通道的空壳请求没有用量:不能凑成「用过的一天」,也不能多出一个工具。
func TestAnnualSummaryLeavesOutCallsWithoutUsage(t *testing.T) {
	db := openTestStore(t)
	seedAnnualCalls(t, db,
		annualCall{id: "a", tool: usage.SourceCodex, model: "gpt-5", at: shanghai(t, "2026-08-09 10:00"), tokens: annualTokens(10, 0, 0)},
		annualCall{id: "shell", tool: "otel", at: shanghai(t, "2026-08-10 10:00")},
	)

	summary := annualSummary(t, db, 2026)
	if len(summary.Days) != 1 || summary.Days[0].Date != "2026-08-09" || len(summary.Tools) != 1 || len(summary.Models) != 1 {
		t.Fatalf("summary counted an empty telemetry call: %+v", summary)
	}
}

func TestAnnualSummaryKeepsKnownCostAsLowerBound(t *testing.T) {
	db := openTestStore(t)
	at := shanghai(t, "2026-08-09 10:00")
	seedAnnualCalls(t, db,
		annualCall{id: "priced", tool: usage.SourceCodex, model: "gpt-5", at: at, tokens: annualTokens(10, 0, 0), cost: usage.Int64(25)},
		annualCall{id: "unpriced", tool: usage.SourceCodex, model: "private-model", at: at.Add(time.Minute), tokens: annualTokens(30, 0, 0)},
	)

	summary := annualSummary(t, db, 2026)
	want := usage.AnnualCost{KnownMicroUSD: 25, PricedCalls: 1, TotalCalls: 2}
	if summary.Days[0].Cost != want || summary.Tools[0].Cost != want {
		t.Fatalf("day cost = %+v, tool cost = %+v, want %+v", summary.Days[0].Cost, summary.Tools[0].Cost, want)
	}
}

// 这份汇总会被做成能发出去的报告。项目、终端、设备、渠道名一个都不能出现在返回值里。
func TestAnnualSummaryCarriesNoIdentifyingNames(t *testing.T) {
	db := openTestStore(t)
	seedAnnualCalls(t, db, annualCall{id: "a", tool: usage.SourceCodex, model: "gpt-5",
		at: shanghai(t, "2026-08-09 10:00"), tokens: annualTokens(10, 0, 0), cost: usage.Int64(25)})

	body, err := json.Marshal(annualSummary(t, db, 2026))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "gpt-5") {
		t.Fatalf("summary lost the seeded call: %s", body)
	}
	if strings.Contains(string(body), "secret") || strings.Contains(string(body), "native-a") {
		t.Fatalf("summary leaked an identifying name: %s", body)
	}
}

func TestAnnualSummaryOfAnEmptyLedgerHasFixedShape(t *testing.T) {
	summary := annualSummary(t, openTestStore(t), 2026)
	if summary.Days == nil || summary.Models == nil || summary.Tools == nil || len(summary.Days) != 0 {
		t.Fatalf("empty summary = %+v, want empty slices", summary)
	}
	if len(summary.WeekdayHours) != usage.AnnualWeekdays || len(summary.WeekdayHours[0]) != usage.AnnualHours {
		t.Fatalf("weekday hours shape = %v", summary.WeekdayHours)
	}
	if summary.FirstYear != 0 || summary.LastYear != 0 {
		t.Fatalf("years = %d..%d, want 0..0", summary.FirstYear, summary.LastYear)
	}
}

func TestAnnualSummaryRejectsInvalidQueries(t *testing.T) {
	db := openTestStore(t)
	for _, query := range []usage.AnnualSummaryQuery{
		{Year: 1999, Timezone: annualTestZone}, {Year: 2101, Timezone: annualTestZone},
		{Year: 2026}, {Year: 2026, Timezone: "Mars/Olympus"},
	} {
		if _, err := db.GetAnnualSummary(context.Background(), query); err == nil {
			t.Fatalf("query %+v was accepted", query)
		}
	}
}

// dashboardTokens 从总览的工具排行取 token 合计,用来确认某类行真的写进了库。
func dashboardTokens(t *testing.T, db *Store) int64 {
	t.Helper()
	filter, err := usage.AnnualSummaryQuery{Year: 2026, Timezone: annualTestZone}.Filter()
	if err != nil {
		t.Fatal(err)
	}
	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, ranking := range dashboard.Rankings {
		if ranking.Dimension == "tool" {
			total += tokenTotal(ranking.Kpis.TokenUsage)
		}
	}
	return total
}
