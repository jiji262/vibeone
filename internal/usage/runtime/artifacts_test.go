package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func TestArtifactReaderLoadsMetadataBeforeAuthenticatedBlob(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	metadata := &artifactMetadataStub{artifact: usage.Artifact{
		ID: id, SizeBytes: 3, CapturedAt: time.Now().UTC(), Content: []byte("must-not-escape"),
	}}
	blobs := &blobStoreStub{content: "raw"}
	reader, err := NewArtifactReader(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	artifact, content, err := reader.Open(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer content.Close()
	got, _ := io.ReadAll(content)
	if string(got) != "raw" || artifact.ID != id || artifact.Content != nil {
		t.Fatalf("artifact=%#v content=%q", artifact, got)
	}
	if metadata.calls != 1 || blobs.calls != 1 {
		t.Fatalf("metadata calls=%d blob calls=%d", metadata.calls, blobs.calls)
	}
}

func TestArtifactReaderDoesNotOpenBlobWhenMetadataFails(t *testing.T) {
	sentinel := errors.New("metadata failed")
	metadata := &artifactMetadataStub{err: sentinel}
	blobs := &blobStoreStub{}
	reader, _ := NewArtifactReader(metadata, blobs)
	_, _, err := reader.Open(context.Background(), "sha256:"+strings.Repeat("b", 64))
	if !errors.Is(err, sentinel) || blobs.calls != 0 {
		t.Fatalf("Open() error=%v blob calls=%d", err, blobs.calls)
	}
}

func TestArtifactReaderRejectsMismatchedMetadataAndCancellation(t *testing.T) {
	wanted := "sha256:" + strings.Repeat("c", 64)
	metadata := &artifactMetadataStub{artifact: usage.Artifact{ID: "sha256:" + strings.Repeat("d", 64)}}
	blobs := &blobStoreStub{}
	reader, _ := NewArtifactReader(metadata, blobs)
	_, _, err := reader.Open(context.Background(), wanted)
	if err == nil || blobs.calls != 0 {
		t.Fatalf("mismatched Open() error=%v blob calls=%d", err, blobs.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = reader.Open(ctx, wanted)
	if !errors.Is(err, context.Canceled) || metadata.calls != 1 {
		t.Fatalf("canceled Open() error=%v metadata calls=%d", err, metadata.calls)
	}
}

func TestArtifactReaderRejectsMissingDependencies(t *testing.T) {
	if _, err := NewArtifactReader(nil, &blobStoreStub{}); err == nil {
		t.Fatal("NewArtifactReader(nil, blobs) succeeded")
	}
	if _, err := NewArtifactReader(&artifactMetadataStub{}, nil); err == nil {
		t.Fatal("NewArtifactReader(metadata, nil) succeeded")
	}
}

func TestEvidenceStoreWritesDeterministicEnvelopeWithExactBody(t *testing.T) {
	blobs := &blobStoreStub{}
	writer, err := NewEvidenceStore(blobs)
	if err != nil {
		t.Fatal(err)
	}
	evidence := realtime.Evidence{
		EnvelopeID: "env-1", SourceID: usage.SourceRelay, CapturedAt: time.Now().UTC(),
		CanonicalHeaders: []byte(`[{"name":"authorization","values":["Bearer secret"]}]`),
		Body:             []byte{0, 1, 2, 255},
	}
	artifact, err := writer.PutEvidence(context.Background(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.ID != usage.ComputeArtifactID(blobs.puts[0]) || artifact.SizeBytes != int64(len(blobs.puts[0])) {
		t.Fatalf("artifact = %#v", artifact)
	}
	if artifact.MediaType != realtime.EvidenceMediaType || artifact.SourceID != usage.SourceRelay {
		t.Fatalf("artifact metadata = %#v", artifact)
	}
	decoded, err := realtime.DecodeEvidence(blobs.puts[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.CanonicalHeaders, evidence.CanonicalHeaders) || !bytes.Equal(decoded.Body, evidence.Body) {
		t.Fatalf("decoded evidence = %#v", decoded)
	}
	_, err = writer.PutEvidence(context.Background(), evidence)
	if err != nil || !bytes.Equal(blobs.puts[0], blobs.puts[1]) {
		t.Fatal("evidence envelope is not deterministic")
	}
}

func TestEvidenceStoreRejectsNilAndCancellation(t *testing.T) {
	if _, err := NewEvidenceStore(nil); err == nil {
		t.Fatal("NewEvidenceStore(nil) succeeded")
	}
	blobs := &blobStoreStub{}
	writer, _ := NewEvidenceStore(blobs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := writer.PutEvidence(ctx, realtime.Evidence{Body: []byte("raw")})
	if !errors.Is(err, context.Canceled) || len(blobs.puts) != 0 {
		t.Fatalf("PutEvidence() error=%v puts=%d", err, len(blobs.puts))
	}
}

func TestEvidenceStorePropagatesPublisherFailure(t *testing.T) {
	sentinel := errors.New("CAS unavailable")
	writer, err := NewEvidenceStore(&blobStoreStub{err: sentinel})
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.PutEvidence(context.Background(), realtime.Evidence{Body: []byte("raw")})
	if !errors.Is(err, sentinel) {
		t.Fatalf("PutEvidence() error = %v", err)
	}
}

type artifactMetadataStub struct {
	artifact usage.Artifact
	err      error
	calls    int
}

func (stub *artifactMetadataStub) GetArtifactMetadata(context.Context, string) (usage.Artifact, error) {
	stub.calls++
	return stub.artifact, stub.err
}

type blobStoreStub struct {
	content string
	err     error
	calls   int
	puts    [][]byte
}

func (stub *blobStoreStub) Open(context.Context, string) (io.ReadCloser, error) {
	stub.calls++
	if stub.err != nil {
		return nil, stub.err
	}
	return io.NopCloser(strings.NewReader(stub.content)), nil
}

func (stub *blobStoreStub) Put(_ context.Context, reader io.Reader) (usage.Artifact, error) {
	if stub.err != nil {
		return usage.Artifact{}, stub.err
	}
	content, err := io.ReadAll(reader)
	if err != nil {
		return usage.Artifact{}, err
	}
	stub.puts = append(stub.puts, append([]byte(nil), content...))
	return usage.Artifact{ID: usage.ComputeArtifactID(content), SizeBytes: int64(len(content))}, nil
}
