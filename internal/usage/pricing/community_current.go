package pricing

import "context"

// CurrentCommunity 返回当前可用的社区价表。下载与内置副本由后续批次接入,在那之前
// 一律返回 nil:只按精选表计价,结果与接入前完全一致。只在 ctx 结束时返回错误。
func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}
