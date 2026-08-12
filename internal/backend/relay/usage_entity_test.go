package relay

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProviderUsageCaptureFromChunkedJSON(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"id":"msg_chunked","usage":{"input_tokens":`))
		writer.(http.Flusher).Flush()
		_, _ = writer.Write([]byte(`7,"output_tokens":2}}`))
	}))
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 16)
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","messages":[]}`)))
	events := receiveAvailable(t, queue, 4)
	for _, event := range events {
		if event.Kind == string(RelayUsageStageProviderUsage) {
			return
		}
	}
	t.Fatalf("provider usage event missing for chunked body: %#v", events)
}
