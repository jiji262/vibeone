package client

import "strings"

// loadPersistedModelTestResults 在首次查询或测速时读一次落盘结果并入内存。
// 文件有条数上限,成本与历史量无关;放在首次调用而不是构造期,不拖慢启动。
// 未配置路径(零值 ProxyService、测试默认)时什么都不做,返回 nil。
func (s *ProxyService) loadPersistedModelTestResults() *modelTestStore {
	s.modelTestStoreOnce.Do(func() {
		path := strings.TrimSpace(s.modelTestStorePath)
		if path == "" {
			return
		}
		store := newModelTestStore(path)
		s.mergeRestoredModelTestResults(store.load())
		s.modelTestPersist = store
	})
	return s.modelTestPersist
}

// mergeRestoredModelTestResults 只填空位:本进程已有的同一渠道结果更新,不被旧结果覆盖。
func (s *ProxyService) mergeRestoredModelTestResults(restored []ModelAdapterTestResult) {
	s.modelTestMu.Lock()
	defer s.modelTestMu.Unlock()
	if s.modelTestResults == nil {
		s.modelTestResults = make(map[string]ModelAdapterTestResult)
	}
	for _, result := range restored {
		if _, exists := s.modelTestResults[result.AdapterID]; !exists {
			s.modelTestResults[result.AdapterID] = result
		}
	}
}

// finishModelAdapterTest 先按原样存内存并广播,再在锁外落盘;落盘副本脱敏且不含原始响应。
func (s *ProxyService) finishModelAdapterTest(result ModelAdapterTestResult, apiKey string) {
	s.storeAndEmitModelAdapterTestResult(result)
	if store := s.loadPersistedModelTestResults(); store != nil {
		store.record(result, apiKey)
	}
}
