package client

import "sync"

// clientTakeoverLocks 按 clientID 串行化 Apply/Restore/Sync 调用。
// StartProxy 的自动接管(后台 goroutine)与用户通过 UI 触发的
// ApplyClientTakeover/RestoreClientTakeover/SaveUserConfig 彼此独立,
// 若不互斥,两次针对同一 clientID 的写盘可能以任意顺序落地(rename 顺序不定),
// 导致后写覆盖用户最新意图(见分支终审 finding #1)。
// syncClaudeIntegrations 只涉及 Claude 生态文件,统一以 ClientClaudeCode
// 作为串行化 key,与 claude-code 的 Apply/Restore 互斥。
type clientTakeoverLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func newClientTakeoverLocks() *clientTakeoverLocks {
	return &clientTakeoverLocks{locks: make(map[string]*sync.Mutex)}
}

// lock 返回该 clientID 专属锁并加锁,调用方需 defer 返回值完成解锁。
func (c *clientTakeoverLocks) lock(clientID string) func() {
	c.mu.Lock()
	m, ok := c.locks[clientID]
	if !ok {
		m = &sync.Mutex{}
		c.locks[clientID] = m
	}
	c.mu.Unlock()
	m.Lock()
	return m.Unlock
}
