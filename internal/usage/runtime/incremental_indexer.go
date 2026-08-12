package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"

	"cursor/internal/usage/store"
)

// IncrementalSearchRepository owns the durable origin queue and FTS commit.
type IncrementalSearchRepository interface {
	ListPendingSearchIndexJobs(context.Context, store.SearchIndexJobQuery) ([]store.SearchIndexJob, error)
	CompleteSearchIndexJobStream(context.Context, store.SearchIndexJob, store.SearchIndexExtractFunc) (bool, error)
	FailSearchIndexJob(context.Context, store.SearchIndexJob, error) error
}

// IncrementalArtifactReader opens one logical artifact byte range.
type IncrementalArtifactReader interface {
	OpenArtifactRange(context.Context, string, int64, int64) (io.ReadCloser, error)
}

// IncrementalIndexer drains only durable, owner-aligned search work.
type IncrementalIndexer struct {
	repository IncrementalSearchRepository
	artifacts  IncrementalArtifactReader
}

func NewIncrementalIndexer(repository IncrementalSearchRepository, artifacts IncrementalArtifactReader) (*IncrementalIndexer, error) {
	if repository == nil || artifacts == nil {
		return nil, errors.New("usage incremental indexer dependencies are required")
	}
	return &IncrementalIndexer{repository: repository, artifacts: artifacts}, nil
}

// IndexArtifacts makes the current ingest batch searchable without a rebuild.
func (indexer *IncrementalIndexer) IndexArtifacts(ctx context.Context, artifactIDs []string) error {
	ids := uniqueIncrementalArtifactIDs(artifactIDs)
	for len(ids) > 0 {
		count := min(len(ids), maxIncrementalArtifactFilter)
		if err := indexer.drain(ctx, ids[:count]); err != nil {
			return err
		}
		ids = ids[count:]
	}
	return nil
}

// DrainPending resumes jobs left by a failed or interrupted process.
func (indexer *IncrementalIndexer) DrainPending(ctx context.Context) error {
	return indexer.drain(ctx, nil)
}

const maxIncrementalArtifactFilter = 128

func (indexer *IncrementalIndexer) drain(ctx context.Context, artifactIDs []string) error {
	for {
		jobs, err := indexer.repository.ListPendingSearchIndexJobs(ctx,
			store.SearchIndexJobQuery{ArtifactIDs: artifactIDs, Limit: maxIncrementalArtifactFilter})
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			return nil
		}
		var failures error
		for _, job := range jobs {
			if err := indexer.indexJob(ctx, job); err != nil {
				failures = errors.Join(failures, err)
			}
		}
		if failures != nil {
			return failures
		}
	}
}

func (indexer *IncrementalIndexer) indexJob(ctx context.Context, job store.SearchIndexJob) error {
	if job.EndOffset < job.StartOffset {
		return indexer.failJob(ctx, job, errors.New("usage search index range is invalid"))
	}
	committed, err := indexer.repository.CompleteSearchIndexJobStream(ctx, job,
		func(ctx context.Context, appender store.SearchIndexDocumentAppender) error {
			return indexer.extractJob(ctx, job, appender)
		})
	if err != nil {
		return indexer.failJob(ctx, job, err)
	}
	if !committed {
		return nil
	}
	return nil
}

func (indexer *IncrementalIndexer) extractJob(ctx context.Context, job store.SearchIndexJob, appender store.SearchIndexDocumentAppender) (result error) {
	reader, err := indexer.artifacts.OpenArtifactRange(ctx, job.ArtifactID,
		job.StartOffset, job.EndOffset-job.StartOffset)
	if err != nil {
		return err
	}
	if reader == nil {
		return errors.New("usage incremental artifact reader is unavailable")
	}
	defer func() { result = errors.Join(result, reader.Close()) }()
	return streamIncrementalDocuments(ctx, job.MediaType, reader,
		func(document store.SearchIndexDocument) error { return appender.Append(ctx, document) })
}

func (indexer *IncrementalIndexer) failJob(ctx context.Context, job store.SearchIndexJob, cause error) error {
	if err := indexer.repository.FailSearchIndexJob(ctx, job, cause); err != nil {
		return errors.Join(cause, fmt.Errorf("persist usage search index failure: %w", err))
	}
	return cause
}

func uniqueIncrementalArtifactIDs(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

var _ IncrementalSearchRepository = (*store.Store)(nil)
var _ IncrementalArtifactReader = (*store.Store)(nil)
