package relay

import "sync"

// maxGuardObservations 限制进程内记录的组合数;类别都是有限集,只有 Origin 的 scheme 可被
// 客户端任意构造,上限防止刷日志。到上限后只再记一行提示。
const maxGuardObservations = 64

// guardObservation 是一条观察:请求事实 + 判定结果,整体作去重键。
type guardObservation struct {
	facts   guardFacts
	rule    guardRule
	blocked bool
}

// guardObservations 让每种组合在进程内只记一行日志(挂在 Host 上,Stop/Start 不重置)。
// 方法均 nil 安全。
type guardObservations struct {
	mu   sync.Mutex
	seen map[guardObservation]struct{}
	full bool
	logf func(format string, args ...any)
}

func newGuardObservations(logf func(format string, args ...any)) *guardObservations {
	return &guardObservations{seen: map[guardObservation]struct{}{}, logf: logf}
}

// observe 在组合首次出现时记一行;到上限时记一行提示,之后的新组合不再记录。
func (observations *guardObservations) observe(item guardObservation) {
	if observations == nil {
		return
	}
	first, capped := observations.record(item)
	if capped {
		observations.logf("relay 入口观察的组合数已达上限 %d,之后的新组合不再记录", maxGuardObservations)
	}
	if !first {
		return
	}
	action := "pass"
	if item.blocked {
		action = "block"
	}
	facts := item.facts
	observations.logf("relay 入口观察(每种组合只记一次): method=%s route=%s origin=%s sec_fetch_site=%s "+
		"content_type=%s host=%s websocket=%t rule=%s action=%s", facts.method, facts.route, facts.origin,
		facts.fetchSite, facts.contentType, facts.host, facts.websocket, item.rule, action)
}

// record 返回 item 是否首次出现,以及本次是否刚好撞到上限(只报告一次)。
func (observations *guardObservations) record(item guardObservation) (first bool, capped bool) {
	observations.mu.Lock()
	defer observations.mu.Unlock()
	if _, ok := observations.seen[item]; ok {
		return false, false
	}
	if len(observations.seen) >= maxGuardObservations {
		capped = !observations.full
		observations.full = true
		return false, capped
	}
	observations.seen[item] = struct{}{}
	return true, false
}

// warnf 直接记一行(非回环监听等启动期提示)。
func (observations *guardObservations) warnf(format string, args ...any) {
	if observations != nil {
		observations.logf(format, args...)
	}
}
