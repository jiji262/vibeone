package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrationFollowUps 是纯 SQL 写不成幂等的迁移步骤:紧跟同名迁移文件、在同一事务里
// 执行,之后的迁移文件照常可以引用这里补上的列。
var migrationFollowUps = map[string]func(context.Context, *sql.Tx) error{
	"migrations/015_cost_source.sql": migrateCostSource,
}

// migrateCostSource 补 cost_source 列与按来源统计的索引。不回填旧行:迁移前定的价都来自精选表,
// 而读侧只认 cost_source='litellm',空来源与 catalog 对所有查询等价;回填会改写全部已定价行,
// 让首次开库阻塞数十秒(真机 54 万行实测),首个查询必超时。
func migrateCostSource(ctx context.Context, tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('network_attempts')
		WHERE name='cost_source')`).Scan(&present); err != nil {
		return fmt.Errorf("inspect network_attempts columns: %w", err)
	}
	statements := []string{
		`CREATE INDEX IF NOT EXISTS network_attempts_cost_source_idx ON network_attempts(cost_source, id)`,
	}
	if !present {
		statements = append([]string{
			`ALTER TABLE network_attempts ADD COLUMN cost_source TEXT NOT NULL DEFAULT ''`,
		}, statements...)
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate network_attempts.cost_source: %w", err)
		}
	}
	return nil
}
