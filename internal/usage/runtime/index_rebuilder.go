package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"strconv"

	"cursor/internal/usage/store"
)

const (
	maxIndexedArtifactBytes = int64(1 << 20)
	indexArtifactPageSize   = 128
	maxIndexRebuildAttempts = 3
)

// IndexArtifactRepository lists only text-capable raw artifact metadata.
type IndexArtifactRepository interface {
	ListIndexableArtifactsPage(context.Context, string, int) ([]store.IndexableArtifact, error)
}

// SearchIndexRepository atomically rebuilds only when raw metadata is unchanged.
type SearchIndexRepository interface {
	RebuildSearchIndexIfArtifactDigest(context.Context, [sha256.Size]byte, store.SearchIndexRebuildFunc) (bool, error)
}

// IndexBlobStore opens authenticated raw artifacts by content identity.
type IndexBlobStore interface {
	Open(context.Context, string) (io.ReadCloser, error)
}

// IndexRebuilderConfig wires the production raw-evidence index rebuild.
type IndexRebuilderConfig struct {
	Artifacts IndexArtifactRepository
	Blobs     IndexBlobStore
	Search    SearchIndexRepository
}

// ProductionIndexRebuilder reconstructs fact FTS and extracted raw evidence.
type ProductionIndexRebuilder struct {
	artifacts IndexArtifactRepository
	blobs     IndexBlobStore
	search    SearchIndexRepository
}

func NewIndexRebuilder(config IndexRebuilderConfig) (*ProductionIndexRebuilder, error) {
	if config.Artifacts == nil || config.Blobs == nil || config.Search == nil {
		return nil, errors.New("usage index rebuilder dependencies are required")
	}
	return &ProductionIndexRebuilder{artifacts: config.Artifacts, blobs: config.Blobs, search: config.Search}, nil
}

// RebuildIndex leaves prior FTS intact on extraction errors or changing raw input.
func (rebuilder *ProductionIndexRebuilder) RebuildIndex(ctx context.Context) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	for attempt := 0; attempt < maxIndexRebuildAttempts; attempt++ {
		digest, err := rebuilder.artifactDigest(ctx)
		if err != nil {
			return err
		}
		committed, err := rebuilder.search.RebuildSearchIndexIfArtifactDigest(ctx, digest, rebuilder.streamDocuments)
		if err != nil {
			return err
		}
		if committed {
			return nil
		}
	}
	return errors.New("usage index changed during rebuild")
}

func (rebuilder *ProductionIndexRebuilder) artifactDigest(ctx context.Context) ([sha256.Size]byte, error) {
	digest := sha256.New()
	for afterID := ""; ; {
		artifacts, err := rebuilder.artifacts.ListIndexableArtifactsPage(ctx, afterID, indexArtifactPageSize)
		if err != nil {
			return [sha256.Size]byte{}, err
		}
		for _, artifact := range artifacts {
			writeIndexableArtifact(digest, artifact)
		}
		if len(artifacts) < indexArtifactPageSize {
			var result [sha256.Size]byte
			copy(result[:], digest.Sum(nil))
			return result, nil
		}
		afterID = artifacts[len(artifacts)-1].ID
	}
}

func (rebuilder *ProductionIndexRebuilder) streamDocuments(ctx context.Context, writer store.SearchDocumentAppender) error {
	for afterID := ""; ; {
		artifacts, err := rebuilder.artifacts.ListIndexableArtifactsPage(ctx, afterID, indexArtifactPageSize)
		if err != nil {
			return err
		}
		for _, artifact := range artifacts {
			if err := rebuilder.indexArtifact(ctx, writer, artifact); err != nil {
				return err
			}
		}
		if len(artifacts) < indexArtifactPageSize {
			return nil
		}
		afterID = artifacts[len(artifacts)-1].ID
	}
}

func (rebuilder *ProductionIndexRebuilder) indexArtifact(ctx context.Context, writer store.SearchDocumentAppender, artifact store.IndexableArtifact) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	if !indexableArtifact(artifact) {
		return nil
	}
	content, err := rebuilder.readArtifact(ctx, artifact.ID)
	if err != nil {
		return fmt.Errorf("read usage index artifact: %w", err)
	}
	fields, err := extractIndexFields(artifact.MediaType, content)
	if err != nil {
		return fmt.Errorf("extract usage index artifact: %w", err)
	}
	documents := newIndexedDocuments()
	if err := documents.add(artifact, fields); err != nil {
		return err
	}
	return writer.Append(ctx, documents.list())
}

func writeIndexableArtifact(writer hash.Hash, artifact store.IndexableArtifact) {
	for _, value := range []string{artifact.ID, artifact.MediaType, strconv.FormatInt(artifact.SizeBytes, 10), artifact.EntityType, artifact.EntityID} {
		_, _ = fmt.Fprintf(writer, "%d:%s", len(value), value)
	}
}

func (rebuilder *ProductionIndexRebuilder) readArtifact(ctx context.Context, id string) (_ []byte, result error) {
	reader, err := rebuilder.blobs.Open(ctx, id)
	if err != nil {
		return nil, err
	}
	if reader == nil {
		return nil, errors.New("usage index artifact reader is unavailable")
	}
	defer func() { result = errors.Join(result, reader.Close()) }()
	content, err := io.ReadAll(io.LimitReader(contextLimitedReader{ctx: ctx, reader: reader}, maxIndexedArtifactBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > maxIndexedArtifactBytes {
		return nil, fmt.Errorf("usage index artifact exceeds size limit")
	}
	return content, contextError(ctx)
}

type contextLimitedReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextLimitedReader) Read(buffer []byte) (int, error) {
	if err := contextError(reader.ctx); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

func indexableArtifact(artifact store.IndexableArtifact) bool {
	return artifact.ID != "" && artifact.EntityType != "" && artifact.EntityID != "" &&
		artifact.SizeBytes >= 0 && artifact.SizeBytes <= maxIndexedArtifactBytes && isIndexableMediaType(artifact.MediaType)
}

var _ IndexRebuilder = (*ProductionIndexRebuilder)(nil)
var _ IndexArtifactRepository = (*store.Store)(nil)
var _ SearchIndexRepository = (*store.Store)(nil)
var _ IndexBlobStore = (store.BlobStore)(nil)
