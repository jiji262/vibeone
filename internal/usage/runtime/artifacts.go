package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

type ArtifactMetadataRepository interface {
	GetArtifactMetadata(context.Context, string) (usage.Artifact, error)
}

type BlobStore interface {
	Open(context.Context, string) (io.ReadCloser, error)
}

type EvidencePublisher interface {
	Put(context.Context, io.Reader) (usage.Artifact, error)
}

type ArtifactReader struct {
	metadata ArtifactMetadataRepository
	blobs    BlobStore
}

func NewArtifactReader(metadata ArtifactMetadataRepository, blobs BlobStore) (*ArtifactReader, error) {
	if metadata == nil || blobs == nil {
		return nil, errors.New("usage artifact dependencies are required")
	}
	return &ArtifactReader{metadata: metadata, blobs: blobs}, nil
}

func (reader *ArtifactReader) Open(ctx context.Context, id string) (usage.Artifact, io.ReadCloser, error) {
	if err := contextError(ctx); err != nil {
		return usage.Artifact{}, nil, err
	}
	artifact, err := reader.metadata.GetArtifactMetadata(ctx, id)
	if err != nil {
		return usage.Artifact{}, nil, err
	}
	if artifact.ID != "" && artifact.ID != id {
		return usage.Artifact{}, nil, fmt.Errorf("usage artifact metadata identity mismatch")
	}
	content, err := reader.blobs.Open(ctx, id)
	if err != nil {
		return usage.Artifact{}, nil, err
	}
	if content == nil {
		return usage.Artifact{}, nil, errors.New("usage artifact reader is unavailable")
	}
	artifact.ID = id
	artifact.Content = nil
	return artifact, content, nil
}

type EvidenceStore struct{ publisher EvidencePublisher }

func NewEvidenceStore(publisher EvidencePublisher) (*EvidenceStore, error) {
	if publisher == nil {
		return nil, errors.New("usage evidence publisher is required")
	}
	return &EvidenceStore{publisher: publisher}, nil
}

func (store *EvidenceStore) PutEvidence(ctx context.Context, evidence realtime.Evidence) (usage.Artifact, error) {
	if err := contextError(ctx); err != nil {
		return usage.Artifact{}, err
	}
	content, err := realtime.EncodeEvidence(evidence)
	if err != nil {
		return usage.Artifact{}, err
	}
	artifact, err := store.publisher.Put(ctx, bytes.NewReader(content))
	if err != nil {
		return usage.Artifact{}, err
	}
	if artifact.ID != usage.ComputeArtifactID(content) || artifact.SizeBytes != int64(len(content)) {
		return usage.Artifact{}, errors.New("usage evidence publisher returned invalid metadata")
	}
	artifact.SourceID = evidence.SourceID
	artifact.MediaType = realtime.EvidenceMediaType
	artifact.CapturedAt = evidence.CapturedAt.UTC()
	artifact.CaptureLevel = usage.CaptureLevelTransportFull
	artifact.Content = nil
	return artifact, nil
}

var _ usageService.ArtifactReader = (*ArtifactReader)(nil)
var _ ArtifactMetadataRepository = (*store.Store)(nil)
var _ BlobStore = (store.BlobStore)(nil)
var _ EvidencePublisher = (store.BlobStore)(nil)
var _ realtime.EvidenceStore = (*EvidenceStore)(nil)
