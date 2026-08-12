package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
)

type latencyTimeRange struct {
	start time.Time
	end   time.Time
}

type latencyAttachQuery struct {
	facts  []aggregateFact
	window *latencyTimeRange
}

func attachRequestLatencies(ctx context.Context, tx *sql.Tx, query latencyAttachQuery) error {
	grouped, err := queryRequestLatencies(ctx, tx, query.window)
	if err != nil {
		return err
	}
	for index := range query.facts {
		if query.facts[index].request {
			query.facts[index].latencyMillis = grouped[query.facts[index].requestID]
		}
	}
	return nil
}

func queryRequestLatencies(ctx context.Context, tx *sql.Tx,
	window *latencyTimeRange) (map[string][]int64, error) {
	query := `SELECT a.request_id,(a.ended_at-a.started_at)/1000 FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id
		WHERE a.capture_level IN (?,?) AND a.ended_at>=a.started_at`
	args := []any{usage.CaptureLevelRequestReported, usage.CaptureLevelTransportFull}
	if window != nil {
		query += ` AND r.started_at>=? AND r.started_at<?`
		args = append(args, timestamp(window.start), timestamp(window.end))
	}
	query += ` ORDER BY a.request_id,a.started_at,a.id`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query usage request latency samples: %w", err)
	}
	defer rows.Close()
	grouped := make(map[string][]int64)
	for rows.Next() {
		var requestID string
		var latency int64
		if err := rows.Scan(&requestID, &latency); err != nil {
			return nil, err
		}
		grouped[requestID] = append(grouped[requestID], latency)
	}
	return grouped, rows.Err()
}
