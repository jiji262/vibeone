package pricing

import "strings"

// modelIDRoutePrefixes 是客户端或上游在模型名前加的路由前缀(如 Codex 记下的 chatgpt/gpt-5.6-sol)。
// 只影响查价的查找键,库里存的原始模型名不变。区分大小写,只去掉一层。
var modelIDRoutePrefixes = []string{"chatgpt/", "openai/", "anthropic/"}

// NormalizeModelID 返回查价用的模型名:去掉首尾空白与一层已知路由前缀。
// 精选表、用户别名与社区价三路查找共用这一个函数,同一次调用在各处落到同一个键上。
func NormalizeModelID(model string) string {
	trimmed := strings.TrimSpace(model)
	for _, prefix := range modelIDRoutePrefixes {
		if rest, found := strings.CutPrefix(trimmed, prefix); found {
			return strings.TrimSpace(rest)
		}
	}
	return trimmed
}

// KnowsModel 判断精选表在任何路由、任何时段是否收录过该模型名(含别名,按归一化比较)。
// 社区价兜底只在这里为 false 时才启用:精选表认识但调用时刻落在价格空档,不能拿别处的价来填。
func (catalog Catalog) KnowsModel(provider, model string) bool {
	normalized := NormalizeModelID(model)
	for _, entry := range catalog.Entries {
		if entry.Provider == provider && matchesModel(entry, normalized) {
			return true
		}
	}
	return false
}
