package store

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

const (
	pagingBuckets   = 8
	pagingPerBucket = 8
	// pagingMaxRebuildsPerBucket:按时间分页时每个桶最多作为「请求所在桶」与「会话起点桶」各重建一次。
	pagingMaxRebuildsPerBucket = 2
)

var pagingBase = time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)

// attempt id 是内容哈希,按 id 分页时每页都散在整个历史上,每页都要增量重建几乎全部的桶,
// 整轮补价的建桶成本变成「页数 × 全量」。补价候选必须按调用时间分页,让每个桶只重建常数次。
func TestRepricePagesRebuildEachBucketBoundedTimes(t *testing.T) {
	db := seedHashOrderedAttempts(t)
	cached := rowCountWhere(t, db, tablePredicate{table: "usage_buckets", where: "1=1"})
	installBucketInsertProbe(t, db)
	pages := repriceAllPagesForTest(t, db, pagingPerBucket)
	inserted := rowCountWhere(t, db, tablePredicate{table: "bucket_insert_probe", where: "1=1"})
	if pages != pagingBuckets || inserted > pagingMaxRebuildsPerBucket*cached {
		t.Fatalf("%d pages re-inserted %d bucket rows, cache holds %d (bucket rebuilds grow with page count)",
			pages, inserted, cached)
	}
	incremental := dumpUsageBuckets(t, db)
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !reflect.DeepEqual(incremental, full) {
		t.Fatalf("paged reprice buckets differ from full rebuild:\nincremental=%v\nfull=%v", incremental, full)
	}
}

// 分页游标与 id 次序无关:逐页取完不重不漏,并且按调用时间推进。
func TestListRepriceCandidatesPagesByCallTime(t *testing.T) {
	db := seedHashOrderedAttempts(t)
	var seen []usage.NetworkAttempt
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), usage.RepriceSelector{Unpriced: true}, afterID, 3)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, page...)
		if len(page) < 3 {
			break
		}
		afterID = page[len(page)-1].ID
	}
	if len(seen) != pagingBuckets*pagingPerBucket {
		t.Fatalf("paged %d candidates, want %d", len(seen), pagingBuckets*pagingPerBucket)
	}
	for index := 1; index < len(seen); index++ {
		if !seen[index-1].StartedAt.Before(seen[index].StartedAt) {
			t.Fatalf("candidates not in call-time order at %d: %s then %s", index, seen[index-1].ID, seen[index].ID)
		}
	}
}

// 顺着调用表的时间主键走,不对候选整体排序;否则每页都要把全部候选排一遍。
func TestRepriceCandidateQueryWalksCallTime(t *testing.T) {
	requireRepricePlanWalksCallTime(t, usage.RepriceSelector{Unpriced: true, SnapshotIDs: []string{"sha256:x"}})
}

func requireRepricePlanWalksCallTime(t *testing.T, selector usage.RepriceSelector) {
	t.Helper()
	db := openTestStore(t)
	condition, args := repriceCondition(selector)
	for want, cursor := range map[string]repriceCursor{
		"SCAN c\n":                     {},
		"SEARCH c USING PRIMARY KEY (": {startedAt: 1, requestID: "request", attemptID: "attempt"},
	} {
		statement, statementArgs := repriceCandidateQuery(condition, args, cursor, defaultRepriceListLimit)
		plan := explainQueryPlan(t, db, statement, statementArgs)
		// 同一请求的几条 attempt 之间还要排一下(LAST TERM),那只涉及一个请求的行。
		if !strings.HasPrefix(plan, want) || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("reprice candidate plan sorts every candidate:\n%s", plan)
		}
	}
}

func seedHashOrderedAttempts(t *testing.T) *Store {
	t.Helper()
	db := openTestStore(t)
	for bucket := range pagingBuckets {
		for index := range pagingPerBucket {
			at := pagingBase.Add(time.Duration(bucket)*time.Hour + time.Duration(index)*time.Minute)
			// id 以桶内序号打头:按 id 排序时同一页里的调用散在全部桶里,与内容哈希 id 同形。
			ingestRepriceFixture(t, db, at, fmt.Sprintf("%02d-%02d", index, bucket))
		}
	}
	filter := usage.DashboardFilter{FromUTC: pagingBase.Add(-4 * time.Hour),
		ToUTC: pagingBase.Add(pagingBuckets * time.Hour), Timezone: "UTC"}
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// installBucketInsertProbe 记下此后每一次桶行写入;增量重建一个桶就是删掉再插回它的行。
func installBucketInsertProbe(t *testing.T, db *Store) {
	t.Helper()
	if _, err := db.db.Exec(`CREATE TABLE bucket_insert_probe (bucket_start_utc INTEGER NOT NULL);
		CREATE TRIGGER bucket_insert_probe_ai AFTER INSERT ON bucket_rows BEGIN
		INSERT INTO bucket_insert_probe VALUES (new.bucket_start_utc); END;`); err != nil {
		t.Fatal(err)
	}
}

// repriceAllPagesForTest 按启动补价的方式逐页列出未定价行、定价并逐页提交,返回页数。
func repriceAllPagesForTest(t *testing.T, db *Store, limit int) int {
	t.Helper()
	ctx := context.Background()
	snapshot := usage.PricingSnapshot{ID: repriceFixtureSnapshot, Version: "paging", EffectiveAt: pagingBase,
		CreatedAt: pagingBase, CatalogJSON: `{"catalogVersion":"2026-08-17","entry":{}}`}
	pages := 0
	for afterID := ""; ; pages++ {
		page, err := db.ListRepriceCandidates(ctx, usage.RepriceSelector{Unpriced: true}, afterID, limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return pages
		}
		for index := range page {
			page[index].CostMicroUSD, page[index].CostCovered = usage.Int64(1_000), true
			page[index].CostFormula, page[index].PricingSnapshotID = "base", repriceFixtureSnapshot
		}
		if _, err := db.ApplyRepricedAttempts(ctx, page, []usage.PricingSnapshot{snapshot}); err != nil {
			t.Fatal(err)
		}
		afterID = page[len(page)-1].ID
	}
}

func explainQueryPlan(t *testing.T, db *Store, statement string, args []any) string {
	t.Helper()
	rows, err := db.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+statement, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	return plan.String()
}

// 游标落在一个请求的中间时,同一请求里排在后面的 attempt 不能被跳过。
func TestListRepriceCandidatesPagesWithinOneRequest(t *testing.T) {
	db := openTestStore(t)
	batch := mergeEvidenceBatch(pagingBase)
	first := batch.Attempts[0]
	batch.Attempts = nil
	for _, suffix := range []string{"c", "a", "b"} {
		attempt := first
		attempt.ID, attempt.AttemptNumber = "attempt-"+suffix, len(batch.Attempts)+1
		batch.Attempts = append(batch.Attempts, attempt)
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	var seen []string
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), usage.RepriceSelector{Unpriced: true}, afterID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		seen = append(seen, page[0].ID)
		afterID = page[0].ID
	}
	if want := []string{"attempt-a", "attempt-b", "attempt-c"}; !reflect.DeepEqual(seen, want) {
		t.Fatalf("paged = %v, want %v", seen, want)
	}
}
