package store

import (
	"context"
	"database/sql"
	"io"
	"os"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

const lateTombstoneArtifactID = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

func TestIngestDropsLateObservationForDeletedEventBeforePublish(t *testing.T) {
	usagetest.WithRawEvidence(t)
	for _, identity := range []string{"request:deleted-request", "session:deleted-session"} {
		t.Run(identity, func(t *testing.T) {
			store := openTestStore(t)
			seedEventForTombstoneTest(t, store, "deleted-event")
			deleteTombstoneTestIdentity(t, store, identity)

			artifact := lateTombstoneRawArtifact([]byte("late deleted raw"))
			publisher := &lateTombstonePublisher{result: artifact}
			store.publisher = publisher
			batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
				Observations: []usage.Observation{lateTombstoneObservation(
					"late-observation", "event", "deleted-event", artifact.ID, time.Unix(20, 0).UTC())},
				Artifacts: []usage.Artifact{artifact}}

			if err := store.Ingest(context.Background(), batch); err != nil {
				t.Fatal(err)
			}
			if publisher.calls != 0 {
				t.Fatalf("late deleted raw reached CAS publisher %d time(s)", publisher.calls)
			}
			assertUsageTablesEmpty(t, store, "observations", "artifacts", "artifact_refs", "search_documents")
		})
	}
}

func TestDeleteDropsLateAttemptObservationBeforeCASPublish(t *testing.T) {
	usagetest.WithRawEvidence(t)
	for _, identity := range []string{"request:deleted-request", "session:deleted-session"} {
		t.Run(identity, func(t *testing.T) {
			setUsageHome(t)
			store := openTestStore(t)
			seedAttemptForTombstoneTest(t, store)
			deleteTombstoneTestIdentity(t, store, identity)
			assertTypedTombstone(t, store, "attempt", "deleted-attempt")

			artifact := lateTombstoneRawArtifact([]byte("late deleted attempt raw"))
			path, err := appdata.UsageBlobPath(artifact.ID)
			if err != nil {
				t.Fatal(err)
			}
			batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
				Observations: []usage.Observation{lateTombstoneObservation(
					"late-attempt-observation", "attempt", "deleted-attempt", artifact.ID,
					time.Unix(20, 0).UTC())},
				Artifacts: []usage.Artifact{artifact}}

			if err := store.Ingest(context.Background(), batch); err != nil {
				t.Fatal(err)
			}
			assertUsageTablesEmpty(t, store, "observations", "artifacts", "artifact_refs", "search_documents")
			assertUsageFTSEmpty(t, store)
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("late attempt artifact reached CAS: %v", err)
			}
		})
	}
}

type lateTombstonePublisher struct {
	result usage.Artifact
	calls  int
}

func (publisher *lateTombstonePublisher) Put(_ context.Context, _ io.Reader) (usage.Artifact, error) {
	publisher.calls++
	return publisher.result, nil
}

func lateTombstoneRawArtifact(content []byte) usage.Artifact {
	return usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		SizeBytes: int64(len(content)), CapturedAt: time.Unix(10, 0).UTC(),
		CaptureLevel: usage.CaptureLevelTransportFull, Content: content}
}

func TestDeleteRemovesObservationWhoseSubjectIsDeletedEvent(t *testing.T) {
	usagetest.WithRawEvidence(t)
	store := openTestStore(t)
	at := time.Unix(10, 0).UTC()
	artifact := usage.Artifact{ID: lateTombstoneArtifactID, SourceID: usage.SourceCodex,
		CapturedAt: at, CaptureLevel: usage.CaptureLevelTransportFull}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions:     []usage.Session{lateTombstoneSession("deleted-session", at)},
		Requests:     []usage.LogicalRequest{lateTombstoneRequest("deleted-request", "deleted-session", at)},
		Events:       []usage.Event{lateTombstoneEvent("deleted-event", "deleted-request", artifact.ID, at)},
		Observations: []usage.Observation{lateTombstoneObservation("event-observation", "event", "deleted-event", artifact.ID, at)},
		Artifacts:    []usage.Artifact{artifact}}
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if err := store.IndexSearchDocuments(context.Background(), []SearchDocument{{
		EntityType: "observation", EntityID: "event-observation", Field: SearchFieldRawJSON, Text: "leaked raw",
	}}); err != nil {
		t.Fatal(err)
	}

	deleteTombstoneTestIdentity(t, store, "request:deleted-request")

	assertUsageTablesEmpty(t, store, "observations", "artifacts", "artifact_refs", "search_documents")
	var matches int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM usage_fts WHERE usage_fts MATCH 'leaked'`).Scan(&matches); err != nil {
		t.Fatal(err)
	}
	if matches != 0 {
		t.Fatalf("FTS retained %d deleted raw document(s)", matches)
	}
}

func seedEventForTombstoneTest(t *testing.T, store *Store, eventID string) {
	t.Helper()
	at := time.Unix(10, 0).UTC()
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{lateTombstoneSession("deleted-session", at)},
		Requests: []usage.LogicalRequest{lateTombstoneRequest("deleted-request", "deleted-session", at)},
		Events:   []usage.Event{lateTombstoneEvent(eventID, "deleted-request", "", at)}}
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func seedAttemptForTombstoneTest(t *testing.T, store *Store) {
	t.Helper()
	at := time.Unix(10, 0).UTC()
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{lateTombstoneSession("deleted-session", at)},
		Requests: []usage.LogicalRequest{lateTombstoneRequest(
			"deleted-request", "deleted-session", at)},
		Attempts: []usage.NetworkAttempt{{ID: "deleted-attempt", RequestID: "deleted-request",
			SourceID: usage.SourceCodex, AttemptNumber: 1,
			CaptureLevel: usage.CaptureLevelTransportFull, StartedAt: at, EndedAt: at}}}
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func lateTombstoneSession(id string, at time.Time) usage.Session {
	return usage.Session{ID: id, SourceID: usage.SourceCodex, NativeID: id,
		CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at}
}

func lateTombstoneRequest(id, sessionID string, at time.Time) usage.LogicalRequest {
	return usage.LogicalRequest{ID: id, SessionID: sessionID, SourceID: usage.SourceCodex,
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at}
}

func lateTombstoneEvent(id, requestID, artifactID string, at time.Time) usage.Event {
	return usage.Event{ID: id, RequestID: requestID, Type: "raw", At: at,
		CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifactID}
}

func lateTombstoneObservation(id, subjectType, subjectID, artifactID string, at time.Time) usage.Observation {
	return usage.Observation{ID: id, SourceID: usage.SourceCodex, SubjectType: subjectType,
		SubjectID: subjectID, Kind: "raw", ObservedAt: at,
		CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifactID}
}

func deleteTombstoneTestIdentity(t *testing.T, store *Store, identity string) {
	t.Helper()
	_, err := store.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{identity},
	}}, DeleteOptions{GarbageCollect: func(context.Context, *sql.DB) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func assertUsageTablesEmpty(t *testing.T, store *Store, tables ...string) {
	t.Helper()
	for _, table := range tables {
		if count := rowCount(t, store, table); count != 0 {
			t.Errorf("%s count = %d, want 0", table, count)
		}
	}
}

func assertTypedTombstone(t *testing.T, store *Store, kind, id string) {
	t.Helper()
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM tombstones
		WHERE entity_type=? AND canonical_id=?`, kind, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("%s tombstone %q count = %d, want 1", kind, id, count)
	}
}

func assertUsageFTSEmpty(t *testing.T, store *Store) {
	t.Helper()
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM usage_fts").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("usage_fts count = %d, want 0", count)
	}
}
