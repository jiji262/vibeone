package config

// SubscribeReload 只在热重载(config.yaml 在应用外被改动且成功加载)时回调,返回取消订阅函数。
// 显式保存与后台写入不触发:它们的调用方清楚自己改了什么,需要广播时自己广播。
// 回调在触发热重载的 goroutine 里同步执行(此时已释放 reloadMu),不得长时间阻塞。
func (manager *Manager) SubscribeReload(listener func(Config)) func() {
	if manager == nil || listener == nil {
		return func() {}
	}
	return manager.addListener(&manager.reloadListeners, listener)
}

func (manager *Manager) notifyReload(cfg Config) {
	callListeners(manager.copyListeners(&manager.reloadListeners), cfg)
}

// addListener 追加一个订阅;取消时只把它的位置置空,不挪动其余订阅的下标。
func (manager *Manager) addListener(list *[]func(Config), listener func(Config)) func() {
	manager.listenersMu.Lock()
	*list = append(*list, listener)
	index := len(*list) - 1
	manager.listenersMu.Unlock()
	return func() {
		manager.listenersMu.Lock()
		defer manager.listenersMu.Unlock()
		if index < 0 || index >= len(*list) {
			return
		}
		(*list)[index] = nil
	}
}

// copyListeners 在锁内拷一份订阅列表,回调在锁外执行,回调里再订阅或取消不会死锁。
func (manager *Manager) copyListeners(list *[]func(Config)) []func(Config) {
	manager.listenersMu.RLock()
	defer manager.listenersMu.RUnlock()
	return append([]func(Config){}, (*list)...)
}

func callListeners(listeners []func(Config), cfg Config) {
	for _, listener := range listeners {
		if listener != nil {
			listener(cfg)
		}
	}
}
