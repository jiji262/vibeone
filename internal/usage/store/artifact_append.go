package store

import (
	"context"
	"errors"
	"fmt"
	"io"

	"cursor/internal/usage"
)

var ErrArtifactAppendRequiresRebuild = errors.New("usage artifact append requires full rebuild")

// LineArtifactAppendInput describes complete new lines after the active source prefix.
type LineArtifactAppendInput struct {
	PreviousRootID string
	Root           usage.Artifact
	StreamID       string
	Generation     uint64
	ObservationID  string
	Delta          []byte
	Lines          []usage.ArtifactLineOwnership
}

// PlanLineArtifactAppend reuses sealed chunks and reads at most one compatible tail chunk.
func (store *Store) PlanLineArtifactAppend(
	ctx context.Context, input LineArtifactAppendInput,
) (usage.ArtifactManifest, error) {
	stream, found, err := store.ActiveRawStream(ctx, input.ObservationID)
	if err != nil {
		return usage.ArtifactManifest{}, err
	}
	if !found || stream.StreamID != input.StreamID || stream.ActiveRootID != input.PreviousRootID ||
		stream.ActiveGeneration != input.Generation {
		return usage.ArtifactManifest{}, ErrArtifactAppendRequiresRebuild
	}
	segments, err := store.ArtifactSegments(ctx, input.PreviousRootID)
	if err != nil || !store.hasArtifactManifest(ctx, input.PreviousRootID) {
		return usage.ArtifactManifest{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	previous, err := store.GetArtifactMetadata(ctx, input.PreviousRootID)
	if err != nil || previous.SizeBytes+int64(len(input.Delta)) != input.Root.SizeBytes {
		return usage.ArtifactManifest{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	base, tail, tailLines, err := store.appendTail(ctx, segments, input.Lines)
	if err != nil {
		return usage.ArtifactManifest{}, err
	}
	combined := append(tail, input.Delta...)
	combinedLines := append(tailLines, input.Lines...)
	start := previous.SizeBytes - int64(len(tail))
	created, err := segmentOwnedLines(combined, combinedLines, start)
	if err != nil {
		return usage.ArtifactManifest{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	manifest := usage.ArtifactManifest{RootID: input.Root.ID, StreamID: input.StreamID,
		Generation: input.Generation, ObservationID: input.ObservationID, PreviousRootID: input.PreviousRootID,
		ReusePrefix: len(base), TotalBytes: input.Root.SizeBytes,
		Segments: append(append([]usage.ArtifactSegment{}, base...), created...)}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactManifest{}, errors.Join(ErrArtifactAppendRequiresRebuild, err)
	}
	return manifest, nil
}

func (store *Store) appendTail(
	ctx context.Context, segments []usage.ArtifactSegment, deltaLines []usage.ArtifactLineOwnership,
) ([]usage.ArtifactSegment, []byte, []usage.ArtifactLineOwnership, error) {
	if len(segments) == 0 || len(deltaLines) == 0 || !tailCanGrow(segments[len(segments)-1], deltaLines[0]) {
		return segments, nil, nil, nil
	}
	last := segments[len(segments)-1]
	reader, err := store.blobOpener().Open(ctx, last.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	content, readErr := io.ReadAll(io.LimitReader(reader, last.ByteLength+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return nil, nil, nil, err
	}
	if int64(len(content)) != last.ByteLength {
		return nil, nil, nil, io.ErrUnexpectedEOF
	}
	lines, err := ownershipForStoredChunk(content, last)
	if err != nil {
		return nil, nil, nil, err
	}
	return segments[:len(segments)-1], content, lines, nil
}

func tailCanGrow(last usage.ArtifactSegment, next usage.ArtifactLineOwnership) bool {
	return last.ByteLength < usage.ArtifactSegmentTargetBytes && last.OwnerType == next.SubjectType &&
		last.OwnerID == next.SubjectID && normalizedConfidence(last.OwnerConfidence) == normalizedConfidence(next.Confidence)
}

func ownershipForStoredChunk(content []byte, segment usage.ArtifactSegment) ([]usage.ArtifactLineOwnership, error) {
	lines := make([]usage.ArtifactLineOwnership, 0, segment.LineCount)
	start, lineIndex := int64(0), segment.FirstLine
	for index, value := range content {
		if value != '\n' {
			continue
		}
		end := int64(index + 1)
		lines = append(lines, usage.ArtifactLineOwnership{ByteStart: segment.StartOffset + start,
			ByteLength: end - start, LineIndex: lineIndex, SubjectType: segment.OwnerType,
			SubjectID: segment.OwnerID, Confidence: segment.OwnerConfidence})
		start, lineIndex = end, lineIndex+1
	}
	if start != int64(len(content)) || int64(len(lines)) != segment.LineCount {
		return nil, fmt.Errorf("stored usage chunk line metadata is invalid")
	}
	return lines, nil
}

func (store *Store) hasArtifactManifest(ctx context.Context, rootID string) bool {
	var exists bool
	err := store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM artifact_manifests WHERE root_id=?)`, rootID).Scan(&exists)
	return err == nil && exists
}
