package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"regexp"

	"cursor/internal/usage"
)

var artifactIDPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (service *Service) GetArtifact(ctx context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	if !artifactIDPattern.MatchString(query.ID) {
		return usage.ArtifactContent{}, fmt.Errorf("artifact identity is invalid")
	}
	if query.Offset < 0 {
		return usage.ArtifactContent{}, fmt.Errorf("artifact offset must not be negative")
	}
	if query.Limit < 0 {
		return usage.ArtifactContent{}, fmt.Errorf("artifact limit must not be negative")
	}
	limit := query.Limit
	if limit == 0 || limit > service.artifactLimit {
		limit = service.artifactLimit
	}
	if query.Offset > math.MaxInt64-limit {
		return usage.ArtifactContent{}, fmt.Errorf("artifact range overflows")
	}
	return withQuery(service, ctx, "read usage artifact", func(queryContext context.Context) (usage.ArtifactContent, error) {
		return service.readArtifact(queryContext, query.ID, query.Offset, limit)
	})
}

func (service *Service) readArtifact(ctx context.Context, id string, offset, limit int64) (usage.ArtifactContent, error) {
	artifact, reader, err := service.artifacts.Open(ctx, id)
	if err != nil {
		return usage.ArtifactContent{}, err
	}
	defer reader.Close()
	if artifact.ID != "" && artifact.ID != id {
		return usage.ArtifactContent{}, fmt.Errorf("artifact identity mismatch")
	}
	if artifact.SizeBytes < 0 {
		return usage.ArtifactContent{}, fmt.Errorf("artifact size is invalid")
	}
	if offset > artifact.SizeBytes {
		return usage.ArtifactContent{}, fmt.Errorf("artifact offset exceeds size")
	}
	if err := discardOffset(ctx, reader, offset, artifact.SizeBytes); err != nil {
		return usage.ArtifactContent{}, err
	}
	content, extra, err := readBounded(ctx, reader, limit)
	if err != nil {
		return usage.ArtifactContent{}, err
	}
	if artifact.ID == "" {
		artifact.ID = id
	}
	end, err := artifactPageEnd(offset, len(content))
	if err != nil || end > artifact.SizeBytes || (!extra && end != artifact.SizeBytes) || (extra && end >= artifact.SizeBytes) {
		return usage.ArtifactContent{}, fmt.Errorf("artifact metadata does not match content")
	}
	truncated := extra || end < artifact.SizeBytes
	return usage.ArtifactContent{Artifact: artifact, Content: content, Offset: offset, TotalBytes: artifact.SizeBytes, Truncated: truncated}, nil
}

func artifactPageEnd(offset int64, length int) (int64, error) {
	if int64(length) > math.MaxInt64-offset {
		return 0, fmt.Errorf("artifact range overflows")
	}
	return offset + int64(length), nil
}

func discardOffset(ctx context.Context, reader io.Reader, offset, expectedSize int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if seeker, ok := reader.(io.Seeker); ok {
		end, err := seeker.Seek(0, io.SeekEnd)
		if err != nil || end != expectedSize || offset > end {
			return fmt.Errorf("artifact metadata does not match content")
		}
		position, err := seeker.Seek(offset, io.SeekStart)
		if err != nil || position != offset {
			return fmt.Errorf("artifact offset exceeds content")
		}
		return ctx.Err()
	}
	if offset == 0 {
		return nil
	}
	buffer := make([]byte, 32<<10)
	for remaining := offset; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		readSize := int64(len(buffer))
		if remaining < readSize {
			readSize = remaining
		}
		read, err := io.ReadFull(reader, buffer[:readSize])
		remaining -= int64(read)
		if err != nil {
			return fmt.Errorf("artifact offset exceeds content")
		}
	}
	return nil
}

func readBounded(ctx context.Context, reader io.Reader, limit int64) ([]byte, bool, error) {
	content := make([]byte, 0, limit)
	buffer := make([]byte, minInt64(32<<10, limit+1))
	for int64(len(content)) < limit+1 {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		remaining := limit + 1 - int64(len(content))
		readSize := int64(len(buffer))
		if remaining < readSize {
			readSize = remaining
		}
		read, err := reader.Read(buffer[:readSize])
		if read > 0 {
			content = append(content, buffer[:read]...)
		}
		if err == io.EOF {
			return content, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if read == 0 {
			return nil, false, io.ErrNoProgress
		}
	}
	return content[:limit], true, nil
}

func minInt64(left, right int64) int {
	if left < right {
		return int(left)
	}
	return int(right)
}
