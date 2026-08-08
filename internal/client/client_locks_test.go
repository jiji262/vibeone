package client

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestClientTakeoverLocksSerializesSameClientID 复现 finding #1 的根因:
// 同一 clientID 的两次 Apply/Restore/Sync 调用必须互斥,不能并发落地,
// 否则 rename 落地顺序不确定,后写会覆盖用户最新意图。
func TestClientTakeoverLocksSerializesSameClientID(t *testing.T) {
	locks := newClientTakeoverLocks()
	var active int32
	var overlapped int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := locks.lock("claude-code")
			defer unlock()
			if atomic.AddInt32(&active, 1) > 1 {
				atomic.StoreInt32(&overlapped, 1)
			}
			time.Sleep(2 * time.Millisecond)
			atomic.AddInt32(&active, -1)
		}()
	}
	wg.Wait()
	if atomic.LoadInt32(&overlapped) != 0 {
		t.Fatal("同一 clientID 的并发调用不应重叠执行")
	}
}

// TestClientTakeoverLocksAllowsDifferentClientIDsConcurrently 确认锁按
// clientID 隔离,不会把互不相关的客户端(如 claude-code 与 codex)也串行化。
func TestClientTakeoverLocksAllowsDifferentClientIDsConcurrently(t *testing.T) {
	locks := newClientTakeoverLocks()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for _, id := range []string{"claude-code", "codex"} {
		wg.Add(1)
		go func(clientID string) {
			defer wg.Done()
			unlock := locks.lock(clientID)
			defer unlock()
			started <- struct{}{}
			<-release
		}(id)
	}
	// 两把不同 clientID 的锁应几乎同时都能拿到,不互相等待。
	timeout := time.After(2 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-timeout:
			t.Fatal("不同 clientID 的锁不应互相阻塞")
		}
	}
	close(release)
	wg.Wait()
}
