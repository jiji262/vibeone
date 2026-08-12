package relay

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestRelayDirectPreservesGzipEntityAndFourStages(t *testing.T) {
	entity := gzipBytes(t, []byte(`{"id":"msg_1","usage":{"input_tokens":2,"output_tokens":1}}`))
	var acceptEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		acceptEncoding = request.Header.Get("Accept-Encoding")
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Content-Encoding", "gzip")
		_, _ = writer.Write(entity)
	}))
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 16)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","messages":[]}`))
	request.Header.Set("Accept-Encoding", "br")
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if acceptEncoding != "br" {
		t.Fatalf("direct Accept-Encoding = %q, want br", acceptEncoding)
	}
	if recorder.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(recorder.Body.Bytes(), entity) {
		t.Fatalf("direct response changed gzip entity: encoding=%q body=%x", recorder.Header().Get("Content-Encoding"), recorder.Body.Bytes())
	}
	events := receiveAvailable(t, queue, 5)
	assertStageBody(t, events, stageBodyExpectation{stage: RelayUsageStageUpstreamResponseEntity, body: entity, encoding: "gzip"})
	assertStageBody(t, events, stageBodyExpectation{stage: RelayUsageStageDownstreamResponseEntity, body: entity, encoding: "gzip"})
	assertCapturedKind(t, events, RelayUsageStageProviderUsage)
}

func TestRelayConvertedNegotiatesGzipAndCapturesBothEntities(t *testing.T) {
	upstreamJSON := []byte(`{"id":"chatcmpl-1","model":"gpt-5.3","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	entity := gzipBytes(t, upstreamJSON)
	var acceptEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		acceptEncoding = request.Header.Get("Accept-Encoding")
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Content-Encoding", "gzip")
		_, _ = writer.Write(entity)
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	cfg := host.configs.Current()
	cfg.Providers[0].CustomHeadersEnabled = true
	cfg.Providers[0].CustomHeadersJSON = `{"Accept-Encoding":"br"}`
	if _, err := host.configs.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	queue := attachObserver(t, host, 32)
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		bytes.NewBufferString(`{"model":"cursorhub-main","input":"hi"}`))
	request.Header.Set("Accept-Encoding", "br")
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if acceptEncoding != "gzip" {
		t.Fatalf("converted Accept-Encoding = %q, want gzip", acceptEncoding)
	}
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Encoding") != "" {
		t.Fatalf("converted response = %d encoding=%q body=%s", recorder.Code, recorder.Header().Get("Content-Encoding"), recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response["object"] != "response" {
		t.Fatalf("converted response JSON = %#v err=%v", response, err)
	}
	events := receiveAvailable(t, queue, 4)
	assertStageBody(t, events, stageBodyExpectation{stage: RelayUsageStageUpstreamResponseEntity, body: entity, encoding: "gzip"})
	assertStageBody(t, events, stageBodyExpectation{stage: RelayUsageStageDownstreamResponseEntity, body: recorder.Body.Bytes()})
}

func TestRelayConvertedDecodesZlibWrappedDeflate(t *testing.T) {
	payload := []byte(`{"id":"chatcmpl-deflate","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	var encoded bytes.Buffer
	compressor := zlib.NewWriter(&encoded)
	_, _ = compressor.Write(payload)
	_ = compressor.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Content-Encoding", "deflate")
		_, _ = writer.Write(encoded.Bytes())
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		bytes.NewBufferString(`{"model":"cursorhub-main","input":"hi"}`)))
	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte(`"output_text":"ok"`)) {
		t.Fatalf("deflate response = %d %q", recorder.Code, recorder.Body.Bytes())
	}
}

func TestSSEDirectCapturesOrderedRawFramesWithoutChangingBytes(t *testing.T) {
	frames := []byte("event: one\ndata: {\"n\":1}\n\n: ping\n\nevent: two\ndata: {\"n\":2}\n\n")
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		flusher := writer.(http.Flusher)
		for _, part := range [][]byte{frames[:13], frames[13:31], frames[31:]} {
			_, _ = writer.Write(part)
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 32)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if !bytes.Equal(recorder.Body.Bytes(), frames) {
		t.Fatalf("SSE bytes changed:\nwant=%q\n got=%q", frames, recorder.Body.Bytes())
	}
	events := receiveAvailable(t, queue, 10)
	upstreamFrames := payloadsForKind(events, string(RelayUsageStageUpstreamSSEFrame))
	downstreamFrames := payloadsForKind(events, string(RelayUsageStageDownstreamSSEFrame))
	wantFrames := [][]byte{
		[]byte("event: one\ndata: {\"n\":1}\n\n"),
		[]byte(": ping\n\n"),
		[]byte("event: two\ndata: {\"n\":2}\n\n"),
	}
	assertPayloads(t, upstreamFrames, wantFrames)
	assertPayloads(t, downstreamFrames, wantFrames)
}

