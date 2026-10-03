package otel

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestSingleListenerServesHTTPAndGRPCThreeSignals(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	connection, err := grpc.NewClient("passthrough:///"+running.address,
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(), strings.ToLower(DefaultTokenHeader), testToken)
	for index, fixture := range signalFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			request := fixture.new()
			var err error
			switch typed := request.(type) {
			case *collectorlogspb.ExportLogsServiceRequest:
				_, err = collectorlogspb.NewLogsServiceClient(connection).Export(ctx, typed, grpc.UseCompressor("gzip"))
			case *collectortracepb.ExportTraceServiceRequest:
				_, err = collectortracepb.NewTraceServiceClient(connection).Export(ctx, typed)
			case *collectormetricspb.ExportMetricsServiceRequest:
				_, err = collectormetricspb.NewMetricsServiceClient(connection).Export(ctx, typed)
			}
			if err != nil {
				t.Fatal(err)
			}
			envelopes := sink.snapshot()
			if len(envelopes) != index+1 {
				t.Fatalf("durable envelopes = %d, want %d", len(envelopes), index+1)
			}
			envelope := envelopes[index]
			if envelope.Kind != fixture.kind || envelope.Attributes["proto_reencoded"] != "true" || envelope.ContentEncoding != "" {
				t.Fatalf("gRPC envelope = %#v", envelope)
			}
			decoded := fixture.new()
			if err := proto.Unmarshal(envelope.Payload, decoded); err != nil {
				t.Fatal(err)
			}
			want, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(envelope.Payload, want) || !proto.Equal(request, decoded) {
				t.Fatal("deterministic gRPC artifact did not round-trip to the request")
			}
		})
	}
	assertSingleListener(t, running.receiver)
}

func assertSingleListener(t *testing.T, receiver *Receiver) {
	t.Helper()
	if receiver.ListenerCount() != 1 {
		t.Fatalf("listener count = %d, want 1", receiver.ListenerCount())
	}
}

func TestGRPCRejectsMalformedAndPostInflateOversize(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	connection, err := grpc.NewClient("passthrough:///"+running.address,
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+testToken)
	client := collectorlogspb.NewLogsServiceClient(connection)
	request := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	_, err = client.Export(ctx, request, grpc.ForceCodec(invalidProtoCodec{}))
	if status.Code(err) == codes.OK {
		t.Fatal("malformed gRPC protobuf was accepted")
	}
	request = sizedLogRequest(t, GRPCMaxRecvMsgSize)
	_, err = client.Export(ctx, request, grpc.UseCompressor("gzip"))
	if err != nil {
		t.Fatalf("boundary gRPC request failed: %v", err)
	}
	request = sizedLogRequest(t, GRPCMaxRecvMsgSize+1)
	_, err = client.Export(ctx, request, grpc.UseCompressor("gzip"))
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("oversize gRPC error = %v, want ResourceExhausted", err)
	}
	if len(sink.snapshot()) != 1 {
		t.Fatal("rejected gRPC request reached durable sink")
	}
}

func sizedLogRequest(t *testing.T, target int) *collectorlogspb.ExportLogsServiceRequest {
	t.Helper()
	request := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	record := request.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	bodySize := target - proto.Size(request)
	for range 8 {
		if bodySize < 0 {
			t.Fatalf("target message size %d is too small", target)
		}
		record.Body = stringValue(strings.Repeat("x", bodySize))
		delta := target - proto.Size(request)
		if delta == 0 {
			return request
		}
		bodySize += delta
	}
	t.Fatalf("could not build protobuf with exact size %d", target)
	return nil
}

type invalidProtoCodec struct{}

func (invalidProtoCodec) Marshal(any) ([]byte, error) { return []byte{0xff}, nil }
func (invalidProtoCodec) Unmarshal([]byte, any) error { return nil }
func (invalidProtoCodec) Name() string                { return "proto" }

func TestGRPCUsesSameAuthAndDurableFailureStatus(t *testing.T) {
	running := startReceiver(t, &recordingSink{})
	connection, err := grpc.NewClient("passthrough:///"+running.address,
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	request := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	_, err = collectorlogspb.NewLogsServiceClient(connection).Export(context.Background(), request)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing auth error = %v, want Unauthenticated", err)
	}

	failing := startReceiver(t, &recordingSink{err: context.Canceled})
	failedConnection, err := grpc.NewClient("passthrough:///"+failing.address,
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { failedConnection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+testToken)
	_, err = collectorlogspb.NewLogsServiceClient(failedConnection).Export(ctx, request)
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("durable failure error = %v, want Unavailable", err)
	}
}

func TestGRPCShutdownWaitsForDurableExport(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	sink := &recordingSink{entered: make(chan struct{}, 1), release: release}
	running := startReceiver(t, sink)
	connection, err := grpc.NewClient("passthrough:///"+running.address,
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+testToken)
	rpcDone := make(chan error, 1)
	go func() {
		_, err := collectorlogspb.NewLogsServiceClient(connection).Export(ctx,
			logRequest().(*collectorlogspb.ExportLogsServiceRequest))
		rpcDone <- err
	}()
	select {
	case <-sink.entered:
	case <-time.After(time.Second):
		t.Fatal("gRPC export did not reach durable sink")
	}
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- running.receiver.Shutdown(context.Background()) }()
	select {
	case err := <-shutdownDone:
		t.Fatalf("shutdown returned before durable export: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-rpcDone; err != nil {
		t.Fatalf("gRPC export failed during graceful shutdown: %v", err)
	}
	if err := <-shutdownDone; err != nil {
		t.Fatal(err)
	}
}
