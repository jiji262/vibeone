package relay

import "sync"

// onceSet 记录键是否首次出现,最多收 limit 个(进程内,挂在 Host 上,Stop/Start 不重置)。
// 到上限后不再收新键,只在第一次撞上限时报告 capped。并发安全。
type onceSet[K comparable] struct {
	mu    sync.Mutex
	seen  map[K]struct{}
	limit int
	full  bool
}

func newOnceSet[K comparable](limit int) *onceSet[K] {
	return &onceSet[K]{seen: map[K]struct{}{}, limit: limit}
}

// record 返回 key 是否首次出现,以及本次是否刚好撞到上限(只报告一次)。
func (set *onceSet[K]) record(key K) (first bool, capped bool) {
	set.mu.Lock()
	defer set.mu.Unlock()
	if _, ok := set.seen[key]; ok {
		return false, false
	}
	if len(set.seen) >= set.limit {
		capped = !set.full
		set.full = true
		return false, capped
	}
	set.seen[key] = struct{}{}
	return true, false
}
