package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// GetHealth returns persisted source diagnostics and gap facts.
func (store *Store) GetHealth(ctx context.Context) (usage.Health, error) {
	health, err := healthFrom(ctx, store.db)
	if err != nil {
		return usage.Health{}, err
	}
	health.Storage, err = storageHealthFrom(ctx, store.db, store.path)
	if err != nil {
		return usage.Health{}, err
	}
	return health, nil
}

func healthFrom(ctx context.Context, db sqlQueryer) (usage.Health, error) {
	sources, err := sourceHealthFrom(ctx, db)
	if err != nil {
		return usage.Health{}, err
	}
	gaps, err := dataGapsFrom(ctx, db)
	if err != nil {
		return usage.Health{}, err
	}
	health := usage.Health{ID: "local", Sources: sources, Gaps: gaps, GeneratedAt: nowUTC()}
	for _, source := range sources {
		if source.LastSuccessAt.After(health.Agent.LastSuccessAt) {
			health.Agent.LastSuccessAt = source.LastSuccessAt
		}
		if source.LastAttemptAt.After(health.Agent.LastStartedAt) {
			health.Agent.LastStartedAt = source.LastAttemptAt
		}
	}
	return health, nil
}

func sourceHealthFrom(ctx context.Context, db sqlQueryer) ([]usage.SourceHealth, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,source_tool,producer_id,status,
		sequence_start,sequence_end,recoverable,action,last_attempt_at,last_success_at,
		discovered,imported,deduplicated,skipped,last_error
		FROM collector_health ORDER BY source_tool`)
	if err != nil {
		return nil, fmt.Errorf("query usage collector health: %w", err)
	}
	defer rows.Close()
	items := make([]usage.SourceHealth, 0)
	for rows.Next() {
		var item usage.SourceHealth
		var status string
		var recoverable int
		var attempt int64
		var success sql.NullInt64
		if err := rows.Scan(&item.ID, &item.SourceID, &item.ProducerID, &status,
			&item.SequenceStart, &item.SequenceEnd, &recoverable, &item.Action, &attempt, &success,
			&item.Discovered, &item.Imported, &item.Deduplicated, &item.Skipped, &item.LastError); err != nil {
			return nil, fmt.Errorf("scan usage collector health: %w", err)
		}
		item.Status, item.Recoverable = usage.CollectStatus(status), recoverable != 0
		item.LastAttemptAt = timeFromMicros(attempt)
		if success.Valid {
			item.LastSuccessAt = timeFromMicros(success.Int64)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func dataGapsFrom(ctx context.Context, db sqlQueryer) ([]usage.DataGap, error) {
	rows, err := db.QueryContext(ctx, `SELECT gaps.id,gaps.source_tool,gaps.producer_id,gaps.sequence_start,
		gaps.sequence_end,gaps.recoverable,COALESCE(exactness.exact,0),gaps.action,gaps.from_utc,gaps.to_utc,
		gaps.reason,gaps.recorded_at FROM data_gaps AS gaps
		LEFT JOIN data_gap_exactness AS exactness ON exactness.id=gaps.id ORDER BY gaps.from_utc,gaps.id`)
	if err != nil {
		return nil, fmt.Errorf("query usage data gaps: %w", err)
	}
	defer rows.Close()
	items := make([]usage.DataGap, 0)
	for rows.Next() {
		var item usage.DataGap
		var recoverable, exact int
		var from, to, recorded int64
		if err := rows.Scan(&item.ID, &item.SourceID, &item.ProducerID, &item.SequenceStart,
			&item.SequenceEnd, &recoverable, &exact, &item.Action, &from, &to, &item.Reason, &recorded); err != nil {
			return nil, fmt.Errorf("scan usage data gap: %w", err)
		}
		item.Recoverable, item.Exact = recoverable != 0, exact != 0
		item.From, item.To, item.RecordedAt = timeFromMicros(from), timeFromMicros(to), timeFromMicros(recorded)
		items = append(items, item)
	}
	return items, rows.Err()
}
