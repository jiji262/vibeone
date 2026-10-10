package store

import (
	"context"

	"cursor/internal/usage/pricing"
)

// RewriteLegacySettingsRow 把 key="usage" 那一行改写成当前的落盘形态,返回是否改写。
//
// main 构建严格解码这一行,本分支早期开发版写出的行带 communityPriceAutoUpdate、unknownModels 的
// count/reason 等键,main 读到就整份拒绝、用量功能起不来;上一版写出的行还可能带 main 校验不过的
// 模型别名,main 的设置页整个不可用。设置只在用户操作时写入,启动时不改写,这样的行就会一直留着。
// 已是当前形态(按当前编码逐字节相同)时不写;改写只换存放方式、不改内容,所以 revision 照常加一,
// 但不发 usage:updated。解不开的行原样保留并返回错误。
func (store *Store) RewriteLegacySettingsRow(ctx context.Context) (bool, error) {
	return store.rewriteSettingsRow(ctx)
}

// PrepareSettingsForCatalogInstall 在「检查价格表」安装候选表之前调用。已安装表与 main 构建共用,
// 装上后 main 就拿它校验 usage 行里的别名;所以先按「main 现在加载的表(已安装文件,没有才是内置表)与
// 候选表都放行」重新分一次别名,再安装。安装成功后调用方立刻按新装的表 RewriteLegacySettingsRow 一次,
// 把新表认得、旧表不认的别名挪回 usage 行;安装失败只是多挪了几条到独立行,下一次写入会按实际装着的表挪回来。
// 没有设置行时什么都不写。
func (store *Store) PrepareSettingsForCatalogInstall(ctx context.Context, candidate pricing.Catalog) error {
	_, err := store.rewriteSettingsRow(ctx, candidate)
	return err
}

func (store *Store) rewriteSettingsRow(ctx context.Context, extra ...pricing.Catalog) (bool, error) {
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
	write, err := newSettingsWrite(row.revision, row.settings, extra...)
	if err != nil {
		return false, err
	}
	if write.usageRow == row.encoded {
		return false, nil
	}
	if err := writeSettingsTx(ctx, tx, write); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
