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

// discoveryGeneration 是一代索引在库里的样子;last 是已写入的最后一条候选。
type discoveryGeneration struct {
	id       int64
	metadata collector.DiscoveryIndexMetadata
	last     collector.DiscoveryRecord
}

func appendDiscoveryRecordPage(mutation discoveryRecordMutation, stage collector.DiscoveryRecordStage,
	records []collector.DiscoveryRecord,
) error {
	generation, err := stagedDiscoveryGeneration(mutation, stage)
	if err != nil {
		return err
	}
	if !storeDiscoveryRecordFollows(generation.last, records[0]) {
		return errors.New("discovery record page does not follow staged records")
	}
	if err := insertDiscoveryRecordPage(mutation, generation.id, bestDiscoveryRecords(records)); err != nil {
		return err
	}
	last := records[len(records)-1]
	_, err = mutation.tx.ExecContext(mutation.ctx, `UPDATE discovery_generations
		SET last_ordinal=?,last_line=?,last_offset=?,activity_at=? WHERE id=?`,
		last.Ordinal, last.LineNumber, last.EndOffset, timestamp(time.Now()), generation.id)
	if err != nil {
		return fmt.Errorf("advance discovery record stage: %w", err)
	}
	return nil
}

// bestDiscoveryRecords 每个键只留得分最高、同分最早的一条:只有它可能成为全局胜者。
func bestDiscoveryRecords(records []collector.DiscoveryRecord) []collector.DiscoveryRecord {
	positions := make(map[string]int, len(records))
	best := make([]collector.DiscoveryRecord, 0, len(records))
	for _, record := range records {
		position, found := positions[record.Key]
		if !found {
			positions[record.Key] = len(best)
			best = append(best, record)
			continue
		}
		if record.Score > best[position].Score {
			best[position] = record
		}
	}
	return best
}

// 同一文件分多页写入:后面的页里出现更高分的同键候选时顶替前面的。
const upsertDiscoveryRecordSQL = `INSERT INTO discovery_records(
	generation,record_key,line_number,end_offset,score) VALUES(?,?,?,?,?)
	ON CONFLICT(generation,record_key) DO UPDATE SET line_number=excluded.line_number,
	end_offset=excluded.end_offset,score=excluded.score WHERE excluded.score>discovery_records.score`

func insertDiscoveryRecordPage(mutation discoveryRecordMutation, generation int64,
	records []collector.DiscoveryRecord,
) error {
	statement, err := mutation.tx.PrepareContext(mutation.ctx, upsertDiscoveryRecordSQL)
	if err != nil {
		return fmt.Errorf("prepare discovery record page: %w", err)
	}
	defer statement.Close()
	for _, record := range records {
		if _, err := statement.ExecContext(mutation.ctx, generation, record.Key,
			record.LineNumber, record.EndOffset, record.Score); err != nil {
			return fmt.Errorf("insert discovery record page: %w", err)
		}
	}
	return nil
}

func abortDiscoveryRecordStages(mutation discoveryRecordMutation, stages []collector.DiscoveryRecordStage) error {
	for _, stage := range stages {
		generation, err := stagedDiscoveryGeneration(mutation, stage)
		if err != nil {
			return err
		}
		if _, err := mutation.tx.ExecContext(mutation.ctx,
			`DELETE FROM discovery_generations WHERE id=?`, generation.id); err != nil {
			return fmt.Errorf("abort discovery record stage: %w", err)
		}
	}
	return nil
}

// stagedDiscoveryGeneration 取回还没提交的一代,并确认它仍对应调用方手里的文件。
func stagedDiscoveryGeneration(mutation discoveryRecordMutation,
	stage collector.DiscoveryRecordStage,
) (discoveryGeneration, error) {
	const query = `SELECT id,source_id,index_version,parser_version,path,file_id,size_bytes,modified_at,
		change_token,last_ordinal,last_line,last_offset FROM discovery_generations WHERE stage=? AND active=0`
	var item discoveryGeneration
	var modifiedAt int64
	metadata := &item.metadata
	err := mutation.tx.QueryRowContext(mutation.ctx, query, stage.ID).Scan(&item.id, &metadata.SourceID,
		&metadata.IndexVersion, &metadata.ParserVersion, &metadata.Path, &metadata.FileID, &metadata.Size,
		&modifiedAt, &metadata.ChangeToken, &item.last.Ordinal, &item.last.LineNumber, &item.last.EndOffset)
	if errors.Is(err, sql.ErrNoRows) {
		return item, errors.New("discovery record stage is unavailable")
	}
	if err != nil {
		return item, fmt.Errorf("load discovery record stage: %w", err)
	}
	metadata.ModifiedAt = time.Unix(0, modifiedAt).UTC()
	if !discoveryMetadataMatches(*metadata, stage.Metadata) {
		return item, errors.New("discovery record stage metadata changed")
	}
	return item, nil
}

func storeDiscoveryRecordFollows(previous, next collector.DiscoveryRecord) bool {
	return next.Ordinal > previous.Ordinal && next.EndOffset > previous.EndOffset &&
		next.LineNumber > previous.LineNumber
}
