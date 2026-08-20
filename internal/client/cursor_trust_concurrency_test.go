package client

import (
	"os"
	"strings"
	"testing"
)

// 证书操作必须用独立的 certMu，不能进 lifecycleMu：
// ShutdownForQuit 是裸锁无超时且被 Wails OnShutdown 同步调用，
// 用户在系统授权框前不作为时会让整个应用挂死。
//
// 这条只能用源码断言：死锁没法在单测里安全复现，而这个约束一旦被违反，
// 表现是「应用退出时卡住」——最难归因的一类故障。
func TestCertOperationsUseDedicatedMutex(t *testing.T) {
	source, err := os.ReadFile("cursor_trust.go")
	if err != nil {
		t.Fatalf("read cursor_trust.go: %v", err)
	}
	text := string(source)
	if !strings.Contains(text, "s.certMu.Lock()") {
		t.Fatal("EnsureCursorCATrust / RemoveCursorCATrust 必须持 certMu")
	}
	if strings.Contains(text, "s.lifecycleMu") {
		t.Fatal("证书路径不得触碰 lifecycleMu —— 会与退出流程死锁")
	}
	if !strings.Contains(text, "s.quitting.Load()") {
		t.Fatal("外部命令前必须检查 quitting，退出时要能拒绝新的证书操作")
	}
}

func TestCertMuIsDeclaredWithRationale(t *testing.T) {
	source, err := os.ReadFile("service.go")
	if err != nil {
		t.Fatalf("read service.go: %v", err)
	}
	text := string(source)
	if !strings.Contains(text, "certMu") {
		t.Fatal("ProxyService 需要声明 certMu")
	}
	// 注释是这条约束唯一的传承载体：下一个人照抄「退出钩子要串行」那条坑就会死锁。
	if !strings.Contains(text, "lifecycleMu") || !strings.Contains(text, "挂死") {
		t.Fatal("certMu 的声明必须带上「为什么不复用 lifecycleMu」的注释")
	}
}
