package otel

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"cursor/internal/usage/realtime"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

const (
	fanoutLogsMethod    = "/opentelemetry.proto.collector.logs.v1.LogsService/Export"
	fanoutTracesMethod  = "/opentelemetry.proto.collector.trace.v1.TraceService/Export"
	fanoutMetricsMethod = "/opentelemetry.proto.collector.metrics.v1.MetricsService/Export"
)

type fanoutRawMessage []byte

type fanoutRawCodec struct{}

func (fanoutRawCodec) Name() string { return "proto" }

func (fanoutRawCodec) Marshal(value any) ([]byte, error) {
	switch typed := value.(type) {
	case fanoutRawMessage:
		return typed, nil
	case *fanoutRawMessage:
		return *typed, nil
	default:
		return nil, fmt.Errorf("fanout raw codec cannot marshal %T", value)
	}
}

func (fanoutRawCodec) Unmarshal(data []byte, value any) error {
	target, ok := value.(*fanoutRawMessage)
	if !ok {
		return fmt.Errorf("fanout raw codec cannot unmarshal %T", value)
	}
	*target = append((*target)[:0], data...)
	return nil
}

func (worker *Fanout) deliverGRPC(ctx context.Context, record realtime.FanoutRecord) error {
	payload, err := canonicalGRPCPayload(record)
	if err != nil {
		return err
	}
	target, useTLS, err := fanoutGRPCTarget(record.Endpoint, record.TLS)
	if err != nil {
		return err
	}
	dialOptions, err := fanoutGRPCDialOptions(useTLS, record.TLS)
	if err != nil {
		return err
	}
	connection, err := grpc.NewClient(target, dialOptions...)
	if err != nil {
		return fmt.Errorf("create fanout gRPC client: %w", err)
	}
	defer connection.Close()
	ctx = metadata.NewOutgoingContext(ctx, worker.grpcMetadata(record.Metadata))
	var response fanoutRawMessage
	callOptions := fanoutGRPCCallOptions(fanoutGRPCCompressor(record))
	if err := connection.Invoke(ctx, record.GRPCMethod, fanoutRawMessage(payload), &response, callOptions...); err != nil {
		return fmt.Errorf("fanout gRPC export: %w", err)
	}
	return nil
}

func fanoutGRPCCompressor(record realtime.FanoutRecord) string {
	if strings.TrimSpace(record.GRPCCompressor) != "" {
		return record.GRPCCompressor
	}
	return record.ContentEncoding // Compatibility with pre-compressor WAL records.
}

func fanoutGRPCCallOptions(contentEncoding string) []grpc.CallOption {
	compressor := strings.ToLower(strings.TrimSpace(contentEncoding))
	if compressor == "" || compressor == "identity" {
		return nil
	}
	return []grpc.CallOption{grpc.UseCompressor(compressor)}
}

func fanoutGRPCDialOptions(useTLS bool, snapshot realtime.TLSSnapshot) ([]grpc.DialOption, error) {
	var transport grpc.DialOption
	if useTLS {
		config, err := fanoutTLSConfig(snapshot)
		if err != nil {
			return nil, err
		}
		transport = grpc.WithTransportCredentials(credentials.NewTLS(config))
	} else {
		transport = grpc.WithTransportCredentials(insecure.NewCredentials())
	}
	return []grpc.DialOption{
		transport,
		grpc.WithDefaultCallOptions(grpc.ForceCodec(fanoutRawCodec{})),
	}, nil
}

func (worker *Fanout) grpcMetadata(source map[string][]string) metadata.MD {
	result := make(metadata.MD, len(source)+1)
	for key, values := range source {
		result[strings.ToLower(key)] = append([]string(nil), values...)
	}
	for _, name := range worker.tokenHeaders {
		delete(result, strings.ToLower(name))
	}
	result.Set(strings.ToLower(FanoutHopHeader), "1")
	return result
}

func canonicalGRPCPayload(record realtime.FanoutRecord) ([]byte, error) {
	message, method, err := fanoutGRPCMessage(record.Signal)
	if err != nil {
		return nil, err
	}
	if record.GRPCMethod != method {
		return nil, fmt.Errorf("fanout gRPC method %q does not match signal %q", record.GRPCMethod, record.Signal)
	}
	if err := proto.Unmarshal(record.Body, message); err != nil {
		return nil, fmt.Errorf("decode fanout %s protobuf: %w", record.Signal, err)
	}
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode fanout %s protobuf: %w", record.Signal, err)
	}
	return body, nil
}

func fanoutGRPCMessage(signal string) (proto.Message, string, error) {
	switch strings.ToLower(strings.TrimSpace(signal)) {
	case "logs":
		return &collectorlogspb.ExportLogsServiceRequest{}, fanoutLogsMethod, nil
	case "traces":
		return &collectortracepb.ExportTraceServiceRequest{}, fanoutTracesMethod, nil
	case "metrics":
		return &collectormetricspb.ExportMetricsServiceRequest{}, fanoutMetricsMethod, nil
	default:
		return nil, "", fmt.Errorf("unsupported fanout gRPC signal %q", signal)
	}
}

func fanoutGRPCTarget(endpoint string, snapshot realtime.TLSSnapshot) (string, bool, error) {
	raw := strings.TrimSpace(endpoint)
	if raw == "" {
		return "", false, fmt.Errorf("fanout gRPC endpoint is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		parsed, err = url.Parse("//" + raw)
	}
	if err != nil || parsed.Host == "" {
		return "", false, fmt.Errorf("parse fanout gRPC endpoint %q", endpoint)
	}
	scheme := strings.ToLower(parsed.Scheme)
	useTLS := scheme == "https" || scheme == "grpcs" || (scheme == "" && hasTLSSnapshot(snapshot))
	return "passthrough:///" + parsed.Host, useTLS, nil
}

func hasTLSSnapshot(snapshot realtime.TLSSnapshot) bool {
	return snapshot.ServerName != "" || snapshot.InsecureSkipVerify || len(snapshot.CABundle) > 0 ||
		len(snapshot.ClientCert) > 0 || len(snapshot.ClientKey) > 0
}
