package realtime

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestMapEnvelopeProviderUsageCreatesValidatedFactHierarchy(t *testing.T) {
	at := time.Date(2026, 8, 11, 9, 30, 0, 0, time.FixedZone("test", 8*60*60))
	envelope := providerUsageEnvelope(at)

	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := usage.ValidateIngestBatch(batch); err != nil {
		t.Fatalf("ValidateIngestBatch() error = %v", err)
	}
	if len(batch.Sessions) != 1 || len(batch.Requests) != 1 || len(batch.Attempts) != 1 {
		t.Fatalf("fact hierarchy counts = %d/%d/%d", len(batch.Sessions), len(batch.Requests), len(batch.Attempts))
	}
	assertProviderUsageFacts(t, batch, at.UTC())
}

func TestMapEnvelopeBuildsMinimalCorrelationHierarchy(t *testing.T) {
	envelope := testEnvelope("producer-a", 21)
	envelope.Records = []SemanticRecord{
		{Kind: "session", SessionID: "session-only", OccurredAt: envelope.OccurredAt},
		{Kind: "request", SessionID: "session-parent", RequestID: "request-only", OccurredAt: envelope.OccurredAt},
		{Kind: "attempt", AttemptID: "attempt-orphan", OccurredAt: envelope.OccurredAt},
	}

	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions) != 2 || len(batch.Requests) != 2 || len(batch.Attempts) != 1 {
		t.Fatalf("minimal hierarchy counts = %d/%d/%d", len(batch.Sessions), len(batch.Requests), len(batch.Attempts))
	}
	attempt := batch.Attempts[0]
	if attempt.ID != "attempt-orphan" || attempt.RequestID == "" || attempt.AttemptNumber != 1 {
		t.Fatalf("orphan attempt hierarchy = %#v", attempt)
	}
	if !containsRequest(batch.Requests, attempt.RequestID) {
		t.Fatalf("synthetic request %q was not materialized", attempt.RequestID)
	}
	assertCommonFactContract(t, batch, envelope.OccurredAt.UTC())
}

func TestMapEnvelopeDeduplicatesAndMergesBestFieldEvidence(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(100, 0).UTC())
	envelope.Records = []SemanticRecord{
		{Kind: "request", SessionID: "session-1", RequestID: "request-1", AttemptID: "attempt-1", OccurredAt: time.Unix(90, 0).UTC(), Attributes: map[string]string{"provider": "must-ignore", "input_non_cached": "999"}},
		{Kind: "provider_usage", SessionID: "session-1", RequestID: "request-1", AttemptID: "attempt-1", OccurredAt: time.Unix(100, 0).UTC(), Attributes: map[string]string{"provider": "anthropic", "input_non_cached": "7"}},
		{Kind: "provider_usage", SessionID: "session-1", RequestID: "request-1", AttemptID: "attempt-1", OccurredAt: time.Unix(110, 0).UTC(), Attributes: map[string]string{"model": "claude-opus", "output_reasoning": "3"}},
	}

	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions) != 1 || len(batch.Requests) != 1 || len(batch.Attempts) != 1 {
		t.Fatalf("deduplicated hierarchy counts = %d/%d/%d", len(batch.Sessions), len(batch.Requests), len(batch.Attempts))
	}
	request, attempt := batch.Requests[0], batch.Attempts[0]
	if request.Provider != "anthropic" || request.Model != "claude-opus" || attempt.Provider != "anthropic" || attempt.Model != "claude-opus" {
		t.Fatalf("merged provider evidence = %#v / %#v", request, attempt)
	}
	if value(request.TokenUsage.InputNonCached) != 7 || value(request.TokenUsage.OutputReasoning) != 3 ||
		value(attempt.TokenUsage.InputNonCached) != 7 || value(attempt.TokenUsage.OutputReasoning) != 3 {
		t.Fatalf("merged tokens = %#v / %#v", request.TokenUsage, attempt.TokenUsage)
	}
	if !request.StartedAt.Equal(time.Unix(90, 0)) || !request.EndedAt.Equal(time.Unix(110, 0)) {
		t.Fatalf("merged request range = %v..%v", request.StartedAt, request.EndedAt)
	}
}

