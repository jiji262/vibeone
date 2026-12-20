package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

const sessionScopedSecret = "sessionscopedsecretmarker"

func TestDeleteSessionShredsSharedSessionScopedEvidence(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, artifact := seedSharedSessionScopedArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	document := SearchDocument{EntityType: "session", EntityID: "session-retained",
		Field: SearchFieldRawJSON, Text: sessionScopedSecret}
	if err := db.IndexSearchDocuments(ctx, []SearchDocument{document}); err != nil {
		t.Fatal(err)
	}
	if got := ftsMatchCount(t, db, sessionScopedSecret); got != 1 {
		t.Fatalf("FTS setup matches = %d, want 1", got)
	}
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"session:session-deleted"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, artifact.ID)
	if got := rowCountWhere(t, db, tablePredicate{"sessions", "id='session-retained'"}); got != 1 {
		t.Fatalf("retained session rows = %d, want 1", got)
	}
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"events", "event-retained", "", false})
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"observations", "observation-retained", "", false})
	assertNoFTSMatch(t, db, sessionScopedSecret)
}

func seedSharedSessionScopedArtifact(t *testing.T, ctx context.Context) (*Store, usage.Artifact) {
	t.Helper()
	db, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	at := time.Unix(200, 0).UTC()
	artifact := rawArtifact([]byte(`{"session":"deleted","secret":"` + sessionScopedSecret + `"}`))
	artifact.CapturedAt = at
	sessions := []usage.Session{
		{ID: "session-deleted", SourceID: usage.SourceClaude, NativeID: "deleted",
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at},
		{ID: "session-retained", SourceID: usage.SourceClaude, NativeID: "retained",
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at},
	}
	events := []usage.Event{
		{ID: "event-deleted", SessionID: "session-deleted", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
		{ID: "event-retained", SessionID: "session-retained", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
	}
	observations := []usage.Observation{
		{ID: "observation-deleted", SourceID: usage.SourceClaude, SubjectType: "session",
			SubjectID: "session-deleted", Kind: "raw", ObservedAt: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
		{ID: "observation-retained", SourceID: usage.SourceClaude, SubjectType: "session",
			SubjectID: "session-retained", Kind: "raw", ObservedAt: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID},
	}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: sessions,
		Events: events, Observations: observations, Artifacts: []usage.Artifact{artifact}}
	if err := db.Ingest(ctx, batch); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	return db, artifact
}
