package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

type unlockedMutationFixture struct {
	call            func(context.Context) error
	assertUnchanged func(*testing.T)
}

func TestMutationLockRejectsAlreadyDoneContext(t *testing.T) {
	for _, test := range doneContextTests() {
		t.Run(test.name, func(t *testing.T) {
			for range 128 {
				lock := newMutationLock()
				err := lock.LockContext(test.ctx)
				if err == nil {
					lock.Unlock()
					t.Fatalf("already-done context acquired mutation lock")
				}
				if !errors.Is(err, test.want) {
					t.Fatalf("lock error = %v, want %v", err, test.want)
				}
			}
		})
	}
}

func TestStoreMutationsRejectAlreadyDoneUnlockedContexts(t *testing.T) {
	for _, mutation := range unlockedMutationTests() {
		t.Run(mutation.name, func(t *testing.T) {
			for _, contextTest := range doneContextTests() {
				t.Run(contextTest.name, func(t *testing.T) {
					fixture := mutation.prepare(t)
					err := fixture.call(contextTest.ctx)
					if !errors.Is(err, contextTest.want) {
						t.Errorf("mutation error = %v, want %v", err, contextTest.want)
					}
					fixture.assertUnchanged(t)
				})
			}
		})
	}
}

type doneContextTest struct {
	name string
	ctx  context.Context
	want error
}

func doneContextTests() []doneContextTest {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	expire()
	return []doneContextTest{{"canceled", canceled, context.Canceled},
		{"expired", expired, context.DeadlineExceeded}}
}

type unlockedMutationTest struct {
	name    string
	prepare func(*testing.T) unlockedMutationFixture
}

func unlockedMutationTests() []unlockedMutationTest {
	return []unlockedMutationTest{
		{"ingest", prepareUnlockedIngest}, {"settings", prepareUnlockedSettings},
		{"search index", prepareUnlockedSearchIndex}, {"search rebuild", prepareUnlockedSearchRebuild},
		{"bucket registration", prepareUnlockedBucketRegistration},
		{"bucket rebuild", prepareUnlockedBucketRebuild}, {"export persistence", prepareUnlockedExport},
		{"delete", prepareUnlockedDelete}, {"blob put", prepareUnlockedBlobPut},
		{"blob garbage collection", prepareUnlockedBlobGC}, {"reconcile", prepareUnlockedReconcile},
	}
}

func prepareUnlockedIngest(t *testing.T) unlockedMutationFixture {
	setUsageHome(t)
	db := openTestStore(t)
	content := []byte("already canceled")
	artifact := usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		SizeBytes: int64(len(content)), Content: content, CapturedAt: time.Unix(1, 0).UTC(),
		CaptureLevel: usage.CaptureLevelTransportFull}
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
			Artifacts: []usage.Artifact{artifact}})
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "artifacts", "usage_event_journal")
		assertNoUsageFiles(t)
	}}
}

func prepareUnlockedSettings(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.CompareAndSwapSettings(ctx, 0, usage.DefaultSettings())
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "settings", "usage_event_journal")
	}}
}

func prepareUnlockedSearchIndex(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.IndexSearchDocuments(ctx, nil)
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "search_documents", "usage_event_journal")
	}}
}

func prepareUnlockedSearchRebuild(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.RebuildSearchIndex(ctx, nil)
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "search_documents", "usage_event_journal")
	}}
}

func prepareUnlockedBucketRegistration(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.ensureBucketCache(ctx, "UTC", "unlocked-v1")
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "bucket_cache_timezones", "usage_buckets")
	}}
}

func prepareUnlockedBucketRebuild(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	registerSentinelBucket(t, db, "UTC", "unlocked-v1")
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.rebuildOneBucketCache(ctx, "UTC", "unlocked-v1")
	}, assertUnchanged: func(t *testing.T) {
		if got := rowCount(t, db, "usage_buckets"); got != 2 {
			t.Errorf("already-done context changed %d bucket rows", got)
		}
	}}
}

func prepareUnlockedExport(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	artifact := usage.Artifact{ID: usage.ComputeArtifactID([]byte("export")), SourceID: usage.SourceRelay,
		SizeBytes: 6, CapturedAt: time.Unix(1, 0).UTC(), CaptureLevel: usage.CaptureLevelTransportFull}
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		_, err := db.persistExportArtifact(ctx, usage.ExportRequest{Filter: queryTestFilter(), Format: "json"}, artifact)
		return err
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "artifacts", "artifact_refs", "usage_event_journal")
	}}
}

func prepareUnlockedDelete(t *testing.T) unlockedMutationFixture {
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		_, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
			Identities: []string{"session:missing"}}}, DeleteOptions{})
		return err
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "tombstones", "usage_event_journal")
	}}
}

func prepareUnlockedBlobPut(t *testing.T) unlockedMutationFixture {
	setUsageHome(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		_, err := NewBlobStore().Put(ctx, strings.NewReader("already canceled"))
		return err
	}, assertUnchanged: func(t *testing.T) { assertNoUsageFiles(t) }}
}

func prepareUnlockedBlobGC(t *testing.T) unlockedMutationFixture {
	setUsageHome(t)
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		return db.garbageCollectArtifactIDs(ctx, nil)
	}, assertUnchanged: func(t *testing.T) { assertNoUsageFiles(t) }}
}

func prepareUnlockedReconcile(t *testing.T) unlockedMutationFixture {
	setUsageHome(t)
	db := openTestStore(t)
	return unlockedMutationFixture{call: func(ctx context.Context) error {
		_, err := NewBlobStore().Reconcile(ctx, db.db)
		return err
	}, assertUnchanged: func(t *testing.T) {
		assertTablesEmpty(t, db, "artifacts", "usage_event_journal")
		assertNoUsageFiles(t)
	}}
}
