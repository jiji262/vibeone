package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"cursor/internal/usage"
)

const (
	SearchFieldPrompt         = "prompt"
	SearchFieldResponse       = "response"
	SearchFieldTool           = "tool"
	SearchFieldHeader         = "header"
	SearchFieldError          = "error"
	SearchFieldRawJSON        = "raw_json"
	SearchFieldBinaryMetadata = "binary_metadata"
	maxSearchTextBytes        = 1 << 20
)

var indexedSearchFields = map[string]bool{
	SearchFieldPrompt: true, SearchFieldResponse: true, SearchFieldTool: true,
	SearchFieldHeader: true, SearchFieldError: true, SearchFieldRawJSON: true,
	SearchFieldBinaryMetadata: true,
}

// SearchDocument is one text field or binary metadata projection for FTS.
type SearchDocument struct {
	EntityType        string
	EntityID          string
	Field             string
	Text              string
	Metadata          string
	SourceID          string
	Model             string
	Project           string
	DeviceID          string
	TerminalID        string
	CaptureLevel      usage.CaptureLevel
	OccurredAt        time.Time
	ProvenanceSources []string
}

// IndexSearchDocuments atomically upserts caller-extracted text evidence.
func (store *Store) IndexSearchDocuments(ctx context.Context, documents []SearchDocument) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage search index: %w", err)
	}
	defer tx.Rollback()
	for _, document := range documents {
		if err := indexSearchDocument(ctx, tx, document); err != nil {
			return err
		}
	}
	if _, err := AppendEventTx(ctx, tx, "usage:index-updated", map[string]int{"documents": len(documents)}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage search index: %w", err)
	}
	return nil
}

// RebuildSearchIndex recreates metadata/error rows and caller-extracted text.
func (store *Store) RebuildSearchIndex(ctx context.Context, documents []SearchDocument) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	return store.rebuildSearchIndexLocked(ctx, documents)
}

func (store *Store) rebuildSearchIndexLocked(ctx context.Context, documents []SearchDocument) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage search rebuild: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_documents"); err != nil {
		return fmt.Errorf("clear usage search index: %w", err)
	}
	if err := rebuildFactSearchDocuments(ctx, tx); err != nil {
		return err
	}
	for _, document := range documents {
		if err := indexSearchDocument(ctx, tx, document); err != nil {
			return err
		}
	}
	if _, err := AppendEventTx(ctx, tx, "usage:index-rebuilt", map[string]int{"documents": len(documents)}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage search rebuild: %w", err)
	}
	return nil
}

// attemptErrorDocumentsSQL 把 attempt 的报错写成可搜索文档;接上 attemptByID 的条件就只写一条。
const attemptErrorDocumentsSQL = `INSERT INTO search_documents(entity_type,entity_id,field,content,
	source_tool,model,project,device_id,terminal_id,capture_level,occurred_at,provenance_sources_json)
	SELECT 'attempt',a.id,'error',a.error,a.source_tool,a.model,COALESCE(s.project,''),
	a.device_id,a.terminal_id,a.capture_level,a.started_at,json_array(a.source_tool) FROM network_attempts a
	LEFT JOIN sessions s ON s.session_row=a.session_row WHERE a.error<>''`

