package otel

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"time"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Signal is one of the three OTLP export services.
type Signal string

const (
	SignalLogs    Signal = "logs"
	SignalTraces  Signal = "traces"
	SignalMetrics Signal = "metrics"
)

func signalFromPath(path string) (Signal, bool) {
	switch path {
	case "/v1/logs":
		return SignalLogs, true
	case "/v1/traces":
		return SignalTraces, true
	case "/v1/metrics":
		return SignalMetrics, true
	default:
		return "", false
	}
}

func (signal Signal) defaultKind() string {
	switch signal {
	case SignalLogs:
		return "otel_log"
	case SignalTraces:
		return "otel_span"
	default:
		return "otel_metric"
	}
}

func (signal Signal) grpcMethod() string {
	switch signal {
	case SignalLogs:
		return "/opentelemetry.proto.collector.logs.v1.LogsService/Export"
	case SignalTraces:
		return "/opentelemetry.proto.collector.trace.v1.TraceService/Export"
	default:
		return "/opentelemetry.proto.collector.metrics.v1.MetricsService/Export"
	}
}

type semanticRecord struct {
	Kind                            string
	occurredAt                      time.Time
	sessionID, requestID, attemptID string
	attributes                      map[string]string
}

func decodeRecords(signal Signal, message proto.Message) []semanticRecord {
	switch typed := message.(type) {
	case *collectorlogspb.ExportLogsServiceRequest:
		return decodeLogs(typed)
	case *collectortracepb.ExportTraceServiceRequest:
		return decodeTraces(typed)
	case *collectormetricspb.ExportMetricsServiceRequest:
		return decodeMetrics(typed)
	default:
		return nil
	}
}

func decodeLogs(request *collectorlogspb.ExportLogsServiceRequest) []semanticRecord {
	var result []semanticRecord
	for _, resourceLogs := range request.GetResourceLogs() {
		base := resourceAttributes(resourceLogs.GetResource())
		for _, scopeLogs := range resourceLogs.GetScopeLogs() {
			scope := mergeScope(base, scopeLogs.GetScope())
			for _, record := range scopeLogs.GetLogRecords() {
				attributes := cloneAttributes(scope)
				applyKeyValues(attributes, record.GetAttributes())
				setIf(attributes, "event.name", record.GetEventName())
				setIf(attributes, "severity.text", record.GetSeverityText())
				setIf(attributes, "body", anyValue(record.GetBody()))
				setIf(attributes, "trace.id", hex.EncodeToString(record.GetTraceId()))
				setIf(attributes, "span.id", hex.EncodeToString(record.GetSpanId()))
				timestamp := record.GetTimeUnixNano()
				if timestamp == 0 {
					timestamp = record.GetObservedTimeUnixNano()
				}
				result = append(result, newRecord("otel_log", timestamp, attributes))
			}
		}
	}
	return result
}

func decodeTraces(request *collectortracepb.ExportTraceServiceRequest) []semanticRecord {
	var result []semanticRecord
	for _, resourceSpans := range request.GetResourceSpans() {
		base := resourceAttributes(resourceSpans.GetResource())
		for _, scopeSpans := range resourceSpans.GetScopeSpans() {
			scope := mergeScope(base, scopeSpans.GetScope())
			for _, span := range scopeSpans.GetSpans() {
				attributes := cloneAttributes(scope)
				applyKeyValues(attributes, span.GetAttributes())
				setIf(attributes, "span.name", span.GetName())
				setIf(attributes, "trace.id", hex.EncodeToString(span.GetTraceId()))
				setIf(attributes, "span.id", hex.EncodeToString(span.GetSpanId()))
				setIf(attributes, "parent_span.id", hex.EncodeToString(span.GetParentSpanId()))
				if span.GetEndTimeUnixNano() != 0 {
					attributes["span.end_unix_nano"] = strconv.FormatUint(span.GetEndTimeUnixNano(), 10)
				}
				result = append(result, newRecord("otel_span", span.GetStartTimeUnixNano(), attributes))
			}
		}
	}
	return result
}

func decodeMetrics(request *collectormetricspb.ExportMetricsServiceRequest) []semanticRecord {
	var result []semanticRecord
	for _, resourceMetrics := range request.GetResourceMetrics() {
		base := resourceAttributes(resourceMetrics.GetResource())
		for _, scopeMetrics := range resourceMetrics.GetScopeMetrics() {
			scope := mergeScope(base, scopeMetrics.GetScope())
			for _, metric := range scopeMetrics.GetMetrics() {
				result = append(result, decodeMetric(scope, metric)...)
			}
		}
	}
	return result
}

func decodeMetric(scope map[string]string, metric *metricspb.Metric) []semanticRecord {
	points := metricPoints(metric)
	if len(points) == 0 {
		points = []metricPoint{{}}
	}
	result := make([]semanticRecord, 0, len(points))
	for _, point := range points {
		attributes := cloneAttributes(scope)
		applyKeyValues(attributes, metric.GetMetadata())
		applyKeyValues(attributes, point.attributes)
		attributes["metric.name"] = metric.GetName()
		setIf(attributes, "metric.description", metric.GetDescription())
		setIf(attributes, "metric.unit", metric.GetUnit())
		for key, value := range point.values {
			attributes[key] = value
		}
		result = append(result, newRecord("otel_metric", point.timestamp, attributes))
	}
	return result
}

