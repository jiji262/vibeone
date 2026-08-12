package otel

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"google.golang.org/protobuf/proto"
)

const testLocalTokenHeader = "X-CursorHub-Usage-Token"

func TestFanoutHTTPPreservesOriginalRequest(t *testing.T) {
	body := []byte("compressed-otel-entity")
	request := make(chan *http.Request, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotBody, _ := io.ReadAll(req.Body)
		if string(gotBody) != string(body) {
			t.Errorf("body = %q", gotBody)
		}
		request <- req.Clone(req.Context())
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	record := fanoutRecord("http", server.URL, body)
	record.ContentType = "application/x-protobuf"
	record.ContentEncoding = "gzip"
	record.Headers = http.Header{
		"Authorization":          {"Bearer original-upstream"},
		"content-encoding":       {"br"},
		"x-cursorhub-fanout-hop": {"0"},
		testLocalTokenHeader:     {"local-secret"},
	}
	record.TLS.InsecureSkipVerify = true
	spool := newMemorySpool(record)
	fanout := NewFanout(FanoutOptions{})

	if err := fanout.Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	got := <-request
	if got.Header.Get("Authorization") != "Bearer original-upstream" ||
		len(got.Header.Values("Content-Encoding")) != 1 || got.Header.Get("Content-Encoding") != "gzip" ||
		len(got.Header.Values(FanoutHopHeader)) != 1 || got.Header.Get(FanoutHopHeader) != "1" {
		t.Fatalf("headers were not preserved: %#v", got.Header)
	}
	if got.Header.Get(testLocalTokenHeader) != "" || len(spool.records) != 0 {
		t.Fatalf("local token=%q pending=%d", got.Header.Get(testLocalTokenHeader), len(spool.records))
	}
}

func TestFanoutGRPCPreservesMethodProtoMetadataAndTLS(t *testing.T) {
	tlsFixture := httptest.NewTLSServer(http.NotFoundHandler())
	serverTLS := tlsFixture.TLS.Clone()
	tlsFixture.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	captured := make(chan grpcCapture, 1)
	compressed := make(chan bool, 1)
	grpcServer := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(serverTLS)),
		grpc.ForceServerCodec(fanoutRawCodec{}),
		grpc.StatsHandler(grpcStatsHandler{compressed: compressed}),
		grpc.UnknownServiceHandler(captureGRPC(captured)),
	)
	go grpcServer.Serve(listener)
	defer grpcServer.Stop()

	message := &collectorlogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{SchemaUrl: strings.Repeat("a", 2048)}},
	}
	body, _ := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	method := "/opentelemetry.proto.collector.logs.v1.LogsService/Export"
	record := fanoutRecord("grpc", "https://"+listener.Addr().String(), body)
	record.Signal, record.GRPCMethod = "logs", method
	record.GRPCCompressor, record.ContentEncoding = "gzip", "identity"
	record.Metadata = map[string][]string{
		"authorization":     {"Bearer original-upstream"},
		"x-cursorhub-token": {"legacy-local-secret"},
	}
	record.TLS.InsecureSkipVerify = true
	spool := newMemorySpool(record)
	fanout := NewFanout(FanoutOptions{})

	if err := fanout.Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	got := <-captured
	if got.method != method || !proto.Equal(got.logs, message) {
		t.Fatalf("method/proto changed: method=%q logs=%v", got.method, got.logs)
	}
	if got.metadata.Get("authorization")[0] != "Bearer original-upstream" ||
		len(got.metadata.Get("x-cursorhub-token")) != 0 ||
		got.metadata.Get("x-cursorhub-fanout-hop")[0] != "1" || !<-compressed {
		t.Fatalf("metadata changed: %#v", got.metadata)
	}
}

func TestFanoutFailureSchedulesRetryWithoutReturningUpstreamError(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		time.Sleep(100 * time.Millisecond)
	}))
	defer server.Close()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	record := fanoutRecord("http", server.URL, []byte("SECRET_REQUEST_BODY"))
	spool, health := newMemorySpool(record), &healthRecorder{}
	fanout := NewFanout(FanoutOptions{Now: func() time.Time { return now }, Health: health, AttemptTimeout: 10 * time.Millisecond})

	if err := fanout.Drain(context.Background(), spool); err != nil {
		t.Fatalf("upstream failure escaped async fan-out: %v", err)
	}
	updated, _ := spool.lookup(record.FanoutID)
	if requests.Load() != 1 || updated.Attempt != 1 || !updated.NextAttempt.Equal(now.Add(time.Second)) {
		t.Fatalf("retry state = requests:%d attempt:%d next:%v", requests.Load(), updated.Attempt, updated.NextAttempt)
	}
	if len(health.events) == 0 || health.events[len(health.events)-1].Error != "upstream_delivery_failed" || fanoutRetryDelay(20) != 5*time.Minute {
		t.Fatal("health leaked a body or retry delay was not capped")
	}
}