func TestMapEnvelopeOTelHierarchyDoesNotInventProviderOrTokens(t *testing.T) {
	envelope := testEnvelope("otel-producer", 4)
	envelope.Source = "otel"
	envelope.Records = []SemanticRecord{{
		Kind: "span", SessionID: "session-otel", RequestID: "request-otel", AttemptID: "attempt-otel",
		OccurredAt: envelope.OccurredAt, Attributes: map[string]string{"provider": "attribute-only", "input_non_cached": "42"},
	}}
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	request, attempt := batch.Requests[0], batch.Attempts[0]
	if request.SourceID != "otel" || attempt.SourceID != "otel" || request.Provider != "" || attempt.Provider != "" {
		t.Fatalf("OTel hierarchy invented provider data = %#v / %#v", request, attempt)
	}
	if tokenUsageKnown(request.TokenUsage) || tokenUsageKnown(attempt.TokenUsage) {
		t.Fatalf("OTel hierarchy invented tokens = %#v / %#v", request.TokenUsage, attempt.TokenUsage)
	}
}

func TestMapEnvelopeProviderUsageDoesNotDoubleCountDuplicateRecords(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(120, 0).UTC())
	record := envelope.Records[0]
	envelope.Records = []SemanticRecord{record, record}
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || len(batch.Attempts) != 1 {
		t.Fatalf("duplicate provider facts = %#v", batch)
	}
	if value(batch.Requests[0].TokenUsage.InputNonCached) != 5 || value(batch.Attempts[0].TokenUsage.InputNonCached) != 5 {
		t.Fatalf("duplicate provider usage was accumulated: %#v", batch)
	}
}

func TestMapEnvelopeKeepsRelayCorrelationWhenProviderRequestIDDiffers(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(125, 0).UTC())
	envelope.Records = []SemanticRecord{
		{Kind: "provider_usage", SessionID: "session-1", RequestID: "provider-wire-id",
			AttemptID: "request-1:attempt:1", OccurredAt: time.Unix(126, 0).UTC(),
			Attributes: envelope.Records[0].Attributes},
		{Kind: "request_start", SessionID: "session-1", RequestID: "request-1",
			AttemptID: "request-1:attempt:1", OccurredAt: time.Unix(124, 0).UTC()},
	}
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 2 || len(batch.Attempts) != 1 {
		t.Fatalf("correlation facts = %#v", batch)
	}
	attempt := batch.Attempts[0]
	if attempt.RequestID != "request-1" || value(attempt.TokenUsage.InputNonCached) != 5 {
		t.Fatalf("attempt correlation = %#v", attempt)
	}
	logical := requestByID(batch.Requests, "request-1")
	wire := requestByID(batch.Requests, "provider-wire-id")
	if logical.Provider != "anthropic" || value(logical.TokenUsage.InputNonCached) != 5 {
		t.Fatalf("logical request lost provider evidence = %#v", logical)
	}
	if wire.Provider != "" || tokenUsageKnown(wire.TokenUsage) {
		t.Fatalf("provider wire placeholder would double count = %#v", wire)
	}
	if batch.Events[0].RequestID != "provider-wire-id" {
		t.Fatalf("provider Event correlation changed = %#v", batch.Events[0])
	}
}

func TestAdapterRejectsInvalidProviderAttributesBeforeAnyWrite(t *testing.T) {
	cases := []struct {
		name, key, value string
	}{
		{name: "negative", key: "input_non_cached", value: "-1"},
		{name: "overflow", key: "input_non_cached", value: "9223372036854775808"},
		{name: "non decimal", key: "input_non_cached", value: "1.5"},
		{name: "control", key: "provider", value: "secret\nprovider"},
		{name: "unknown", key: "secret_extension", value: "private-value"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			envelope := providerUsageEnvelope(time.Unix(130, 0).UTC())
			envelope.Payload = []byte("raw")
			envelope.Records[0].Attributes[test.key] = test.value
			client := &recordingIngestClient{}
			evidence := &recordingEvidenceStore{artifact: usage.Artifact{ID: usage.ComputeArtifactID(envelope.Payload)}}
			err := NewAdapter(client, evidence).Ingest(context.Background(), envelope)
			if err == nil {
				t.Fatal("invalid provider attribute was accepted")
			}
			if strings.Contains(err.Error(), test.value) {
				t.Fatalf("validation error leaked attribute value: %v", err)
			}
			if len(client.batches) != 0 || len(evidence.evidence) != 0 {
				t.Fatalf("invalid attributes partially wrote client=%d evidence=%d", len(client.batches), len(evidence.evidence))
			}
			if batch, mapErr := MapEnvelope(envelope); mapErr == nil || batchHasFacts(batch) {
				t.Fatalf("invalid mapping returned partial batch %#v, error=%v", batch, mapErr)
			}
		})
	}
}

func TestMapEnvelopeRejectsProviderTokenTotalOverflow(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(140, 0).UTC())
	envelope.Records[0].Attributes["input_non_cached"] = "9223372036854775807"
	envelope.Records[0].Attributes["output_non_reasoning"] = "1"
	if batch, err := MapEnvelope(envelope); err == nil || batchHasFacts(batch) {
		t.Fatalf("overflow mapping returned %#v, error=%v", batch, err)
	}
}

