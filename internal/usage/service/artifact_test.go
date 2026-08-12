package service

import (
	"bytes"
	"context"
	"io"
	"math"
	"testing"

	"cursor/internal/usage"
)

type trackingReadSeekCloser struct {
	*bytes.Reader
	seeks int
}

func (reader *trackingReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	reader.seeks++
	return reader.Reader.Seek(offset, whence)
}

func (*trackingReadSeekCloser) Close() error { return nil }

type cancelingReadCloser struct {
	reader *bytes.Reader
	cancel context.CancelFunc
}

func (reader *cancelingReadCloser) Read(content []byte) (int, error) {
	read, err := reader.reader.Read(content)
	if read > 0 {
		reader.cancel()
	}
	return read, err
}

func (*cancelingReadCloser) Close() error { return nil }

type artifactReaderFunc func(context.Context, string) (usage.Artifact, io.ReadCloser, error)

func (open artifactReaderFunc) Open(ctx context.Context, id string) (usage.Artifact, io.ReadCloser, error) {
	return open(ctx, id)
}

func TestArtifactReadIsOffsetAwareHardCappedAndTruncated(t *testing.T) {
	config := testServiceConfig()
	content := []byte("0123456789")
	config.ArtifactReader = fakeArtifactReader{
		artifact: usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content))},
		content:  content,
	}
	config.ArtifactReadLimit = 4
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: usage.ComputeArtifactID(content), Offset: 3, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Content) != "3456" || result.Offset != 3 || result.TotalBytes != 10 || !result.Truncated {
		t.Fatalf("artifact result = %#v", result)
	}
}

func TestArtifactQueryRejectsOverflowAndReturnsEOFPage(t *testing.T) {
	content := []byte("0123456789")
	config := testServiceConfig()
	config.ArtifactReader = fakeArtifactReader{artifact: usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content))}, content: content}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	query := usage.ArtifactQuery{ID: usage.ComputeArtifactID(content), Offset: int64(len(content)), Limit: 1}
	page, err := service.GetArtifact(context.Background(), query)
	if err != nil || len(page.Content) != 0 || page.Truncated || page.Offset != query.Offset || page.TotalBytes != int64(len(content)) {
		t.Fatalf("EOF page = %#v, err=%v", page, err)
	}
	if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: query.ID, Offset: math.MaxInt64, Limit: 1}); err == nil {
		t.Fatal("expected overflow-safe offset rejection")
	}
}

func TestArtifactReadStopsWhenPageContextIsCanceled(t *testing.T) {
	content := bytes.Repeat([]byte("page"), 16<<10)
	ctx, cancel := context.WithCancel(context.Background())
	config := testServiceConfig()
	config.ArtifactReader = artifactReaderFunc(func(context.Context, string) (usage.Artifact, io.ReadCloser, error) {
		return usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content))}, &cancelingReadCloser{reader: bytes.NewReader(content), cancel: cancel}, nil
	})
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.GetArtifact(ctx, usage.ArtifactQuery{ID: usage.ComputeArtifactID(content), Limit: int64(len(content))})
	if err == nil || ctx.Err() == nil {
		t.Fatalf("canceled read error = %v context=%v", err, ctx.Err())
	}
}

func TestArtifactRejectsUnsafeIdentityAndNegativeOffset(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: "../../secret"}); err == nil {
		t.Fatal("expected unsafe identity rejection")
	}
	if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Offset: -1, Limit: 2}); err == nil {
		t.Fatal("expected negative offset rejection")
	}
	if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Limit: -1}); err == nil {
		t.Fatal("expected negative limit rejection")
	}
}

func TestArtifactRangeSeeksWhenVerifiedReaderSupportsIt(t *testing.T) {
	content := []byte("0123456789")
	reader := &trackingReadSeekCloser{Reader: bytes.NewReader(content)}
	config := testServiceConfig()
	config.ArtifactReader = artifactReaderFunc(func(context.Context, string) (usage.Artifact, io.ReadCloser, error) {
		return usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content))}, reader, nil
	})
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: usage.ComputeArtifactID(content), Offset: 4, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if reader.seeks != 2 || string(result.Content) != "456" {
		t.Fatalf("seeks=%d content=%q", reader.seeks, result.Content)
	}
}

func TestArtifactSeekRejectsBeyondEOFAndMetadataMismatch(t *testing.T) {
	content := []byte("0123456789")
	for _, test := range []struct {
		name, id     string
		size, offset int64
	}{
		{name: "beyond eof", id: usage.ComputeArtifactID(content), size: 20, offset: 15},
		{name: "metadata mismatch", id: usage.ComputeArtifactID(content), size: 9, offset: 2},
		{name: "negative metadata", id: usage.ComputeArtifactID(content), size: -1, offset: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := &trackingReadSeekCloser{Reader: bytes.NewReader(content)}
			config := testServiceConfig()
			config.ArtifactReader = artifactReaderFunc(func(context.Context, string) (usage.Artifact, io.ReadCloser, error) {
				return usage.Artifact{ID: test.id, SizeBytes: test.size}, reader, nil
			})
			service, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: test.id, Offset: test.offset, Limit: 2}); err == nil {
				t.Fatal("expected corrupt artifact rejection")
			}
		})
	}
}

func TestArtifactReadRejectsMetadataShorterThanNonSeekerContent(t *testing.T) {
	content := []byte("0123456789")
	config := testServiceConfig()
	config.ArtifactReadLimit = int64(len(content))
	config.ArtifactReader = artifactReaderFunc(func(context.Context, string) (usage.Artifact, io.ReadCloser, error) {
		return usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content) - 1)}, io.NopCloser(bytes.NewBuffer(content)), nil
	})
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetArtifact(context.Background(), usage.ArtifactQuery{ID: usage.ComputeArtifactID(content)}); err == nil {
		t.Fatal("expected non-seeker metadata mismatch")
	}
}
