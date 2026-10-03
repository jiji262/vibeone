package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"hash"
	"strconv"

	"cursor/internal/usage"
)

const (
	jsonArtifactMediaType      = "application/json"
	jsonLinesArtifactMediaType = "application/x-ndjson"
	jsonLinesAliasMediaType    = "application/jsonl"
	evidenceArtifactMediaType  = usage.EvidenceMediaType
	maxIndexableArtifactBytes  = 1 << 20
	maxIndexableArtifactPage   = 128
)

// IndexableArtifact identifies one bounded text-capable raw artifact and its
// nearest searchable fact. It deliberately omits filenames and paths.
type IndexableArtifact struct {
	ID         string
	MediaType  string
	SizeBytes  int64
	EntityType string
	EntityID   string
}

// ListIndexableArtifactsPage returns one stable, bounded metadata page.
func (store *Store) ListIndexableArtifactsPage(ctx context.Context, afterID string, limit int) ([]IndexableArtifact, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	if ctx == nil || limit < 1 || limit > maxIndexableArtifactPage {
		return nil, fmt.Errorf("usage index page request is invalid")
	}
	rows, err := store.indexableArtifactRows(ctx, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIndexableArtifacts(rows)
}

// SearchDocumentAppender streams extracted evidence into an atomic FTS rebuild.
type SearchDocumentAppender interface {
	Append(context.Context, []SearchDocument) error
}

// SearchIndexRebuildFunc runs only after the raw artifact snapshot is stable.
type SearchIndexRebuildFunc func(context.Context, SearchDocumentAppender) error

// RebuildSearchIndexIfArtifactDigest refuses to clear FTS after changed raw input.
func (store *Store) RebuildSearchIndexIfArtifactDigest(ctx context.Context, expected [sha256.Size]byte, rebuild SearchIndexRebuildFunc) (bool, error) {
	if store == nil || store.db == nil || rebuild == nil {
		return false, fmt.Errorf("usage index rebuild dependencies are required")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return false, err
	}
	defer usageMutationMu.Unlock()
	current, err := store.indexableArtifactDigest(ctx)
	if err != nil {
		return false, err
	}
	if current != expected {
		return false, nil
	}
	return true, store.rebuildSearchIndexStreamLocked(ctx, rebuild)
}

func (store *Store) indexableArtifactDigest(ctx context.Context) ([sha256.Size]byte, error) {
	rows, err := store.indexableArtifactRows(ctx, "", 0)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer rows.Close()
	digest := sha256.New()
	for rows.Next() {
		var item IndexableArtifact
		if err := rows.Scan(&item.ID, &item.MediaType, &item.SizeBytes, &item.EntityType, &item.EntityID); err != nil {
			return [sha256.Size]byte{}, fmt.Errorf("scan indexable usage artifact: %w", err)
		}
		writeIndexableArtifact(digest, item)
	}
	if err := rows.Err(); err != nil {
		return [sha256.Size]byte{}, err
	}
	var result [sha256.Size]byte
	copy(result[:], digest.Sum(nil))
	return result, nil
}

func (store *Store) indexableArtifactRows(ctx context.Context, afterID string, limit int) (*sql.Rows, error) {
	query, args := indexableArtifactsSQL, []any{}
	if limit > 0 {
		query += " AND a.id>? ORDER BY a.id LIMIT ?"
		args = append(args, afterID, limit)
	} else {
		query += " ORDER BY a.id"
	}
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query indexable usage artifacts: %w", err)
	}
	return rows, nil
}

func scanIndexableArtifacts(rows *sql.Rows) ([]IndexableArtifact, error) {
	items := make([]IndexableArtifact, 0, maxIndexableArtifactPage)
	for rows.Next() {
		var item IndexableArtifact
		if err := rows.Scan(&item.ID, &item.MediaType, &item.SizeBytes, &item.EntityType, &item.EntityID); err != nil {
			return nil, fmt.Errorf("scan indexable usage artifact: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func writeIndexableArtifact(writer hash.Hash, item IndexableArtifact) {
	for _, value := range []string{item.ID, item.MediaType, strconv.FormatInt(item.SizeBytes, 10), item.EntityType, item.EntityID} {
		_, _ = fmt.Fprintf(writer, "%d:%s", len(value), value)
	}
}

const indexableArtifactsSQL = `SELECT a.id,a.media_type,a.size_bytes,
	COALESCE((SELECT o.subject_type FROM observations o WHERE o.artifact_id=a.id
		AND o.subject_type IN ('session','request','attempt') ORDER BY CASE o.subject_type
			WHEN 'request' THEN 0 WHEN 'attempt' THEN 1 ELSE 2 END,o.id LIMIT 1),'artifact'),
	COALESCE((SELECT o.subject_id FROM observations o WHERE o.artifact_id=a.id
		AND o.subject_type IN ('session','request','attempt') ORDER BY CASE o.subject_type
			WHEN 'request' THEN 0 WHEN 'attempt' THEN 1 ELSE 2 END,o.id LIMIT 1),a.id)
	FROM artifacts a WHERE lower(trim(CASE WHEN instr(a.media_type,';')>0 THEN substr(a.media_type,1,instr(a.media_type,';')-1) ELSE a.media_type END)) IN ('` + jsonArtifactMediaType + `','` + jsonLinesArtifactMediaType + `','` + jsonLinesAliasMediaType + `','` + evidenceArtifactMediaType + `')
	AND a.size_bytes BETWEEN 0 AND 1048576`
