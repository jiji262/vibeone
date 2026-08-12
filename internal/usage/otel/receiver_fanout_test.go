package otel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestReceiverHTTPDurableCapturePrecedesFanoutAndEnqueueFailureStaysSuccess(t *testing.T) {
	sink := &recordingSink{}
	appender := &orderedFailingAppender{sink: sink, err: errors.New("SECRET_UPSTREAM_ENQUEUE_ERROR")}
	diagnostics := &recordingDiagnosticSink{}
	planner := testHTTPPlanner(t, appender)
	running := startFanoutReceiver(t, sink, planner, diagnostics)
	body, _ := marshalHTTP(t, logRequest(), "protobuf")
	request, _ := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("fanout enqueue failure changed OTLP status: %d", response.StatusCode)
	}
	if !appender.durableBeforeAppend || len(sink.snapshot()) != 1 || len(appender.records) != 1 {
		t.Fatalf("ordering/capture = durableFirst:%t captured:%d appended:%d", appender.durableBeforeAppend, len(sink.snapshot()), len(appender.records))
	}
	assertSanitizedDiagnostic(t, diagnostics.snapshot(), appender.records[0])
}

func TestReceiverGRPCEnqueueFailureStaysSuccessAndUsesCapturedProto(t *testing.T) {
	sink := &recordingSink{}
	appender := &orderedFailingAppender{sink: sink, err: errors.New("SECRET_GRPC_ENQUEUE_ERROR")}
	diagnostics := &recordingDiagnosticSink{}
	planner := testGRPCPlanner(t, appender)
	running := startFanoutReceiver(t, sink, planner, diagnostics)
	connection, err := grpc.NewClient("passthrough:///"+running.address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+testToken)
	request := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	if _, err := collectorlogspb.NewLogsServiceClient(connection).Export(ctx, request); err != nil {
		t.Fatalf("fanout enqueue failure changed gRPC success: %v", err)
	}
	if !appender.durableBeforeAppend || len(sink.snapshot()) != 1 || len(appender.records) != 1 {
		t.Fatalf("gRPC ordering/capture = durableFirst:%t captured:%d appended:%d", appender.durableBeforeAppend, len(sink.snapshot()), len(appender.records))
	}
	assertSanitizedDiagnostic(t, diagnostics.snapshot(), appender.records[0])
}

func TestReceiverSuppressesAuthenticatedFanoutHopWithoutCaptureOrEnqueue(t *testing.T) {
	sink := &recordingSink{}
	appender := &orderedFailingAppender{sink: sink}
	planner := testHTTPPlanner(t, appender)
	running := startFanoutReceiver(t, sink, planner, &recordingDiagnosticSink{})
	body, _ := marshalHTTP(t, logRequest(), "protobuf")
	request, _ := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/x-protobuf")
	request.Header.Set(FanoutHopHeader, "1")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || len(sink.snapshot()) != 0 || len(appender.records) != 0 {
		t.Fatalf("HTTP hop suppression = status:%d captured:%d appended:%d", response.StatusCode, len(sink.snapshot()), len(appender.records))
	}

	connection, err := grpc.NewClient("passthrough:///"+running.address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(),
		"authorization", "Bearer "+testToken, strings.ToLower(FanoutHopHeader), "1")
	if _, err := collectorlogspb.NewLogsServiceClient(connection).Export(ctx,
		logRequest().(*collectorlogspb.ExportLogsServiceRequest)); err != nil {
		t.Fatalf("gRPC hop was not acknowledged: %v", err)
	}
	if len(sink.snapshot()) != 0 || len(appender.records) != 0 {
		t.Fatalf("gRPC hop captured/enqueued: %d/%d", len(sink.snapshot()), len(appender.records))
	}

	unauthorized := metadata.AppendToOutgoingContext(context.Background(), strings.ToLower(FanoutHopHeader), "1")
	_, err = collectorlogspb.NewLogsServiceClient(connection).Export(unauthorized,
		logRequest().(*collectorlogspb.ExportLogsServiceRequest))
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("hop bypassed authentication: %v", err)
	}
}

func testHTTPPlanner(t *testing.T, appender FanoutAppender) *FanoutPlanner {
	t.Helper()
	destination, err := NewDestination(DestinationConfig{
		Protocol: "http", Endpoint: "https://upstream.example/v1/logs",
		Headers: http.Header{"Authorization": {"Bearer SECRET_UPSTREAM_AUTH"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{LocalToken: testToken})
}

func testGRPCPlanner(t *testing.T, appender FanoutAppender) *FanoutPlanner {
	t.Helper()
	destination, err := NewDestination(DestinationConfig{
		Protocol: "grpc", Endpoint: "https://upstream.example:4317",
		GRPCMethod: SignalLogs.grpcMethod(), Metadata: map[string][]string{"authorization": {"Bearer SECRET_UPSTREAM_AUTH"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{SignalLogs: destination})
	if err != nil {
		t.Fatal(err)
	}
	return NewFanoutPlanner(snapshot, appender, FanoutPlannerOptions{LocalToken: testToken})
}

type orderedFailingAppender struct {
	sink                *recordingSink
	records             []realtime.FanoutRecord
	err                 error
	durableBeforeAppend bool
}

func (appender *orderedFailingAppender) Append(_ context.Context, record realtime.FanoutRecord) error {
	appender.durableBeforeAppend = len(appender.sink.snapshot()) > 0
	appender.records = append(appender.records, record)
	return appender.err
}

type recordingDiagnosticSink struct {
	mu     sync.Mutex
	events []FanoutDiagnostic
}

func (sink *recordingDiagnosticSink) RecordFanoutDiagnostic(_ context.Context, event FanoutDiagnostic) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.events = append(sink.events, event)
	return nil
}

func (sink *recordingDiagnosticSink) snapshot() []FanoutDiagnostic {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]FanoutDiagnostic(nil), sink.events...)
}

func assertSanitizedDiagnostic(t *testing.T, events []FanoutDiagnostic, record realtime.FanoutRecord) {
	t.Helper()
	if len(events) != 1 || events[0].Code != FanoutEnqueueFailedAfterCapture || events[0].FanoutID != record.FanoutID || events[0].DestinationID != record.DestinationID {
		t.Fatalf("diagnostic = %#v", events)
	}
	printed := fmt.Sprintf("%+v", events[0])
	for _, secret := range []string{"SECRET_", testToken, record.Endpoint, string(record.Body)} {
		if secret != "" && strings.Contains(printed, secret) {
			t.Fatalf("diagnostic leaked %q: %s", secret, printed)
		}
	}
}

func startFanoutReceiver(t *testing.T, sink *recordingSink, planner *FanoutPlanner, diagnostics FanoutDiagnosticSink) runningReceiver {
	return startConfiguredFanoutReceiver(t, sink, planner, diagnostics, Config{Token: testToken})
}

func startConfiguredFanoutReceiver(
	t *testing.T,
	sink *recordingSink,
	planner *FanoutPlanner,
	diagnostics FanoutDiagnosticSink,
	config Config,
) runningReceiver {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config.Sequencer, config.Fanout, config.Diagnostics = &testSequencer{}, planner, diagnostics
	receiver, err := NewReceiver(config, sink)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- receiver.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := receiver.Shutdown(ctx); err != nil {
			t.Errorf("shutdown receiver: %v", err)
		}
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("serve receiver: %v", err)
			}
		case <-ctx.Done():
			t.Error("receiver did not stop")
		}
	})
	return runningReceiver{receiver: receiver, address: listener.Addr().String(), sink: sink}
}
