package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"cursor/internal/usage/collector"
)

func (repository *DiscoveryIndexRepository) BeginRecordStage(ctx context.Context,
	metadata collector.DiscoveryIndexMetadata,
) (collector.DiscoveryRecordStage, error) {
	if err := repository.ready(ctx); err != nil {
		return collector.DiscoveryRecordStage{}, err
	}
	metadata.ModifiedAt = metadata.ModifiedAt.UTC()
	if err := collector.ValidateDiscoveryIndexMetadata(metadata); err != nil {
		return collector.DiscoveryRecordStage{}, err
	}
	if err := ctx.Err(); err != nil {
		return collector.DiscoveryRecordStage{}, err
	}
	stage, err := newDiscoveryRecordStage(metadata)
	if err != nil {
		return collector.DiscoveryRecordStage{}, err
	}
	err = repository.mutate(ctx, func(tx *sql.Tx) error {
		return insertDiscoveryRecordStage(ctx, tx, stage)
	})
	if err != nil {
		return collector.DiscoveryRecordStage{}, err
	}
	return stage, nil
}

func (repository *DiscoveryIndexRepository) AppendRecordPage(ctx context.Context,
	stage collector.DiscoveryRecordStage, records []collector.DiscoveryRecord,
) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	if err := collector.ValidateDiscoveryRecordStage(stage); err != nil {
		return err
	}
	if err := collector.ValidateDiscoveryRecordPage(records); err != nil {
		return err
	}
	page := compactDiscoveryPage(records)
	return repository.mutate(ctx, func(tx *sql.Tx) error {
		mutation := discoveryRecordMutation{ctx: ctx, tx: tx}
		return appendDiscoveryRecordPage(mutation, stage, page)
	})
}

// 同一文件内得分最高、同分最早的行才可能成为全局胜者。保留页尾供下一页校验。
func compactDiscoveryPage(records []collector.DiscoveryRecord) []collector.DiscoveryRecord {
	best := make(map[string]int, len(records))
	for index, record := range records {
		previous, found := best[record.Key]
		if !found || record.Score > records[previous].Score {
			best[record.Key] = index
		}
	}
	page := make([]collector.DiscoveryRecord, 0, len(best)+1)
	for index, record := range records {
		if best[record.Key] == index || index == len(records)-1 {
			page = append(page, record)
		}
	}
	return page
}

func (repository *DiscoveryIndexRepository) AbortRecordStages(ctx context.Context,
	stages []collector.DiscoveryRecordStage,
) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	for index, stage := range stages {
		if err := collector.ValidateDiscoveryRecordStage(stage); err != nil {
			return fmt.Errorf("validate discovery stage %d: %w", index, err)
		}
	}
	if len(stages) == 0 {
		return nil
	}
	return repository.mutate(ctx, func(tx *sql.Tx) error {
		return abortDiscoveryRecordStages(ctx, tx, stages)
	})
}

func newDiscoveryRecordStage(metadata collector.DiscoveryIndexMetadata) (collector.DiscoveryRecordStage, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return collector.DiscoveryRecordStage{}, fmt.Errorf("create discovery stage ID: %w", err)
	}
	return collector.DiscoveryRecordStage{ID: hex.EncodeToString(raw[:]), Metadata: metadata}, nil
}

func insertDiscoveryRecordStage(ctx context.Context, tx *sql.Tx,
	stage collector.DiscoveryRecordStage,
) error {
	const query = `INSERT INTO discovery_record_generations(
		generation_id,source_id,index_version,parser_version,path,file_id,size_bytes,
		modified_at,change_token,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,'staging',?)`
	metadata := stage.Metadata
	_, err := tx.ExecContext(ctx, query, stage.ID, metadata.SourceID, metadata.IndexVersion,
		metadata.ParserVersion, metadata.Path, metadata.FileID, metadata.Size,
		metadata.ModifiedAt.UnixNano(), metadata.ChangeToken, time.Now().UTC().UnixMicro())
	if err != nil {
		return fmt.Errorf("insert discovery record stage: %w", err)
	}
	return nil
}

var _ collector.DiscoveryRecordRepository = (*DiscoveryIndexRepository)(nil)
