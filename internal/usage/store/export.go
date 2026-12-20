package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"cursor/internal/usage"
)

type ExportOptions struct {
	MaxBytes int64
}

const defaultExportMaxBytes = int64(256 << 20)

var ErrExportTooLarge = errors.New("usage export exceeds maximum size")

var errExportPublisherStoppedReading = errors.New("usage export publisher stopped reading")

// Export writes one immutable local JSON or CSV artifact from shared filters.
func (store *Store) Export(ctx context.Context, request usage.ExportRequest, options ExportOptions) (usage.ExportResult, error) {
	if err := normalizeQueryFilter(&request.Filter); err != nil {
		return usage.ExportResult{}, err
	}
	if request.Format != "json" && request.Format != "csv" {
		return usage.ExportResult{}, fmt.Errorf("unsupported usage export format %q", request.Format)
	}
	if store.publisher == nil {
		return usage.ExportResult{}, fmt.Errorf("usage artifact publisher is unavailable")
	}
	if options.MaxBytes < 0 {
		return usage.ExportResult{}, fmt.Errorf("usage export max bytes must not be negative")
	}
	if options.MaxBytes == 0 {
		options.MaxBytes = defaultExportMaxBytes
	}
	if request.Format == "csv" {
		if err := store.ensureBucketCache(ctx, request.Filter.Timezone, defaultAggregationVersion); err != nil {
			return usage.ExportResult{}, err
		}
	}
	reader, encoded := store.streamExport(ctx, request, options.MaxBytes)
	artifact, publishErr := store.publisher.Put(ctx, reader)
	contextErr := ctx.Err()
	closeExportReader(reader)
	encodeErr := <-encoded
	if err := exportStreamError(publishErr, encodeErr, contextErr); err != nil {
		clearPendingArtifacts([]usage.Artifact{artifact})
		return usage.ExportResult{}, errors.Join(err, store.cleanupExportArtifact(ctx, artifact.ID))
	}
	artifact.SourceID = usage.SourceRelay
	artifact.MediaType = exportMediaType(request.Format)
	artifact.Filename = "vibeone-usage-" + nowUTC().Format("20060102-150405") + "." + request.Format
	artifact.CaptureLevel = usage.CaptureLevelTransportFull
	obsolete, err := store.persistExportArtifact(ctx, request, artifact)
	if err != nil {
		clearPendingArtifacts([]usage.Artifact{artifact})
		return usage.ExportResult{}, errors.Join(err, store.cleanupExportArtifact(ctx, artifact.ID))
	}
	if err := store.cleanupExportArtifacts(ctx, obsolete); err != nil {
		clearPendingArtifacts([]usage.Artifact{artifact})
		return usage.ExportResult{}, err
	}
	clearPendingArtifacts([]usage.Artifact{artifact})
	return usage.ExportResult{Artifact: artifact, CreatedAt: nowUTC()}, nil
}

func (store *Store) streamExport(ctx context.Context, request usage.ExportRequest,
	maxBytes int64) (*io.PipeReader, <-chan error) {
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := store.encodeExportSnapshot(ctx, request, &boundedExportWriter{ctx: ctx, writer: writer, remaining: maxBytes})
		_ = writer.CloseWithError(err)
		done <- err
	}()
	return reader, done
}

func closeExportReader(reader *io.PipeReader) {
	_ = reader.CloseWithError(errExportPublisherStoppedReading)
}

func exportStreamError(publishErr, encodeErr, contextErr error) error {
	encodeErr = normalizeExportEncodeError(encodeErr, publishErr, contextErr)
	if publishErr != nil {
		publishErr = fmt.Errorf("publish usage export: %w", publishErr)
	}
	return errors.Join(publishErr, encodeErr, contextErr)
}

func normalizeExportEncodeError(encodeErr, publishErr, contextErr error) error {
	if encodeErr == errExportPublisherStoppedReading && (publishErr != nil || contextErr != nil) {
		return nil
	}
	if contextErr != nil && encodeErr == contextErr {
		return nil
	}
	return encodeErr
}

func (store *Store) encodeExportSnapshot(ctx context.Context, request usage.ExportRequest, writer io.Writer) error {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if request.Format == "json" {
		err = encodeJSONExport(ctx, tx, writer, request)
	} else {
		err = encodeCSVExport(ctx, tx, writer, request.Filter)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

type boundedExportWriter struct {
	ctx       context.Context
	writer    io.Writer
	remaining int64
}

func (writer *boundedExportWriter) Write(content []byte) (int, error) {
	if err := writer.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(content)) > writer.remaining {
		return 0, ErrExportTooLarge
	}
	written, err := writer.writer.Write(content)
	writer.remaining -= int64(written)
	return written, err
}

func (store *Store) persistExportArtifact(ctx context.Context, request usage.ExportRequest, artifact usage.Artifact) ([]string, error) {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return nil, err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ingestArtifacts(ctx, tx, []usage.Artifact{artifact}); err != nil {
		return nil, err
	}
	exportID := exportScopeID(request)
	obsolete, err := exportArtifactIDs(ctx, tx, exportID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_refs WHERE entity_type='export' AND entity_id=?`, exportID); err != nil {
		return nil, fmt.Errorf("replace usage export reference: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO artifact_refs(artifact_id,entity_type,entity_id,field)
		VALUES (?,'export',?,'file')`, artifact.ID, exportID); err != nil {
		return nil, fmt.Errorf("reference usage export: %w", err)
	}
	if err := deleteUnreferencedArtifacts(ctx, tx, obsolete); err != nil {
		return nil, fmt.Errorf("trim previous usage exports: %w", err)
	}
	if _, err := AppendEventTx(ctx, tx, "usage:exported", map[string]string{"artifactId": artifact.ID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return obsolete, nil
}

func exportArtifactIDs(ctx context.Context, tx *sql.Tx, scope string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT artifact_id FROM artifact_refs WHERE entity_type='export' AND entity_id=?`, scope)
	if err != nil {
		return nil, fmt.Errorf("list previous usage exports: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (store *Store) cleanupExportArtifacts(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return store.garbageCollectArtifactIDs(cleanup, ids)
}

func (store *Store) cleanupExportArtifact(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	return store.cleanupExportArtifacts(ctx, []string{id})
}

func exportScopeID(request usage.ExportRequest) string {
	filter := request.Filter
	payload := struct {
		Format                                                            string
		From, To                                                          int64
		Timezone, Pricing                                                 string
		Tools, Provenance, Models, Projects, Devices, Terminals, Captures []string
	}{request.Format, timestamp(filter.FromUTC), timestamp(filter.ToUTC), filter.Timezone, string(filter.PricingMode),
		exportScopeValues(filter.Tools), exportScopeValues(filter.ProvenanceSources), exportScopeValues(filter.Models),
		exportScopeValues(filter.Projects), exportScopeValues(filter.Devices), exportScopeValues(filter.Terminals), exportCaptureValues(filter.CaptureLevels)}
	encoded, _ := json.Marshal(payload)
	digest := sha256.Sum256(encoded)
	return "export:" + hex.EncodeToString(digest[:])
}

func exportScopeValues(values []string) []string {
	result := append([]string(nil), values...)
	sort.Strings(result)
	return uniqueStrings(result)
}

func exportCaptureValues(values []usage.CaptureLevel) []string {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = string(value)
	}
	return exportScopeValues(result)
}

func exportMediaType(format string) string {
	if format == "csv" {
		return "text/csv"
	}
	return "application/json"
}