// syncAttemptErrorDocument 让一条 attempt 的报错文档与库里现状一致。
func syncAttemptErrorDocument(ctx context.Context, tx *sql.Tx, attemptID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM search_documents
		WHERE entity_type='attempt' AND entity_id=? AND field='error'`, attemptID); err != nil {
		return fmt.Errorf("clear usage error search document: %w", err)
	}
	where, arg := attemptByID(attemptID)
	if _, err := tx.ExecContext(ctx, attemptErrorDocumentsSQL+" AND "+where, arg); err != nil {
		return fmt.Errorf("write usage error search document: %w", err)
	}
	return nil
}

func rebuildFactSearchDocuments(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, attemptErrorDocumentsSQL); err != nil {
		return fmt.Errorf("rebuild usage error search documents: %w", err)
	}
	const metadataSQL = `INSERT INTO search_documents(entity_type,entity_id,field,content,
		source_tool,capture_level,occurred_at,provenance_sources_json) SELECT 'artifact',id,'binary_metadata',
		trim(media_type||' '||id),source_tool,capture_level,captured_at,json_array(source_tool) FROM artifacts`
	if _, err := tx.ExecContext(ctx, metadataSQL); err != nil {
		return fmt.Errorf("rebuild usage artifact search documents: %w", err)
	}
	return nil
}

func indexSearchDocument(ctx context.Context, tx *sql.Tx, document SearchDocument) error {
	return writeSearchDocument(ctx, tx, document, false)
}

func appendSearchDocument(ctx context.Context, tx *sql.Tx, document SearchDocument) error {
	return writeSearchDocument(ctx, tx, document, true)
}

func writeSearchDocument(ctx context.Context, tx *sql.Tx, document SearchDocument, appendText bool) error {
	document.EntityID = compactSubjectID(document.EntityType, document.EntityID)
	if err := validateSearchDocument(document); err != nil {
		return err
	}
	if err := hydrateSearchDocument(ctx, tx, &document); err != nil {
		return err
	}
	content := document.Text
	if document.Field == SearchFieldBinaryMetadata {
		content = strings.TrimSpace(document.Metadata + " " + document.EntityID)
	}
	provenance, err := encodeProvenanceSources(document.ProvenanceSources)
	if err != nil {
		return err
	}
	statement := replaceSearchDocumentSQL
	if appendText {
		statement = appendSearchDocumentSQL
	}
	_, err = tx.ExecContext(ctx, statement, document.EntityType, document.EntityID, document.Field,
		content, document.Metadata, document.SourceID, document.Model, document.Project,
		document.DeviceID, document.TerminalID, document.CaptureLevel, timestamp(document.OccurredAt), provenance)
	if err != nil {
		return fmt.Errorf("index usage search document %s/%s: %w", document.EntityType, document.EntityID, err)
	}
	return nil
}

const replaceSearchDocumentSQL = `INSERT INTO search_documents
	(entity_type,entity_id,field,content,metadata_json,source_tool,model,project,
	 device_id,terminal_id,capture_level,occurred_at,provenance_sources_json)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(entity_type,entity_id,field) DO UPDATE SET content=excluded.content,
	metadata_json=excluded.metadata_json,source_tool=excluded.source_tool,model=excluded.model,
	project=excluded.project,device_id=excluded.device_id,terminal_id=excluded.terminal_id,
	capture_level=excluded.capture_level,occurred_at=excluded.occurred_at,
	provenance_sources_json=excluded.provenance_sources_json`

const appendSearchDocumentSQL = `INSERT INTO search_documents
	(entity_type,entity_id,field,content,metadata_json,source_tool,model,project,
	 device_id,terminal_id,capture_level,occurred_at,provenance_sources_json)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(entity_type,entity_id,field) DO UPDATE SET
	content=substr(search_documents.content || char(10) || excluded.content,1,65536),
	metadata_json=excluded.metadata_json,source_tool=excluded.source_tool,model=excluded.model,
	project=excluded.project,device_id=excluded.device_id,terminal_id=excluded.terminal_id,
	capture_level=excluded.capture_level,occurred_at=excluded.occurred_at,
	provenance_sources_json=excluded.provenance_sources_json`

func validateSearchDocument(document SearchDocument) error {
	if strings.TrimSpace(document.EntityType) == "" || strings.TrimSpace(document.EntityID) == "" {
		return fmt.Errorf("usage search document requires entity identity")
	}
	if !indexedEntityTypes[document.EntityType] {
		return fmt.Errorf("unsupported usage search entity %q", document.EntityType)
	}
	if !indexedSearchFields[document.Field] {
		return fmt.Errorf("unsupported usage search field %q", document.Field)
	}
	if len(document.Text) > maxSearchTextBytes || len(document.Metadata) > maxSearchTextBytes {
		return fmt.Errorf("usage search document exceeds size limit")
	}
	return nil
}

// Search performs literal full-text matching with stable keyset pagination.
func (store *Store) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	if err := normalizeQueryFilter(&query.Filter); err != nil {
		return usage.SearchResults{}, err
	}
	limit, err := pageLimit(query.Limit)
	if err != nil {
		return usage.SearchResults{}, err
	}
	if strings.TrimSpace(query.Text) == "" {
		return usage.SearchResults{Items: []usage.SearchResult{}}, nil
	}
	cursor, err := decodePageCursor(query.Cursor)
	if err != nil {
		return usage.SearchResults{}, err
	}
	filter := searchFilter(query.Filter)
	statement, args := searchStatement(filter, literalFTSQuery(query.Text), cursor, limit)
	rows, err := store.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return usage.SearchResults{}, fmt.Errorf("search usage evidence: %w", err)
	}
	return scanSearchResults(rows, limit)
}

func searchStatement(filter queryFilter, text string, cursor pageCursor, limit int) (string, []any) {
	statement := `SELECT sort_id,entity_type,entity_id,field,snippet FROM (
		SELECT d.id*2 sort_id,d.entity_type,d.entity_id,d.field,
		snippet(usage_fts,0,'[',']','...',12) snippet
		FROM usage_fts JOIN search_documents d ON d.id=usage_fts.rowid
		WHERE usage_fts MATCH ? AND ` + filter.clause + `
		UNION ALL
		SELECT d.id*2+1 sort_id,d.entity_type,d.entity_id,d.field,
		snippet(usage_origin_fts,0,'[',']','...',12) snippet
		FROM usage_origin_fts JOIN search_origin_documents d ON d.id=usage_origin_fts.rowid
		WHERE usage_origin_fts MATCH ? AND ` + filter.clause + `) hits WHERE 1=1`
	args := append([]any{text}, filter.args...)
	args = append(args, text)
	args = append(args, filter.args...)
	if cursor.ID != "" {
		statement += " AND sort_id > ?"
		args = append(args, cursor.At)
	}
	statement += " ORDER BY sort_id ASC LIMIT ?"
	return statement, append(args, limit+1)
}

func literalFTSQuery(text string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(text, "\x00", " "))
	if trimmed == "" {
		return `""`
	}
	return `"` + strings.ReplaceAll(trimmed, `"`, `""`) + `"`
}

func scanSearchResults(rows *sql.Rows, limit int) (usage.SearchResults, error) {
	defer rows.Close()
	result := usage.SearchResults{Items: make([]usage.SearchResult, 0, limit)}
	var rowID, emittedID int64
	for rows.Next() {
		var item usage.SearchResult
		if err := rows.Scan(&rowID, &item.EntityType, &item.EntityID, &item.Field, &item.Snippet); err != nil {
			return result, fmt.Errorf("scan usage search result: %w", err)
		}
		if len(result.Items) == limit {
			result.NextCursor = encodePageCursor(emittedID, fmt.Sprint(emittedID))
			break
		}
		result.Items = append(result.Items, item)
		emittedID = rowID
	}
	return result, rows.Err()
}