func TestFanoutSuppressesLocalEndpoint(t *testing.T) {
	local := fanoutRecord("http", "http://localhost:18082/v1/logs", []byte("local"))
	spool := newMemorySpool(local)
	health := &healthRecorder{}
	fanout := NewFanout(FanoutOptions{
		LocalEndpoints: []string{"http://127.0.0.1:18082"},
		Health:         health,
	})

	if err := fanout.Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	if len(spool.records) != 0 || health.stateCount(FanoutSuppressed) != 1 {
		t.Fatal("loop records were not durably suppressed")
	}
}

func TestFanoutAckFailureReplaysAtLeastOnceAndMarksDuplicateRisk(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	record := fanoutRecord("http", server.URL, []byte("payload"))
	spool, health := newMemorySpool(record), &healthRecorder{}
	spool.ackFailures = 1
	fanout := NewFanout(FanoutOptions{Health: health})

	if err := fanout.Drain(context.Background(), spool); err == nil {
		t.Fatal("injected crash-before-ack was not observable")
	}
	if err := fanout.Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 || health.stateCount(FanoutDuplicateRisk) == 0 {
		t.Fatalf("at-least-once replay = requests:%d health:%#v", requests.Load(), health.events)
	}
}

type memorySpool struct {
	mu          sync.Mutex
	records     map[string]realtime.FanoutRecord
	ackFailures int
}

func newMemorySpool(records ...realtime.FanoutRecord) *memorySpool {
	spool := &memorySpool{records: make(map[string]realtime.FanoutRecord)}
	for _, record := range records {
		spool.records[record.FanoutID] = record
	}
	return spool
}

func (spool *memorySpool) Replay(ctx context.Context, fn func(context.Context, realtime.FanoutRecord) error) error {
	spool.mu.Lock()
	records := make([]realtime.FanoutRecord, 0, len(spool.records))
	for _, record := range spool.records {
		records = append(records, record)
	}
	spool.mu.Unlock()
	for _, record := range records {
		if err := fn(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (spool *memorySpool) Ack(id string) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.ackFailures > 0 {
		spool.ackFailures--
		return context.Canceled
	}
	delete(spool.records, id)
	return nil
}

func (spool *memorySpool) Reschedule(_ context.Context, record realtime.FanoutRecord) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	spool.records[record.FanoutID] = record
	return nil
}

func (spool *memorySpool) lookup(id string) (realtime.FanoutRecord, bool) {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	record, ok := spool.records[id]
	return record, ok
}

type healthRecorder struct {
	mu     sync.Mutex
	events []FanoutHealthEvent
}

func (health *healthRecorder) RecordFanout(event FanoutHealthEvent) {
	health.mu.Lock()
	defer health.mu.Unlock()
	health.events = append(health.events, event)
}

func (health *healthRecorder) stateCount(state FanoutState) int {
	health.mu.Lock()
	defer health.mu.Unlock()
	count := 0
	for _, event := range health.events {
		if event.State == state {
			count++
		}
	}
	return count
}

type grpcCapture struct {
	method   string
	metadata metadata.MD
	logs     *collectorlogspb.ExportLogsServiceRequest
}

type grpcStatsHandler struct{ compressed chan<- bool }

func (handler grpcStatsHandler) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	return ctx
}
func (handler grpcStatsHandler) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}
func (grpcStatsHandler) HandleConn(context.Context, stats.ConnStats) {}
func (handler grpcStatsHandler) HandleRPC(_ context.Context, event stats.RPCStats) {
	if payload, ok := event.(*stats.InPayload); ok {
		handler.compressed <- payload.CompressedLength > 0 && payload.CompressedLength < payload.Length
	}
}

func captureGRPC(captured chan<- grpcCapture) grpc.StreamHandler {
	return func(_ any, stream grpc.ServerStream) error {
		var body fanoutRawMessage
		if err := stream.RecvMsg(&body); err != nil {
			return err
		}
		message := &collectorlogspb.ExportLogsServiceRequest{}
		if err := proto.Unmarshal(body, message); err != nil {
			return err
		}
		method, _ := grpc.Method(stream.Context())
		md, _ := metadata.FromIncomingContext(stream.Context())
		captured <- grpcCapture{method: method, metadata: md, logs: message}
		return stream.SendMsg(fanoutRawMessage(nil))
	}
}

func fanoutRecord(protocol, endpoint string, body []byte) realtime.FanoutRecord {
	return realtime.FanoutRecord{FanoutID: protocol + endpoint, Signal: "logs", Protocol: protocol, Endpoint: endpoint, Body: body, Headers: make(http.Header)}
}
