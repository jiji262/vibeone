package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"cursor/internal/usage"
)

type artifactBlobOpener interface {
	Open(context.Context, string) (io.ReadCloser, error)
}

// ArtifactSegments returns physical ranges, or one virtual range for a legacy singleton.
func (store *Store) ArtifactSegments(ctx context.Context, rootID string) ([]usage.ArtifactSegment, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT chunk_id,start_offset,byte_length,source_start,
		first_line,line_count,owner_type,owner_id,owner_confidence FROM raw_chunks
		WHERE root_id=? ORDER BY ordinal`, rootID)
	if err != nil {
		return nil, fmt.Errorf("list usage artifact chunks: %w", err)
	}
	segments := make([]usage.ArtifactSegment, 0)
	for rows.Next() {
		var item usage.ArtifactSegment
		if err := rows.Scan(&item.ID, &item.StartOffset, &item.ByteLength, &item.SourceStart,
			&item.FirstLine, &item.LineCount, &item.OwnerType, &item.OwnerID, &item.OwnerConfidence); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan usage artifact chunk: %w", err)
		}
		segments = append(segments, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if len(segments) > 0 {
		return segments, nil
	}
	metadata, err := store.GetArtifactMetadata(ctx, rootID)
	if err != nil {
		return nil, err
	}
	if metadata.SizeBytes == 0 {
		return nil, nil
	}
	return []usage.ArtifactSegment{{ID: rootID, ByteLength: metadata.SizeBytes}}, nil
}

// SegmentOwners returns owner-aligned byte ranges for one physical chunk.
func (store *Store) SegmentOwners(ctx context.Context, rootID, chunkID string) ([]usage.ArtifactLineOwnership, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT start_offset,byte_length,first_line,owner_type,owner_id,owner_confidence
		FROM raw_chunks WHERE root_id=? AND chunk_id=? ORDER BY ordinal`, rootID, chunkID)
	if err != nil {
		return nil, fmt.Errorf("list usage chunk owners: %w", err)
	}
	defer rows.Close()
	owners := make([]usage.ArtifactLineOwnership, 0)
	for rows.Next() {
		var item usage.ArtifactLineOwnership
		if err := rows.Scan(&item.ByteStart, &item.ByteLength, &item.LineIndex,
			&item.SubjectType, &item.SubjectID, &item.Confidence); err != nil {
			return nil, err
		}
		owners = append(owners, item)
	}
	return owners, rows.Err()
}

// OpenArtifact streams a logical artifact across its ordered physical chunks.
func (store *Store) OpenArtifact(ctx context.Context, rootID string) (io.ReadCloser, error) {
	segments, err := store.ArtifactSegments(ctx, rootID)
	if err != nil {
		return nil, err
	}
	parts := artifactParts(segments, 0, -1)
	return newArtifactChain(ctx, store.blobOpener(), parts, rootID), nil
}

// OpenArtifactRange streams exactly length logical bytes across chunk boundaries.
func (store *Store) OpenArtifactRange(ctx context.Context, rootID string, offset, length int64) (io.ReadCloser, error) {
	metadata, err := store.GetArtifactMetadata(ctx, rootID)
	if err != nil {
		return nil, err
	}
	if offset < 0 || length < 0 || offset > metadata.SizeBytes || length > metadata.SizeBytes-offset {
		return nil, fmt.Errorf("usage artifact range is invalid")
	}
	segments, err := store.ArtifactSegments(ctx, rootID)
	if err != nil {
		return nil, err
	}
	return newArtifactChain(ctx, store.blobOpener(), artifactParts(segments, offset, length), ""), nil
}

// OpenArtifactSegment streams one physical chunk selected by root ordinal.
func (store *Store) OpenArtifactSegment(ctx context.Context, rootID string, ordinal int) (io.ReadCloser, error) {
	segments, err := store.ArtifactSegments(ctx, rootID)
	if err != nil {
		return nil, err
	}
	if ordinal < 0 || ordinal >= len(segments) {
		return nil, fmt.Errorf("usage artifact segment ordinal is invalid")
	}
	return store.blobOpener().Open(ctx, segments[ordinal].ID)
}

func (store *Store) blobOpener() artifactBlobOpener {
	if blobs, ok := store.publisher.(artifactBlobOpener); ok {
		return blobs
	}
	return NewBlobStore()
}

type artifactPart struct {
	id             string
	offset, length int64
}

func artifactParts(segments []usage.ArtifactSegment, offset, length int64) []artifactPart {
	end := int64(^uint64(0) >> 1)
	if length >= 0 {
		end = offset + length
	}
	parts := make([]artifactPart, 0, len(segments))
	for _, segment := range segments {
		segmentEnd := segment.StartOffset + segment.ByteLength
		start, stop := max64(offset, segment.StartOffset), min64(end, segmentEnd)
		if start < stop {
			parts = append(parts, artifactPart{segment.ID, start - segment.StartOffset, stop - start})
		}
	}
	return parts
}

type artifactChain struct {
	ctx       context.Context
	blobs     artifactBlobOpener
	parts     []artifactPart
	index     int
	current   io.ReadCloser
	remaining int64
	digest    hashWriter
	expected  string
	verified  bool
}

type hashWriter interface {
	Write([]byte) (int, error)
	Sum([]byte) []byte
}

func newArtifactChain(ctx context.Context, blobs artifactBlobOpener, parts []artifactPart, expected string) io.ReadCloser {
	return &artifactChain{ctx: ctx, blobs: blobs, parts: parts, digest: sha256.New(), expected: expected}
}

func (reader *artifactChain) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	for {
		if reader.current == nil {
			if reader.index == len(reader.parts) {
				return 0, reader.verify()
			}
			if err := reader.openCurrent(); err != nil {
				return 0, err
			}
		}
		if reader.remaining == 0 {
			if err := reader.closeCurrent(); err != nil {
				return 0, err
			}
			continue
		}
		if int64(len(buffer)) > reader.remaining {
			buffer = buffer[:reader.remaining]
		}
		n, err := reader.current.Read(buffer)
		if n > 0 {
			reader.remaining -= int64(n)
			_, _ = reader.digest.Write(buffer[:n])
			return n, nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		return 0, io.ErrUnexpectedEOF
	}
}

func (reader *artifactChain) openCurrent() error {
	part := reader.parts[reader.index]
	current, err := reader.blobs.Open(reader.ctx, part.id)
	if err != nil {
		return err
	}
	if part.offset > 0 {
		seeker, ok := current.(io.Seeker)
		if !ok {
			_ = current.Close()
			return fmt.Errorf("usage artifact chunk does not support ranges")
		}
		if _, err := seeker.Seek(part.offset, io.SeekStart); err != nil {
			_ = current.Close()
			return err
		}
	}
	reader.current, reader.remaining = current, part.length
	return nil
}

func (reader *artifactChain) closeCurrent() error {
	err := reader.current.Close()
	reader.current, reader.index = nil, reader.index+1
	return err
}

func (reader *artifactChain) verify() error {
	if reader.verified {
		return io.EOF
	}
	reader.verified = true
	if reader.expected != "" && "sha256:"+hex.EncodeToString(reader.digest.Sum(nil)) != reader.expected {
		return fmt.Errorf("usage artifact manifest checksum mismatch")
	}
	return io.EOF
}

func (reader *artifactChain) Close() error {
	if reader.current != nil {
		return reader.current.Close()
	}
	return nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
