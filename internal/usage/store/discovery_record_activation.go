package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage/collector"
)

func (repository *DiscoveryIndexRepository) CommitRecordStages(ctx context.Context,
	commits []collector.DiscoveryRecordCommit,
) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	prepared, err := prepareDiscoveryRecordCommits(commits)
	if err != nil {
		return err
	}
	err = repository.mutate(ctx, func(tx *sql.Tx) error {
		return activateDiscoveryRecordCommits(ctx, tx, prepared)
	})
 if err == nil { repository.store.wakeDiscoveryMaintenance() }
 return err
}

func prepareDiscoveryRecordCommits(commits []collector.DiscoveryRecordCommit) ([]collector.DiscoveryRecordCommit, error) {
	if len(commits) == 0 {
		return nil, errors.New("discovery record commit is empty")
	}
	prepared := make([]collector.DiscoveryRecordCommit, len(commits))
	seenStages := make(map[string]struct{}, len(commits))
	seenPaths := make(map[collector.DiscoveryIndexKey]struct{}, len(commits))
	for index, commit := range commits {
		if err := validateDiscoveryRecordCommit(commit, seenStages, seenPaths); err != nil {
			return nil, fmt.Errorf("validate discovery record commit %d: %w", index, err)
		}
		commit.Entry.PayloadChecksum = collector.DiscoveryPayloadChecksum(commit.Entry.Payload)
		if err := collector.ValidateDiscoveryIndexEntry(commit.Entry); err != nil {
			return nil, fmt.Errorf("validate discovery record commit %d: %w", index, err)
		}
		commit.Entry.Payload = append([]byte(nil), commit.Entry.Payload...)
		prepared[index] = commit
	}
	return prepared, nil
}

func validateDiscoveryRecordCommit(commit collector.DiscoveryRecordCommit, seenStages map[string]struct{},
	seenPaths map[collector.DiscoveryIndexKey]struct{},
) error {
	if err := collector.ValidateDiscoveryRecordStage(commit.Stage); err != nil {
		return err
	}
	if !discoveryMetadataMatches(commit.Stage.Metadata, commit.Entry.Metadata) {
		return errors.New("discovery stage and compact metadata differ")
	}
	if _, exists := seenStages[commit.Stage.ID]; exists {
		return errors.New("duplicate discovery record stage")
	}
	if _, exists := seenPaths[commit.Stage.Metadata.Key()]; exists {
		return errors.New("duplicate discovery record path")
	}
	seenStages[commit.Stage.ID] = struct{}{}
	seenPaths[commit.Stage.Metadata.Key()] = struct{}{}
	return nil
}

func activateDiscoveryRecordCommits(ctx context.Context, tx *sql.Tx,
	commits []collector.DiscoveryRecordCommit,
) error {
	for _, commit := range commits {
		mutation := discoveryRecordMutation{ctx: ctx, tx: tx}
		if err := verifyDiscoveryRecordStage(mutation, commit.Stage, "staging"); err != nil {
			return err
		}
	}
	entries := make([]collector.DiscoveryIndexEntry, len(commits))
	for index := range commits {
		entries[index] = commits[index].Entry
	}
	if err := upsertDiscoveryEntries(ctx, tx, entries); err != nil {
		return err
	}
	for _, commit := range commits {
		if err := activateDiscoveryRecordStage(ctx, tx, commit.Stage); err != nil {
			return err
		}
	}
	if err := rebuildTouchedDiscoveryWinners(ctx, tx, commits); err != nil {
		return err
	}
	return collectDiscoveryRecordGenerations(ctx, tx)
}

func activateDiscoveryRecordStage(ctx context.Context, tx *sql.Tx,
	stage collector.DiscoveryRecordStage,
) error {
	result, err := tx.ExecContext(ctx, `UPDATE discovery_record_generations
		SET state='complete',completed_at=? WHERE generation_id=? AND state='staging'`,
		time.Now().UTC().UnixMicro(), stage.ID)
	if err != nil {
		return fmt.Errorf("complete discovery record stage: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return errors.New("discovery record stage was not completed")
	}
	metadata := stage.Metadata
	const query = `INSERT INTO discovery_active_generations(
		source_id,index_version,parser_version,path,generation_id) VALUES(?,?,?,?,?)
		ON CONFLICT(source_id,index_version,parser_version,path) DO UPDATE SET
		generation_id=excluded.generation_id`
	_, err = tx.ExecContext(ctx, query, metadata.SourceID, metadata.IndexVersion,
		metadata.ParserVersion, metadata.Path, stage.ID)
	if err != nil {
		return fmt.Errorf("activate discovery record stage: %w", err)
	}
	return nil
}

func rebuildTouchedDiscoveryWinners(ctx context.Context, tx *sql.Tx,
	commits []collector.DiscoveryRecordCommit,
) error {
	seen := make(map[collector.DiscoveryIndexScope]struct{}, len(commits))
	for _, commit := range commits {
		scope := commit.Stage.Metadata.Scope()
		if _, exists := seen[scope]; exists {
			continue
		}
		seen[scope] = struct{}{}
		if err := rebuildDiscoveryWinners(ctx, tx, scope); err != nil {
			return err
		}
	}
	return nil
}
