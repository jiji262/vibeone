package otel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestPlannerOutboundHopIsDeliveredByWorker(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests++
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	destination, err := NewDestination(DestinationConfig{Protocol: "http", Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	spool := newMemorySpool()
	planner := NewFanoutPlanner(snapshot, spool, FanoutPlannerOptions{})
	record, err := planner.AppendHTTP(context.Background(), SignalLogs, realtime.CaptureEnvelope{
		EnvelopeID: "outbound-hop", Payload: []byte("body"), ContentType: "application/x-protobuf",
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.Headers.Get(FanoutHopHeader) != "1" {
		t.Fatalf("planned outbound hop = %q", record.Headers.Get(FanoutHopHeader))
	}
	if err := NewFanout(FanoutOptions{}).Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	if requests != 1 || len(spool.records) != 0 {
		t.Fatalf("planned request was self-suppressed: requests=%d pending=%d", requests, len(spool.records))
	}
}

func TestReceiverFanoutAppendUsesLifecycleContextAfterRequestCancellation(t *testing.T) {
	for _, protocol := range []string{"http", "grpc"} {
		t.Run(protocol, func(t *testing.T) {
			endpoint := "https://collector.example/v1/logs"
			if protocol == "grpc" {
				endpoint = "https://collector.example:4317"
			}
			destination, err := NewDestination(DestinationConfig{Protocol: protocol, Endpoint: endpoint})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := NewOriginalExporterSnapshot(destination, nil)
			if err != nil {
				t.Fatal(err)
			}
			appender := &contextRecordingAppender{}
			planner := NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{})
			receiver, err := NewReceiver(Config{
				Token: "token", Sequencer: &testSequencer{}, Fanout: planner,
				Diagnostics: &recordingDiagnosticSink{}, FanoutEnqueueTimeout: time.Second,
			}, &recordingSink{})
			if err != nil {
				t.Fatal(err)
			}
			requestCtx, cancel := context.WithCancel(context.Background())
			cancel()
			envelope := realtime.CaptureEnvelope{EnvelopeID: "captured", Payload: []byte("body")}
			if protocol == "http" {
				receiver.enqueueHTTP(requestCtx, SignalLogs, envelope)
			} else {
				receiver.enqueueGRPC(requestCtx, SignalLogs, envelope, logRequest())
			}
			if appender.ctxErr != nil || !appender.hadDeadline {
				t.Fatalf("outbox context = err:%v deadline:%t", appender.ctxErr, appender.hadDeadline)
			}
		})
	}
}

func TestReceiverRequiresPersistentDiagnosticSinkWhenFanoutEnabled(t *testing.T) {
	destination, err := NewDestination(DestinationConfig{Protocol: "http", Endpoint: "https://collector.example/v1/logs"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	planner := NewFanoutPlanner(snapshot, &recordingFanoutAppender{}, FanoutPlannerOptions{})
	_, err = NewReceiver(Config{Token: "token", Sequencer: &testSequencer{}, Fanout: planner}, &recordingSink{})
	if err == nil {
		t.Fatal("fanout receiver accepted no persistent diagnostic sink")
	}
}

func TestReceiverDiagnosticDeliveryHasLifecycleBound(t *testing.T) {
	sink := &deadlineDiagnosticSink{}
	receiver, err := NewReceiver(Config{
		Token: "token", Sequencer: &testSequencer{}, Fanout: testHTTPPlanner(t, &recordingFanoutAppender{}),
		Diagnostics: sink, DiagnosticTimeout: 20 * time.Millisecond,
	}, &recordingSink{})
	if err != nil {
		t.Fatal(err)
	}
	receiver.recordFanoutFailure(SignalLogs, "http", "", realtime.FanoutRecord{}, ErrFanoutEnqueue)
	if !sink.hadDeadline || sink.ctxErr != nil {
		t.Fatalf("diagnostic context = deadline:%t err:%v", sink.hadDeadline, sink.ctxErr)
	}
}

func TestDestinationIdentityUsesSanitizedEffectiveTransport(t *testing.T) {
	first := plannedRecordWithLocalToken(t, "local-a")
	second := plannedRecordWithLocalToken(t, "local-b")
	if first.DestinationID != second.DestinationID || first.FanoutID != second.FanoutID {
		t.Fatalf("local token changed effective identity: %q/%q vs %q/%q",
			first.DestinationID, first.FanoutID, second.DestinationID, second.FanoutID)
	}
}

func TestPlannerStripsEverySourceLocalToken(t *testing.T) {
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
		Headers: http.Header{"Authorization": {
			"Bearer " + claudeSourceToken, "Bearer " + codexSourceToken, "Bearer upstream",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	planner := NewFanoutPlanner(snapshot, &recordingFanoutAppender{}, FanoutPlannerOptions{
		LocalTokens: []string{claudeSourceToken, codexSourceToken},
	})
	record, err := planner.AppendHTTP(context.Background(), SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "tokens", Payload: []byte("body")})
	if err != nil {
		t.Fatal(err)
	}
	if got := record.Headers.Values("Authorization"); len(got) != 1 || got[0] != "Bearer upstream" {
		t.Fatalf("source tokens survived sanitization: %#v", got)
	}
}

func TestDestinationRejectsDuplicateHeadersInvalidMetadataAndCompressor(t *testing.T) {
	_, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
		Headers: http.Header{"X-Team": {"a"}, "x-team": {"b"}},
	})
	if err == nil {
		t.Fatal("case-insensitive duplicate headers accepted")
	}
	for _, config := range []DestinationConfig{
		{Protocol: "grpc", Endpoint: "https://collector.example:4317", Metadata: map[string][]string{"x+bad": {"value"}}},
		{Protocol: "grpc", Endpoint: "https://collector.example:4317", GRPCCompressor: "brotli"},
		{Protocol: "http", Endpoint: "https://collector.example/v1/logs", ContentType: "text/plain"},
		{Protocol: "http", Endpoint: "https://collector.example/v1/logs", ContentEncoding: "br"},
	} {
		destination, destinationErr := NewDestination(config)
		if destinationErr == nil {
			_, destinationErr = NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{SignalLogs: destination})
		}
		if destinationErr == nil {
			t.Fatalf("invalid destination accepted: %#v", config)
		}
	}
}

func plannedRecordWithLocalToken(t *testing.T, token string) realtime.FanoutRecord {
	t.Helper()
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
		Headers: http.Header{DefaultTokenHeader: {token}, "Authorization": {"Bearer upstream"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	planner := NewFanoutPlanner(snapshot, &recordingFanoutAppender{}, FanoutPlannerOptions{LocalToken: token})
	record, err := planner.AppendHTTP(context.Background(), SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "same-envelope", Payload: []byte("same-body")})
	if err != nil {
		t.Fatal(err)
	}
	return record
}

type contextRecordingAppender struct {
	ctxErr      error
	hadDeadline bool
}

func (spool *memorySpool) Append(_ context.Context, record realtime.FanoutRecord) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if _, exists := spool.records[record.FanoutID]; !exists {
		spool.records[record.FanoutID] = record
	}
	return nil
}

func (appender *contextRecordingAppender) Append(ctx context.Context, _ realtime.FanoutRecord) error {
	appender.ctxErr = ctx.Err()
	_, appender.hadDeadline = ctx.Deadline()
	return nil
}

type deadlineDiagnosticSink struct {
	hadDeadline bool
	ctxErr      error
}

func (sink *deadlineDiagnosticSink) RecordFanoutDiagnostic(ctx context.Context, _ FanoutDiagnostic) error {
	_, sink.hadDeadline = ctx.Deadline()
	sink.ctxErr = ctx.Err()
	return nil
}
