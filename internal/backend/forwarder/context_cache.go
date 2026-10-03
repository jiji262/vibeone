// context_cache.go 把已解析的 context.json 常驻内存。
//
// 背景：history 的每一次 append 都要先把整份 context.json 读回来重新 json.Unmarshal。
// 单会话上下文在真机上是 0.2–2 MB，而 Cursor 的 plan 模式会同时开上百个子代理会话，
// 每秒上百次 append —— 读回 + 反序列化本身就是几十 MB/s 的垃圾，GC 把整个后端拖垮，
// 连 /healthz 都要几秒。缓存把「读盘 + 解析」换成一次 stat + 一次浅拷贝。
//
// 正确性：条目按 (size, mtime) 校验，文件被本进程以外的写者改动即失效；
// 命中与写回都发生在 conversation 锁内部，同一会话不会有并发写者。
package forwarder

import (
	"container/list"
	"os"
	"sync"
)

const (
	// conversationContextCacheMaxBytes 限制常驻的已解析 context 总量（按落盘字节估算）。
	conversationContextCacheMaxBytes int64 = 256 << 20
	// conversationContextCacheMaxItems 兜住条目数，避免大量极小会话把 map 撑爆。
	conversationContextCacheMaxItems = 1024
)

// contextFileStamp 是 context.json 的轻量指纹：只要 stat 一次即可判定缓存是否仍然有效。
type contextFileStamp struct {
	size            int64
	modTimeUnixNano int64
}

func statContextFile(path string) (contextFileStamp, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return contextFileStamp{}, false
	}
	return contextFileStamp{
		size:            info.Size(),
		modTimeUnixNano: info.ModTime().UnixNano(),
	}, true
}

type conversationContextCacheEntry struct {
	key     string
	stamp   contextFileStamp
	entries []HistoryEntry
	bytes   int64
	element *list.Element
}

type conversationContextCache struct {
	mu       sync.Mutex
	items    map[string]*conversationContextCacheEntry
	order    *list.List
	bytes    int64
	maxBytes int64
	maxItems int
}

func newConversationContextCache() *conversationContextCache {
	return &conversationContextCache{
		items:    make(map[string]*conversationContextCacheEntry),
		order:    list.New(),
		maxBytes: conversationContextCacheMaxBytes,
		maxItems: conversationContextCacheMaxItems,
	}
}

// Get 在指纹一致时返回条目的浅拷贝。拷贝的是 entry 头（每条约 120 字节），
// payload 字节切片是共享的——history entry 一经写入即只读，全仓没有原地改写。
func (cache *conversationContextCache) Get(path string, stamp contextFileStamp) ([]HistoryEntry, bool) {
	if cache == nil {
		return nil, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	item, ok := cache.items[path]
	if !ok || item == nil || item.stamp != stamp {
		return nil, false
	}
	cache.order.MoveToFront(item.element)
	return append([]HistoryEntry(nil), item.entries...), true
}

// Put 写入或替换缓存条目；entries 由调用方保证不再被修改（内部另存一份浅拷贝）。
func (cache *conversationContextCache) Put(path string, stamp contextFileStamp, entries []HistoryEntry, bytes int64) {
	if cache == nil {
		return
	}
	stored := append([]HistoryEntry(nil), entries...)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if item, ok := cache.items[path]; ok && item != nil {
		cache.bytes -= item.bytes
		item.stamp = stamp
		item.entries = stored
		item.bytes = bytes
		cache.bytes += bytes
		cache.order.MoveToFront(item.element)
		cache.evictLocked()
		return
	}
	item := &conversationContextCacheEntry{
		key:     path,
		stamp:   stamp,
		entries: stored,
		bytes:   bytes,
	}
	item.element = cache.order.PushFront(item)
	cache.items[path] = item
	cache.bytes += bytes
	cache.evictLocked()
}

// Invalidate 丢弃指定条目：写失败或落盘状态不可确认时必须调用，
// 否则下一次读会拿到与磁盘不一致的历史。
func (cache *conversationContextCache) Invalidate(path string) {
	if cache == nil {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.removeLocked(path)
}

func (cache *conversationContextCache) evictLocked() {
	for (cache.maxBytes > 0 && cache.bytes > cache.maxBytes) ||
		(cache.maxItems > 0 && len(cache.items) > cache.maxItems) {
		oldest := cache.order.Back()
		if oldest == nil {
			return
		}
		item, _ := oldest.Value.(*conversationContextCacheEntry)
		if item == nil {
			cache.order.Remove(oldest)
			continue
		}
		cache.removeLocked(item.key)
	}
}

func (cache *conversationContextCache) removeLocked(path string) {
	item, ok := cache.items[path]
	if !ok || item == nil {
		return
	}
	if item.element != nil {
		cache.order.Remove(item.element)
	}
	cache.bytes -= item.bytes
	delete(cache.items, path)
}
