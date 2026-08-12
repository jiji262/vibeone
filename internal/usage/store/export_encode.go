package store

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"time"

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
		LEFT JOIN sessions s ON s.id=r.session_id WHERE `+where.clause+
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
	writer := csv.NewWriter(output)
	if err := writer.Write(exportCSVHeader); err != nil {
		return err
	}
	if err := streamSessionsCSV(ctx, tx, writer, filter); err != nil {
		return err
	}
	if err := streamRequestsCSV(ctx, tx, writer, filter); err != nil {
		return err
	}
	writer.Flush()
	return writer.Error()
}

var exportCSVHeader = []string{"entity_type", "id", "session_id", "source", "model", "project", "started_at", "ended_at", "tokens"}

func streamSessionsCSV(ctx context.Context, tx *sql.Tx, writer *csv.Writer, filter usage.DashboardFilter) error {
	where := sessionFilter(filter)
	rows, err := tx.QueryContext(ctx, "SELECT "+sessionColumns+" FROM sessions s WHERE "+where.clause, where.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			return err
		}
		row := []string{"session", item.ID, "", item.SourceID, item.PrimaryModel, item.Project,
			item.StartedAt.Format(time.RFC3339Nano), item.EndedAt.Format(time.RFC3339Nano), strconv.FormatInt(tokenTotal(item.TokenUsage), 10)}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

func streamRequestsCSV(ctx context.Context, tx *sql.Tx, writer *csv.Writer, filter usage.DashboardFilter) error {
	where := requestFilter(filter)
	rows, err := tx.QueryContext(ctx, "SELECT "+requestColumns+` FROM logical_requests r
		LEFT JOIN sessions s ON s.id=r.session_id WHERE `+where.clause, where.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return err
		}
		row := []string{"request", item.ID, item.SessionID, item.SourceID, item.Model, "",
			item.StartedAt.Format(time.RFC3339Nano), item.EndedAt.Format(time.RFC3339Nano), strconv.FormatInt(tokenTotal(item.TokenUsage), 10)}
		if err := writer.Write(row); err != nil {
			return err
		}
	}
	return rows.Err()
}
