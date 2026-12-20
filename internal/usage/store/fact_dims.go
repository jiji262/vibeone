package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// dimTable 是一张维度表:全部列合起来唯一,事实行只存它的整数编号。
type dimTable struct {
	name    string
	columns []string
}

var (
	projectDims = newDimTable("projects", "project,working_dir")
	sessionDims = newDimTable("session_dims", `source_tool,device_id,device_name,device_os,
		terminal_id,terminal_device_id,terminal_name,terminal_kind,primary_model,models_json,status,capture_level`)
	requestDims = newDimTable("request_dims", `source_tool,provider,model,device_id,device_name,device_os,
		terminal_id,terminal_device_id,terminal_name,terminal_kind,status,capture_level`)
	attemptDims = newDimTable("attempt_dims", `source_tool,provider,model,billing_surface,region,tier,
		device_id,device_name,device_os,terminal_id,terminal_device_id,terminal_name,terminal_kind,
		attempt_number,tool_calls,status,http_status,error,capture_level,
		cost_covered,cost_formula,cost_unknown_reason,pricing_snapshot_id,cost_source`)
	bucketDims = newDimTable("bucket_dims", `source_tool,model,project,device_id,terminal_id,
		capture_level,provenance_sources_json`)
)

func newDimTable(name, columns string) dimTable {
	fields := strings.FieldsFunc(columns, func(char rune) bool { return strings.ContainsRune(", \t\n", char) })
	return dimTable{name: name, columns: fields}
}

// dimInterner 把维度值换成编号。编号缓存只在一个事务内有效:回滚后新插入的编号就不存在了。
type dimInterner struct {
	tx  *sql.Tx
	ids map[string]int64
}

func newDimInterner(tx *sql.Tx) *dimInterner {
	return &dimInterner{tx: tx, ids: make(map[string]int64)}
}

func (interner *dimInterner) intern(ctx context.Context, table dimTable, values []any) (int64, error) {
	key := table.name + fmt.Sprintf("%#v", values)
	if id, cached := interner.ids[key]; cached {
		return id, nil
	}
	var id int64
	lookup := "SELECT id FROM " + table.name + " WHERE " + strings.Join(table.columns, "=? AND ") + "=?"
	err := interner.tx.QueryRowContext(ctx, lookup, values...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		insert := "INSERT INTO " + table.name + "(" + strings.Join(table.columns, ",") + ") VALUES (" +
			placeholders(len(values)) + ") RETURNING id"
		err = interner.tx.QueryRowContext(ctx, insert, values...).Scan(&id)
	}
	if err != nil {
		return 0, fmt.Errorf("intern %s: %w", table.name, err)
	}
	interner.ids[key] = id
	return id, nil
}
