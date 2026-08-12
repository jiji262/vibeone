package otel

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
)

func TestPlannerSpoolWorkerDeliversGRPCProtoAndOutboundHop(t *testing.T) {
	address, captured := startGRPCCaptureServer(t)
	message := &collectorlogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{SchemaUrl: strings.Repeat("source-aware", 64)}},
	}
	destination, err := NewDestination(DestinationConfig{
		Protocol: "grpc", Endpoint: "https://" + address,
		GRPCMethod: SignalLogs.grpcMethod(), GRPCCompressor: "gzip",
		Metadata: map[string][]string{
			"authorization":    {"Bearer upstream"},
			DefaultTokenHeader: {"local-secret"},
		},
		TLS: realtime.TLSSnapshot{InsecureSkipVerify: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewOriginalExporterSnapshot(Destination{}, map[Signal]Destination{SignalLogs: destination})
	if err != nil {
		t.Fatal(err)
	}
	spool := newMemorySpool()
	planner := NewFanoutPlanner(snapshot, spool, FanoutPlannerOptions{LocalToken: "local-secret"})
	record, err := planner.AppendGRPC(context.Background(), SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "grpc-e2e"}, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewFanout(FanoutOptions{}).Drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	assertGRPCPlannerDelivery(t, <-captured, message, spool, record.FanoutID)
}

func startGRPCCaptureServer(t *testing.T) (string, <-chan grpcCapture) {
	t.Helper()
	tlsFixture := httptest.NewTLSServer(http.NotFoundHandler())
	serverTLS := tlsFixture.TLS.Clone()
	tlsFixture.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	captured := make(chan grpcCapture, 1)
	grpcServer := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(serverTLS)),
		grpc.ForceServerCodec(fanoutRawCodec{}),
		grpc.UnknownServiceHandler(captureGRPC(captured)),
	)
	go grpcServer.Serve(listener)
	t.Cleanup(grpcServer.Stop)
	return listener.Addr().String(), captured
}

func assertGRPCPlannerDelivery(t *testing.T, got grpcCapture, message proto.Message, spool *memorySpool, fanoutID string) {
	t.Helper()
	if !proto.Equal(got.logs, message) || got.method != SignalLogs.grpcMethod() {
		t.Fatalf("gRPC planner delivery changed proto/method: %#v", got)
	}
	if got.metadata.Get("authorization")[0] != "Bearer upstream" || len(got.metadata.Get(strings.ToLower(DefaultTokenHeader))) != 0 || got.metadata.Get(strings.ToLower(FanoutHopHeader))[0] != "1" {
		t.Fatalf("gRPC planner delivery metadata = %#v", got.metadata)
	}
	if _, pending := spool.lookup(fanoutID); pending {
		t.Fatal("delivered planner record remains pending")
	}
}
