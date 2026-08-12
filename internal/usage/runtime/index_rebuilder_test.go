package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"cursor/internal/usage/store"
)

func TestIndexRebuilderRebuildsFactsAndExtractsAllowedJSONFields(t *testing.T) {
	artifacts := []store.IndexableArtifact{{
		ID: "sha256:json", MediaType: "application/json", SizeBytes: 512,
		EntityType: "request", EntityID: "request-1",
	}}
	search := &searchRebuildStub{}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: &indexArtifactStub{items: artifacts}, Blobs: &indexBlobStub{content: map[string]string{
			"sha256:json": `{"prompt":"find this prompt","response":"find this response","tool":{"name":"find-this-tool"},"headers":{"content-type":"application/json","authorization":"Bearer TOP_SECRET"},"api_key":"TOP_SECRET","raw_json":"{\"api_key\":\"NESTED_SECRET\"}","binary":"\u0000\u0001"}`,
		}}, Search: search,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !search.called {
		t.Fatal("fact FTS rebuild was not called")
	}
	assertIndexedField(t, search.documents, store.SearchFieldPrompt, "find this prompt")
	assertIndexedField(t, search.documents, store.SearchFieldResponse, "find this response")
	assertIndexedField(t, search.documents, store.SearchFieldTool, "find-this-tool")
	assertIndexedField(t, search.documents, store.SearchFieldHeader, "application/json")
	for _, document := range search.documents {
		if strings.Contains(document.Text, "TOP_SECRET") || strings.Contains(document.Text, "NESTED_SECRET") || strings.Contains(document.Text, "\x00") {
			t.Fatalf("unsafe content entered FTS: %#v", document)
		}
	}
}

func TestIndexRebuilderSkipsBinaryAndOversizedArtifacts(t *testing.T) {
	search := &searchRebuildStub{}
	artifacts := indexArtifactStub{items: []store.IndexableArtifact{
		{ID: "binary", MediaType: "application/octet-stream", SizeBytes: 12, EntityType: "request", EntityID: "request-1"},
		{ID: "large", MediaType: "application/json", SizeBytes: maxIndexedArtifactBytes + 1, EntityType: "request", EntityID: "request-1"},
	}}
	blobs := indexBlobStub{content: map[string]string{"binary": "binary", "large": `{"prompt":"too-large"}`}}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{Artifacts: &artifacts, Blobs: &blobs, Search: search})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if blobs.opens != 0 || len(search.documents) != 0 || search.documents == nil {
		t.Fatalf("binary/oversized artifacts were indexed: opens=%d documents=%#v", blobs.opens, search.documents)
	}
}

func TestIndexRebuilderDoesNotRebuildAfterMalformedRawEvidence(t *testing.T) {
	search := &searchRebuildStub{}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: &indexArtifactStub{items: []store.IndexableArtifact{{
			ID: "broken", MediaType: "application/json", SizeBytes: 16, EntityType: "request", EntityID: "request-1",
		}}},
		Blobs: &indexBlobStub{content: map[string]string{"broken": `{"prompt":`}}, Search: search,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); err == nil {
		t.Fatal("RebuildIndex() accepted malformed raw JSON")
	}
	if search.called {
		t.Fatal("rebuild cleared extracted evidence after malformed raw JSON")
	}
}

func TestIndexRebuilderDoesNotRebuildWithMissingExtractedEvidence(t *testing.T) {
	sentinel := errors.New("blob unavailable")
	search := &searchRebuildStub{}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: &indexArtifactStub{items: []store.IndexableArtifact{{
			ID: "raw", MediaType: "application/json", SizeBytes: 16, EntityType: "request", EntityID: "request-1",
		}}},
		Blobs: &indexBlobStub{err: sentinel}, Search: search,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("RebuildIndex() error = %v, want blob failure", err)
	}
	if search.called {
		t.Fatal("rebuild cleared extracted evidence after blob extraction failed")
	}
}

func TestIndexRebuilderRetriesChangedArtifactSnapshot(t *testing.T) {
	artifacts := &indexArtifactStub{items: []store.IndexableArtifact{{
		ID: "raw", MediaType: "application/json", SizeBytes: 16, EntityType: "request", EntityID: "request-1",
	}}}
	search := &searchRebuildStub{mismatches: 1}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: artifacts, Blobs: &indexBlobStub{content: map[string]string{"raw": `{"prompt":"retry"}`}}, Search: search,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if artifacts.calls != 3 || !search.called {
		t.Fatalf("RebuildIndex() artifact calls=%d rebuilt=%t", artifacts.calls, search.called)
	}
}

