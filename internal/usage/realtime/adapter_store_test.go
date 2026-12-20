package realtime

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/store"
	"cursor/internal/usage/usagetest"
)

func TestMapEnvelopeFactsPersistThroughProductionStoreInAnyStageOrder(t *testing.T) {
	usagetest.WithRawEvidence(t)
	orders := [][]string{
		{"request_start", "authenticated_upstream_request", "provider_usage", "downstream_response", "request_error"},
		{"provider_usage", "request_error", "request_start", "downstream_response", "authenticated_upstream_request"},
	}
	for orderIndex, order := range orders {
		t.Run(stageOrderName(orderIndex), func(t *testing.T) {
			database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "private", "usage.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			for sequence, stage := range order {
				batch, mapErr := MapEnvelope(storeStageEnvelope(stage, uint64(sequence+1)))
				if mapErr != nil {
					t.Fatalf("map stage %q: %v", stage, mapErr)
				}
				if ingestErr := database.Ingest(context.Background(), batch); ingestErr != nil {
					t.Fatalf("ingest stage %q: %v", stage, ingestErr)
				}
			}
			detail, err := database.GetRequest(context.Background(), "request-store", nil)
			if err != nil {
				t.Fatal(err)
			}
			if detail.Summary.Request.ID != "request-store" || len(detail.Attempts) != 1 || len(detail.Events) != len(order) {
				t.Fatalf("persisted request detail = %#v", detail)
			}
			if detail.Attempts[0].RequestID != "request-store" || detail.Attempts[0].ID != "attempt-store" {
				t.Fatalf("persisted attempt hierarchy = %#v", detail.Attempts)
			}
		})
	}
}

func TestProviderUsagePersistsTokensWithoutDoubleCounting(t *testing.T) {
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "private", "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	envelope := storeStageEnvelope(providerUsageKind, 1)
	record := envelope.Records[0]
	envelope.Records = []SemanticRecord{record, record}
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	detail, err := database.GetRequest(context.Background(), "request-store", nil)
	if err != nil {
		t.Fatal(err)
	}
	request, attempt := detail.Summary.Request, detail.Attempts[0]
	if value(request.TokenUsage.InputNonCached) != 5 || value(attempt.TokenUsage.InputNonCached) != 5 {
		t.Fatalf("persisted tokens were lost or doubled = %#v / %#v", request.TokenUsage, attempt.TokenUsage)
	}
	if detail.Summary.PriceCoverage.TotalTokens != 10 {
		t.Fatalf("attempt rollup tokens = %d, want 10", detail.Summary.PriceCoverage.TotalTokens)
	}
}

func TestMapEnvelopeReplayIsIdempotentInProductionStore(t *testing.T) {
	usagetest.WithRawEvidence(t)
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "private", "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	batch, err := MapEnvelope(storeStageEnvelope(providerUsageKind, 1))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := database.Ingest(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := database.GetRequest(context.Background(), "request-store", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Attempts) != 1 || len(detail.Events) != 1 || len(detail.Observations) != 1 {
		t.Fatalf("replayed facts duplicated = %#v", detail)
	}
}

func TestOrphanAttemptSyntheticRequestPersistsWithoutInventingSession(t *testing.T) {
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "private", "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	envelope := testEnvelope("orphan-producer", 1)
	envelope.Records = []SemanticRecord{{Kind: "attempt", AttemptID: "orphan-attempt", OccurredAt: envelope.OccurredAt}}
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Requests) != 1 || batch.Requests[0].SessionID != "" {
		t.Fatalf("orphan parent should be the minimal nullable-session request: %#v", batch.Requests)
	}
	if err := database.Ingest(context.Background(), batch); err != nil {
		t.Fatalf("nullable request session did not satisfy production FK: %v", err)
	}
	detail, err := database.GetRequest(context.Background(), batch.Requests[0].ID, nil)
	if err != nil || len(detail.Attempts) != 1 || detail.Attempts[0].ID != "orphan-attempt" {
		t.Fatalf("orphan attempt persistence = %#v, error=%v", detail, err)
	}
}

func TestRelayHTTPStatusRoundTripsThroughProductionStore(t *testing.T) {
	database, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "private", "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	envelope := storeStageEnvelope("downstream_response", 1)
	envelope.Records[0].Attributes[httpStatusAttribute] = "429"
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	detail, err := database.GetRequest(context.Background(), "request-store", nil)
	if err != nil || len(detail.Attempts) != 1 || detail.Attempts[0].HTTPStatus != 429 {
		t.Fatalf("HTTP status round trip = %#v, error=%v", detail, err)
	}
}

func TestMapEnvelopeArtifactPublishesToReadableProductionCAS(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	database, err := store.Open(context.Background(), filepath.Join(home, "private", "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	envelope := storeStageEnvelope(providerUsageKind, 1)
	envelope.Payload = []byte("raw transport body")
	envelope.ContentType = "application/json"
	batch, err := MapEnvelope(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	artifact := batch.Artifacts[0]
	reader, err := store.NewBlobStore().Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(content, artifact.Content) {
		t.Fatalf("published CAS content differs: got=%d want=%d", len(content), len(artifact.Content))
	}
	metadata, err := database.GetArtifactMetadata(context.Background(), artifact.ID)
	if err != nil || metadata.ID != artifact.ID || metadata.SizeBytes != artifact.SizeBytes {
		t.Fatalf("published artifact metadata = %#v, error=%v", metadata, err)
	}
}

func storeStageEnvelope(stage string, sequence uint64) CaptureEnvelope {
	at := time.Unix(int64(200+sequence), 0).UTC()
	attributes := map[string]string{}
	if stage == providerUsageKind {
		attributes = map[string]string{
			"provider": "anthropic", "model": "claude-sonnet", "status": "complete",
			"billing_surface": "api", "region": "us-east", "tier": "standard",
			"input_non_cached": "5", "output_non_reasoning": "5",
		}
	}
	return CaptureEnvelope{
		EnvelopeID: "store-envelope-" + stage, ProducerID: "store-producer", Sequence: sequence,
		Source: usage.SourceRelay, Kind: stage, SessionID: "session-store", RequestID: "request-store",
		AttemptID: "attempt-store", OccurredAt: at, Records: []SemanticRecord{{
			Kind: stage, SessionID: "session-store", RequestID: "request-store",
			AttemptID: "attempt-store", OccurredAt: at, Attributes: attributes,
		}},
	}
}

func stageOrderName(index int) string {
	if index == 0 {
		return "provider-middle"
	}
	return "provider-first"
}
