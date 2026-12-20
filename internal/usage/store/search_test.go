package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestSearchIndexesTextEvidenceAndBinaryMetadataOnly(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	binaryID := usage.ComputeArtifactID([]byte("binary"))
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{{ID: binaryID, SourceID: usage.SourceCodex, SizeBytes: 6,
			CapturedAt: queryTestFilter().FromUTC.Add(time.Hour), CaptureLevel: usage.CaptureLevelTransportFull}}}); err != nil {
		t.Fatal(err)
	}
	documents := []SearchDocument{
		{EntityType: "request", EntityID: "request-1", Field: SearchFieldPrompt, Text: "needle prompt", SourceID: usage.SourceCodex, Model: "gpt-5", Project: "vibeone", DeviceID: "laptop", TerminalID: "zsh", CaptureLevel: usage.CaptureLevelRequestReported},
		{EntityType: "artifact", EntityID: binaryID, Field: SearchFieldBinaryMetadata, Text: "secret binary payload", Metadata: "image/png screenshot.png", Project: "vibeone"},
	}
	if err := db.IndexSearchDocuments(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	results, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: "needle", Limit: 20})
	if err != nil || len(results.Items) != 1 || results.Items[0].Field != SearchFieldPrompt {
		t.Fatalf("text search = %#v, err=%v", results, err)
	}
	metadata, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: "screenshot", Limit: 20})
	if err != nil || len(metadata.Items) != 1 {
		t.Fatalf("binary metadata search = %#v, err=%v", metadata, err)
	}
	payload, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: "secret", Limit: 20})
	if err != nil || len(payload.Items) != 0 {
		t.Fatalf("binary payload leaked into FTS: %#v, err=%v", payload, err)
	}
	hash, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: binaryID, Limit: 20})
	if err != nil || len(hash.Items) != 1 {
		t.Fatalf("binary hash search = %#v, err=%v", hash, err)
	}
}

func TestSearchRejectsFTSSyntaxInjection(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.IndexSearchDocuments(context.Background(), []SearchDocument{{EntityType: "request", EntityID: "request-1", Field: SearchFieldRawJSON, Text: `{"message":"safe"}`, Project: "vibeone"}}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`" OR *`, `safe NOT`, `safe' UNION SELECT`} {
		if _, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: query, Limit: 20}); err != nil && strings.Contains(strings.ToLower(err.Error()), "fts5") {
			t.Fatalf("untrusted FTS syntax reached parser for %q: %v", query, err)
		}
	}
}

func TestRebuildSearchIndexRestoresFactAndExtractedFields(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ingestAttemptError(t, db, "wire failure")
	fields := []string{SearchFieldPrompt, SearchFieldResponse, SearchFieldTool,
		SearchFieldHeader, SearchFieldRawJSON}
	documents := make([]SearchDocument, 0, len(fields))
	for _, field := range fields {
		documents = append(documents, SearchDocument{EntityType: "request", EntityID: "request-1",
			Field: field, Text: "marker-" + field, SourceID: usage.SourceCodex,
			Project: "vibeone", OccurredAt: queryTestFilter().FromUTC.Add(time.Hour)})
	}
	if err := db.RebuildSearchIndex(context.Background(), documents); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"wire failure", "marker-prompt", "marker-response", "marker-tool", "marker-header", "marker-raw_json"} {
		result, err := db.Search(context.Background(), usage.SearchQuery{Filter: queryTestFilter(), Text: needle, Limit: 20})
		if err != nil || len(result.Items) != 1 {
			t.Fatalf("rebuilt search %q = %#v, err=%v", needle, result, err)
		}
	}
}

// ingestAttemptError 让 attempt-1 的后一次采集带上报错,其余内容归并时保持原样。
func ingestAttemptError(t *testing.T, db *Store, message string) {
	t.Helper()
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Attempts: []usage.NetworkAttempt{{ID: "attempt-1", RequestID: "request-1", Error: message,
			CaptureLevel: usage.CaptureLevelTransportFull}}}); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticSearchDocumentsTrackProvenance(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ingestAttemptError(t, db, "automatic wire error")
	binaryID := usage.ComputeArtifactID([]byte("automatic binary"))
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{{ID: binaryID, SourceID: usage.SourceCodex, MediaType: "application/x-automatic", SizeBytes: 16,
			Filename: "automatic.bin", CapturedAt: queryTestFilter().FromUTC.Add(time.Hour),
			CaptureLevel: usage.CaptureLevelTransportFull}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.IndexSearchDocuments(context.Background(), []SearchDocument{{EntityType: "request",
		EntityID: "request-1", Field: SearchFieldPrompt, Text: "late provenance marker"}}); err != nil {
		t.Fatal(err)
	}
	at := queryTestFilter().FromUTC.Add(time.Hour)
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Observations: []usage.Observation{{ID: "late-request-proof", SourceID: usage.SourceRelay,
			SubjectType: "request", SubjectID: "request-1", Kind: "transcript", ObservedAt: at,
			CaptureLevel: usage.CaptureLevelTransportFull}, {ID: "late-attempt-proof", SourceID: usage.SourceRelay,
			SubjectType: "attempt", SubjectID: "attempt-1", Kind: "otel_event", ObservedAt: at,
			CaptureLevel: usage.CaptureLevelTransportFull}}}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		text, provenance string
		unscoped         bool
	}{
		{"automatic wire error", usage.SourceRelay, false}, {"x-automatic", usage.SourceCodex, true},
		{"late provenance marker", "transcript", false},
	} {
		filter := queryTestFilter()
		filter.ProvenanceSources = []string{test.provenance}
		if test.unscoped {
			filter.Projects = nil
		}
		result, err := db.Search(context.Background(), usage.SearchQuery{Filter: filter, Text: test.text, Limit: 20})
		if err != nil || len(result.Items) != 1 {
			t.Fatalf("search %q by provenance %q = %#v, err=%v", test.text, test.provenance, result, err)
		}
	}
}

func TestRebuildSearchIndexOmitsArtifactPaths(t *testing.T) {
	db := openTestStore(t)
	artifact := usage.Artifact{ID: usage.ComputeArtifactID([]byte("path")), SourceID: usage.SourceClaude,
		MediaType: "application/json", Filename: "/private/usage/transcript.jsonl", SizeBytes: 4,
		CapturedAt: queryTestFilter().FromUTC, CaptureLevel: usage.CaptureLevelRequestReported}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{artifact}}); err != nil {
		t.Fatal(err)
	}
	if err := db.RebuildSearchIndex(context.Background(), []SearchDocument{}); err != nil {
		t.Fatal(err)
	}
	var content string
	if err := db.db.QueryRow(`SELECT content FROM search_documents WHERE entity_type='artifact' AND entity_id=?`, artifact.ID).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "/private/") || !strings.Contains(content, artifact.MediaType) {
		t.Fatalf("artifact FTS metadata leaked path: %q", content)
	}
}
