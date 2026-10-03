package realtime

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestMapEnvelopeParsesAllNullableProviderTokenFields(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(150, 0).UTC())
	attributes := envelope.Records[0].Attributes
	attributes["input_cache_write"] = "4"
	attributes["output_reasoning"] = "1"
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	assertGenericTokens(t, batch.Requests[0].TokenUsage)
	assertGenericTokens(t, batch.Attempts[0].TokenUsage)

	delete(attributes, "input_cache_write")
	attributes["input_cache_write_5m"] = "6"
	attributes["input_cache_write_1h"] = "7"
	attributes["input_cache_write_unknown"] = "8"
	batch, err = MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	assertTTLTokens(t, batch.Requests[0].TokenUsage)
	assertTTLTokens(t, batch.Attempts[0].TokenUsage)
}

func TestMapEnvelopeDerivesStableRelayAttemptNumber(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(160, 0).UTC())
	envelope.Records[0].AttemptID = "request-1:attempt:7"
	first, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	second, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if first.Attempts[0].AttemptNumber != 7 || second.Attempts[0].AttemptNumber != 7 {
		t.Fatalf("attempt numbers = %d/%d, want stable 7", first.Attempts[0].AttemptNumber, second.Attempts[0].AttemptNumber)
	}
}

func TestMapEnvelopePreservesNonFactSourceEvidence(t *testing.T) {
	envelope := testEnvelope("raw-body-producer", 9)
	envelope.Source = usage.SourceClaude
	envelope.Kind = "claude_raw_api_body"
	envelope.Payload = []byte("{}")
	envelope.ContentType = "application/json"
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions)+len(batch.Requests)+len(batch.Attempts) != 0 ||
		len(batch.Events) != 1 || len(batch.Observations) != 1 || len(batch.Artifacts) != 1 {
		t.Fatalf("non-fact source evidence mapping = %#v", batch)
	}
	if batch.Events[0].ArtifactID == "" || batch.Observations[0].ArtifactID != batch.Events[0].ArtifactID {
		t.Fatalf("non-fact source artifact refs = %#v / %#v", batch.Events, batch.Observations)
	}
}

func TestMapEnvelopeNormalizesArtifactTimeToUTC(t *testing.T) {
	envelope := providerUsageEnvelope(time.Date(2026, 8, 11, 10, 0, 0, 0, time.FixedZone("test", 8*60*60)))
	envelope.Payload = []byte("raw")
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Artifacts) != 1 || batch.Artifacts[0].CapturedAt.Location() != time.UTC {
		t.Fatalf("artifact timestamp is not UTC: %#v", batch.Artifacts)
	}
}

func TestMapEnvelopeArtifactMetadataIsContentAddressable(t *testing.T) {
	envelope := providerUsageEnvelope(time.Unix(170, 0).UTC())
	envelope.Payload = []byte{0, 1, 2, 255}
	envelope.Headers = map[string][]string{"X-Z": {"last"}, "X-A": {"first", "second"}}
	envelope.ContentType = "application/json"
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Artifacts) != 1 {
		t.Fatalf("artifacts = %#v", batch.Artifacts)
	}
	artifact := batch.Artifacts[0]
	if artifact.ID != usage.ComputeArtifactID(artifact.Content) || artifact.SizeBytes != int64(len(artifact.Content)) ||
		artifact.MediaType != usage.EvidenceMediaType {
		t.Fatalf("artifact is not content addressable: %#v", artifact)
	}
	decoded, err := DecodeEvidence(artifact.Content)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.Body, envelope.Payload) || !bytes.Equal(decoded.CanonicalHeaders, CanonicalHeaderBytes(envelope.Headers)) {
		t.Fatalf("decoded artifact = %#v", decoded)
	}
	if batch.Events[0].ArtifactID != artifact.ID || batch.Observations[0].ArtifactID != artifact.ID {
		t.Fatalf("artifact refs = %#v / %#v", batch.Events, batch.Observations)
	}
}

func TestMapEnvelopeWithoutEvidenceEmitsNoArtifactMetadata(t *testing.T) {
	batch, err := MapEnvelope(providerUsageEnvelope(time.Unix(180, 0).UTC()))
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Artifacts) != 0 || batch.Events[0].ArtifactID != "" || batch.Observations[0].ArtifactID != "" {
		t.Fatalf("evidence-free mapping emitted artifact metadata: %#v", batch)
	}
}

func TestMapEnvelopeRejectsInvalidHTTPStatusWithoutPartialFacts(t *testing.T) {
	for _, value := range []string{"-1", "0", "1000", "2xx"} {
		envelope := testEnvelope("status-producer", 10)
		envelope.RequestID, envelope.AttemptID = "request-status", "request-status:attempt:1"
		envelope.Records = []SemanticRecord{{Kind: "downstream_response", RequestID: envelope.RequestID,
			AttemptID: envelope.AttemptID, OccurredAt: envelope.OccurredAt,
			Attributes: map[string]string{httpStatusAttribute: value}}}
		batch, err := MapEnvelope(envelope)
		if err == nil || batchHasFacts(batch) {
			t.Fatalf("HTTP status %q returned batch=%#v error=%v", value, batch, err)
		}
		if strings.Contains(err.Error(), value) {
			t.Fatalf("HTTP status validation leaked value: %v", err)
		}
	}
}

func assertGenericTokens(t *testing.T, tokens usage.TokenUsage) {
	t.Helper()
	if value(tokens.InputNonCached) != 5 || value(tokens.InputCacheRead) != 2 ||
		value(tokens.InputCacheWrite) != 4 || value(tokens.OutputNonReasoning) != 3 ||
		value(tokens.OutputReasoning) != 1 {
		t.Fatalf("generic provider tokens = %#v", tokens)
	}
	if tokens.InputCacheWrite5m != nil || tokens.InputCacheWrite1h != nil || tokens.InputCacheWriteUnknown != nil {
		t.Fatalf("generic provider tokens invented TTL values = %#v", tokens)
	}
}

func assertTTLTokens(t *testing.T, tokens usage.TokenUsage) {
	t.Helper()
	if value(tokens.InputNonCached) != 5 || value(tokens.InputCacheRead) != 2 ||
		value(tokens.InputCacheWrite5m) != 6 || value(tokens.InputCacheWrite1h) != 7 ||
		value(tokens.InputCacheWriteUnknown) != 8 || value(tokens.OutputNonReasoning) != 3 ||
		value(tokens.OutputReasoning) != 1 {
		t.Fatalf("TTL provider tokens = %#v", tokens)
	}
	if tokens.InputCacheWrite != nil {
		t.Fatalf("TTL provider tokens retained generic cache write = %#v", tokens)
	}
}
