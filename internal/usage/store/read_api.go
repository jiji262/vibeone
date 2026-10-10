package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type JournalEvent struct {
	Cursor    int64
	Name      string
	Payload   json.RawMessage
	CreatedAt time.Time
}

func (store *Store) ListUsageEvents(ctx context.Context, after int64, limit int) ([]JournalEvent, error) {
	if after < 0 || limit < 1 || limit > 256 {
		return nil, fmt.Errorf("usage event query is invalid")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT cursor,name,payload_json,created_at
		FROM usage_event_journal WHERE cursor>? ORDER BY cursor LIMIT ?`, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list usage events: %w", err)
	}
	defer rows.Close()
	items := make([]JournalEvent, 0, limit)
	for rows.Next() {
		var item JournalEvent
		var payload string
		var created int64
		if err := rows.Scan(&item.Cursor, &item.Name, &payload, &created); err != nil {
			return nil, err
		}
		item.Payload, item.CreatedAt = json.RawMessage(payload), timeFromMicros(created)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) GetArtifactMetadata(ctx context.Context, id string) (usage.Artifact, error) {
	var item usage.Artifact
	var capture string
	var captured int64
	err := store.db.QueryRowContext(ctx, `SELECT id,source_tool,media_type,filename,size_bytes,captured_at,capture_level
		FROM artifacts WHERE id=?`, strings.TrimSpace(id)).Scan(&item.ID, &item.SourceID, &item.MediaType,
		&item.Filename, &item.SizeBytes, &captured, &capture)
	if err != nil {
		return item, fmt.Errorf("get usage artifact metadata: %w", err)
	}
	item.CapturedAt, item.CaptureLevel = timeFromMicros(captured), usage.CaptureLevel(capture)
	return item, nil
}

func (store *Store) UnknownPricingModels(ctx context.Context) ([]pricing.UnknownModel, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT provider,billing_surface,region,tier,model,COUNT(*)
		FROM network_attempts WHERE cost_covered=0 AND model<>''
		GROUP BY provider,billing_surface,region,tier,model
		ORDER BY COUNT(*) DESC,provider,billing_surface,region,tier,model`)
	if err != nil {
		return nil, fmt.Errorf("query unknown usage pricing models: %w", err)
	}
	defer rows.Close()
	items := make([]pricing.UnknownModel, 0)
	for rows.Next() {
		var item pricing.UnknownModel
		if err := rows.Scan(&item.Provider, &item.BillingSurface, &item.Region, &item.Tier,
			&item.Model, &item.Count); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// communityVersionCeiling 与 pricing.CommunityVersionPrefix 圈出社区价快照:它们的 version 是
// 「litellm:<sha12>:<hash>」,按字节序恰好落在 [前缀, 前缀末字节加一) 之间。
var communityVersionCeiling = prefixUpperBound(pricing.CommunityVersionPrefix)

// communityPricedModelsSQL 不按 cost_source 扫全表(迁移 015 不给它建索引):先经 version 的
// 唯一索引找出社区价快照,再经 network_attempts_pricing_snapshot_idx 取行。社区价行必然指向
// 社区价快照;cost_covered 与 cost_source 照判,口径与近似统计(approximateAttemptCondition)一致。
const communityPricedModelsSQL = `SELECT a.provider, a.model, COUNT(*) FROM network_attempts a
	WHERE a.pricing_snapshot_id IN (SELECT id FROM pricing_snapshots WHERE version >= ? AND version < ?)
		AND a.cost_covered=1 AND a.cost_source=?
	GROUP BY a.provider, a.model ORDER BY COUNT(*) DESC, a.provider, a.model`

// CommunityPricedModels 按调用次数列出按 LiteLLM 社区价估算过的模型;只读,不拿 mutation 锁。
func (store *Store) CommunityPricedModels(ctx context.Context) ([]pricing.CommunityModelUsage, error) {
	rows, err := store.db.QueryContext(ctx, communityPricedModelsSQL, communityPricedModelsArgs()...)
	if err != nil {
		return nil, fmt.Errorf("query community priced usage models: %w", err)
	}
	defer rows.Close()
	items := make([]pricing.CommunityModelUsage, 0)
	for rows.Next() {
		var item pricing.CommunityModelUsage
		if err := rows.Scan(&item.Provider, &item.Model, &item.Count); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func communityPricedModelsArgs() []any {
	return []any{pricing.CommunityVersionPrefix, communityVersionCeiling, string(pricing.CostSourceCommunity)}
}

// prefixUpperBound 返回以 prefix 开头的所有字符串按字节序的上界(不含):末字节加一。
func prefixUpperBound(prefix string) string {
	last := len(prefix) - 1
	return prefix[:last] + string(prefix[last]+1)
}

var _ sqlQueryer = (*sql.Tx)(nil)
