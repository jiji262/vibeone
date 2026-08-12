package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"cursor/internal/usage/store"
)

func TestIncrementalExtractorCoversSearchableEvidenceFields(t *testing.T) {
	raw := strings.Join([]string{
		`{"role":"user","content":"prompt-sentinel","headers":{"content-type":"application/json"}}`,
		`{"role":"assistant","content":"response-sentinel","tool":{"name":"tool-sentinel"}}`,
		`{"error":"error-sentinel","raw_json":"raw-sentinel"}`,
	}, "\n") + "\n"
	documents := collectIncrementalDocuments(t, "application/x-ndjson", strings.NewReader(raw))
	for field, sentinel := range map[string]string{
		store.SearchFieldPrompt: "prompt-sentinel", store.SearchFieldResponse: "response-sentinel",
		store.SearchFieldTool: "tool-sentinel", store.SearchFieldHeader: "content-type",
		store.SearchFieldError: "error-sentinel", store.SearchFieldRawJSON: "raw-sentinel",
	} {
		assertIncrementalDocument(t, documents, field, sentinel)
	}
}

func TestIncrementalExtractorFindsTailBeyondOneMiBWithBoundedReads(t *testing.T) {
	var raw bytes.Buffer
	for raw.Len() < 2<<20 {
		fmt.Fprintln(&raw, `{"role":"user","content":"padding"}`)
	}
	fmt.Fprintln(&raw, `{"role":"assistant","content":"large-tail-sentinel"}`)
	reader := &boundedReadSpy{reader: bytes.NewReader(raw.Bytes()), maxRequest: 64 << 10}
	documents := collectIncrementalDocuments(t, "application/jsonl", reader)
	assertIncrementalDocument(t, documents, store.SearchFieldResponse, "large-tail-sentinel")
	if reader.largest > reader.maxRequest {
		t.Fatalf("largest source read = %d", reader.largest)
	}
}

func TestIncrementalExtractorIndexesEightMiBSingletonTailInParts(t *testing.T) {
	value := strings.Repeat("x", (8<<20)-128) + " singleton-tail-sentinel"
	raw := `{"prompt":"` + value + `"}` + "\n"
	reader := &boundedReadSpy{reader: strings.NewReader(raw), maxRequest: 64 << 10}
	documents := collectIncrementalDocuments(t, "application/x-ndjson", reader)
	assertIncrementalDocument(t, documents, store.SearchFieldPrompt, "singleton-tail-sentinel")
	for _, document := range documents {
		if len(document.Text) > maxIncrementalDocumentBytes {
			t.Fatalf("document part = %d bytes", len(document.Text))
		}
	}
}

func collectIncrementalDocuments(t *testing.T, mediaType string, reader io.Reader) []store.SearchIndexDocument {
	t.Helper()
	documents := make([]store.SearchIndexDocument, 0)
	err := streamIncrementalDocuments(context.Background(), mediaType, reader,
		func(document store.SearchIndexDocument) error {
			documents = append(documents, document)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return documents
}

func assertIncrementalDocument(t *testing.T, documents []store.SearchIndexDocument, field, sentinel string) {
	t.Helper()
	for _, document := range documents {
		if document.Field == field && strings.Contains(document.Text, sentinel) {
			return
		}
	}
	t.Fatalf("missing %s sentinel %q in %d documents", field, sentinel, len(documents))
}

type boundedReadSpy struct {
	reader     io.Reader
	maxRequest int
	largest    int
}

func (reader *boundedReadSpy) Read(buffer []byte) (int, error) {
	reader.largest = max(reader.largest, len(buffer))
	if len(buffer) > reader.maxRequest {
		return 0, fmt.Errorf("unbounded source read request: %d", len(buffer))
	}
	return reader.reader.Read(buffer)
}
