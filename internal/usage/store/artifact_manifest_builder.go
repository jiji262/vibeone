package store

import (
	"fmt"

	"cursor/internal/usage"
)

// LineArtifactInput describes a complete owner-indexed JSONL artifact.
type LineArtifactInput struct {
	Root          usage.Artifact
	StreamID      string
	Generation    uint64
	ObservationID string
	Content       []byte
	Lines         []usage.ArtifactLineOwnership
}

// BuildLineArtifactManifest chunks complete lines without crossing request or session owners.
func BuildLineArtifactManifest(input LineArtifactInput) (usage.ArtifactManifest, error) {
	if input.Root.ID != usage.ComputeArtifactID(input.Content) || input.Root.SizeBytes != int64(len(input.Content)) {
		return usage.ArtifactManifest{}, fmt.Errorf("line artifact content does not match root metadata")
	}
	segments, err := segmentOwnedLines(input.Content, input.Lines, 0)
	if err != nil {
		return usage.ArtifactManifest{}, err
	}
	manifest := usage.ArtifactManifest{RootID: input.Root.ID, StreamID: input.StreamID,
		Generation: input.Generation, ObservationID: input.ObservationID,
		TotalBytes: input.Root.SizeBytes, Segments: segments}
	if err := usage.ValidateArtifactManifest(manifest); err != nil {
		return usage.ArtifactManifest{}, err
	}
	return manifest, nil
}

func segmentOwnedLines(content []byte, lines []usage.ArtifactLineOwnership, logicalStart int64) ([]usage.ArtifactSegment, error) {
	if len(content) == 0 {
		if len(lines) != 0 {
			return nil, fmt.Errorf("empty line artifact has ownership entries")
		}
		return nil, nil
	}
	if err := validateOwnedLines(content, lines, logicalStart); err != nil {
		return nil, err
	}
	segments := make([]usage.ArtifactSegment, 0, len(content)/int(usage.ArtifactSegmentTargetBytes)+1)
	start := 0
	for start < len(lines) {
		end := start + 1
		bytesInChunk := lines[start].ByteLength
		for end < len(lines) && sameLineOwner(lines[start], lines[end]) &&
			bytesInChunk+lines[end].ByteLength <= usage.ArtifactSegmentTargetBytes {
			bytesInChunk += lines[end].ByteLength
			end++
		}
		first := lines[start]
		localStart := first.ByteStart - logicalStart
		chunk := append([]byte{}, content[localStart:localStart+bytesInChunk]...)
		confidence := first.Confidence
		if confidence == "" {
			confidence = usage.OwnershipExact
		}
		segments = append(segments, usage.ArtifactSegment{
			ID: usage.ComputeArtifactID(chunk), StartOffset: first.ByteStart, ByteLength: bytesInChunk,
			SourceStart: first.ByteStart, FirstLine: first.LineIndex, LineCount: int64(end - start),
			OwnerType: first.SubjectType, OwnerID: first.SubjectID, OwnerConfidence: confidence,
			Content: chunk, Lines: append([]usage.ArtifactLineOwnership{}, lines[start:end]...),
		})
		start = end
	}
	return segments, nil
}

func validateOwnedLines(content []byte, lines []usage.ArtifactLineOwnership, logicalStart int64) error {
	nextByte := logicalStart
	var nextLine int64
	if len(lines) > 0 {
		nextLine = lines[0].LineIndex
	}
	for _, line := range lines {
		if line.ByteStart != nextByte || line.ByteLength <= 0 || line.LineIndex != nextLine {
			return fmt.Errorf("line artifact ownership is not contiguous")
		}
		localEnd := line.ByteStart - logicalStart + line.ByteLength
		if localEnd <= 0 || localEnd > int64(len(content)) || content[localEnd-1] != '\n' ||
			(line.ByteStart > logicalStart && content[line.ByteStart-logicalStart-1] != '\n') {
			return fmt.Errorf("line artifact ownership is not line aligned")
		}
		if line.SubjectType != usage.LineSubjectRequest && line.SubjectType != usage.LineSubjectSession {
			return fmt.Errorf("line artifact owner is invalid")
		}
		nextByte += line.ByteLength
		nextLine++
	}
	if nextByte-logicalStart != int64(len(content)) {
		return fmt.Errorf("line artifact ownership does not cover content")
	}
	return nil
}

func sameLineOwner(left, right usage.ArtifactLineOwnership) bool {
	return left.SubjectType == right.SubjectType && left.SubjectID == right.SubjectID &&
		normalizedConfidence(left.Confidence) == normalizedConfidence(right.Confidence)
}

func normalizedConfidence(value string) string {
	if value == "" {
		return usage.OwnershipExact
	}
	return value
}
