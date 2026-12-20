package store

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

const repriceFixtureSnapshot = "sha256:00000000000000000000000000000000000000000000000000000000000000a1"

var bucketDumpColumns = []string{"timezone", "aggregation_version", "bucket_start_utc", "source_tool", "model",
	"project", "device_id", "terminal_id", "capture_level", "provenance_sources_json", "metrics"}

func TestListRepriceCandidatesHonorsSelector(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	ingestRepriceFixture(t, db, at.Add(3*time.Hour), "b")
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	both := usage.RepriceSelector{Unpriced: true, SnapshotIDs: []string{repriceFixtureSnapshot}}
	cases := []struct {
		name     string
		selector usage.RepriceSelector
		afterID  string
		want     []string
	}{
		{"空选择器不取任何行", usage.RepriceSelector{}, "", nil},
		{"只取未定价行", usage.RepriceSelector{Unpriced: true}, "", []string{"attempt-b"}},
		{"只取引用指定快照的行", usage.RepriceSelector{SnapshotIDs: []string{repriceFixtureSnapshot}}, "", []string{"attempt-a"}},
		{"两者取并集并按 id 排序", both, "", []string{"attempt-a", "attempt-b"}},
		{"游标之后继续", both, "attempt-a", []string{"attempt-b"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			page, err := db.ListRepriceCandidates(context.Background(), test.selector, test.afterID, 10)
			if err != nil {
				t.Fatal(err)
			}
			if got := repriceCandidateIDs(page); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("candidates = %v, want %v", got, test.want)
			}
		})
	}
}

func TestListReferencedPricingSnapshotsOnlyReturnsCoveredReferences(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	if _, err := db.db.Exec(`INSERT INTO pricing_snapshots (id,version,effective_at,catalog_json,source_url,created_at)
		VALUES ('sha256:unreferenced','unreferenced',0,'{}','',0)`); err != nil {
		t.Fatal(err)
	}
	snapshots, err := db.ListReferencedPricingSnapshots(context.Background())
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != repriceFixtureSnapshot {
		t.Fatalf("referenced snapshots = %#v, %v", snapshots, err)
	}
	if !strings.Contains(snapshots[0].CatalogJSON, `"catalogVersion":"2026-08-17"`) {
		t.Fatalf("catalog JSON not preserved: %q", snapshots[0].CatalogJSON)
	}
}

// 补价改为逐页提交后,每页整库重建桶缓存会把成本放大成「页数 × 全量」,所以只重建受影响的桶。
// 增量结果必须与整库重建逐行一致,并且确实反映了新价。
func TestRepriceIncrementalBucketsMatchFullRebuild(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	ingestRepriceFixture(t, db, at.Add(3*time.Hour), "b")
	filter := usage.DashboardFilter{FromUTC: at.Add(-4 * time.Hour), ToUTC: at.Add(4 * time.Hour), Timezone: "UTC"}
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	before := dumpUsageBuckets(t, db)
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	incremental := dumpUsageBuckets(t, db)
	if reflect.DeepEqual(before, incremental) {
		t.Fatal("reprice did not reach the bucket cache")
	}
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !reflect.DeepEqual(incremental, full) {
		t.Fatalf("增量桶重建与整库重建不一致:\nincremental=%v\nfull=%v", incremental, full)
	}
}

func ingestRepriceFixture(t *testing.T, db *Store, at time.Time, suffix string) {
	t.Helper()
	batch := mergeEvidenceBatch(at)
	session, request, attempt := "session-"+suffix, "request-"+suffix, "attempt-"+suffix
	// 会话起点挪出请求所在桶,与 TestRepriceRoundTripUpdatesAttemptAndBuckets 的理由相同。
	batch.Sessions[0].ID, batch.Sessions[0].NativeID = session, session
	batch.Sessions[0].StartedAt, batch.Sessions[0].EndedAt = at.Add(-2*time.Hour), at.Add(-2*time.Hour)
	batch.Requests[0].ID, batch.Requests[0].NativeID, batch.Requests[0].SessionID = request, request, session
	batch.Attempts[0].ID, batch.Attempts[0].RequestID = attempt, request
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func priceFixtureAttempt(t *testing.T, db *Store, attemptID, snapshotID string) {
	t.Helper()
	ctx := context.Background()
	page, err := db.ListRepriceCandidates(ctx, usage.RepriceSelector{Unpriced: true}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range page {
		if attempt.ID != attemptID {
			continue
		}
		attempt.CostMicroUSD, attempt.CostCovered = usage.Int64(1_500_000), true
		attempt.CostFormula, attempt.CostUnknownReason, attempt.PricingSnapshotID = "base", "", snapshotID
		snapshot := usage.PricingSnapshot{ID: snapshotID, Version: "reprice-fixture:" + snapshotID,
			EffectiveAt: attempt.StartedAt, CreatedAt: attempt.StartedAt,
			CatalogJSON: `{"catalogVersion":"2026-08-17","entry":{}}`}
		count, err := db.ApplyRepricedAttempts(ctx, []usage.NetworkAttempt{attempt}, []usage.PricingSnapshot{snapshot})
		if err != nil || count != 1 {
			t.Fatalf("apply repriced = %d, %v", count, err)
		}
		return
	}
	t.Fatalf("attempt %s is not unpriced", attemptID)
}

func repriceCandidateIDs(attempts []usage.NetworkAttempt) []string {
	var ids []string
	for _, attempt := range attempts {
		ids = append(ids, attempt.ID)
	}
	return ids
}

func dumpUsageBuckets(t *testing.T, db *Store) []string {
	t.Helper()
	columns := strings.Join(bucketDumpColumns, ",")
	rows, err := db.db.Query("SELECT " + columns + " FROM usage_buckets ORDER BY " + columns)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		values := make([]string, len(bucketDumpColumns))
		targets := make([]any, len(values))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		metrics, err := unpackText([]byte(values[len(values)-1]))
		if err != nil {
			t.Fatal(err)
		}
		values[len(values)-1] = metrics
		result = append(result, strings.Join(values, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func rebuildAllBucketsForTest(t *testing.T, db *Store) {
	t.Helper()
	ctx := context.Background()
	if err := usageMutationMu.LockContext(ctx); err != nil {
		t.Fatal(err)
	}
	defer usageMutationMu.Unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := db.rebuildRegisteredBucketCachesTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
