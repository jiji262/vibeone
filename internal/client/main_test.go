package client

import (
	"slices"
	"sync"
	"testing"

	"cursor/internal/testhome"
)

// nodeCACertCalls 记录测试进程对系统级 NODE_EXTRA_CA_CERTS 的写入/清理请求。
// 真实实现会经 launchctl 改动开发机登录会话的环境变量,测试进程一律换成它。
var nodeCACertCalls struct {
	sync.Mutex
	calls []string
}

func recordNodeCACertCall(call string) error {
	nodeCACertCalls.Lock()
	defer nodeCACertCalls.Unlock()
	nodeCACertCalls.calls = append(nodeCACertCalls.calls, call)
	return nil
}

// takeNodeCACertCalls 返回并清空已记录的调用。
func takeNodeCACertCalls() []string {
	nodeCACertCalls.Lock()
	defer nodeCACertCalls.Unlock()
	calls := slices.Clone(nodeCACertCalls.calls)
	nodeCACertCalls.calls = nil
	return calls
}

func TestMain(m *testing.M) {
	// testhome.Main 会 os.Exit,替换必须在它之前完成。
	cursorSetSystemNodeExtraCACerts = func(path string) (func() error, error) { return nil, recordNodeCACertCall("set " + path) }
	cursorClearSystemNodeExtraCACerts = func() error { return recordNodeCACertCall("clear") }
	testhome.Main(m)
}