func TestIndexRebuilderStreamsMoreThanFourThousandDocuments(t *testing.T) {
	const artifactCount = 4097
	artifacts := make([]store.IndexableArtifact, 0, artifactCount)
	content := make(map[string]string, artifactCount)
	for index := 0; index < artifactCount; index++ {
		id := fmt.Sprintf("raw-%05d", index)
		artifacts = append(artifacts, store.IndexableArtifact{ID: id, MediaType: "application/json", SizeBytes: 16,
			EntityType: "request", EntityID: id})
		content[id] = `{"prompt":"streamed"}`
	}
	search := &searchRebuildStub{}
	rebuilder, err := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: &indexArtifactStub{items: artifacts}, Blobs: &indexBlobStub{content: content}, Search: search,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rebuilder.RebuildIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(search.documents) != artifactCount {
		t.Fatalf("streamed documents=%d, want %d", len(search.documents), artifactCount)
	}
}

func TestIndexRebuilderHonorsCanceledContext(t *testing.T) {
	search := &searchRebuildStub{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rebuilder, _ := NewIndexRebuilder(IndexRebuilderConfig{
		Artifacts: &indexArtifactStub{}, Blobs: &indexBlobStub{}, Search: search,
	})
	if err := rebuilder.RebuildIndex(ctx); !errors.Is(err, context.Canceled) || search.called {
		t.Fatalf("RebuildIndex() error=%v called=%t", err, search.called)
	}
}

func assertIndexedField(t *testing.T, documents []store.SearchDocument, field, want string) {
	t.Helper()
	for _, document := range documents {
		if document.Field == field && strings.Contains(document.Text, want) {
			return
		}
	}
	t.Fatalf("missing %s document containing %q: %#v", field, want, documents)
}

type indexArtifactStub struct {
	items []store.IndexableArtifact
	err   error
	calls int
}

func (stub *indexArtifactStub) ListIndexableArtifactsPage(_ context.Context, afterID string, limit int) ([]store.IndexableArtifact, error) {
	stub.calls++
	if stub.err != nil {
		return nil, stub.err
	}
	items := make([]store.IndexableArtifact, 0, limit)
	for _, item := range stub.items {
		if item.ID > afterID && len(items) < limit {
			items = append(items, item)
		}
	}
	return items, nil
}

type indexBlobStub struct {
	content map[string]string
	err     error
	opens   int
}

func (stub *indexBlobStub) Open(_ context.Context, id string) (io.ReadCloser, error) {
	stub.opens++
	if stub.err != nil {
		return nil, stub.err
	}
	return io.NopCloser(bytes.NewBufferString(stub.content[id])), nil
}

type searchRebuildStub struct {
	called     bool
	documents  []store.SearchDocument
	mismatches int
}

func (stub *searchRebuildStub) RebuildSearchIndex(_ context.Context, documents []store.SearchDocument) error {
	stub.called = true
	stub.documents = append(make([]store.SearchDocument, 0, len(documents)), documents...)
	return nil
}

func (stub *searchRebuildStub) RebuildSearchIndexIfArtifactDigest(ctx context.Context, _ [sha256.Size]byte, rebuild store.SearchIndexRebuildFunc) (bool, error) {
	if stub.mismatches > 0 {
		stub.mismatches--
		return false, nil
	}
	documents := make([]store.SearchDocument, 0)
	if err := rebuild(ctx, searchAppenderStub{documents: &documents}); err != nil {
		return true, err
	}
	stub.called, stub.documents = true, documents
	return true, nil
}

type searchAppenderStub struct{ documents *[]store.SearchDocument }

func (stub searchAppenderStub) Append(_ context.Context, documents []store.SearchDocument) error {
	*stub.documents = append(*stub.documents, documents...)
	return nil
}

func TestIndexRebuilderRejectsDoubleEncodedSensitiveJSON(t *testing.T) {
	encoded, err := json.Marshal(`{"api_key":"NESTED_SECRET"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := safeIndexText(string(encoded)); got != "" {
		t.Fatalf("safeIndexText() leaked double-encoded credential: %q", got)
	}
}

func TestIndexRebuilderRejectsExtendedSensitiveKeys(t *testing.T) {
	for _, key := range []string{"access_key", "signing_key", "encryption_key"} {
		value := `{"` + key + `":"SECRET"}`
		if got := safeIndexText(value); got != "" {
			t.Fatalf("safeIndexText(%q) leaked credential: %q", key, got)
		}
		if got := safeIndexText(key + ": SECRET"); got != "" {
			t.Fatalf("safeIndexText(%q) leaked textual credential: %q", key, got)
		}
	}
}

func TestIndexRebuilderRejectsMalformedNestedSensitiveJSON(t *testing.T) {
	if got := safeIndexText(`{"apiKey":"SECRET",}`); got != "" {
		t.Fatalf("safeIndexText() leaked malformed sensitive JSON: %q", got)
	}
}

func TestIndexDocumentTruncationKeepsUTF8Valid(t *testing.T) {
	existing := strings.Repeat("a", maxIndexedFieldBytes-3)
	value := appendIndexText(existing, "你")
	if !utf8.ValidString(value) || len(value) > maxIndexedFieldBytes {
		t.Fatalf("truncated FTS text is invalid: valid=%t size=%d", utf8.ValidString(value), len(value))
	}
}
