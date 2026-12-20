package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/usagetest"
)

func TestIngestUpsertsPricingSnapshotsBeforeAttempts(t *testing.T) {
	db := openTestStore(t)
	batch := completeFactBatch()
	batch.Events, batch.Artifacts, batch.Observations = nil, nil, nil
	batch.LegacyDaily, batch.Checkpoint = nil, nil
	snapshot := pricingSnapshotFact()
	batch.PricingSnapshots = []usage.PricingSnapshot{snapshot, snapshot}
	batch.Attempts[0].PricingSnapshotID = snapshot.ID
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, db, "pricing_snapshots"); got != 1 {
		t.Fatalf("pricing snapshot count = %d, want 1", got)
	}
	var attemptSnapshot string
	if err := db.db.QueryRow("SELECT pricing_snapshot_id FROM network_attempts WHERE id='attempt-1'").Scan(&attemptSnapshot); err != nil {
		t.Fatal(err)
	}
	if attemptSnapshot != snapshot.ID {
		t.Fatalf("attempt pricing snapshot = %q, want %q", attemptSnapshot, snapshot.ID)
	}
}

func TestIngestRollsBackPricingSnapshotWithFailedAttempt(t *testing.T) {
	db := openTestStore(t)
	snapshot := pricingSnapshotFact()
	batch := completeFactBatch()
	batch.Sessions, batch.Requests = nil, nil
	batch.PricingSnapshots = []usage.PricingSnapshot{snapshot}
	batch.Attempts[0].RequestID = "missing-request"
	batch.Attempts[0].PricingSnapshotID = snapshot.ID
	if err := db.Ingest(context.Background(), batch); err == nil {
		t.Fatal("invalid attempt ingest succeeded")
	}
	if got := rowCount(t, db, "pricing_snapshots"); got != 0 {
		t.Fatalf("rolled-back pricing snapshot count = %d", got)
	}
}

func TestRealAttemptReplacesAndSuppressesRequestInferredAttempt(t *testing.T) {
	db := openTestStore(t)
	batch := completeFactBatch()
	batch.Events, batch.Artifacts, batch.Observations = nil, nil, nil
	batch.LegacyDaily, batch.Checkpoint = nil, nil
	batch.Attempts[0].ID = usage.RequestInferredAttemptID(batch.Requests[0].ID)
	batch.Attempts[0].RequestID = batch.Requests[0].ID
	batch.Attempts[0].CaptureLevel = usage.CaptureLevelRequestInferred
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	real := completeFactBatch()
	real.Events, real.Artifacts, real.Observations = nil, nil, nil
	real.LegacyDaily, real.Checkpoint = nil, nil
	real.Attempts[0].ID = "real-attempt"
	if err := db.Ingest(context.Background(), real); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, db, "network_attempts"); got != 1 {
		t.Fatalf("attempt count after real evidence = %d", got)
	}
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.db.QueryRow("SELECT id FROM network_attempts").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != "real-attempt" || rowCount(t, db, "network_attempts") != 1 {
		t.Fatalf("attempts regressed to inferred: %q", id)
	}
}

func TestIngestKeepsFirstAttemptPricingOnReplay(t *testing.T) {
	db := openTestStore(t)
	batch := completeFactBatch()
	batch.Events, batch.Artifacts, batch.Observations = nil, nil, nil
	batch.LegacyDaily, batch.Checkpoint = nil, nil
	batch.Attempts[0].CostMicroUSD = usage.Int64(10)
	batch.Attempts[0].CostCovered = true
	batch.Attempts[0].CostFormula = "first"
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	batch.Attempts[0].CostMicroUSD = usage.Int64(99)
	batch.Attempts[0].CostFormula = "replayed"
	batch.Attempts[0].Model = "changed-model"
	batch.Attempts[0].TokenUsage.InputNonCached = usage.Int64(2_000_000)
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	var cost int64
	var input int64
	var formula, model string
	if err := db.db.QueryRow(`SELECT cost_micro_usd, cost_formula, model, input_non_cached
		FROM network_attempts WHERE id='attempt-1'`).Scan(&cost, &formula, &model, &input); err != nil {
		t.Fatal(err)
	}
	if cost != 10 || formula != "first" || model != "gpt" || input != 10 {
		t.Fatalf("frozen pricing inputs/output were rewritten: %d/%q/%q/%d", cost, formula, model, input)
	}
}

func TestRealAttemptReplacementPreservesInferredEvidence(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	batch := completeFactBatch()
	batch.LegacyDaily, batch.Checkpoint = nil, nil
	inferredID := usage.RequestInferredAttemptID(batch.Requests[0].ID)
	batch.Attempts[0].ID = inferredID
	batch.Events[0].AttemptID = inferredID
	batch.Observations[0].SubjectType, batch.Observations[0].SubjectID = "attempt", inferredID
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO search_documents(entity_type,entity_id,field,content)
		VALUES ('attempt',?,'error','inferred')`, inferredID); err != nil {
		t.Fatal(err)
	}
	real := completeFactBatch()
	real.Events, real.Artifacts, real.Observations, real.LegacyDaily = nil, nil, nil, nil
	real.Checkpoint = nil
	real.Attempts[0].ID = "real-with-evidence"
	if err := db.Ingest(context.Background(), real); err != nil {
		t.Fatal(err)
	}
	assertInferredEvidenceMigrated(t, db)
}

func assertInferredEvidenceMigrated(t *testing.T, db *Store) {
	t.Helper()
	if rowCount(t, db, "events") != 1 || rowCount(t, db, "observations") != 1 ||
		rowCount(t, db, "artifact_refs") != 2 || rowCount(t, db, "artifacts") != 1 {
		t.Fatal("real attempt replacement removed inferred request evidence")
	}
	var attemptID, subjectType, subjectID string
	if err := db.db.QueryRow("SELECT COALESCE(attempt_id,'') FROM events").Scan(&attemptID); err != nil {
		t.Fatal(err)
	}
	if err := db.db.QueryRow("SELECT subject_type,subject_id FROM observations").Scan(&subjectType, &subjectID); err != nil {
		t.Fatal(err)
	}
	if attemptID != "" || subjectType != "request" || subjectID != "request-1" {
		t.Fatalf("migrated evidence = %q/%q/%q", attemptID, subjectType, subjectID)
	}
	var indexed int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM search_documents
		WHERE entity_type='attempt'`).Scan(&indexed); err != nil || indexed != 0 {
		t.Fatalf("inferred search documents = %d, err=%v", indexed, err)
	}
}

func pricingSnapshotFact() usage.PricingSnapshot {
	input, output := "1", "2"
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entry := pricing.Entry{Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt", EffectiveFrom: at, Currency: "USD", Unit: "USD/MTok",
		Rates:     pricing.Rates{Input: &input, Output: &output},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt"}
	payload, err := json.Marshal(struct {
		CatalogVersion string        `json:"catalogVersion"`
		Entry          pricing.Entry `json:"entry"`
	}{CatalogVersion: "v1", Entry: entry})
	if err != nil {
		panic(err)
	}
	catalogJSON := string(payload)
	sum := sha256.Sum256([]byte(catalogJSON))
	digest := fmt.Sprintf("%x", sum)
	return usage.PricingSnapshot{
		ID: "sha256:" + digest, Version: "v1:" + digest, EffectiveAt: at,
		CatalogJSON: catalogJSON, SourceURL: entry.SourceURL, CreatedAt: at,
	}
}
