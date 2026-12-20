package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
	"cursor/internal/usage/usagetest"
)

const secondTestArtifactID = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestIngestFiltersTombstonedDependencySubtrees(t *testing.T) {
	usagetest.WithRawEvidence(t)
	store := openTestStore(t)
	insertTestTombstone(t, store, "session", "dead-session")
	insertTestTombstone(t, store, "request", "dead-request")
	batch := tombstoneFilterBatch()

	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"sessions": 1, "logical_requests": 1, "network_attempts": 1,
		"events": 1, "observations": 1, "artifacts": 1, "artifact_refs": 2}
	for table, count := range want {
		if got := rowCount(t, store, table); got != count {
			t.Errorf("%s count = %d, want %d", table, got, count)
		}
	}
	assertOnlyID(t, store, "sessions", "live-session")
	assertOnlyID(t, store, "logical_requests", "live-request")
	assertOnlyID(t, store, "network_attempts", "live-attempt")
	assertOnlyID(t, store, "events", "live-event")
}

func TestIngestBackfillsEdgeWhenParentArrivesLater(t *testing.T) {
	store := openTestStore(t)
	at := time.Unix(100, 0).UTC()
	child := testSession("child", "parent", at)
	parent := testSession("parent", "", at.Add(-time.Minute))
	for _, session := range []usage.Session{child, parent} {
		batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session}}
		if err := store.Ingest(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
	var parentID string
	err := store.db.QueryRow(`SELECT parent_id FROM session_edges
		WHERE child_id='child' AND relation='parent'`).Scan(&parentID)
	if err != nil || parentID != "parent" {
		t.Fatalf("late parent edge = %q, err=%v", parentID, err)
	}
}

func TestIngestDoesNotRepublishTombstonedRaw(t *testing.T) {
	usagetest.WithRawEvidence(t)
	store := openTestStore(t)
	insertTestTombstone(t, store, "session", "dead-session")
	artifact := rawArtifact([]byte("deleted raw must stay deleted"))
	publisher := &fakeArtifactPublisher{result: artifact}
	store.publisher = publisher
	at := time.Unix(100, 0).UTC()
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions:  []usage.Session{testSession("dead-session", "", at)},
		Events:    []usage.Event{testEvent("dead-event", "dead-session", "", "", artifact.ID, at)},
		Artifacts: []usage.Artifact{artifact}}

	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 0 || rowCount(t, store, "artifacts") != 0 {
		t.Fatalf("publisher/artifact counts = %d/%d", publisher.calls, rowCount(t, store, "artifacts"))
	}
}

func TestIngestRebuildsRegisteredBucketCachesInTransaction(t *testing.T) {
	store := openTestStore(t)
	registerSentinelBucket(t, store, "UTC", "v1")
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{testSession("session", "", time.Unix(100, 0).UTC())}}
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	var sentinels int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM usage_buckets WHERE source_tool='sentinel'").Scan(&sentinels); err != nil {
		t.Fatal(err)
	}
	if sentinels != 1 || rowCount(t, store, "usage_buckets") < 2 {
		t.Fatalf("sentinel/bucket counts = %d/%d", sentinels, rowCount(t, store, "usage_buckets"))
	}
}

func TestIngestRollsBackFactsWhenBucketCacheRebuildFails(t *testing.T) {
	store := openTestStore(t)
	_, err := store.db.Exec(`INSERT INTO bucket_cache_timezones
		(timezone,aggregation_version,created_at) VALUES ('Invalid/Timezone','v1',1)`)
	if err != nil {
		t.Fatal(err)
	}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions:   []usage.Session{testSession("session", "", time.Unix(100, 0).UTC())},
		Checkpoint: &usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Cursor: "new", UpdatedAt: time.Unix(100, 0).UTC()}}
	if err := store.Ingest(context.Background(), batch); err == nil {
		t.Fatal("ingest succeeded with invalid registered timezone")
	}
	for _, table := range []string{"sessions", "collector_cursors", "usage_event_journal"} {
		if got := rowCount(t, store, table); got != 0 {
			t.Fatalf("%s count = %d after rollback", table, got)
		}
	}
}

