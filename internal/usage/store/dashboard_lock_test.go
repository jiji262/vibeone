package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

// A scan holds usageMutationMu for almost the entire run (one ingest write per
// batch plus incremental bucket rebuilds). GetDashboard used to re-enter the
// same lock through ensureBucketCache on every query, so during a scan every
// dashboard call queued behind ingest until its 15s budget expired with
// "context deadline exceeded". Once the timezone is registered the query must
// run lock-free: WAL readers are never blocked by the writer.
func TestDashboardQueryDoesNotWaitForTheMutationLockOnceRegistered(t *testing.T) {
	db := openTestStore(t)
	filter := latencyFilter()
	// First call registers the timezone cache (slow path, may take the lock).
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}

	// Simulate an in-flight scan batch owning the global mutation lock.
	if err := usageMutationMu.LockContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer usageMutationMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := db.GetDashboard(ctx, filter, QueryOptions{}); err != nil {
		t.Fatalf("dashboard query waited for the mutation lock: %v", err)
	}
}

// The first query for a timezone must still register and build the cache.
func TestDashboardFirstQueryStillRegistersTheTimezoneCache(t *testing.T) {
	db := openTestStore(t)
	if _, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	var registered int
	err := db.db.QueryRow(`SELECT COUNT(*) FROM bucket_cache_timezones`).Scan(&registered)
	if err != nil || registered != 1 {
		t.Fatalf("registered timezones = %d, %v", registered, err)
	}
}

var _ = usage.Settings{} // keep the usage import stable alongside latencyFilter helpers
