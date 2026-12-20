package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestIngestEnqueuesDurableIncrementalSearchJob(t *testing.T) {
	usagetest.WithRawEvidence(t)
	path := filepath.Join(t.TempDir(), "usage.db")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	seedQueryFacts(t, db)
	artifact := incrementalArtifact("durable-job", time.Unix(100, 0).UTC())
	observation := incrementalObservation("durable-origin", artifact.ID)
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Observations: []usage.Observation{observation}}); err != nil {
		t.Fatal(err)
	}
	assertPendingJob(t, db, artifact.ID, "request", "request-1")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	assertPendingJob(t, reopened, artifact.ID, "request", "request-1")
}

func TestCompleteIncrementalSearchJobReplacesChangedOrigin(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	oldArtifact := incrementalArtifact("old-origin", time.Unix(100, 0).UTC())
	observation := incrementalObservation("replace-origin", oldArtifact.ID)
	ingestIncrementalOrigin(t, db, oldArtifact, observation)
	completePendingJob(t, db, "old-unique-term")
	assertIncrementalSearchCount(t, db, "old-unique-term", 1)

	newArtifact := incrementalArtifact("new-origin", time.Unix(101, 0).UTC())
	observation.ArtifactID = newArtifact.ID
	observation.ObservedAt = observation.ObservedAt.Add(time.Second)
	ingestIncrementalOrigin(t, db, newArtifact, observation)
	assertIncrementalSearchCount(t, db, "old-unique-term", 0)
	completePendingJob(t, db, "new-unique-term")
	assertIncrementalSearchCount(t, db, "new-unique-term", 1)
}

func TestDeleteRemovesIncrementalOriginDocumentsAndJobs(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	artifact := incrementalArtifact("delete-origin", time.Unix(100, 0).UTC())
	ingestIncrementalOrigin(t, db, artifact, incrementalObservation("delete-origin", artifact.ID))
	completePendingJob(t, db, "delete-unique-term")
	if _, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request-1"}, Filter: queryTestFilter(),
	}}, DeleteOptions{Rebuild: func(context.Context) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	assertIncrementalSearchCount(t, db, "delete-unique-term", 0)
	for _, table := range []string{"search_index_origins", "search_index_jobs", "search_origin_documents"} {
		if count := rowCount(t, db, table); count != 0 {
			t.Fatalf("%s rows after delete = %d", table, count)
		}
	}
}

func assertPendingJob(t *testing.T, db *Store, artifactID, entityType, entityID string) SearchIndexJob {
	t.Helper()
	jobs, err := db.ListPendingSearchIndexJobs(context.Background(), SearchIndexJobQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	wrongArtifact := artifactID != "" && len(jobs) == 1 && jobs[0].ArtifactID != artifactID
	if len(jobs) != 1 || wrongArtifact || jobs[0].EntityType != entityType || jobs[0].EntityID != entityID {
		t.Fatalf("pending search jobs = %#v", jobs)
	}
	return jobs[0]
}

func completePendingJob(t *testing.T, db *Store, text string) {
	t.Helper()
	job := assertPendingJob(t, db, "", "request", "request-1")
	committed, err := db.CompleteSearchIndexJob(context.Background(), job, []SearchIndexDocument{{
		Field: SearchFieldPrompt, Text: text, SourceOrdinal: 1,
	}})
	if err != nil || !committed {
		t.Fatalf("complete search job committed=%t err=%v", committed, err)
	}
}

func assertIncrementalSearchCount(t *testing.T, db *Store, text string, want int) {
	t.Helper()
	result, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: text, Limit: 20})
	if err != nil || len(result.Items) != want {
		t.Fatalf("search %q = %#v err=%v, want %d", text, result, err, want)
	}
}

func ingestIncrementalOrigin(t *testing.T, db *Store, artifact usage.Artifact, observation usage.Observation) {
	t.Helper()
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Observations: []usage.Observation{observation}}); err != nil {
		t.Fatal(err)
	}
}

func incrementalArtifact(content string, at time.Time) usage.Artifact {
	raw := []byte(`{"prompt":"` + content + `"}`)
	return usage.Artifact{ID: usage.ComputeArtifactID(raw), SourceID: usage.SourceCodex,
		MediaType: "application/json", SizeBytes: int64(len(raw)), CapturedAt: at,
		CaptureLevel: usage.CaptureLevelRequestReported}
}

func incrementalObservation(id, artifactID string) usage.Observation {
	return usage.Observation{ID: id, SourceID: usage.SourceCodex, SubjectType: "request",
		SubjectID: "request-1", Kind: "raw_json", ObservedAt: queryTestFilter().FromUTC.Add(time.Hour),
		CaptureLevel: usage.CaptureLevelRequestReported, ArtifactID: artifactID}
}
