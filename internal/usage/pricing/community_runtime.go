package pricing

import "context"

// CurrentCommunity 返回生效的社区价格表;没有配置拉取器时返回 nil(只用精选表)。
// 只在 ctx 结束时返回错误;读取失败由拉取器自行回退内置副本并记 app.log。
func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error) {
	if updater.community == nil {
		return nil, ctx.Err()
	}
	return updater.community.Current(ctx)
}

// CommunityStatus 报告社区价格表副本状态,供设置页展示。
func (updater *Updater) CommunityStatus(ctx context.Context) (CommunityStatus, error) {
	if updater.community == nil {
		return CommunityStatus{}, ctx.Err()
	}
	return updater.community.Status(ctx)
}