type metricPoint struct {
	timestamp  uint64
	attributes []*commonpb.KeyValue
	values     map[string]string
}

func metricPoints(metric *metricspb.Metric) []metricPoint {
	var result []metricPoint
	appendNumbers := func(points []*metricspb.NumberDataPoint) {
		for _, point := range points {
			result = append(result, metricPoint{timestamp: point.GetTimeUnixNano(), attributes: point.GetAttributes(),
				values: map[string]string{"metric.value": numberValue(point)}})
		}
	}
	switch data := metric.GetData().(type) {
	case *metricspb.Metric_Gauge:
		appendNumbers(data.Gauge.GetDataPoints())
	case *metricspb.Metric_Sum:
		appendNumbers(data.Sum.GetDataPoints())
	case *metricspb.Metric_Histogram:
		for _, point := range data.Histogram.GetDataPoints() {
			result = append(result, aggregatePoint(point.GetTimeUnixNano(), point.GetAttributes(), aggregateValues{point.GetCount(), point.GetSum()}))
		}
	case *metricspb.Metric_ExponentialHistogram:
		for _, point := range data.ExponentialHistogram.GetDataPoints() {
			result = append(result, aggregatePoint(point.GetTimeUnixNano(), point.GetAttributes(), aggregateValues{point.GetCount(), point.GetSum()}))
		}
	case *metricspb.Metric_Summary:
		for _, point := range data.Summary.GetDataPoints() {
			result = append(result, aggregatePoint(point.GetTimeUnixNano(), point.GetAttributes(), aggregateValues{point.GetCount(), point.GetSum()}))
		}
	}
	return result
}

type aggregateValues struct {
	count uint64
	sum   float64
}

func aggregatePoint(timestamp uint64, attributes []*commonpb.KeyValue, values aggregateValues) metricPoint {
	return metricPoint{timestamp: timestamp, attributes: attributes, values: map[string]string{
		"metric.count": strconv.FormatUint(values.count, 10), "metric.sum": strconv.FormatFloat(values.sum, 'g', -1, 64),
	}}
}

func numberValue(point *metricspb.NumberDataPoint) string {
	switch value := point.GetValue().(type) {
	case *metricspb.NumberDataPoint_AsInt:
		return strconv.FormatInt(value.AsInt, 10)
	case *metricspb.NumberDataPoint_AsDouble:
		return strconv.FormatFloat(value.AsDouble, 'g', -1, 64)
	default:
		return ""
	}
}

func newRecord(kind string, timestamp uint64, attributes map[string]string) semanticRecord {
	return semanticRecord{Kind: kind, occurredAt: unixNano(timestamp), attributes: attributes,
		sessionID: firstAttribute(attributes, "session.id", "session_id", "gen_ai.conversation.id"),
		requestID: firstAttribute(attributes, "request.id", "request_id", "gen_ai.request.id"),
		attemptID: firstAttribute(attributes, "attempt.id", "attempt_id", "gen_ai.attempt.id")}
}

func resourceAttributes(resource *resourcepb.Resource) map[string]string {
	attributes := map[string]string{}
	if resource != nil {
		applyKeyValues(attributes, resource.GetAttributes())
	}
	return attributes
}

func mergeScope(base map[string]string, scope *commonpb.InstrumentationScope) map[string]string {
	attributes := cloneAttributes(base)
	if scope != nil {
		setIf(attributes, "otel.scope.name", scope.GetName())
		setIf(attributes, "otel.scope.version", scope.GetVersion())
		applyKeyValues(attributes, scope.GetAttributes())
	}
	return attributes
}

func applyKeyValues(target map[string]string, values []*commonpb.KeyValue) {
	for _, value := range values {
		if value != nil && value.Value != nil {
			target[value.Key] = anyValue(value.Value)
		}
	}
}

func anyValue(value *commonpb.AnyValue) string {
	if value == nil {
		return ""
	}
	switch typed := value.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return typed.StringValue
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(typed.BoolValue)
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(typed.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(typed.DoubleValue, 'g', -1, 64)
	case *commonpb.AnyValue_BytesValue:
		return base64.StdEncoding.EncodeToString(typed.BytesValue)
	default:
		encoded, _ := protojson.Marshal(value)
		return string(encoded)
	}
}

func firstAttribute(attributes map[string]string, keys ...string) string {
	for _, key := range keys {
		if attributes[key] != "" {
			return attributes[key]
		}
	}
	return ""
}

func setIf(attributes map[string]string, key, value string) {
	if value != "" {
		attributes[key] = value
	}
}

func unixNano(value uint64) time.Time {
	if value == 0 || value > uint64(^uint64(0)>>1) {
		return time.Time{}
	}
	return time.Unix(0, int64(value)).UTC()
}
