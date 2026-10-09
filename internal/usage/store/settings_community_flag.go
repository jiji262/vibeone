package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"cursor/internal/logger"
	"cursor/internal/usage"
)

// communityAutoUpdateSettingsKey 是社区价自动更新开关在 settings 表里的独立行。
// 开关不写进 key="usage" 那一行:main 构建严格解码那一行,多一个键整个用量功能就起不来。
const communityAutoUpdateSettingsKey = "usage.communityPriceAutoUpdate"

// loadCommunityAutoUpdateTx 用独立行覆盖开关;没有这一行时保留 usage 行里的遗留值或默认值。
// 这一行解不开时同样保留,只记日志:一个展示开关不值得让整份设置读不出来。
func loadCommunityAutoUpdateTx(ctx context.Context, tx *sql.Tx, settings *usage.Settings) error {
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key=?`,
		communityAutoUpdateSettingsKey).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load community price auto-update: %w", err)
	}
	var enabled *bool
	if err := json.Unmarshal([]byte(encoded), &enabled); err != nil || enabled == nil {
		logger.Errorf("社区价自动更新开关行无法解析,沿用用量设置里的值: %q", encoded)
		return nil
	}
	settings.CommunityPriceAutoUpdate = *enabled
	return nil
}

// writeCommunityAutoUpdateTx 与 usage 行同事务写入;调用方须先确认 usage 行的 CAS 已成功。
func writeCommunityAutoUpdateTx(ctx context.Context, tx *sql.Tx, settings usage.Settings) error {
	encoded, err := json.Marshal(settings.CommunityPriceAutoUpdate)
	if err != nil {
		return fmt.Errorf("encode community price auto-update: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value_json,revision,updated_at) VALUES (?,?,1,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,revision=revision+1,updated_at=excluded.updated_at`,
		communityAutoUpdateSettingsKey, string(encoded), timestamp(settings.UpdatedAt)); err != nil {
		return fmt.Errorf("write community price auto-update: %w", err)
	}
	return nil
}