func TestSSEConvertedCapturesDecodedUpstreamAndExactDownstreamFrames(t *testing.T) {
	upstreamFrames := []byte("data: {\"id\":\"chat-1\",\"model\":\"gpt-5.3\",\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" + "data: [DONE]\n\n")
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.Header().Set("Content-Encoding", "gzip")
		compressed := gzip.NewWriter(writer)
		_, _ = compressed.Write(upstreamFrames)
		_ = compressed.Close()
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	queue := attachObserver(t, host, 128)
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		bytes.NewBufferString(`{"model":"cursorhub-main","input":"hi","stream":true}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte("response.completed")) {
		t.Fatalf("converted SSE response = %d %q", recorder.Code, recorder.Body.Bytes())
	}
	events := receiveAvailable(t, queue, 8)
	if got := bytes.Join(payloadsForKind(events, string(RelayUsageStageUpstreamSSEFrame)), nil); !bytes.Equal(got, upstreamFrames) {
		t.Fatalf("upstream SSE frames changed:\nwant=%q\n got=%q", upstreamFrames, got)
	}
	if got := bytes.Join(payloadsForKind(events, string(RelayUsageStageDownstreamSSEFrame)), nil); !bytes.Equal(got, recorder.Body.Bytes()) {
		t.Fatalf("downstream SSE capture differs from client bytes:\nwant=%q\n got=%q", recorder.Body.Bytes(), got)
	}
}

func TestProviderUsageCaptureIncludesExclusiveTokenAttributes(t *testing.T) {
	payload := []byte(`{"id":"msg_usage","model":"claude-sonnet-4-6","usage":{"input_tokens":5,"cache_read_input_tokens":2,"output_tokens":3,"output_tokens_details":{"thinking_tokens":0}}}`)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = writer.Write(payload)
	}))
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 16)
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","messages":[]}`)))
	events := receiveAvailable(t, queue, 5)
	for _, event := range events {
		if event.Kind != string(RelayUsageStageProviderUsage) {
			continue
		}
		attributes := event.Records[0].Attributes
		if attributes["input_non_cached"] != "5" || attributes["input_cache_read"] != "2" || attributes["output_non_reasoning"] != "3" {
			t.Fatalf("provider attributes = %#v", attributes)
		}
		return
	}
	t.Fatalf("provider usage event missing: %#v", events)
}

func TestSaturatedProductionRelayPreservesStatusBodyAndExactGap(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/octet-stream")
		writer.WriteHeader(http.StatusPartialContent)
		_, _ = writer.Write([]byte("unchanged"))
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	queue := realtime.NewRelayQueue(1)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "relay-full", Start: 1, End: 8})
	host.SetUsageObserver(observer)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","messages":[]}`))
	recorder := &firstByteRecorder{ResponseRecorder: httptest.NewRecorder(), startedAt: time.Now()}
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusPartialContent || recorder.Body.String() != "unchanged" || recorder.firstWrite.IsZero() {
		t.Fatalf("saturated response = %d/%q first=%v", recorder.Code, recorder.Body.String(), recorder.firstWrite)
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 2 || gaps[0].SequenceEnd != 4 || !gaps[0].Exact || gaps[0].Reason != "relay_queue_full" {
		t.Fatalf("saturated gaps = %#v", gaps)
	}
}

func TestUsageResponseWriterPreservesOptionalInterfaces(t *testing.T) {
	underlying := &optionalResponseWriter{header: make(http.Header)}
	wrapped := newUsageResponseWriter(underlying, nil, relayRequestIdentity{})
	if wrapped.Unwrap() != underlying {
		t.Fatal("Unwrap did not return the underlying writer")
	}
	wrapped.Flush()
	if !underlying.flushed {
		t.Fatal("Flush was not delegated")
	}
}

func TestUsageResponseWriterForwardsOnlyFirstStatus(t *testing.T) {
	underlying := &optionalResponseWriter{header: make(http.Header)}
	wrapped := newUsageResponseWriter(underlying, nil, relayRequestIdentity{})
	wrapped.WriteHeader(http.StatusAccepted)
	wrapped.WriteHeader(http.StatusTeapot)
	if underlying.statusCalls != 1 || underlying.status != http.StatusAccepted {
		t.Fatalf("status calls/value = %d/%d", underlying.statusCalls, underlying.status)
	}
}

type optionalResponseWriter struct {
	header              http.Header
	flushed             bool
	statusCalls, status int
}

func (writer *optionalResponseWriter) Header() http.Header { return writer.header }
func (writer *optionalResponseWriter) WriteHeader(status int) {
	writer.statusCalls++
	writer.status = status
}
func (writer *optionalResponseWriter) Write(body []byte) (int, error) { return len(body), nil }
func (writer *optionalResponseWriter) Flush()                         { writer.flushed = true }
