package store

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"cursor/internal/usage"
)

type artifactPublisher interface {
	Put(context.Context, io.Reader) (usage.Artifact, error)
}

type lockedArtifactPublisher interface {
	putWhileMutationLocked(context.Context, io.Reader) (usage.Artifact, error)
}

func (store *Store) publishArtifactContents(ctx context.Context, items []usage.Artifact) ([]usage.Artifact, error) {
	published := make(map[string]struct{}, len(items))
	markers := make([]usage.Artifact, 0, len(items))
	for _, item := range items {
		if item.Content == nil {
			continue
		}
		if _, ok := published[item.ID]; ok {
			continue
		}
		if store.publisher == nil {
			return markers, fmt.Errorf("usage artifact publisher is unavailable")
		}
		result, err := store.publishArtifact(ctx, item.Content)
		if err != nil {
			return markers, fmt.Errorf("publish usage artifact %s: %w", item.ID, err)
		}
		markers = append(markers, result)
		if result.ID != item.ID || result.SizeBytes != item.SizeBytes {
			return markers, fmt.Errorf("published usage artifact %s identity or size mismatch", item.ID)
		}
		published[item.ID] = struct{}{}
	}
	return markers, nil
}

func (store *Store) publishArtifact(ctx context.Context, content []byte) (usage.Artifact, error) {
	reader := bytes.NewReader(content)
	if publisher, ok := store.publisher.(lockedArtifactPublisher); ok {
		return publisher.putWhileMutationLocked(ctx, reader)
	}
	return store.publisher.Put(ctx, reader)
}
