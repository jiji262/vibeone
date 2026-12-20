package store

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"

	"cursor/internal/usage"
)

func encodeJSONExport(ctx context.Context, tx *sql.Tx, writer io.Writer, request usage.ExportRequest) error {
	filter, err := json.Marshal(request.Filter)
	if err != nil {
		return err
	}
	if _, err := writer.Write(append([]byte(`{"filter":`), filter...)); err != nil {
		return err
	}
	if _, err := writer.Write([]byte(`,"sessions":[`)); err != nil {
		return err
	}
	if err := streamSessionsJSON(ctx, tx, writer, request.Filter); err != nil {
		return err
	}
	if _, err := writer.Write([]byte(`],"requests":[`)); err != nil {
		return err
	}
	if err := streamRequestsJSON(ctx, tx, writer, request.Filter); err != nil {
		return err
	}
	_, err = writer.Write([]byte("]}\n"))
	return err
}

func streamSessionsJSON(ctx context.Context, tx *sql.Tx, writer io.Writer, filter usage.DashboardFilter) error {
	where := sessionFilter(filter)
	rows, err := tx.QueryContext(ctx, "SELECT "+sessionColumns+" FROM sessions s WHERE "+where.clause+
		" ORDER BY s.ended_at DESC,s.id DESC", where.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	first := true
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := scanSession(rows)
		if err != nil {
			return err
		}
		if err := writeJSONItem(writer, item, &first); err != nil {
			return err
		}
	}
	return rows.Err()
}

func streamRequestsJSON(ctx context.Context, tx *sql.Tx, writer io.Writer, filter usage.DashboardFilter) error {
	where := requestFilter(filter)
	rows, err := tx.QueryContext(ctx, "SELECT "+requestColumns+` FROM logical_requests r
		LEFT JOIN sessions s ON s.session_row=r.session_row WHERE `+where.clause+
		" ORDER BY r.started_at DESC,r.id DESC", where.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	first := true
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := scanRequest(rows)
		if err != nil {
			return err
		}
		if err := writeJSONItem(writer, item, &first); err != nil {
			return err
		}
	}
	return rows.Err()
}

func writeJSONItem(writer io.Writer, item any, first *bool) error {
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if !*first {
		if _, err := writer.Write([]byte(",")); err != nil {
			return err
		}
	}
	*first = false
	_, err = writer.Write(encoded)
	return err
}

func encodeCSVExport(ctx context.Context, tx *sql.Tx, output io.Writer, filter usage.DashboardFilter) error {
	records, err := readDailyRecordSnapshot(ctx, tx, filter, defaultAggregationVersion)
	if err != nil {
		return err
	}
	writer := csv.NewWriter(output)
	if err := writer.Write([]string{"date", "source", "model", "project", "terminal", "input_tokens", "output_tokens", "cache_tokens", "estimated_cost_micro_usd"}); err != nil {
		return err
	}
	for _, item := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		cost := ""
		if item.EstimatedCostMicroUSD != nil {
			cost = strconv.FormatInt(*item.EstimatedCostMicroUSD, 10)
		}
		if err := writer.Write([]string{item.Date, item.SourceTool, item.Model, item.Project, item.Terminal,
			strconv.FormatInt(item.InputTokens, 10), strconv.FormatInt(item.OutputTokens, 10), strconv.FormatInt(item.CacheTokens, 10), cost}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
