package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"cursor/internal/usage"
)

// PrepareLineArtifactAppend verifies an active stream and returns a bounded append seed.
func (store *Store) PrepareLineArtifactAppend(ctx context.Context,
	request usage.ArtifactAppendRequest,
) (usage.ArtifactAppendSeed, error) {
	if ctx == nil {
		return usage.ArtifactAppendSeed{}, errors.New("usage artifact append context is required")
	}
	if err := ctx.Err(); err != nil {
		return usage.ArtifactAppendSeed{}, err
	}
	if err := validateArtifactAppendRequest(request); err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	stream, found, err := store.ActiveRawStream(ctx, request.ObservationID)
	if err != nil {
		return usage.ArtifactAppendSeed{}, err
	}
	if !found || !appendRequestMatchesStream(request, stream) {
		return usage.ArtifactAppendSeed{}, ErrArtifactAppendRequiresRebuild
	}
	return store.prepareActiveArtifactAppend(ctx, request)
}

func (store *Store) prepareActiveArtifactAppend(ctx context.Context,
	request usage.ArtifactAppendRequest,
) (usage.ArtifactAppendSeed, error) {
	if !store.hasArtifactManifest(ctx, request.PreviousRootID) {
		return usage.ArtifactAppendSeed{}, ErrArtifactAppendRequiresRebuild
	}
	metadata, err := store.GetArtifactMetadata(ctx, request.PreviousRootID)
	if err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	segments, err := store.ArtifactSegments(ctx, request.PreviousRootID)
	if err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	manifest := usage.ArtifactManifest{RootID: request.PreviousRootID, StreamID: request.StreamID,
		Generation: request.Generation, ObservationID: request.ObservationID,
		TotalBytes: metadata.SizeBytes, Segments: segments}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	seed := usage.ArtifactAppendSeed{PreviousRootID: request.PreviousRootID,
		PreviousBytes: metadata.SizeBytes, Reusable: cloneReusableSegments(segments)}
	if err := store.loadArtifactAppendTail(ctx, segments, &seed); err != nil {
		return usage.ArtifactAppendSeed{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	if err := ctx.Err(); err != nil {
		return usage.ArtifactAppendSeed{}, err
	}
	return seed, nil
}

func (store *Store) loadArtifactAppendTail(ctx context.Context, segments []usage.ArtifactSegment,
	seed *usage.ArtifactAppendSeed,
) error {
	if len(segments) == 0 {
		return nil
	}
	last := segments[len(segments)-1]
	if last.ByteLength >= usage.ArtifactSegmentTargetBytes {
		return nil
	}
	reader, err := store.blobOpener().Open(ctx, last.ID)
	if err != nil {
		return err
	}
	content, readErr := io.ReadAll(io.LimitReader(reader, last.ByteLength+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return err
	}
	if int64(len(content)) != last.ByteLength {
		return io.ErrUnexpectedEOF
	}
	lines, err := ownershipForStoredChunk(content, last)
	if err != nil {
		return err
	}
	seed.TailContent = content
	seed.TailLines = lines
	return nil
}

func validateArtifactAppendRequest(request usage.ArtifactAppendRequest) error {
	if strings.TrimSpace(request.PreviousRootID) == "" || strings.TrimSpace(request.StreamID) == "" ||
		len(request.StreamID) > 512 || request.Generation == 0 || strings.TrimSpace(request.ObservationID) == "" {
		return fmt.Errorf("usage artifact append request is invalid")
	}
	return nil
}

func appendRequestMatchesStream(request usage.ArtifactAppendRequest, stream RawStream) bool {
	return stream.StreamID == request.StreamID && stream.ActiveRootID == request.PreviousRootID &&
		stream.ActiveGeneration == request.Generation && stream.ObservationID == request.ObservationID
}

func cloneReusableSegments(segments []usage.ArtifactSegment) []usage.ArtifactSegment {
	result := make([]usage.ArtifactSegment, len(segments))
	for index, segment := range segments {
		segment.Content, segment.Lines = nil, nil
		result[index] = segment
	}
	return result
}
