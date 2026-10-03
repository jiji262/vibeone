package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"strconv"
	"strings"

	"cursor/internal/usage"
)

func syncIncrementalSearchOriginsTx(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) error {
	manifestRoots := make(map[string]struct{}, len(batch.ArtifactManifests))
	for _, manifest := range batch.ArtifactManifests {
		manifestRoots[manifest.RootID] = struct{}{}
	}
	winners := observationSearchOriginWinners(batch.Observations)
	for _, item := range batch.Observations {
		_, segmented := manifestRoots[item.ArtifactID]
		if segmented || winners[item.ArtifactID] != item.ID {
			if err := deleteSingletonSearchOriginTx(ctx, tx, "observation", item.ID); err != nil {
				return err
			}
			continue
		}
		ownerType, ownerID, err := resolveSearchOwner(ctx, tx, item.SubjectType, item.SubjectID)
		if err != nil {
			return err
		}
		if err := syncSingletonSearchOriginTx(ctx, tx, "observation", item.ID, item.ArtifactID, ownerType, ownerID); err != nil {
			return err
		}
	}
	for _, item := range batch.Events {
		if _, segmented := manifestRoots[item.ArtifactID]; segmented {
			if err := deleteSingletonSearchOriginTx(ctx, tx, "event", item.ID); err != nil {
				return err
			}
			continue
		}
		ownerType, ownerID, err := eventSearchOwner(ctx, tx, item)
		if err != nil {
			return err
		}
		if err := syncSingletonSearchOriginTx(ctx, tx, "event", item.ID, item.ArtifactID, ownerType, ownerID); err != nil {
			return err
		}
	}
	return nil
}

// observationSearchOriginWinners 每个 artifact 只选出一条 observation 去建搜索 origin。
//
// makeObservations 为每个 request 各发一条 observation, 全部共享同一个 artifactID, 而
// singleton origin 的范围是整个文件(EndOffset=size)。此前每条都建 origin, 于是含 N 个
// request 的会话文件把整文件索引了 N+1 遍 —— 真机实测单个 402 KB 文件上有 500 条区间
// 完全相同的 origin。搜索 SQL 也没有 DISTINCT, 一次匹配因此返回 N+1 条内容相同的命中,
// 各自归给不同 request, 而真正命中哪个 request 从未被定位(所有 origin 范围都是整文件)。
//
// 优先选 session 主体: 折叠后搜索结果归属到会话, 这是唯一被整文件范围真正支撑的粒度。
// 没有 session observation 时保留首条, 否则该文件会彻底搜不到。
func observationSearchOriginWinners(items []usage.Observation) map[string]string {
	winners := make(map[string]string, len(items))
	sessionOwned := make(map[string]bool, len(items))
	for _, item := range items {
		if item.ArtifactID == "" || sessionOwned[item.ArtifactID] {
			continue
		}
		if _, seen := winners[item.ArtifactID]; !seen || item.SubjectType == "session" {
			winners[item.ArtifactID] = item.ID
		}
		if item.SubjectType == "session" {
			sessionOwned[item.ArtifactID] = true
		}
	}
	return winners
}

func deleteSingletonSearchOriginTx(ctx context.Context, tx *sql.Tx, sourceKind, sourceID string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM search_index_origins WHERE id=?`, searchOriginID(sourceKind, sourceID, 0))
	return err
}

func syncSingletonSearchOriginTx(ctx context.Context, tx *sql.Tx, sourceKind, sourceID, artifactID, entityType, entityID string) error {
	originID := searchOriginID(sourceKind, sourceID, 0)
	if artifactID == "" || entityType == "" || entityID == "" {
		return deleteSingletonSearchOriginTx(ctx, tx, sourceKind, sourceID)
	}
	var mediaType string
	var size int64
	err := tx.QueryRowContext(ctx, `SELECT media_type,size_bytes FROM artifacts WHERE id=?`, artifactID).Scan(&mediaType, &size)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !incrementalIndexMediaType(mediaType) {
		_, deleteErr := tx.ExecContext(ctx, `DELETE FROM search_index_origins WHERE id=?`, originID)
		return deleteErr
	}
	if err != nil {
		return fmt.Errorf("resolve usage search artifact: %w", err)
	}
	return upsertSearchIndexOriginTx(ctx, tx, searchIndexOrigin{ID: originID, SourceKind: sourceKind,
		SourceID: sourceID, ArtifactID: artifactID, MediaType: mediaType, EndOffset: size,
		EntityType: entityType, EntityID: entityID})
}

func upsertSearchIndexOriginTx(ctx context.Context, tx *sql.Tx, item searchIndexOrigin) error {
	var existing searchIndexOrigin
	err := tx.QueryRowContext(ctx, `SELECT artifact_id,media_type,start_offset,end_offset,entity_type,entity_id
		FROM search_index_origins WHERE id=?`, item.ID).Scan(&existing.ArtifactID, &existing.MediaType,
		&existing.StartOffset, &existing.EndOffset, &existing.EntityType, &existing.EntityID)
	if err == nil && sameSearchIndexOrigin(existing, item) {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("load usage search index origin: %w", err)
	}
	now := timestamp(nowUTC())
	_, err = tx.ExecContext(ctx, upsertSearchIndexOriginSQL, item.ID, item.SourceKind, item.SourceID,
		item.SourceOrdinal, item.ArtifactID, item.MediaType, item.StartOffset, item.EndOffset,
		item.EntityType, item.EntityID, now)
	if err != nil {
		return fmt.Errorf("upsert usage search index origin: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM search_origin_documents WHERE origin_id=?`, item.ID); err != nil {
		return fmt.Errorf("clear changed usage search origin: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO search_index_jobs(origin_id,revision,created_at,updated_at)
		SELECT id,revision,?,? FROM search_index_origins WHERE id=?
		ON CONFLICT(origin_id) DO UPDATE SET revision=excluded.revision,attempts=0,last_error='',updated_at=excluded.updated_at`,
		now, now, item.ID)
	if err != nil {
		return fmt.Errorf("enqueue usage search index origin: %w", err)
	}
	return nil
}

const upsertSearchIndexOriginSQL = `INSERT INTO search_index_origins(id,source_kind,source_id,source_ordinal,
	artifact_id,media_type,start_offset,end_offset,entity_type,entity_id,updated_at)
	VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET source_kind=excluded.source_kind,
	source_id=excluded.source_id,source_ordinal=excluded.source_ordinal,artifact_id=excluded.artifact_id,
	media_type=excluded.media_type,start_offset=excluded.start_offset,end_offset=excluded.end_offset,
	entity_type=excluded.entity_type,entity_id=excluded.entity_id,revision=search_index_origins.revision+1,
	updated_at=excluded.updated_at`

func sameSearchIndexOrigin(left, right searchIndexOrigin) bool {
	return left.ArtifactID == right.ArtifactID && left.MediaType == right.MediaType &&
		left.StartOffset == right.StartOffset && left.EndOffset == right.EndOffset &&
		left.EntityType == right.EntityType && left.EntityID == right.EntityID
}

func searchOriginID(kind, id string, ordinal int64) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + id + "\x00" + strconv.FormatInt(ordinal, 10)))
	return "search-origin:" + hex.EncodeToString(sum[:])
}

func incrementalIndexMediaType(value string) bool {
	base, _, err := mime.ParseMediaType(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	switch strings.ToLower(base) {
	case jsonArtifactMediaType, jsonLinesArtifactMediaType, jsonLinesAliasMediaType,
		evidenceArtifactMediaType:
		return true
	default:
		return false
	}
}
