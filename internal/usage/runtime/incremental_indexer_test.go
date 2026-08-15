package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/store"
)

func TestIncrementalIndexerKeepsOwnerAlignedRangesSeparated(t *testing.T) {
	first := []byte(`{"prompt":"request-a-only"}` + "\n")
	second := []byte(`{"prompt":"request-b-only"}` + "\n")
	raw := append(append([]byte{}, first...), second...)
	repository := &incrementalSearchStub{jobs: []store.SearchIndexJob{
		incrementalJob("origin-a", "root", 0, int64(len(first)), "request-a"),
		incrementalJob("origin-b", "root", int64(len(first)), int64(len(raw)), "request-b"),
	}}
	indexer, err := NewIncrementalIndexer(repository, &rangeReaderStub{content: map[string][]byte{"root": raw}})
	if err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexArtifacts(context.Background(), []string{"root"}); err != nil {
		t.Fatal(err)
	}
	assertOwnerDocument(t, repository.completed["origin-a"], "request-a-only", "request-b-only")
	assertOwnerDocument(t, repository.completed["origin-b"], "request-b-only", "request-a-only")
}

func TestIncrementalIndexerRetriesDurableFailureAfterRestart(t *testing.T) {
	repository := &incrementalSearchStub{jobs: []store.SearchIndexJob{
		incrementalJob("retry-origin", "retry-artifact", 0, 28, "request-a"),
	}}
	reader := &rangeReaderStub{content: map[string][]byte{
		"retry-artifact": []byte(`{"prompt":"restart-search"}` + "\n"),
	}, fail: errors.New("transient open failure")}
	first, _ := NewIncrementalIndexer(repository, reader)
	if err := first.DrainPending(context.Background()); !errors.Is(err, reader.fail) {
		t.Fatalf("first drain error = %v", err)
	}
	if len(repository.jobs) != 1 || repository.failures != 1 {
		t.Fatalf("durable jobs/failures = %d/%d", len(repository.jobs), repository.failures)
	}
	reader.fail = nil
	restarted, _ := NewIncrementalIndexer(repository, reader)
	if err := restarted.DrainPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repository.jobs) != 0 {
		t.Fatalf("restart left %d jobs", len(repository.jobs))
	}
	assertOwnerDocument(t, repository.completed["retry-origin"], "restart-search", "")
}

func TestIndexedIngestIndexesCurrentBatchWithoutManualRebuild(t *testing.T) {
	job := incrementalJob("immediate-origin", "immediate-artifact", 0, 32, "request-a")
	repository := &incrementalSearchStub{jobs: []store.SearchIndexJob{job}}
	reader := &rangeReaderStub{content: map[string][]byte{
		"immediate-artifact": []byte(`{"response":"immediate-search"}` + "\n"),
	}}
	indexer, _ := NewIncrementalIndexer(repository, reader)
	next := &indexedIngestStoreStub{}
	ingest, err := NewIndexedIngest(next, indexer)
	if err != nil {
		t.Fatal(err)
	}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{{ID: "immediate-artifact"}}}
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if err := ingest.DrainSearchIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if next.calls != 1 || len(repository.jobs) != 0 {
		t.Fatalf("downstream calls/jobs = %d/%d", next.calls, len(repository.jobs))
	}
	assertOwnerDocument(t, repository.completed[job.OriginID], "immediate-search", "")
}

func incrementalJob(origin, artifact string, start, end int64, owner string) store.SearchIndexJob {
	return store.SearchIndexJob{OriginID: origin, ArtifactID: artifact, MediaType: "application/x-ndjson",
		StartOffset: start, EndOffset: end, EntityType: "request", EntityID: owner, Revision: 1}
}

func assertOwnerDocument(t *testing.T, documents []store.SearchIndexDocument, want, forbidden string) {
	t.Helper()
	joined := ""
	for _, document := range documents {
		joined += document.Text
	}
	if !strings.Contains(joined, want) || forbidden != "" && strings.Contains(joined, forbidden) {
		t.Fatalf("owner documents = %q, want %q without %q", joined, want, forbidden)
	}
}

type incrementalSearchStub struct {
	jobs      []store.SearchIndexJob
	completed map[string][]store.SearchIndexDocument
	failures  int
}

func (stub *incrementalSearchStub) ListPendingSearchIndexJobs(_ context.Context, query store.SearchIndexJobQuery) ([]store.SearchIndexJob, error) {
	allowed := make(map[string]bool, len(query.ArtifactIDs))
	for _, id := range query.ArtifactIDs {
		allowed[id] = true
	}
	result := make([]store.SearchIndexJob, 0, query.Limit)
	for _, job := range stub.jobs {
		if len(allowed) == 0 || allowed[job.ArtifactID] {
			result = append(result, job)
		}
		if len(result) == query.Limit {
			break
		}
	}
	return result, nil
}

func (stub *incrementalSearchStub) CompleteSearchIndexJobStream(ctx context.Context, job store.SearchIndexJob, extract store.SearchIndexExtractFunc) (bool, error) {
	collector := &searchIndexCollector{}
	if err := extract(ctx, collector); err != nil {
		return false, err
	}
	if stub.completed == nil {
		stub.completed = make(map[string][]store.SearchIndexDocument)
	}
	stub.completed[job.OriginID] = collector.documents
	for index, pending := range stub.jobs {
		if pending.OriginID == job.OriginID {
			stub.jobs = append(stub.jobs[:index], stub.jobs[index+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (stub *incrementalSearchStub) FailSearchIndexJob(_ context.Context, _ store.SearchIndexJob, _ error) error {
	stub.failures++
	return nil
}

type searchIndexCollector struct{ documents []store.SearchIndexDocument }

func (collector *searchIndexCollector) Append(_ context.Context, document store.SearchIndexDocument) error {
	collector.documents = append(collector.documents, document)
	return nil
}

type rangeReaderStub struct {
	content map[string][]byte
	fail    error
}

func (stub *rangeReaderStub) OpenArtifactRange(_ context.Context, id string, offset, length int64) (io.ReadCloser, error) {
	if stub.fail != nil {
		return nil, stub.fail
	}
	content := stub.content[id]
	return io.NopCloser(bytes.NewReader(content[offset : offset+length])), nil
}

type indexedIngestStoreStub struct{ calls int }

func (stub *indexedIngestStoreStub) Ingest(context.Context, usage.IngestBatch) error {
	stub.calls++
	return nil
}
func (*indexedIngestStoreStub) LoadCheckpoint(context.Context, string, string) (usage.CollectorCheckpoint, bool, error) {
	return usage.CollectorCheckpoint{}, false, nil
}
func (*indexedIngestStoreStub) IsTombstoned(context.Context, string) (bool, error) { return false, nil }
func (*indexedIngestStoreStub) RecordCollectorOutcome(context.Context, usage.CollectReport, usage.SourceHealth, []usage.DataGap) error {
	return nil
}
