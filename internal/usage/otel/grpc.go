package otel

import (
	"context"
	"net/http"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (receiver *Receiver) newGRPCServer() *grpc.Server {
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(GRPCMaxRecvMsgSize),
		grpc.UnaryInterceptor(receiver.grpcAuthInterceptor),
	)
	collectorlogspb.RegisterLogsServiceServer(server, logsService{receiver: receiver})
	collectortracepb.RegisterTraceServiceServer(server, traceService{receiver: receiver})
	collectormetricspb.RegisterMetricsServiceServer(server, metricsService{receiver: receiver})
	return server
}

func (receiver *Receiver) grpcAuthInterceptor(
	ctx context.Context,
	request any,
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	if receiver.rejectsRPC(ctx) {
		return nil, status.Error(codes.Unavailable, "OTLP receiver is shutting down")
	}
	values, _ := metadata.FromIncomingContext(ctx)
	header := make(http.Header, len(values))
	for key, entries := range values {
		for _, entry := range entries {
			header.Add(key, entry)
		}
	}
	source, authenticated := receiver.authenticate(header)
	if !authenticated {
		return nil, status.Error(codes.Unauthenticated, "unauthorized")
	}
	ctx = contextWithAuthenticatedSource(ctx, source)
	if requestHasFanoutHop(header) {
		ctx = context.WithValue(ctx, fanoutHopSuppressedKey{}, true)
	}
	return handler(ctx, request)
}

type fanoutHopSuppressedKey struct{}

func fanoutHopSuppressed(ctx context.Context) bool {
	suppressed, _ := ctx.Value(fanoutHopSuppressedKey{}).(bool)
	return suppressed
}

type logsService struct {
	collectorlogspb.UnimplementedLogsServiceServer
	receiver *Receiver
}

func (service logsService) Export(ctx context.Context, request *collectorlogspb.ExportLogsServiceRequest) (*collectorlogspb.ExportLogsServiceResponse, error) {
	if err := service.receiver.submitGRPC(ctx, SignalLogs, request); err != nil {
		return nil, err
	}
	return &collectorlogspb.ExportLogsServiceResponse{}, nil
}

type traceService struct {
	collectortracepb.UnimplementedTraceServiceServer
	receiver *Receiver
}

func (service traceService) Export(ctx context.Context, request *collectortracepb.ExportTraceServiceRequest) (*collectortracepb.ExportTraceServiceResponse, error) {
	if err := service.receiver.submitGRPC(ctx, SignalTraces, request); err != nil {
		return nil, err
	}
	return &collectortracepb.ExportTraceServiceResponse{}, nil
}

type metricsService struct {
	collectormetricspb.UnimplementedMetricsServiceServer
	receiver *Receiver
}

func (service metricsService) Export(ctx context.Context, request *collectormetricspb.ExportMetricsServiceRequest) (*collectormetricspb.ExportMetricsServiceResponse, error) {
	if err := service.receiver.submitGRPC(ctx, SignalMetrics, request); err != nil {
		return nil, err
	}
	return &collectormetricspb.ExportMetricsServiceResponse{}, nil
}

func (receiver *Receiver) submitGRPC(ctx context.Context, signal Signal, message proto.Message) error {
	if fanoutHopSuppressed(ctx) {
		return nil
	}
	payload, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid OTLP protobuf")
	}
	records := decodeRecords(signal, message)
	method := signal.grpcMethod()
	for index := range records {
		records[index].attributes["grpc_method"] = method
	}
	artifact := artifact{payload: payload, contentType: "application/x-protobuf", reencoded: true, defaultKind: signal.defaultKind()}
	envelope, err := receiver.submit(ctx, signal, records, artifact)
	if err != nil {
		return status.Error(codes.Unavailable, "durable OTLP capture failed")
	}
	receiver.enqueueGRPC(ctx, signal, envelope, message)
	return nil
}
