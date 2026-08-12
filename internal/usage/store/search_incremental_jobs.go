package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// ListPendingSearchIndexJobs returns a bounded durable queue page.
func (store *Store) ListPendingSearchIndexJobs(ctx context.Context, query SearchIndexJobQuery) ([]SearchIndexJob, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	if ctx == nil || query.Limit < 1 || query.Limit > maxSearchIndexJobPage || len(query.ArtifactIDs) > maxSearchIndexJobPage {
		return nil, fmt.Errorf("usage search index job query is invalid")
	}
	statement := pendingSearchJobsSQL
	args := make([]any, 0, len(query.ArtifactIDs)+1)
	if len(query.ArtifactIDs) > 0 {
		statement += " AND o.artifact_id IN (" + placeholders(len(query.ArtifactIDs)) + ")"
		args = append(args, stringArgs(query.ArtifactIDs)...)
	}
	statement += " ORDER BY j.attempts,j.updated_at,j.origin_id LIMIT ?"
	args = append(args, query.Limit)
	rows, err := store.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("list usage search index jobs: %w", err)
	}
	defer rows.Close()
	return scanSearchIndexJobs(rows)
}

const pendingSearchJobsSQL = `SELECT o.id,o.artifact_id,o.media_type,o.start_offset,o.end_offset,
	o.entity_type,o.entity_id,j.revision,j.attempts,j.last_error,j.updated_at
	FROM search_index_jobs j JOIN search_index_origins o ON o.id=j.origin_id WHERE j.revision=o.revision`

func scanSearchIndexJobs(rows *sql.Rows) ([]SearchIndexJob, error) {
	jobs := make([]SearchIndexJob, 0)
	for rows.Next() {
		var job SearchIndexJob
		var updated int64
		if err := rows.Scan(&job.OriginID, &job.ArtifactID, &job.MediaType, &job.StartOffset,
			&job.EndOffset, &job.EntityType, &job.EntityID, &job.Revision, &job.Attempts,
			&job.LastError, &updated); err != nil {
			return nil, fmt.Errorf("scan usage search index job: %w", err)
		}
		job.UpdatedAt = timeFromMicros(updated)
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// FailSearchIndexJob records a retryable extraction failure without losing work.
func (store *Store) FailSearchIndexJob(ctx context.Context, job SearchIndexJob, cause error) error {
	if store == nil || store.db == nil || ctx == nil || strings.TrimSpace(job.OriginID) == "" || cause == nil {
		return fmt.Errorf("usage search index job failure is invalid")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	message := cause.Error()
	if len(message) > 1024 {
		message = message[:1024]
	}
	_, err := store.db.ExecContext(ctx, `UPDATE search_index_jobs SET attempts=attempts+1,last_error=?,updated_at=?
		WHERE origin_id=? AND revision=?`, message, timestamp(nowUTC()), job.OriginID, job.Revision)
	if err != nil {
		return fmt.Errorf("record usage search index failure: %w", err)
	}
	return nil
}
