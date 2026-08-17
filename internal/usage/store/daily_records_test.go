package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 用量页的「详细记录」表:按日×(工具,模型,项目,终端)组合聚合,日期倒序,分页,
// 行含输入/输出/缓存三段 token 与预估费用。数据完全来自 bucket 缓存行,
// 与 dashboard 同一口径;查询路径不得触碰 usageMutationMu。
func TestListDailyRecordsGroupsByDayAndDimensions(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	result, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) == 0 || result.Total != len(result.Items) {
		t.Fatalf("items=%d total=%d, want a fully materialized first page", len(result.Items), result.Total)
	}
	previous := ""
	for _, item := range result.Items {
		if item.Date == "" || item.SourceTool == "" {
			t.Fatalf("record missing identity: %+v", item)
		}
		if previous != "" && item.Date > previous {
			t.Fatalf("dates not descending: %q after %q", item.Date, previous)
		}
		previous = item.Date
		if item.Terminal != "zsh" {
			t.Fatalf("terminal = %q, want seeded zsh", item.Terminal)
		}
		total := item.InputTokens + item.OutputTokens + item.CacheTokens
		if total <= 0 {
			t.Fatalf("record has no tokens: %+v", item)
		}
	}
}

func TestListDailyRecordsPaginatesWithAStableCursor(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	first, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Total < 1 {
		t.Fatalf("first page items=%d total=%d", len(first.Items), first.Total)
	}
	if first.Total > 1 && first.NextCursor == "" {
		t.Fatal("expected a next cursor when more records remain")
	}
	if first.NextCursor != "" {
		second, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
			Filter: latencyFilter(), Limit: 1, Cursor: first.NextCursor,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(second.Items) == 1 && second.Items[0] == first.Items[0] {
			t.Fatal("second page repeated the first record")
		}
	}
}

// 与 rankings 相同的保守规则:该组合当日尝试未全部定价时费用为 nil,不给部分数字。
func TestListDailyRecordsCostFollowsCoverage(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	result, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range result.Items {
		if item.EstimatedCostMicroUSD != nil && *item.EstimatedCostMicroUSD < 0 {
			t.Fatalf("negative cost: %+v", item)
		}
	}
}

// 真机问题(2026-08-17):OTel 遥测通道(Claude Code 通过 OTLP 推来的 user_prompt /
// tool_decision 等事件)带 session/request id 却不带任何 token,采集层为了让事件
// 有父级必须把它们物化成事实(见 realtime 的最小相关性契约),于是「详细记录」里
// 冒出一行工具叫 otel、模型和项目都是空、数字全零的行。用量表只该列有用量的行。
func TestListDailyRecordsHidesRowsWithoutUsage(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	at := latencyFilter().FromUTC.Add(time.Minute)
	// 与 OTel 通道同形:只有相关性 id,没有模型、没有 token、没有费用。
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session-telemetry", SourceID: "otel", NativeID: "session-telemetry",
			Status: "completed", CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at}},
		Requests: []usage.LogicalRequest{{ID: "request-telemetry", SessionID: "session-telemetry",
			SourceID: "otel", NativeID: "request-telemetry", Status: "completed",
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at}},
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}

	result, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range result.Items {
		if item.SourceTool == "otel" {
			t.Fatalf("零用量的遥测行不该出现在详细记录: %+v", item)
		}
		if item.InputTokens+item.OutputTokens+item.CacheTokens == 0 &&
			(item.EstimatedCostMicroUSD == nil || *item.EstimatedCostMicroUSD == 0) {
			t.Fatalf("详细记录出现零用量行: %+v", item)
		}
	}
	if result.Total != len(result.Items) {
		t.Fatalf("total=%d 应与过滤后的条目数 %d 一致", result.Total, len(result.Items))
	}
}

// 同一来源(OTel 遥测)的空壳会话不该计入「会话数」KPI:真机今天 107 个会话里
// 有 42 个是零消息零时长零 token 的遥测壳,把这张卡虚高了 39%。
func TestDashboardSessionCountIgnoresEmptyTelemetrySessions(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := latencyFilter()
	before, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}

	at := filter.FromUTC.Add(time.Minute)
	// 首尾差一秒:遥测骨架的时间跨度只是两个事件的时间差,真机 42 个壳全是这形态,
	// 早先把「有时长」当活动的判据会把它们整批放行。
	empty := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session-empty", SourceID: "otel", NativeID: "session-empty",
			Status: "completed", CaptureLevel: usage.CaptureLevelTransportFull,
			StartedAt: at, EndedAt: at.Add(time.Second)}}}
	if err := db.Ingest(context.Background(), empty); err != nil {
		t.Fatal(err)
	}

	after, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if after.Totals.Sessions != before.Totals.Sessions {
		t.Fatalf("会话数 %d -> %d,零活动的遥测会话不该被计入", before.Totals.Sessions, after.Totals.Sessions)
	}
}

// 迁移 013 只准定向删 otel 桶行,不准清空桶注册表:清空会让下一次 dashboard
// 查询触发全量重建,真机 41 万事实行要 30~40 秒,直接打爆 15 秒查询预算
// (上一版这么写导致页面连报 111 次 context deadline exceeded)。
func TestTelemetryShellMigrationKeepsBucketCacheRegistered(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := latencyFilter()
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	var registered, buckets int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM bucket_cache_timezones`).Scan(&registered); err != nil {
		t.Fatal(err)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM usage_buckets`).Scan(&buckets); err != nil {
		t.Fatal(err)
	}
	if registered == 0 || buckets == 0 {
		t.Fatalf("注册表/桶行 = %d/%d,迁移不该清空桶缓存", registered, buckets)
	}
	// 标记表存在即代表迁移跑过,且上面的桶仍在。
	var marker int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM telemetry_shell_bucket_prune_done`).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != 1 {
		t.Fatalf("一次性标记 = %d, want 1", marker)
	}
}

// 首次建桶缓存是 O(全库):真机 41 万事实行要 30~40 秒,而查询预算只有 15 秒。
// 若让它继承查询的 deadline,结果是每次查询都超时、缓存永远建不完——上一版
// 清空型迁移把注册表清掉后就卡进了这个死锁,页面连报 context deadline exceeded。
// 契约:构建缓存用自己的预算,不被调用方的查询 deadline 掐断。
func TestBucketCacheBuildSurvivesTightQueryDeadline(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	filter := latencyFilter()

	// 极短的查询预算:调用进来时尚未到期,但任何继承该 deadline 的构建都会
	// 在跑完之前被掐断(真机是 15 秒预算对上 30~40 秒的全量重建)。
	tight, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := db.ensureBucketCache(tight, filter.Timezone, defaultAggregationVersion); err != nil {
		t.Fatalf("首次建缓存被查询 deadline 掐断: %v", err)
	}

	var registered int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM bucket_cache_timezones`).Scan(&registered); err != nil {
		t.Fatal(err)
	}
	if registered == 0 {
		t.Fatal("缓存未注册,下次查询还会重来一遍全量重建")
	}
}
