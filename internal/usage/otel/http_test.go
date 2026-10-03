package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
	collectorlogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestReceiverHTTPMatrixPreservesEntityAndDecodedRecord(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	for _, fixture := range signalFixtures() {
		t.Run(fixture.name, func(t *testing.T) { runHTTPFormats(t, running, fixture) })
	}
}

func runHTTPFormats(t *testing.T, running runningReceiver, fixture signalFixture) {
	t.Helper()
	for _, format := range []string{"json", "protobuf"} {
		for _, encoding := range []string{"plain", "gzip"} {
			test := httpMatrixCase{fixture: fixture, format: format, encoding: encoding}
			name := strings.Join([]string{format, encoding}, "/")
			t.Run(name, func(t *testing.T) { runHTTPMatrixCase(t, running, test) })
		}
	}
}

type httpMatrixCase struct {
	fixture          signalFixture
	format, encoding string
}

func runHTTPMatrixCase(t *testing.T, running runningReceiver, test httpMatrixCase) {
	t.Helper()
	body, contentType := marshalHTTP(t, test.fixture.new(), test.format)
	entity := body
	if test.encoding == "gzip" {
		entity = gzipBytes(t, body)
	}
	before := len(running.sink.snapshot())
	request, err := http.NewRequest(http.MethodPost, "http://"+running.address+test.fixture.path, bytes.NewReader(entity))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", contentType)
	if test.encoding == "gzip" {
		request.Header.Set("Content-Encoding", "gzip")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	envelopes := running.sink.snapshot()
	if len(envelopes) != before+1 {
		t.Fatalf("durable envelopes = %d, want %d", len(envelopes), before+1)
	}
	envelope := envelopes[len(envelopes)-1]
	if !bytes.Equal(envelope.Payload, entity) {
		t.Fatal("HTTP artifact did not preserve request entity bytes")
	}
	if envelope.Kind != test.fixture.kind || envelope.ContentType != contentType || envelope.ContentEncoding != request.Header.Get("Content-Encoding") {
		t.Fatalf("envelope transport = %#v", envelope)
	}
	if envelope.SessionID != "session-1" || envelope.RequestID != "request-1" || envelope.Attributes["service.name"] != "codex" {
		t.Fatalf("decoded semantics = %#v", envelope)
	}
}

func TestReceiverHTTPAuthAndMalformed(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	valid, _ := marshalHTTP(t, logRequest(), "protobuf")
	cases := []struct {
		name, contentType, contentEncoding string
		body                               []byte
		headers                            map[string]string
		want                               int
	}{
		{name: "missing auth", contentType: "application/x-protobuf", body: valid, want: http.StatusUnauthorized},
		{name: "custom token", contentType: "application/x-protobuf", body: valid, headers: map[string]string{DefaultTokenHeader: testToken}, want: http.StatusOK},
		{name: "unknown token header", contentType: "application/x-protobuf", body: valid, headers: map[string]string{"X-Other-Usage-Token": testToken}, want: http.StatusUnauthorized},
		{name: "malformed protobuf", contentType: "application/x-protobuf", body: []byte{0xff}, headers: bearerHeader(), want: http.StatusBadRequest},
		{name: "malformed json", contentType: "application/json", body: []byte("{"), headers: bearerHeader(), want: http.StatusBadRequest},
		{name: "bad gzip", contentType: "application/json", contentEncoding: "gzip", body: []byte("not-gzip"), headers: bearerHeader(), want: http.StatusBadRequest},
		{name: "unsupported content", contentType: "text/plain", body: valid, headers: bearerHeader(), want: http.StatusUnsupportedMediaType},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(test.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", test.contentType)
			request.Header.Set("Content-Encoding", test.contentEncoding)
			for key, value := range test.headers {
				request.Header.Set(key, value)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != test.want {
				t.Fatalf("status = %d, want %d", response.StatusCode, test.want)
			}
		})
	}
}

func TestReceiverAcknowledgesOnlyAfterDurableSuccess(t *testing.T) {
	release := make(chan struct{})
	sink := &recordingSink{entered: make(chan struct{}, 1), release: release}
	running := startReceiver(t, sink)
	body, _ := marshalHTTP(t, logRequest(), "protobuf")
	done := make(chan int, 1)
	go func() {
		request, _ := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+testToken)
		request.Header.Set("Content-Type", "application/x-protobuf")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			done <- 0
			return
		}
		response.Body.Close()
		done <- response.StatusCode
	}()
	select {
	case <-sink.entered:
	case <-time.After(time.Second):
		t.Fatal("sink was not called")
	}
	select {
	case status := <-done:
		t.Fatalf("receiver acknowledged before durable completion: %d", status)
	default:
	}
	close(release)
	if status := <-done; status != http.StatusOK {
		t.Fatalf("status after durable success = %d", status)
	}

	failing := &recordingSink{err: context.Canceled}
	failed := startReceiver(t, failing)
	request, _ := http.NewRequest(http.MethodPost, "http://"+failed.address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("failed durable status = %d, want 503", response.StatusCode)
	}
}

