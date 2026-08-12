package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	ArtifactManifestVersion    = 1
	ArtifactSegmentTargetBytes = int64(1 << 20)
	ArtifactLineMaxBytes       = int64(8 << 20)

	LineSubjectRequest = "request"
	LineSubjectSession = "session"
	LineSubjectAttempt = "attempt"
	LineSubjectEvent   = "event"

	OwnershipExact        = "exact"
	OwnershipInferred     = "inferred"
	OwnershipConservative = "conservative"
)

// ArtifactManifest maps a logical artifact onto ordered, line-aligned CAS chunks.
// ReusePrefix copies line ownership from the same prefix of PreviousRootID.
type ArtifactManifest struct {
	RootID         string            `json:"rootId"`
	StreamID       string            `json:"streamId"`
	Generation     uint64            `json:"generation"`
	ObservationID  string            `json:"observationId"`
	PreviousRootID string            `json:"previousRootId,omitempty"`
	ReusePrefix    int               `json:"reusePrefix,omitempty"`
	TotalBytes     int64             `json:"totalBytes"`
	Segments       []ArtifactSegment `json:"segments,omitempty"`
}

// ArtifactSegment is one physical CAS chunk in a logical artifact.
type ArtifactSegment struct {
	ID              string                  `json:"id"`
	StartOffset     int64                   `json:"startOffset"`
	ByteLength      int64                   `json:"byteLength"`
	SourceStart     int64                   `json:"sourceStart"`
	FirstLine       int64                   `json:"firstLine"`
	LineCount       int64                   `json:"lineCount"`
	OwnerType       string                  `json:"ownerType"`
	OwnerID         string                  `json:"ownerId"`
	OwnerConfidence string                  `json:"ownerConfidence,omitempty"`
	Content         []byte                  `json:"-"`
	Lines           []ArtifactLineOwnership `json:"-"`
}

// ArtifactLineOwnership maps one complete JSONL line to a normalized subject.
type ArtifactLineOwnership struct {
	ByteStart   int64  `json:"byteStart"`
	ByteLength  int64  `json:"byteLength"`
	LineIndex   int64  `json:"lineIndex"`
	SubjectType string `json:"subjectType"`
	SubjectID   string `json:"subjectId"`
	Confidence  string `json:"confidence,omitempty"`
}

// ArtifactAppendRequest identifies the active segmented stream to extend.
type ArtifactAppendRequest struct {
	PreviousRootID string `json:"previousRootId"`
	StreamID       string `json:"streamId"`
	Generation     uint64 `json:"generation"`
	ObservationID  string `json:"observationId"`
}

// ArtifactAppendSeed contains reusable metadata and at most one bounded tail.
type ArtifactAppendSeed struct {
	PreviousRootID string                  `json:"previousRootId"`
	PreviousBytes  int64                   `json:"previousBytes"`
	Reusable       []ArtifactSegment       `json:"reusable,omitempty"`
	TailContent    []byte                  `json:"-"`
	TailLines      []ArtifactLineOwnership `json:"-"`
}

func validateArtifactManifests(batch IngestBatch) error {
	artifacts := make(map[string]Artifact, len(batch.Artifacts))
	for _, artifact := range batch.Artifacts {
		artifacts[artifact.ID] = artifact
	}
	seen := make(map[string]struct{}, len(batch.ArtifactManifests))
	observations := make(map[string]string, len(batch.Observations))
	for _, observation := range batch.Observations {
		observations[observation.ID] = observation.ArtifactID
	}
	for _, manifest := range batch.ArtifactManifests {
		if _, duplicate := seen[manifest.RootID]; duplicate {
			return fmt.Errorf("artifact manifest root %s is duplicated", manifest.RootID)
		}
		seen[manifest.RootID] = struct{}{}
		root, exists := artifacts[manifest.RootID]
		if !exists || root.Content != nil || root.SizeBytes != manifest.TotalBytes {
			return fmt.Errorf("artifact manifest root %s requires matching metadata without inline content", manifest.RootID)
		}
		if observations[manifest.ObservationID] != manifest.RootID {
			return fmt.Errorf("artifact manifest root %s requires stable observation activation", manifest.RootID)
		}
		if err := ValidateArtifactManifest(manifest); err != nil {
			return err
		}
	}
	return nil
}

// ValidateArtifactManifest checks immutable identity, contiguous ranges, and line ownership bounds.
func ValidateArtifactManifest(manifest ArtifactManifest) error {
	if err := validateManifestIdentity(manifest); err != nil {
		return err
	}
	if err := validateManifestReuse(manifest); err != nil {
		return err
	}
	digest, complete, err := validateManifestSegments(manifest)
	if err != nil {
		return err
	}
	if complete && digest != manifest.RootID {
		return fmt.Errorf("artifact manifest content does not match root identity")
	}
	return nil
}

func validateManifestIdentity(manifest ArtifactManifest) error {
	if !isArtifactID(manifest.RootID) || manifest.TotalBytes < 0 {
		return fmt.Errorf("artifact manifest requires SHA-256 root and non-negative size")
	}
	if !validRawStreamID(manifest.StreamID) || manifest.Generation == 0 || manifest.ObservationID == "" {
		return fmt.Errorf("artifact manifest requires stream, generation, and observation")
	}
	return nil
}

