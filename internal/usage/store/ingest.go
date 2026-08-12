package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"cursor/internal/usage"
)

// Ingest atomically upserts facts and an optional complete collector checkpoint.
func (store *Store) Ingest(ctx context.Context, batch usage.IngestBatch) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	usage.NormalizeIngestBatchUTC(&batch)
	pending := append(pendingArtifactsWithoutContent(batch.Artifacts), pendingManifestSegments(batch.ArtifactManifests)...)
	defer func() { clearPendingArtifactLeases(pending) }()
	if err := usage.ValidateIngestBatch(batch); err != nil {
		return fmt.Errorf("validate usage ingest: %w", err)
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	filtered, err := store.filterIngestBatch(ctx, batch)
	if err != nil {
		return err
	}
	filtered.ArtifactManifests = filterArtifactManifests(filtered)
	pending, err = store.collectFilteredArtifactBlobs(ctx, filteredArtifactCandidates{
		original: batch.Artifacts, filtered: filtered.Artifacts, pending: pending,
	})
	if err != nil {
		return err
	}
	published, err := store.publishArtifactContents(ctx, filtered.Artifacts)
	pending = append(pending, published...)
	if err != nil {
		var cleanupErr error
		pending, cleanupErr = store.collectFailedIngestArtifactBlobs(ctx, pending)
		return errors.Join(err, cleanupErr)
	}
	published, err = store.publishArtifactManifestContents(ctx, filtered.ArtifactManifests)
	pending = append(pending, published...)
	if err != nil {
		var cleanupErr error
		pending, cleanupErr = store.collectFailedIngestArtifactBlobs(ctx, pending)
		return errors.Join(err, cleanupErr)
	}
	if err := store.ingestTransaction(ctx, filtered); err != nil {
		var cleanupErr error
		pending, cleanupErr = store.collectFailedIngestArtifactBlobs(ctx, pending)
		return errors.Join(err, cleanupErr)
	}
	_, _ = store.drainArtifactGarbage(ctx)
	return nil
}

func (store *Store) ingestTransaction(ctx context.Context, batch usage.IngestBatch) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage ingest: %w", err)
	}
	defer tx.Rollback()
	plan, err := store.planBucketCacheChangesTx(ctx, tx, batch)
	if err != nil {
		return err
	}
	if err := ingestFacts(ctx, tx, batch); err != nil {
		return err
	}
	if err := store.rebuildAffectedBucketCachesTx(ctx, tx, plan); err != nil {
		return err
	}
	if batch.Checkpoint != nil {
		if err := upsertCheckpoint(ctx, tx, *batch.Checkpoint); err != nil {
			return err
		}
	}
	if ingestChangesUsageFacts(batch) {
		if _, err := AppendEventTx(ctx, tx, "usage:updated", ingestEventPayload(batch)); err != nil {
			return err
		}
	}
	if err := secureSQLiteFiles(store.path); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage ingest: %w", err)
	}
	return nil
}

func ingestChangesUsageFacts(batch usage.IngestBatch) bool {
	return len(batch.PricingSnapshots) != 0 || len(batch.Artifacts) != 0 || len(batch.LegacyDaily) != 0 ||
		len(batch.Sessions) != 0 || len(batch.Requests) != 0 || len(batch.Attempts) != 0 ||
		len(batch.Events) != 0 || len(batch.Observations) != 0
}

func ingestEventPayload(batch usage.IngestBatch) map[string]any {
	return map[string]any{
		"sessions": len(batch.Sessions), "requests": len(batch.Requests),
		"attempts": len(batch.Attempts), "events": len(batch.Events),
		"artifacts": len(batch.Artifacts), "observations": len(batch.Observations),
		"artifactManifests": len(batch.ArtifactManifests),
		"legacyDaily":       len(batch.LegacyDaily), "pricingSnapshots": len(batch.PricingSnapshots),
	}
}

func ingestFacts(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) error {
	steps := []func(context.Context, *sql.Tx) error{
		func(ctx context.Context, tx *sql.Tx) error {
			return ingestPricingSnapshots(ctx, tx, batch.PricingSnapshots)
		},
		func(ctx context.Context, tx *sql.Tx) error { return ingestArtifacts(ctx, tx, batch.Artifacts) },
		func(ctx context.Context, tx *sql.Tx) error {
			return ingestArtifactManifests(ctx, tx, batch.ArtifactManifests)
		},
		func(ctx context.Context, tx *sql.Tx) error { return ingestLegacyDaily(ctx, tx, batch.LegacyDaily) },
		func(ctx context.Context, tx *sql.Tx) error { return ingestSessions(ctx, tx, batch.Sessions) },
		func(ctx context.Context, tx *sql.Tx) error { return ingestRequests(ctx, tx, batch.Requests) },
		func(ctx context.Context, tx *sql.Tx) error { return ingestPricedAttempts(ctx, tx, batch.Attempts) },
		func(ctx context.Context, tx *sql.Tx) error { return ingestEvents(ctx, tx, batch.Events) },
		func(ctx context.Context, tx *sql.Tx) error { return ingestObservations(ctx, tx, batch.Observations) },
	}
	for _, step := range steps {
		if err := step(ctx, tx); err != nil {
			return err
		}
	}
	if err := syncArtifactRefs(ctx, tx, batch); err != nil {
		return err
	}
	return syncIncrementalSearchOriginsTx(ctx, tx, batch)
}
