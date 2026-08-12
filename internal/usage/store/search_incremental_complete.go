package store

import (
	"context"
	"database/sql"
	"fmt"
)

// SearchIndexDocumentAppender writes one bounded origin part.
type SearchIndexDocumentAppender interface {
	Append(context.Context, SearchIndexDocument) error
}

// SearchIndexExtractFunc streams a bounded-memory origin extraction.
type SearchIndexExtractFunc func(context.Context, SearchIndexDocumentAppender) error

// CompleteSearchIndexJob replaces one origin from an in-memory bounded batch.
func (store *Store) CompleteSearchIndexJob(ctx context.Context, job SearchIndexJob, documents []SearchIndexDocument) (bool, error) {
	return store.CompleteSearchIndexJobStream(ctx, job, func(ctx context.Context, appender SearchIndexDocumentAppender) error {
		for _, document := range documents {
			if err := appender.Append(ctx, document); err != nil {
				return err
			}
		}
		return nil
	})
}

// CompleteSearchIndexJobStream atomically replaces every part for one origin.
func (store *Store) CompleteSearchIndexJobStream(ctx context.Context, job SearchIndexJob, extract SearchIndexExtractFunc) (bool, error) {
	if store == nil || store.db == nil || ctx == nil || job.OriginID == "" || job.Revision < 1 || extract == nil {
		return false, fmt.Errorf("usage search index completion is invalid")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return false, err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin usage search index completion: %w", err)
	}
	defer tx.Rollback()
	committed, err := completeSearchIndexJobTx(ctx, tx, job, extract)
	if err != nil || !committed {
		return committed, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit usage search index completion: %w", err)
	}
	return true, nil
}

func completeSearchIndexJobTx(ctx context.Context, tx *sql.Tx, job SearchIndexJob, extract SearchIndexExtractFunc) (bool, error) {
	current, err := currentSearchIndexJob(ctx, tx, job.OriginID, job.Revision)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	appender, err := newOriginSearchAppender(ctx, tx, current)
	if err != nil {
		return false, err
	}
	if err := extract(ctx, appender); err != nil {
		return false, err
	}
	if err := deleteCompletedSearchJob(ctx, tx, job); err != nil {
		return false, err
	}
	_, err = AppendEventTx(ctx, tx, "usage:index-updated", map[string]int{"documents": appender.count})
	return err == nil, err
}

func currentSearchIndexJob(ctx context.Context, tx *sql.Tx, originID string, revision int64) (SearchIndexJob, error) {
	var job SearchIndexJob
	var updated int64
	err := tx.QueryRowContext(ctx, pendingSearchJobsSQL+" AND o.id=? AND j.revision=?", originID, revision).
		Scan(&job.OriginID, &job.ArtifactID, &job.MediaType, &job.StartOffset, &job.EndOffset,
			&job.EntityType, &job.EntityID, &job.Revision, &job.Attempts, &job.LastError, &updated)
	if err != nil {
		return SearchIndexJob{}, err
	}
	job.UpdatedAt = timeFromMicros(updated)
	return job, nil
}

func deleteCompletedSearchJob(ctx context.Context, tx *sql.Tx, job SearchIndexJob) error {
	result, err := tx.ExecContext(ctx, `DELETE FROM search_index_jobs WHERE origin_id=? AND revision=?`,
		job.OriginID, job.Revision)
	if err != nil {
		return fmt.Errorf("complete usage search index job: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return fmt.Errorf("usage search index job changed before completion")
	}
	return nil
}

type originSearchAppender struct {
	tx         *sql.Tx
	originID   string
	base       SearchDocument
	provenance string
	count      int
}

func newOriginSearchAppender(ctx context.Context, tx *sql.Tx, job SearchIndexJob) (*originSearchAppender, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM search_origin_documents WHERE origin_id=?`, job.OriginID); err != nil {
		return nil, fmt.Errorf("clear usage origin search documents: %w", err)
	}
	base := SearchDocument{EntityType: job.EntityType, EntityID: job.EntityID}
	if err := hydrateSearchDocument(ctx, tx, &base); err != nil {
		return nil, err
	}
	provenance, err := encodeProvenanceSources(base.ProvenanceSources)
	if err != nil {
		return nil, err
	}
	return &originSearchAppender{tx: tx, originID: job.OriginID, base: base, provenance: provenance}, nil
}

func (appender *originSearchAppender) Append(ctx context.Context, document SearchIndexDocument) error {
	item := SearchDocument{EntityType: appender.base.EntityType, EntityID: appender.base.EntityID,
		Field: document.Field, Text: document.Text}
	if err := validateSearchDocument(item); err != nil {
		return err
	}
	if err := appender.insert(ctx, document); err != nil {
		return err
	}
	appender.count++
	return nil
}

func (appender *originSearchAppender) insert(ctx context.Context, document SearchIndexDocument) error {
	_, err := appender.tx.ExecContext(ctx, `INSERT INTO search_origin_documents(origin_id,entity_type,entity_id,field,
		source_ordinal,content,source_tool,model,project,device_id,terminal_id,capture_level,
		provenance_sources_json,occurred_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, appender.originID,
		appender.base.EntityType, appender.base.EntityID, document.Field, document.SourceOrdinal, document.Text,
		appender.base.SourceID, appender.base.Model, appender.base.Project, appender.base.DeviceID,
		appender.base.TerminalID, appender.base.CaptureLevel, appender.provenance, timestamp(appender.base.OccurredAt))
	if err != nil {
		return fmt.Errorf("insert usage origin search document: %w", err)
	}
	return nil
}

var _ SearchIndexDocumentAppender = (*originSearchAppender)(nil)
