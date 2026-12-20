package store

import (
	"context"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestDeleteSharedArtifactPurgesDerivedRawFTSInBothDirections(t *testing.T) {
	usagetest.WithRawEvidence(t)
	for _, test := range []struct {
		name, entityType, entityID, deleted, retained, secret string
	}{
		{"index-a-delete-b", "request", "request-a", "request-b", "request-a", "directionalsecreta"},
		{"index-b-delete-a", "request", "request-b", "request-a", "request-b", "directionalsecretb"},
		{"observation-b-delete-a", "observation", "observation-b", "request-a", "request-b", "observationsecretb"},
	} {
		t.Run(test.name, func(t *testing.T) {
			setUsageHome(t)
			ctx := context.Background()
			db, artifact := seedSharedRequestArtifact(t, ctx)
			t.Cleanup(func() { _ = db.Close() })
			document := SearchDocument{EntityType: test.entityType, EntityID: test.entityID,
				Field: SearchFieldRawJSON, Text: test.secret}
			if err := db.IndexSearchDocuments(ctx, []SearchDocument{document}); err != nil {
				t.Fatal(err)
			}
			if got := ftsMatchCount(t, db, test.secret); got != 1 {
				t.Fatalf("FTS setup matches = %d, want 1", got)
			}
			if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
				Identities: []string{"request:" + test.deleted},
			}}, DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
			assertSharedArtifactShredded(t, db, artifact.ID)
			assertRequestEvidenceDetached(t, db, test.retained)
			assertNoFTSMatch(t, db, test.secret)
		})
	}
}

func assertRequestEvidenceDetached(t *testing.T, db *Store, requestID string) {
	t.Helper()
	if got := rowCountWhere(t, db, tablePredicate{"logical_requests", "id='" + requestID + "'"}); got != 1 {
		t.Fatalf("retained request %s rows = %d, want 1", requestID, got)
	}
	suffix := requestID[len("request-"):]
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"events", "event-" + suffix, "", false})
	assertArtifactColumn(t, db.db, artifactColumnExpectation{"observations", "observation-" + suffix, "", false})
}

func assertNoFTSMatch(t *testing.T, db *Store, secret string) {
	t.Helper()
	if matches := ftsMatchCount(t, db, secret); matches != 0 {
		t.Fatalf("FTS retained %d shared raw match(es) for %q", matches, secret)
	}
}

func ftsMatchCount(t *testing.T, db *Store, secret string) int {
	t.Helper()
	var matches int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM usage_fts WHERE usage_fts MATCH ?`, secret).Scan(&matches); err != nil {
		t.Fatal(err)
	}
	return matches
}