func TestReceiverCreatesEnvelopeForEveryDecodedRecord(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	message := logRequest().(*collectorlogspb.ExportLogsServiceRequest)
	records := message.ResourceLogs[0].ScopeLogs[0].LogRecords
	second := proto.Clone(records[0]).(*logspb.LogRecord)
	second.Attributes = []*commonpb.KeyValue{
		{Key: "session.id", Value: stringValue("session-2")},
		{Key: "request.id", Value: stringValue("request-2")},
	}
	message.ResourceLogs[0].ScopeLogs[0].LogRecords = append(records, second)
	body, _ := marshalHTTP(t, message, "protobuf")
	request, _ := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	envelopes := sink.snapshot()
	if len(envelopes) != 1 || len(envelopes[0].Records) != 2 {
		t.Fatalf("decoded envelopes = %#v", envelopes)
	}
	if envelopes[0].Records[0].RequestID != "request-1" || envelopes[0].Records[1].RequestID != "request-2" {
		t.Fatalf("decoded semantic records = %#v", envelopes[0].Records)
	}
	if _, exists := envelopes[0].Attributes["otel.decoded_records"]; exists {
		t.Fatal("semantic records were hidden in a private JSON attribute")
	}
	if !bytes.Equal(envelopes[0].Payload, body) {
		t.Fatal("request envelope lost its original HTTP entity artifact")
	}
	batch, err := realtime.MapEnvelope(envelopes[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Events) != 2 || len(batch.Observations) != 2 || len(batch.Artifacts) != 1 {
		t.Fatalf("adapter facts = events:%d observations:%d artifacts:%d", len(batch.Events), len(batch.Observations), len(batch.Artifacts))
	}
	artifactID := batch.Artifacts[0].ID
	if batch.Events[0].ArtifactID != artifactID || batch.Events[1].ArtifactID != artifactID ||
		batch.Observations[0].ArtifactID != artifactID || batch.Observations[1].ArtifactID != artifactID {
		t.Fatal("semantic records did not share the transport artifact")
	}
}

func TestReceiverLocalTokenNeverPersistsInEnvelope(t *testing.T) {
	sink := &recordingSink{}
	running := startReceiver(t, sink)
	body, _ := marshalHTTP(t, logRequest(), "protobuf")
	request, _ := http.NewRequest(http.MethodPost, "http://"+running.address+"/v1/logs", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	request.Header.Set(DefaultTokenHeader, testToken)
	request.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	envelope := sink.snapshot()[0]
	if envelope.Headers.Get("Authorization") != "" || envelope.Headers.Get(DefaultTokenHeader) != "" {
		t.Fatalf("local auth token persisted in headers: %#v", envelope.Headers)
	}
	if bytes.Contains(envelope.Payload, []byte(testToken)) {
		t.Fatal("local auth token persisted in payload")
	}
}

func marshalHTTP(t *testing.T, message proto.Message, format string) ([]byte, string) {
	t.Helper()
	if format == "json" {
		body, err := protojson.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		return body, "application/json"
	}
	body, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return body, "application/x-protobuf"
}

func gzipBytes(t *testing.T, body []byte) []byte {
	t.Helper()
	var encoded bytes.Buffer
	writer := gzip.NewWriter(&encoded)
	if _, err := writer.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func bearerHeader() map[string]string {
	return map[string]string{"Authorization": "Bearer " + testToken}
}