func tombstoneFilterBatch() usage.IngestBatch {
	at := time.Unix(100, 0).UTC()
	sessions := []usage.Session{testSession("dead-session", "", at), testSession("live-session", "", at)}
	requests := []usage.LogicalRequest{
		testRequest("under-dead", "dead-session", at), testRequest("dead-request", "live-session", at),
		testRequest("live-request", "live-session", at),
	}
	attempts := []usage.NetworkAttempt{
		testAttempt("under-dead-attempt", "under-dead", at), testAttempt("dead-attempt", "dead-request", at),
		testAttempt("live-attempt", "live-request", at),
	}
	events := []usage.Event{
		testEvent("dead-session-event", "dead-session", "", "", testArtifactID, at),
		testEvent("dead-request-event", "", "dead-request", "", testArtifactID, at),
		testEvent("dead-attempt-event", "", "", "dead-attempt", testArtifactID, at),
		testEvent("live-event", "live-session", "live-request", "live-attempt", secondTestArtifactID, at),
	}
	observations := []usage.Observation{
		testObservation("dead-observation", "request", "dead-request", testArtifactID, at),
		testObservation("dead-event-observation", "event", "dead-request-event", testArtifactID, at),
		testObservation("live-observation", "request", "live-request", secondTestArtifactID, at),
	}
	artifacts := []usage.Artifact{
		{ID: testArtifactID, SourceID: usage.SourceCodex, CaptureLevel: usage.CaptureLevelTransportFull, CapturedAt: at},
		{ID: secondTestArtifactID, SourceID: usage.SourceCodex, CaptureLevel: usage.CaptureLevelTransportFull, CapturedAt: at},
	}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: sessions, Requests: requests,
		Attempts: attempts, Events: events, Observations: observations, Artifacts: artifacts}
}

func testSession(id, parent string, at time.Time) usage.Session {
	// MessageCount 非零:代表一次真实会话。零活动的会话被聚合层当遥测骨架挡掉,
	// 不会产出桶,而这些用例要验证的是摄入/桶重建本身。
	return usage.Session{ID: id, SourceID: usage.SourceCodex, NativeID: id, ParentID: parent,
		CaptureLevel: usage.CaptureLevelSessionOnly, MessageCount: 1,
		StartedAt: at, EndedAt: at.Add(time.Second)}
}

func testRequest(id, session string, at time.Time) usage.LogicalRequest {
	return usage.LogicalRequest{ID: id, SessionID: session, SourceID: usage.SourceCodex,
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second)}
}

func testAttempt(id, request string, at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{ID: id, RequestID: request, SourceID: usage.SourceCodex, AttemptNumber: 1,
		CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at.Add(time.Second)}
}

func testEvent(id, session, request, attempt, artifact string, at time.Time) usage.Event {
	return usage.Event{ID: id, SessionID: session, RequestID: request, AttemptID: attempt,
		Sequence: 1, Type: "test", At: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact}
}

func testObservation(id, kind, subject, artifact string, at time.Time) usage.Observation {
	return usage.Observation{ID: id, SourceID: usage.SourceCodex, SubjectType: kind, SubjectID: subject,
		Kind: "test", ObservedAt: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact}
}

func insertTestTombstone(t *testing.T, store *Store, kind, id string) {
	t.Helper()
	_, err := store.db.Exec(`INSERT INTO tombstones(entity_type,canonical_id,deleted_at)
		VALUES (?,?,1)`, kind, id)
	if err != nil {
		t.Fatal(err)
	}
}

func assertOnlyID(t *testing.T, store *Store, table, want string) {
	t.Helper()
	var id string
	if err := store.db.QueryRow("SELECT id FROM " + table).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != want {
		t.Fatalf("%s id = %q, want %q", table, id, want)
	}
}

// registerSentinelBucket 登记一份桶缓存并放两行哨兵桶:重建过的桶里不会再有它们。
func registerSentinelBucket(t *testing.T, store *Store, timezone, version string) bucketZone {
	t.Helper()
	zone := bucketZone{timezone: timezone, version: version}
	if err := store.db.QueryRow(`INSERT INTO bucket_cache_timezones(timezone,aggregation_version,created_at)
		VALUES (?,?,1) RETURNING id`, timezone, version).Scan(&zone.id); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(insertSentinelBucket(store, zone, timeFromMicros(0)),
		insertSentinelBucket(store, zone, timeFromMicros(7200))); err != nil {
		t.Fatal(err)
	}
	return zone
}

func insertSentinelBucket(store *Store, zone bucketZone, start time.Time) error {
	tx, err := store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	metrics := cachedBucketMetrics{Bucket: aggregate.Bucket{StartAt: start}}
	if err := newBucketWriter(tx, zone).insert(context.Background(), aggregateDimensions{source: "sentinel"}, metrics); err != nil {
		return err
	}
	return tx.Commit()
}
