package otel

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var errBodyTooLarge = errors.New("OTLP body exceeds limit")

func (receiver *Receiver) httpHandler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		signal, ok := signalFromPath(request.URL.Path)
		if !ok {
			http.NotFound(writer, request)
			return
		}
		source, authenticated := receiver.authenticate(request.Header)
		if !authenticated {
			http.Error(writer, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		request = request.WithContext(contextWithAuthenticatedSource(request.Context(), source))
		if request.Method != http.MethodPost {
			writer.Header().Set("Allow", http.MethodPost)
			http.Error(writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if requestHasFanoutHop(request.Header) {
			receiver.writeHTTPSuccess(writer, signal, request.Header.Get("Content-Type"))
			return
		}
		receiver.receiveHTTP(writer, request, signal)
	})
}

func (receiver *Receiver) receiveHTTP(writer http.ResponseWriter, request *http.Request, signal Signal) {
	mediaType, err := parseHTTPContentType(request.Header.Get("Content-Type"))
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusUnsupportedMediaType), http.StatusUnsupportedMediaType)
		return
	}
	entity, decoded, err := readEntity(request.Body, request.Header.Get("Content-Encoding"))
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		} else if errors.Is(err, errUnsupportedEncoding) {
			status = http.StatusUnsupportedMediaType
		}
		http.Error(writer, http.StatusText(status), status)
		return
	}
	message, response := exportMessages(signal)
	if err := unmarshalHTTP(decoded, mediaType, message); err != nil {
		http.Error(writer, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	artifact := artifact{payload: entity, contentType: request.Header.Get("Content-Type"),
		contentEncoding: request.Header.Get("Content-Encoding"), headers: receiver.evidenceHeaders(request.Header),
		defaultKind: signal.defaultKind()}
	envelope, err := receiver.submit(request.Context(), signal, decodeRecords(signal, message), artifact)
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	receiver.enqueueHTTP(request.Context(), signal, envelope, message)
	receiver.writeHTTPResponse(writer, response, mediaType)
}

func (receiver *Receiver) writeHTTPSuccess(writer http.ResponseWriter, signal Signal, contentType string) {
	mediaType, err := parseHTTPContentType(contentType)
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusUnsupportedMediaType), http.StatusUnsupportedMediaType)
		return
	}
	_, response := exportMessages(signal)
	receiver.writeHTTPResponse(writer, response, mediaType)
}

func (*Receiver) writeHTTPResponse(writer http.ResponseWriter, response proto.Message, mediaType string) {
	body, err := marshalHTTPResponse(response, mediaType)
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", mediaType)
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(body)
}

// requestHasFanoutHop 对头名 EqualFold 匹配:gRPC 侧 metadata key 是全小写,
// 漏认就会形成转发回环。
func requestHasFanoutHop(header http.Header) bool {
	for key, values := range header {
		if strings.EqualFold(key, FanoutHopHeader) && hasFanoutHop(values) {
			return true
		}
	}
	return false
}

func parseHTTPContentType(value string) (string, error) {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(mediaType) {
	case "application/json":
		return "application/json", nil
	case "application/x-protobuf", "application/protobuf":
		return "application/x-protobuf", nil
	default:
		return "", fmt.Errorf("unsupported OTLP content type")
	}
}

var errUnsupportedEncoding = errors.New("unsupported OTLP content encoding")

func readEntity(body io.ReadCloser, encoding string) ([]byte, []byte, error) {
	defer body.Close()
	entity, err := readLimited(body, MaxHTTPWireBytes)
	if err != nil {
		return nil, nil, err
	}
	if encoding == "" || strings.EqualFold(encoding, "identity") {
		return entity, append([]byte(nil), entity...), nil
	}
	if !strings.EqualFold(encoding, "gzip") {
		return nil, nil, errUnsupportedEncoding
	}
	reader, err := gzip.NewReader(bytes.NewReader(entity))
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()
	decoded, err := readLimited(reader, MaxHTTPDecodedBytes)
	return entity, decoded, err
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(reader, limit+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errBodyTooLarge
	}
	return body, nil
}

func unmarshalHTTP(body []byte, mediaType string, message proto.Message) error {
	if mediaType == "application/json" {
		return protojson.UnmarshalOptions{DiscardUnknown: false}.Unmarshal(body, message)
	}
	return proto.Unmarshal(body, message)
}

func marshalHTTPResponse(message proto.Message, mediaType string) ([]byte, error) {
	if mediaType == "application/json" {
		return protojson.Marshal(message)
	}
	return proto.Marshal(message)
}

func exportMessages(signal Signal) (proto.Message, proto.Message) {
	switch signal {
	case SignalLogs:
		return &collectorlogspb.ExportLogsServiceRequest{}, &collectorlogspb.ExportLogsServiceResponse{}
	case SignalTraces:
		return &collectortracepb.ExportTraceServiceRequest{}, &collectortracepb.ExportTraceServiceResponse{}
	default:
		return &collectormetricspb.ExportMetricsServiceRequest{}, &collectormetricspb.ExportMetricsServiceResponse{}
	}
}
