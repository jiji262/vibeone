package client

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// hangGuardTimeout 只用于「必须完成」方向，不是性能预算。
const hangGuardTimeout = 10 * time.Second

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
	// 必须按函数体逐个断言：对整文件 grep 时，Ensure 里那两处就能让断言通过，
	// Remove 一处不写也照样绿 —— 那正是这条守卫上一版漏掉 Remove 的原因。
	for _, marker := range []string{
		"func (s *ProxyService) EnsureCursorCATrust(ctx context.Context) (CursorCAStatus, error) {",
		"func (s *ProxyService) RemoveCursorCATrust(ctx context.Context) (CursorCAStatus, error) {",
	} {
		body := funcBody(t, text, marker)
		// spec §5 要求外部命令前后各查一次，所以是两处而不是一处。
		if got := strings.Count(body, "s.quitting.Load()"); got < 2 {
			t.Fatalf("%s 只有 %d 处 quitting 检查，spec §5 要求外部命令前后各查一次", marker, got)
		}
	}
}

// funcBody 切出以 marker 开头、到下一个顶层 func 为止的函数体。
// 与 cursor_ca_test.go 的 applyProxySettingsBody 同一手法。
func funcBody(t *testing.T, source, marker string) string {
	t.Helper()
	start := strings.Index(source, marker)
	if start < 0 {
		t.Fatalf("未找到 %s", marker)
	}
	rest := source[start+len(marker):]
	end := strings.Index(rest, "\nfunc ")
	if end < 0 {
		return rest
	}
	return rest[:end]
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

// GetCursorCAStatus 必须用 certMu.TryLock()，不能用 Lock()。
//
// 反过来会死锁 UX：EnsureCursorCATrust/RemoveCursorCATrust 持 certMu 阻塞在系统
// 授权框上（用户不作为可无限久），此时任何状态查询如果也去抢 certMu，就会继承那个
// 阻塞时长——Task 11 的证书设置 UI 会拿这个入口做轮询展示，前端的 withApiLogging
// 没有超时，那次调用会永不返回。这里用真实的持锁 + goroutine 复现，不是源码断言：
// 死锁类问题只有跑起来才能证明「真的不会等」。
func TestGetCursorCAStatusDoesNotBlockWhileCertMuIsHeld(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	// 模拟 EnsureCursorCATrust/RemoveCursorCATrust 正卡在系统授权框上：
	// 直接持有 certMu 且久久不放。
	service.certMu.Lock()
	defer service.certMu.Unlock()

	result := make(chan CursorCAStatus, 1)
	go func() { result <- service.GetCursorCAStatus() }()

	select {
	case status := <-result:
		if status.LastError == "" {
			t.Fatalf("锁被占用且无缓存时应返回带提示的占位状态，实际 %#v", status)
		}
		if status.ProbeFailed {
			t.Fatal("锁被占用不是探测失败，不应设 ProbeFailed——那会误导成「无法检测证书状态」")
		}
		if status.State == "" {
			t.Fatal("占位状态也必须回填 State，否则前端拿到空字符串会静默显示成 unsupported")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("GetCursorCAStatus 在 certMu 被占用期间阻塞了——应立即返回缓存或占位态，不能等锁")
	}
}

// 装证书与停服不共用锁：写设置、注入登录缓存期间服务停了，停服那边的清理可能已经跑完，
// 不自己撤掉就会留下指向死端口的代理设置和占位登录。
func TestEnsureCursorCATrustUndoesTakeoverWhenServiceStopsMeanwhile(t *testing.T) {
	rec := &recordingBackend{proxyRunning: true}
	backend := rec.backend()
	inject := backend.InjectCursorAccount
	backend.InjectCursorAccount = func(service *ProxyService) error {
		rec.proxyRunning = false
		return inject(service)
	}
	swapTrustBackend(t, backend)
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}
	rest := rec.calls[indexOf(rec.calls, "injectaccount")+1:]
	if !contains(rest, "clearsettings") || !contains(rest, "restoreaccount") {
		t.Fatalf("服务已停，必须撤掉刚写的代理设置与登录缓存，实际 %v", rec.calls)
	}
}

// 「备份再覆盖」与「还原再删备份」必须互斥：还原插在中间会删掉备份，随后写进去的占位登录就再也还原不了。
func TestCursorAccountInjectAndRestoreAreExclusive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	service := &ProxyService{}
	done := make(chan error, 2)
	cursorAccountMu.Lock()
	unlock := sync.OnceFunc(cursorAccountMu.Unlock) // 断言失败也要放开，别把包里其他用例一起卡死
	defer unlock()
	go func() { done <- service.injectCursorAccountState() }()
	go func() { done <- service.restoreCursorAccountState() }()
	waitForCursorAccountLock(t, "injectCursorAccountState", "restoreCursorAccountState")
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Errorf("没拿到锁就动了文件: %v %v", entries, err)
	}
	unlock()
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// waitForCursorAccountLock 靠调用栈确认这些函数都停在取锁上，不靠 sleep。
func waitForCursorAccountLock(t *testing.T, functions ...string) {
	t.Helper()
	deadline := time.Now().Add(hangGuardTimeout)
	buffer := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		blocked := 0
		for _, stack := range strings.Split(string(buffer[:runtime.Stack(buffer, true)]), "\n\n") {
			for _, function := range functions {
				if strings.Contains(stack, "(*ProxyService)."+function+"(") && strings.Contains(stack, "sync.(*Mutex).Lock") {
					blocked++
				}
			}
		}
		if blocked == len(functions) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("%v 没有停在取锁上", functions)
}
