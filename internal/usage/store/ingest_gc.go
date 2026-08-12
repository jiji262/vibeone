package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
)

const failedIngestCleanupTimeout = 5 * time.Second

var (
	removeQuarantinedUsageFile     = removeUsageFile
	invalidateFilteredBlobSnapshot = sharedBlobSnapshots.invalidate
)

type filteredArtifactCandidates struct {
	original []usage.Artifact
	filtered []usage.Artifact
	pending  []usage.Artifact
}

// collectFilteredArtifactBlobs removes prepublished CAS objects whose only
// incoming facts were rejected by the tombstone filter. The caller holds the
// usage mutation lock, so a new local publisher cannot race the ref-count
// check and quarantine sequence.
func (store *Store) collectFilteredArtifactBlobs(
	ctx context.Context,
	candidates filteredArtifactCandidates,
) ([]usage.Artifact, error) {
	removed := filteredPrepublishedArtifacts(candidates.original, candidates.filtered, candidates.pending)
	remaining := append([]usage.Artifact(nil), candidates.pending...)
	for _, artifact := range removed {
		remaining = removePendingArtifact(remaining, artifact.ID)
		if releaseArtifactLeaseAndCheckPending(artifact.ID) {
			continue
		}
		if err := store.collectFilteredArtifactBlob(ctx, artifact.ID); err != nil {
			return remaining, err
		}
	}
	return remaining, nil
}

func (store *Store) collectFailedIngestArtifactBlobs(
	parent context.Context,
	pending []usage.Artifact,
) ([]usage.Artifact, error) {
	ctx, cancel := failedIngestCleanupContext(parent)
	defer cancel()
	remaining := append([]usage.Artifact(nil), pending...)
	var cleanupErr error
	for _, artifact := range pending {
		remaining = removePendingArtifact(remaining, artifact.ID)
		if releaseArtifactLeaseAndCheckPending(artifact.ID) {
			continue
		}
		if err := store.collectFilteredArtifactBlob(ctx, artifact.ID); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	return remaining, cleanupErr
}

func failedIngestCleanupContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), failedIngestCleanupTimeout)
}

func filteredPrepublishedArtifacts(
	original, filtered, pending []usage.Artifact,
) []usage.Artifact {
	kept := artifactIDSet(filtered)
	published := artifactIDSet(pending)
	removed := make([]usage.Artifact, 0, len(pending))
	seen := make(map[string]struct{}, len(pending))
	for _, artifact := range original {
		_, isKept := kept[artifact.ID]
		_, wasPublished := published[artifact.ID]
		_, duplicate := seen[artifact.ID]
		if !isKept && wasPublished && !duplicate {
			removed = append(removed, artifact)
			seen[artifact.ID] = struct{}{}
		}
	}
	return removed
}

func artifactIDSet(items []usage.Artifact) map[string]struct{} {
	ids := make(map[string]struct{}, len(items))
	for _, item := range items {
		ids[item.ID] = struct{}{}
	}
	return ids
}

func removePendingArtifact(pending []usage.Artifact, id string) []usage.Artifact {
	remaining := make([]usage.Artifact, 0, len(pending))
	for _, artifact := range pending {
		if artifact.ID != id {
			remaining = append(remaining, artifact)
		}
	}
	return remaining
}

func releaseArtifactLeaseAndCheckPending(id string) bool {
	pendingArtifacts.Lock()
	defer pendingArtifacts.Unlock()
	clearPendingArtifactLocked(id)
	return pendingArtifacts.counts[id] > 0
}

func (store *Store) collectFilteredArtifactBlob(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	relative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return err
	}
	exists, err := secureBlobExists(relative)
	if err != nil {
		return err
	}
	if exists {
		removed, err := collectUnreferencedBlob(ctx, store.db, relative, id)
		if err != nil || !removed {
			return err
		}
	}
	if err := invalidateFilteredBlobSnapshot(id); err != nil {
		return fmt.Errorf("invalidate filtered usage artifact %s: %w", id, err)
	}
	return nil
}
