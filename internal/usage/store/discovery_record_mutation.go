package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage/collector"
)

type discoveryRecordMutation struct {
	ctx context.Context
	tx  *sql.Tx
}

func appendDiscoveryRecordPage(mutation discoveryRecordMutation, stage collector.DiscoveryRecordStage,
	records []collector.DiscoveryRecord,
) error {
	if err := verifyDiscoveryRecordStage(mutation, stage, "staging"); err != nil {
		return err
	}
	last, found, err := lastDiscoveryRecord(mutation.ctx, mutation.tx, stage.ID)
	if err != nil {
		return err
	}
	if found && !storeDiscoveryRecordFollows(last, records[0]) {
		return errors.New("discovery record page does not follow staged records")
	}
	if err := insertDiscoveryRecordPage(mutation, stage.ID, records); err != nil {
		return err
	}
	// 长时间运行的扫描只需在半个租期后续期，避免逐页重写同一行。
	now := time.Now()
	_, err = mutation.tx.ExecContext(mutation.ctx, `UPDATE discovery_record_generations SET last_page_at=?
		WHERE generation_id=? AND COALESCE(last_page_at,created_at)<?`,
		now.UnixMicro(), stage.ID, now.Add(-staleDiscoveryStageAge/2).UnixMicro())
	return err
}

func lastDiscoveryRecord(ctx context.Context, tx *sql.Tx, generationID string) (collector.DiscoveryRecord, bool, error) {
	const query = `SELECT ordinal,record_key,end_offset,line_number,score
		FROM discovery_record_entries WHERE generation_id=? ORDER BY ordinal DESC LIMIT 1`
	var record collector.DiscoveryRecord
	err := tx.QueryRowContext(ctx, query, generationID).Scan(&record.Ordinal, &record.Key,
		&record.EndOffset, &record.LineNumber, &record.Score)
	if errors.Is(err, sql.ErrNoRows) {
		return collector.DiscoveryRecord{}, false, nil
	}
	if err != nil {
		return collector.DiscoveryRecord{}, false, fmt.Errorf("load last discovery record: %w", err)
	}
	return record, true, nil
}

func insertDiscoveryRecordPage(mutation discoveryRecordMutation, generationID string,
	records []collector.DiscoveryRecord,
) error {
	const query = `INSERT INTO discovery_record_entries(
		generation_id,ordinal,record_key,end_offset,line_number,score) VALUES(?,?,?,?,?,?)`
	statement, err := mutation.tx.PrepareContext(mutation.ctx, query)
	if err != nil {
		return fmt.Errorf("prepare discovery record page: %w", err)
	}
	defer statement.Close()
	for _, record := range records {
		if _, err := statement.ExecContext(mutation.ctx, generationID, record.Ordinal, record.Key,
			record.EndOffset, record.LineNumber, record.Score); err != nil {
			return fmt.Errorf("insert discovery record page: %w", err)
		}
	}
	return nil
}

func abortDiscoveryRecordStages(ctx context.Context, tx *sql.Tx,
	stages []collector.DiscoveryRecordStage,
) error {
	mutation := discoveryRecordMutation{ctx: ctx, tx: tx}
	for _, stage := range stages {
		if err := verifyDiscoveryRecordStage(mutation, stage, "staging"); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM discovery_record_generations
			WHERE generation_id=? AND state='staging'`, stage.ID)
		if err != nil {
			return fmt.Errorf("abort discovery record stage: %w", err)
		}
		if affected, _ := result.RowsAffected(); affected != 1 {
			return errors.New("discovery record stage was not aborted")
		}
	}
	return nil
}

func verifyDiscoveryRecordStage(mutation discoveryRecordMutation,
	stage collector.DiscoveryRecordStage, expectedState string,
) error {
	stored, state, err := loadDiscoveryRecordStage(mutation.ctx, mutation.tx, stage.ID)
	if err != nil {
		return err
	}
	if state != expectedState || !discoveryMetadataMatches(stored, stage.Metadata) {
		return errors.New("discovery record stage metadata or state changed")
	}
	return nil
}

func loadDiscoveryRecordStage(ctx context.Context, tx *sql.Tx,
	generationID string,
) (collector.DiscoveryIndexMetadata, string, error) {
	const query = `SELECT source_id,index_version,parser_version,path,file_id,size_bytes,
		modified_at,change_token,state FROM discovery_record_generations WHERE generation_id=?`
	var metadata collector.DiscoveryIndexMetadata
	var modifiedAt int64
	var state string
	err := tx.QueryRowContext(ctx, query, generationID).Scan(&metadata.SourceID, &metadata.IndexVersion,
		&metadata.ParserVersion, &metadata.Path, &metadata.FileID, &metadata.Size, &modifiedAt,
		&metadata.ChangeToken, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return metadata, "", errors.New("discovery record stage is unavailable")
	}
	if err != nil {
		return metadata, "", fmt.Errorf("load discovery record stage: %w", err)
	}
	metadata.ModifiedAt = time.Unix(0, modifiedAt).UTC()
	return metadata, state, nil
}

func storeDiscoveryRecordFollows(previous, next collector.DiscoveryRecord) bool {
	return next.Ordinal > previous.Ordinal && next.EndOffset > previous.EndOffset &&
		next.LineNumber > previous.LineNumber
}