func providerUsageEnvelope(at time.Time) CaptureEnvelope {
	envelope := testEnvelope("relay-producer", 11)
	envelope.OccurredAt = at
	envelope.SessionID, envelope.RequestID, envelope.AttemptID = "session-1", "request-1", "attempt-1"
	envelope.Kind = "provider_usage"
	envelope.Records = []SemanticRecord{{
		Kind: "provider_usage", SessionID: envelope.SessionID, RequestID: envelope.RequestID,
		AttemptID: envelope.AttemptID, OccurredAt: at, Attributes: map[string]string{
			"provider": "anthropic", "model": "claude-sonnet", "status": "complete",
			"billing_surface": "api", "region": "us-east", "tier": "standard",
			"input_non_cached": "5", "input_cache_read": "2", "output_non_reasoning": "3",
		},
	}}
	return envelope
}

func assertProviderUsageFacts(t *testing.T, batch usage.IngestBatch, at time.Time) {
	t.Helper()
	session, request, attempt := batch.Sessions[0], batch.Requests[0], batch.Attempts[0]
	if session.ID != "session-1" || request.ID != "request-1" || request.SessionID != session.ID ||
		attempt.ID != "attempt-1" || attempt.RequestID != request.ID {
		t.Fatalf("fact IDs/correlation = %#v / %#v / %#v", session, request, attempt)
	}
	if request.Provider != "anthropic" || request.Model != "claude-sonnet" || request.Status != "complete" {
		t.Fatalf("request provider usage = %#v", request)
	}
	if attempt.Provider != "anthropic" || attempt.Model != "claude-sonnet" || attempt.Status != "complete" ||
		attempt.BillingSurface != "api" || attempt.Region != "us-east" || attempt.Tier != "standard" || attempt.AttemptNumber != 1 {
		t.Fatalf("attempt provider usage = %#v", attempt)
	}
	if value(request.TokenUsage.InputNonCached) != 5 || value(attempt.TokenUsage.InputCacheRead) != 2 {
		t.Fatalf("provider tokens = %#v / %#v", request.TokenUsage, attempt.TokenUsage)
	}
	assertCommonFactContract(t, batch, at)
}

func assertCommonFactContract(t *testing.T, batch usage.IngestBatch, at time.Time) {
	t.Helper()
	for _, session := range batch.Sessions {
		if session.SourceID != batchSource(batch) || session.CaptureLevel != usage.CaptureLevelTransportFull || session.StartedAt.Location() != time.UTC {
			t.Fatalf("session contract = %#v", session)
		}
	}
	for _, request := range batch.Requests {
		if request.SourceID != batchSource(batch) || request.CaptureLevel != usage.CaptureLevelTransportFull || request.StartedAt.Location() != time.UTC {
			t.Fatalf("request contract = %#v", request)
		}
	}
	for _, attempt := range batch.Attempts {
		if attempt.SourceID != batchSource(batch) || attempt.CaptureLevel != usage.CaptureLevelTransportFull || attempt.StartedAt.Location() != time.UTC {
			t.Fatalf("attempt contract = %#v", attempt)
		}
	}
	if len(batch.Requests) != 0 && !batch.Requests[0].StartedAt.Equal(at) && at.Location() == time.UTC {
		t.Fatalf("request time = %v, want %v", batch.Requests[0].StartedAt, at)
	}
}

func batchSource(batch usage.IngestBatch) string {
	if len(batch.Observations) != 0 {
		return batch.Observations[0].SourceID
	}
	return ""
}

func containsRequest(requests []usage.LogicalRequest, id string) bool {
	for _, request := range requests {
		if request.ID == id {
			return true
		}
	}
	return false
}

func requestByID(requests []usage.LogicalRequest, id string) usage.LogicalRequest {
	for _, request := range requests {
		if request.ID == id {
			return request
		}
	}
	return usage.LogicalRequest{}
}

func tokenUsageKnown(tokens usage.TokenUsage) bool {
	return tokens.InputNonCached != nil || tokens.InputCacheRead != nil || tokens.InputCacheWrite != nil ||
		tokens.InputCacheWrite5m != nil || tokens.InputCacheWrite1h != nil || tokens.InputCacheWriteUnknown != nil ||
		tokens.OutputNonReasoning != nil || tokens.OutputReasoning != nil
}

func value(value *int64) int64 {
	if value == nil {
		return math.MinInt64
	}
	return *value
}

func batchHasFacts(batch usage.IngestBatch) bool {
	return len(batch.Sessions)+len(batch.Requests)+len(batch.Attempts)+len(batch.Events)+len(batch.Artifacts)+len(batch.Observations) != 0
}
