package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

const deletedRequestSecret = "requestasecretmarker"

func TestDeleteRequestShredsSharedRawArtifactGlobally(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, artifact := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-a"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, artifact.ID)
	assertRetainedRequestDetached(t, db)
}

func TestDeleteRequestArtifactTombstoneBlocksHistoricalReingest(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, artifact := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-a"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(ctx, sharedRequestArtifactBatch(artifact, artifact.CapturedAt)); err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, artifact.ID)
	assertRetainedRequestDetached(t, db)
	query := tablePredicate{"tombstones", "entity_type='artifact' AND canonical_id='" + artifact.ID + "'"}
	if got := rowCountWhere(t, db, query); got != 1 {
		t.Fatalf("artifact tombstones = %d, want 1", got)
	}
}

func TestDeleteSessionShredsArtifactSharedWithAnotherSession(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, artifact := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	seedOtherSessionReference(t, db, artifact)
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"session:session-shared"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, artifact.ID)
	if got := rowCountWhere(t, db, tablePredicate{"logical_requests", "id='request-other'"}); got != 1 {
		t.Fatalf("retained request rows = %d, want 1", got)
	}
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"events", "event-other", "", false})
}

func TestDeleteRequestGCEvidenceEvenWhenCacheRebuildFails(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, artifact := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	result, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-a"},
	}}, DeleteOptions{Rebuild: func(context.Context) error { return errors.New("rebuild sentinel") }})
	if err != nil {
		t.Fatal(err)
	}
	if !result.MaintenancePending {
		t.Fatalf("delete result = %#v, want pending cache maintenance", result)
	}
	path, _ := appdata.UsageBlobPath(artifact.ID)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("privacy CAS survived unrelated rebuild failure: %v", err)
	}
}

func seedSharedRequestArtifact(t *testing.T, ctx context.Context) (*Store, usage.Artifact) {
	t.Helper()
	db, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	at := time.Unix(100, 0).UTC()
	artifact := rawArtifact([]byte(`{"request":"a","authorization":"` + deletedRequestSecret + `","request_b":"kept"}`))
	artifact.CapturedAt = at
	batch := sharedRequestArtifactBatch(artifact, at)
	if err := db.Ingest(ctx, batch); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.IndexSearchDocuments(ctx, []SearchDocument{{EntityType: "artifact",
		EntityID: artifact.ID, Field: SearchFieldRawJSON, Text: deletedRequestSecret}}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	return db, artifact
}

func sharedRequestArtifactBatch(artifact usage.Artifact, at time.Time) usage.IngestBatch {
	session := usage.Session{ID: "session-shared", SourceID: usage.SourceClaude, NativeID: "shared",
		CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at}
	requests := []usage.LogicalRequest{
		{ID: "request-a", SessionID: session.ID, SourceID: usage.SourceClaude,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at},
		{ID: "request-b", SessionID: session.ID, SourceID: usage.SourceClaude,
			CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at},
	}
	events := []usage.Event{
		{ID: "event-a", SessionID: session.ID, RequestID: "request-a", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
		{ID: "event-b", SessionID: session.ID, RequestID: "request-b", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
	}
	observations := []usage.Observation{
		{ID: "observation-a", SourceID: usage.SourceClaude, SubjectType: "request", SubjectID: "request-a",
			Kind: "raw", ObservedAt: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
		{ID: "observation-b", SourceID: usage.SourceClaude, SubjectType: "request", SubjectID: "request-b",
			Kind: "raw", ObservedAt: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
	}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Requests: requests, Events: events, Observations: observations, Artifacts: []usage.Artifact{artifact}}
}

func seedOtherSessionReference(t *testing.T, db *Store, artifact usage.Artifact) {
	t.Helper()
	at := artifact.CapturedAt.Add(time.Second)
	artifact.Content = nil
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "session-other", SourceID: usage.SourceClaude, NativeID: "other",
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at}},
		Requests: []usage.LogicalRequest{{ID: "request-other", SessionID: "session-other",
			SourceID: usage.SourceClaude, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at}},
		Events: []usage.Event{{ID: "event-other", SessionID: "session-other", RequestID: "request-other",
			Type: "raw", At: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func assertSharedArtifactShredded(t *testing.T, db *Store, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.GetArtifactMetadata(ctx, id); err == nil {
		t.Fatal("shared raw artifact metadata remained addressable")
	}
	for _, table := range []string{"artifacts", "artifact_refs"} {
		if got := rowCount(t, db, table); got != 0 {
			t.Fatalf("%s rows = %d, want privacy shred", table, got)
		}
	}
	var indexed int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM search_documents WHERE entity_type='artifact' AND entity_id=?`, id).Scan(&indexed); err != nil || indexed != 0 {
		t.Fatalf("artifact search rows = %d, err=%v", indexed, err)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM usage_fts WHERE usage_fts MATCH ?`, deletedRequestSecret).Scan(&indexed); err != nil || indexed != 0 {
		t.Fatalf("artifact FTS matches = %d, err=%v", indexed, err)
	}
	path, _ := appdata.UsageBlobPath(id)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("shared raw CAS path remained: %v", err)
	}
	if reader, err := NewBlobStore().Open(ctx, id); err == nil {
		_ = reader.Close()
		t.Fatal("shared raw CAS content remained addressable")
	}
}

func assertRetainedRequestDetached(t *testing.T, db *Store) {
	t.Helper()
	// Transitional privacy policy keeps request B's facts but intentionally
	// sacrifices its evidence because the raw object also contains request A.
	if got := rowCountWhere(t, db, tablePredicate{"logical_requests", "id='request-b'"}); got != 1 {
		t.Fatalf("retained request rows = %d, want 1", got)
	}
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"events", "event-b", "", false})
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"observations", "observation-b", "", false})
	if got := rowCountWhere(t, db, tablePredicate{"logical_requests", "id='request-a'"}); got != 0 {
		t.Fatalf("deleted request rows = %d, want 0", got)
	}
	for _, item := range []struct{ table, id string }{{"events", "event-a"}, {"observations", "observation-a"}} {
		if got := rowCountWhere(t, db, tablePredicate{item.table, "id='" + item.id + "'"}); got != 0 {
			t.Fatalf("deleted %s rows = %d, want 0", item.table, got)
		}
	}
}

type artifactColumnExpectation struct {
	table, id, want string
	valid           bool
}

func assertArtifactColumn(t *testing.T, db *sql.DB, expected artifactColumnExpectation) {
	t.Helper()
	var artifact sql.NullString
	if err := db.QueryRow("SELECT artifact_id FROM "+expected.table+" WHERE id=?", expected.id).Scan(&artifact); err != nil {
		t.Fatal(err)
	}
	if artifact.Valid != expected.valid || artifact.String != expected.want {
		t.Fatalf("%s %s artifact = %#v, want valid=%v value=%q",
			expected.table, expected.id, artifact, expected.valid, expected.want)
	}
}

type tablePredicate struct{ table, where string }

func rowCountWhere(t *testing.T, db *Store, query tablePredicate) int {
	t.Helper()
	var count int
	if err := db.db.QueryRow("SELECT COUNT(*) FROM " + query.table + " WHERE " + query.where).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}
