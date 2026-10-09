package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/pricing"
)

// migrationFollowUps 是纯 SQL 写不成幂等的迁移步骤:紧跟同名迁移文件、在同一事务里
// 执行,之后的迁移文件照常可以引用这里补上的列。
var migrationFollowUps = map[string]func(context.Context, *sql.Tx) error{
	"migrations/015_cost_source.sql": migrateCostSource,
}

type migrationStatement struct {
	query string
	args  []any
}

// migrateCostSource 补 cost_source 列与补价筛选索引,并把迁移前已定价的行一次性标为
// 精选价:社区价兜底在此之前不存在,已定价的只可能来自精选表。回填由标记表钉成一次性,
// 否则每次开库都会把之后写入的空来源行改掉。
func migrateCostSource(ctx context.Context, tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('network_attempts')
		WHERE name='cost_source')`).Scan(&present); err != nil {
		return fmt.Errorf("inspect network_attempts columns: %w", err)
	}
	statements := []migrationStatement{
		{query: `CREATE INDEX IF NOT EXISTS network_attempts_cost_source_idx ON network_attempts(cost_source, id)`},
		{query: `UPDATE network_attempts SET cost_source=? WHERE cost_covered=1 AND cost_source=''
			AND NOT EXISTS (SELECT 1 FROM cost_source_backfill_done)`, args: []any{string(pricing.CostSourceCatalog)}},
		{query: `INSERT OR IGNORE INTO cost_source_backfill_done(done) VALUES (1)`},
	}
	if !present {
		addColumn := migrationStatement{query: `ALTER TABLE network_attempts ADD COLUMN cost_source TEXT NOT NULL DEFAULT ''`}
		statements = append([]migrationStatement{addColumn}, statements...)
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return fmt.Errorf("migrate network_attempts.cost_source: %w", err)
		}
	}
	return nil
}
