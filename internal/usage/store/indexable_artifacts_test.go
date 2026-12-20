package store

import (
	"context"
	"fmt"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestListIndexableArtifactsReturnsRawMetadataAndSearchableFact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	at := queryTestFilter().FromUTC
	jsonID := usage.ComputeArtifactID([]byte("json"))
	parameterizedID := usage.ComputeArtifactID([]byte("parameterized"))
	jsonLinesID := usage.ComputeArtifactID([]byte("json-lines"))
	binaryID := usage.ComputeArtifactID([]byte("binary"))
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{
			{ID: jsonID, SourceID: usage.SourceCodex, MediaType: "application/json", SizeBytes: 4, CapturedAt: at, CaptureLevel: usage.CaptureLevelRequestReported},
			{ID: parameterizedID, SourceID: usage.SourceCodex, MediaType: "application/json; charset=utf-8", SizeBytes: 13, CapturedAt: at, CaptureLevel: usage.CaptureLevelRequestReported},
			{ID: jsonLinesID, SourceID: usage.SourceCodex, MediaType: "application/jsonl", SizeBytes: 10, CapturedAt: at, CaptureLevel: usage.CaptureLevelRequestReported},
			{ID: binaryID, SourceID: usage.SourceCodex, MediaType: "application/octet-stream", SizeBytes: 6, CapturedAt: at, CaptureLevel: usage.CaptureLevelRequestReported},
		},
		Observations: []usage.Observation{{ID: "json-observation", SourceID: usage.SourceCodex,
			SubjectType: "request", SubjectID: "request-1", Kind: "raw_json", ObservedAt: at,
			CaptureLevel: usage.CaptureLevelRequestReported, ArtifactID: jsonID}},
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	artifacts, err := db.ListIndexableArtifactsPage(context.Background(), "", maxIndexableArtifactPage)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 3 {
		t.Fatalf("indexable artifacts = %#v", artifacts)
	}
	byID := make(map[string]IndexableArtifact, len(artifacts))
	for _, artifact := range artifacts {
		byID[artifact.ID] = artifact
	}
	if byID[jsonID] != (IndexableArtifact{ID: jsonID, MediaType: "application/json", SizeBytes: 4, EntityType: "request", EntityID: "request-1"}) ||
		byID[parameterizedID].MediaType != "application/json; charset=utf-8" || byID[jsonLinesID].MediaType != "application/jsonl" {
		t.Fatalf("indexable artifacts = %#v", artifacts)
	}
}

func TestListIndexableArtifactsPageUsesStableCursor(t *testing.T) {
	db := openTestStore(t)
	artifacts := make([]usage.Artifact, 0, maxIndexableArtifactPage+1)
	for index := 0; index <= maxIndexableArtifactPage; index++ {
		content := []byte(fmt.Sprintf("raw-%03d", index))
		artifacts = append(artifacts, usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
			MediaType: "application/json", SizeBytes: int64(len(content)), CapturedAt: queryTestFilter().FromUTC,
			CaptureLevel: usage.CaptureLevelRequestReported})
	}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: artifacts}); err != nil {
		t.Fatal(err)
	}
	first, err := db.ListIndexableArtifactsPage(context.Background(), "", maxIndexableArtifactPage)
	if err != nil || len(first) != maxIndexableArtifactPage {
		t.Fatalf("first page=%d err=%v", len(first), err)
	}
	second, err := db.ListIndexableArtifactsPage(context.Background(), first[len(first)-1].ID, maxIndexableArtifactPage)
	if err != nil || len(second) != 1 || second[0].ID <= first[len(first)-1].ID {
		t.Fatalf("second page=%#v err=%v", second, err)
	}
}

func TestListIndexableArtifactsPageRejectsInvalidRequests(t *testing.T) {
	db := openTestStore(t)
	if _, err := db.ListIndexableArtifactsPage(nil, "", 1); err == nil {
		t.Fatal("ListIndexableArtifactsPage(nil) succeeded")
	}
	if _, err := db.ListIndexableArtifactsPage(context.Background(), "", maxIndexableArtifactPage+1); err == nil {
		t.Fatal("ListIndexableArtifactsPage() accepted oversized page")
	}
}

func TestRebuildSearchIndexIfArtifactDigestRefusesStaleRawSnapshot(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	jsonID := usage.ComputeArtifactID([]byte("raw"))
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{{ID: jsonID, SourceID: usage.SourceCodex, MediaType: "application/json", SizeBytes: 3,
			CapturedAt: queryTestFilter().FromUTC, CaptureLevel: usage.CaptureLevelRequestReported}},
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	document := SearchDocument{EntityType: "request", EntityID: "request-1", Field: SearchFieldPrompt, Text: "keep-indexed"}
	if err := db.IndexSearchDocuments(context.Background(), []SearchDocument{document}); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := db.RebuildSearchIndexIfArtifactDigest(context.Background(), [32]byte{}, func(context.Context, SearchDocumentAppender) error { return nil })
	if err != nil || rebuilt {
		t.Fatalf("RebuildSearchIndexIfArtifactDigest() rebuilt=%t err=%v", rebuilt, err)
	}
	var count int
	if err := db.db.QueryRow(`SELECT count(*) FROM search_documents WHERE content='keep-indexed'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("stale rebuild cleared FTS count=%d err=%v", count, err)
	}
}

// 证据媒体类型必须进可索引集合——Go 判定与 SQL IN 列表两条路都要认。
func TestEvidenceMediaTypeIsIndexable(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	at := queryTestFilter().FromUTC
	evidenceID := usage.ComputeArtifactID([]byte("current-evidence"))
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{
			{ID: evidenceID, SourceID: usage.SourceRelay, MediaType: usage.EvidenceMediaType, SizeBytes: 16, CapturedAt: at, CaptureLevel: usage.CaptureLevelTransportFull},
		},
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	artifacts, err := db.ListIndexableArtifactsPage(context.Background(), "", maxIndexableArtifactPage)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, artifact := range artifacts {
		found[artifact.ID] = true
	}
	if !found[evidenceID] {
		t.Fatalf("SQL IN list dropped the evidence media type: %#v", artifacts)
	}
	if !incrementalIndexMediaType(usage.EvidenceMediaType) {
		t.Fatal("incremental index predicate dropped the evidence media type")
	}
	if incrementalIndexMediaType("application/octet-stream") {
		t.Fatal("incremental index predicate accepted a binary media type")
	}
}
