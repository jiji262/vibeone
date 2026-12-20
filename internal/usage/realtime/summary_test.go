package realtime

import (
	"context"
	"testing"
)

func TestSummaryCaptureSkipsOnlyTelemetry(t *testing.T) {
	client := &recordingIngestClient{}
	adapter := NewAdapterWithConfig(AdapterConfig{Ingest: client, SummaryOnly: true})
	env := testEnvelope("producer", 1)
	env.Source, env.Kind = "otel", "otel_log"
	env.SessionID = "session-1"
	if err := adapter.Ingest(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if len(client.batches) != 0 {
		t.Fatal("telemetry was persisted")
	}
	env.Source, env.Kind = "relay", "provider_usage"
	env.AttemptID, env.RequestID = "attempt-1", "request-1"
	env.Attributes = map[string]string{"input_non_cached": "10", "model": "sample"}
	if err := adapter.Ingest(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if len(client.batches) != 1 || len(client.batches[0].Attempts) != 1 {
		t.Fatal("billable capture was lost")
	}
}

func TestSummaryCaptureRetainsAttributedHTTPErrors(t *testing.T) {
	client := &recordingIngestClient{}
	adapter := NewAdapterWithConfig(AdapterConfig{Ingest: client, SummaryOnly: true})
	env := testEnvelope("producer", 1)
	env.Source, env.Kind = "otel", "otel_span"
	env.AttemptID, env.RequestID = "attempt-1", "request-1"
	env.Attributes = map[string]string{"http.status_code": "429"}
	if err := adapter.Ingest(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if len(client.batches) != 1 || len(client.batches[0].Attempts) != 1 || client.batches[0].Attempts[0].HTTPStatus != 429 {
		t.Fatal("lost attempt status")
	}
}
