package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

func splitDeleteIdentity(identity string) (string, string) {
	for _, prefix := range []string{"session:", "request:"} {
		if strings.HasPrefix(identity, prefix) {
			return strings.TrimSuffix(prefix, ":"), strings.TrimPrefix(identity, prefix)
		}
	}
	return "", identity
}

func rowExists(ctx context.Context, tx *sql.Tx, table, id string) bool {
	if table != "sessions" && table != "logical_requests" {
		return false
	}
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=?)", id).Scan(&exists)
	return err == nil && exists
}

func relatedIDs(ctx context.Context, tx *sql.Tx, query string, ids []string) ([]string, error) {
	return relatedIDsArgs(ctx, tx, query, stringArgs(ids))
}

func relatedIDsArgs(ctx context.Context, tx *sql.Tx, query string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("resolve usage delete targets: %w", err)
	}
	defer rows.Close()
	items := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		items = append(items, id)
	}
	return uniqueStrings(items), rows.Err()
}

func deleteIDs(ctx context.Context, tx *sql.Tx, table string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	column, ok := deleteColumn(table)
	if !ok {
		return 0, fmt.Errorf("unsupported usage delete table %q", table)
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+column+" IN ("+
		placeholders(len(ids))+")", stringArgs(ids)...)
	if err != nil {
		return 0, fmt.Errorf("delete usage %s: %w", table, err)
	}
	return result.RowsAffected()
}

func deleteColumn(table string) (string, bool) {
	switch table {
	case "sessions", "logical_requests", "observations":
		return "id", true
	case "artifact_refs":
		return "entity_id", true
	default:
		return "", false
	}
}

func placeholders(count int) string {
	if count == 0 {
		return "NULL"
	}
	items := make([]string, count)
	for index := range items {
		items[index] = "?"
	}
	return strings.Join(items, ",")
}

func stringArgs(items []string) []any {
	result := make([]any, len(items))
	for index, item := range items {
		result[index] = item
	}
	return result
}

func uniqueStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok || item == "" {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func normalizedDeleteIdentities(items []string) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return uniqueStrings(result)
}
