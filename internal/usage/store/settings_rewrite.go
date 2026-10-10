package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

// RewriteLegacySettingsRow 把 key="usage" 那一行改写成当前的落盘形态,返回是否改写。
//
// main 构建严格解码这一行,本分支早期开发版写出的行带 communityPriceAutoUpdate、unknownModels 的
// count/reason 等键,main 读到就整份拒绝、用量功能起不来。设置只在用户操作时写入,启动时不改写,
// 这样的行就会一直留着。已是当前形态(按当前编码逐字节相同)时不写;改写只换形态、不改内容,
// 所以 revision 照常加一,但不发 usage:updated。解不开的行原样保留并返回错误。
func (store *Store) RewriteLegacySettingsRow(ctx context.Context) (bool, error) {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return false, err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	row, err := loadSettingsRowTx(ctx, tx)
	if err != nil || !row.exists {
		return false, err
	}
	settings := row.settings
	if err := usage.NormalizeSettings(&settings); err != nil {
		return false, err
	}
	encoded, err := encodePersistedSettings(settings)
	if err != nil {
		return false, fmt.Errorf("encode usage settings: %w", err)
	}
	if string(encoded) == row.encoded {
		return false, nil
	}
	if err := writeSettingsTx(ctx, tx, row.revision, string(encoded), settings); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
