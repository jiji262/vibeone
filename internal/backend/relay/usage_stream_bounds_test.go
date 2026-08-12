package relay

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestSSEFramerPreservesCRLFFrameBoundariesAcrossChunks(t *testing.T) {
	queue := realtime.NewRelayQueue(4)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "relay-sse-crlf", Start: 1, End: 4})
	framer := newSSEFramer(observer, relayRequestIdentity{}, RelayUsageStageUpstreamSSEFrame)

	framer.Write([]byte("data: one\r\n\r"))
	framer.Write([]byte("\ndata: two\r\n\r\n"))
	framer.Finish()

	assertPayloads(t, payloadsForKind(receiveAvailable(t, queue, 2), string(RelayUsageStageUpstreamSSEFrame)), [][]byte{
		[]byte("data: one\r\n\r\n"), []byte("data: two\r\n\r\n"),
	})
}

func TestSSEFramerDropsUnterminatedOversizeFrameAndRecordsGap(t *testing.T) {
	queue := realtime.NewRelayQueue(4)
	observer := mustUsageObserver(t, queue, UsageSequenceLease{ProducerID: "relay-sse-limit", Start: 1, End: 4})
	framer := newSSEFramer(observer, relayRequestIdentity{}, RelayUsageStageUpstreamSSEFrame)
	payload := bytes.Repeat([]byte("x"), maxSSEFrameCaptureBytes+1)

	framer.Write(payload)
	framer.Write([]byte("data: ignored\n\n"))
	framer.Finish()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if event, err := queue.Receive(ctx); err == nil {
		t.Fatalf("unterminated oversize frame was captured: %#v", event)
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || !gaps[0].Exact || gaps[0].Reason != "sse_frame_capture_limit_exceeded" {
		t.Fatalf("SSE capture limit gaps = %#v", gaps)
	}
}

func TestSSEDirectPreservesUnterminatedOversizeBytesAndRecordsCaptureGap(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), maxSSEFrameCaptureBytes+1)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = writer.Write(payload)
	}))
	defer upstream.Close()

	host, queue := observedClaudeHost(t, upstream.URL, 32)
	recorder := &firstByteRecorder{ResponseRecorder: httptest.NewRecorder(), startedAt: time.Now()}
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		bytes.NewBufferString(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`)))

	if recorder.firstWrite.IsZero() || !bytes.Equal(recorder.Body.Bytes(), payload) {
		t.Fatalf("direct SSE changed/delayed: first=%v len=%d want=%d", recorder.firstWrite, recorder.Body.Len(), len(payload))
	}
	if frames := payloadsForKind(receiveAvailable(t, queue, 1), string(RelayUsageStageDownstreamSSEFrame)); len(frames) != 0 {
		t.Fatalf("downstream oversize frame was captured: %d frames", len(frames))
	}
	for _, gap := range queue.IrrecoverableGaps() {
		if gap.Exact && gap.Reason == "sse_frame_capture_limit_exceeded" {
			return
		}
	}
	t.Fatalf("SSE capture gap missing: %#v", queue.IrrecoverableGaps())
}