func validateManifestSegments(manifest ArtifactManifest) (string, bool, error) {
	offset, sourceEnd, nextLine, complete := int64(0), int64(0), int64(0), true
	digest := sha256.New()
	for ordinal, segment := range manifest.Segments {
		if err := validateArtifactSegment(segment, offset); err != nil {
			return "", false, fmt.Errorf("artifact manifest segment %d: %w", ordinal, err)
		}
		if segment.SourceStart < sourceEnd || segment.FirstLine != nextLine {
			return "", false, fmt.Errorf("artifact manifest segment %d source or line range is not ordered", ordinal)
		}
		offset += segment.ByteLength
		sourceEnd = segment.SourceStart + segment.ByteLength
		nextLine += segment.LineCount
		if segment.Content == nil {
			complete = false
		} else {
			_, _ = digest.Write(segment.Content)
		}
	}
	if offset != manifest.TotalBytes || (manifest.TotalBytes > 0 && len(manifest.Segments) == 0) {
		return "", false, fmt.Errorf("artifact manifest ranges do not cover total bytes")
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), complete, nil
}

func validateManifestReuse(manifest ArtifactManifest) error {
	if manifest.ReusePrefix < 0 || manifest.ReusePrefix > len(manifest.Segments) {
		return fmt.Errorf("artifact manifest reuse prefix is invalid")
	}
	if manifest.PreviousRootID != "" && (!isArtifactID(manifest.PreviousRootID) || manifest.PreviousRootID == manifest.RootID) {
		return fmt.Errorf("artifact manifest reuse source is invalid")
	}
	if manifest.ReusePrefix > 0 && manifest.PreviousRootID == "" {
		return fmt.Errorf("artifact manifest reused segments require previous root")
	}
	return nil
}

func validateArtifactSegment(segment ArtifactSegment, offset int64) error {
	if err := validateArtifactSegmentIdentity(segment, offset); err != nil {
		return err
	}
	if !validChunkOwner(segment.OwnerType, segment.OwnerID) || !validOwnershipConfidence(segment.OwnerConfidence) {
		return fmt.Errorf("segment owner is invalid")
	}
	if err := validateArtifactSegmentContent(segment); err != nil {
		return err
	}
	for index, owner := range segment.Lines {
		if err := validateLineOwnership(segment, owner); err != nil {
			return err
		}
		if !lineMatchesSegment(segment, owner, index) {
			return fmt.Errorf("segment crosses line owner")
		}
	}
	return nil
}

func validateArtifactSegmentIdentity(segment ArtifactSegment, offset int64) error {
	if !isArtifactID(segment.ID) || segment.StartOffset != offset {
		return fmt.Errorf("segment requires SHA-256 identity and contiguous positive range")
	}
	if segment.ByteLength <= 0 || segment.ByteLength > ArtifactLineMaxBytes {
		return fmt.Errorf("segment requires SHA-256 identity and contiguous positive range")
	}
	if segment.SourceStart < 0 || segment.FirstLine < 0 || segment.LineCount <= 0 {
		return fmt.Errorf("segment requires SHA-256 identity and contiguous positive range")
	}
	return nil
}

func validateArtifactSegmentContent(segment ArtifactSegment) error {
	if segment.Content == nil {
		return nil
	}
	if int64(len(segment.Content)) != segment.ByteLength || ComputeArtifactID(segment.Content) != segment.ID {
		return fmt.Errorf("segment content does not match identity or size")
	}
	if segment.Content[len(segment.Content)-1] != '\n' || int64(len(segment.Lines)) != segment.LineCount {
		return fmt.Errorf("segment must contain complete owned lines")
	}
	return nil
}

func lineMatchesSegment(segment ArtifactSegment, owner ArtifactLineOwnership, index int) bool {
	return owner.LineIndex == segment.FirstLine+int64(index) && owner.SubjectType == segment.OwnerType &&
		owner.SubjectID == segment.OwnerID
}

func validateLineOwnership(segment ArtifactSegment, owner ArtifactLineOwnership) error {
	end := owner.ByteStart + owner.ByteLength
	segmentEnd := segment.StartOffset + segment.ByteLength
	if owner.ByteStart < segment.StartOffset || owner.ByteLength <= 0 || end < owner.ByteStart || end > segmentEnd {
		return fmt.Errorf("line ownership range escapes segment")
	}
	if !validLineSubject(owner.SubjectType) || owner.SubjectID == "" || !validOwnershipConfidence(owner.Confidence) {
		return fmt.Errorf("line ownership subject is invalid")
	}
	if segment.Content != nil && !isCompleteLineRange(segment, owner.ByteStart, owner.ByteLength) {
		return fmt.Errorf("line ownership range is not one complete line")
	}
	return nil
}

func isCompleteLineRange(segment ArtifactSegment, start, length int64) bool {
	localStart, localEnd := start-segment.StartOffset, start-segment.StartOffset+length
	if localStart > 0 && segment.Content[localStart-1] != '\n' {
		return false
	}
	return localEnd > localStart && segment.Content[localEnd-1] == '\n'
}

func validLineSubject(value string) bool {
	return value == LineSubjectRequest || value == LineSubjectSession
}

func validChunkOwner(kind, id string) bool { return validLineSubject(kind) && id != "" }

func validRawStreamID(value string) bool {
	return value != "" && len(value) <= 512
}

func validOwnershipConfidence(value string) bool {
	return value == "" || value == OwnershipExact || value == OwnershipInferred || value == OwnershipConservative
}
