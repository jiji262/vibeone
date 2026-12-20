package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
	return repository.mutate(ctx, func(tx *sql.Tx) error {
		return activateDiscoveryRecordCommits(discoveryRecordMutation{ctx: ctx, tx: tx}, prepared)
	})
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

func activateDiscoveryRecordCommits(mutation discoveryRecordMutation,
	commits []collector.DiscoveryRecordCommit,
) error {
	entries := make([]collector.DiscoveryIndexEntry, len(commits))
	for index := range commits {
		entries[index] = commits[index].Entry
	}
	if err := upsertDiscoveryEntries(mutation.ctx, mutation.tx, entries); err != nil {
		return err
	}
	for _, commit := range commits {
		if err := activateDiscoveryRecordStage(mutation, commit.Stage); err != nil {
			return err
		}
	}
	return dropStaleDiscoveryStages(mutation)
}

// activateDiscoveryRecordStage 用新的一代顶替旧的一代;旧代的候选行随外键一起删掉。
func activateDiscoveryRecordStage(mutation discoveryRecordMutation, stage collector.DiscoveryRecordStage) error {
	generation, err := stagedDiscoveryGeneration(mutation, stage)
	if err != nil {
		return err
	}
	if err := dropActiveDiscoveryGeneration(mutation, stage.Metadata.Key()); err != nil {
		return err
	}
	if _, err := mutation.tx.ExecContext(mutation.ctx,
		`UPDATE discovery_generations SET active=1 WHERE id=?`, generation.id); err != nil {
		return fmt.Errorf("activate discovery record stage: %w", err)
	}
	return nil
}

func dropActiveDiscoveryGeneration(mutation discoveryRecordMutation, key collector.DiscoveryIndexKey) error {
	const query = `DELETE FROM discovery_generations
		WHERE source_id=? AND index_version=? AND parser_version=? AND path=? AND active=1`
	if _, err := mutation.tx.ExecContext(mutation.ctx, query,
		key.SourceID, key.IndexVersion, key.ParserVersion, key.Path); err != nil {
		return fmt.Errorf("drop active discovery generation: %w", err)
	}
	return nil
}
