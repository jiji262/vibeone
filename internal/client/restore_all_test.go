package client

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/license"
)

// restoreAllTimeout 只是防止测试永久挂住的兜底,不参与任何断言的时序判断。
const restoreAllTimeout = 20 * time.Second

const takenOverOriginal = `{"env":{"FOO":"bar"}}`

func runRestoreAll(t *testing.T, service *ProxyService, opts RestoreAllOptions) (ManagedFootprint, error) {
	t.Helper()
	type outcome struct {
		footprint ManagedFootprint
		err       error
	}
	done := make(chan outcome, 1)
	go func() {
		footprint, err := service.RestoreAllManaged(opts)
		done <- outcome{footprint, err}
	}()
	select {
	case result := <-done:
		return result.footprint, result.err
	case <-time.After(restoreAllTimeout):
		t.Fatal("全部还原没有返回(多半是持 lifecycleMu 时又调了 StopProxy)")
		return ManagedFootprint{}, nil
	}
}

func assertFileContent(t *testing.T, path string, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s 内容不符:\n got %q\nwant %q", path, got, want)
	}
}

func assertNoSnapshotEntry(t *testing.T, clientID string) {
	t.Helper()
	captured, _, err := clientsengine.SnapshotInfo(clientID)
	if err != nil || captured {
		t.Fatalf("%s 的快照条目应已丢弃, got captured=%t err=%v", clientID, captured, err)
	}
}

// 授权失效时 StartProxy 被闸门拦下,全部还原必须照样能做——这是崩溃后唯一的应用内出口。
func TestRestoreAllWorksWithoutLicense(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := takeOverClaude(t, service, home)
	service.license = license.NewManager(filepath.Join(t.TempDir(), "license.json"), nil, "1.0.0")
	if _, err := service.StartProxy(); err == nil || !strings.Contains(err.Error(), "激活") {
		t.Fatalf("前提:未激活时 StartProxy 应被授权闸门拦下, got %v", err)
	}

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	assertNoSnapshotEntry(t, serverconfig.ClientClaudeCode)
}

// 按快照条目还原,不看接管开关,也不读 config.yaml:配置坏了(读取时只会退回默认配置)也要还原。
func TestRestoreAllRestoresByManifestNotBinding(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := takeOverClaude(t, service, home)
	broken := "clients: [broken"
	if err := os.WriteFile(service.configPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	footprint, err := runRestoreAll(t, service, RestoreAllOptions{})
	if err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	assertNoSnapshotEntry(t, serverconfig.ClientClaudeCode)
	assertFileContent(t, service.configPath, broken)
	if copies, _ := filepath.Glob(service.configPath + ".corrupt-*"); len(copies) != 0 {
		t.Fatalf("主路径不应读取 config.yaml, 却留下了副本 %v", copies)
	}
	if footprint.Pending {
		t.Fatalf("还原后托管清单不应再有待还原项: %+v", footprint)
	}
}

// 全部还原的每一步都在 lifecycleMu 内执行(StartProxy / StopProxy / 退出都拿这把锁),
// 用 TryLock 做确定性握手,不靠时间窗。
func TestRestoreAllSerializesWithStartProxy(t *testing.T) {
	service, home := residueTestService(t)
	takeOverClaude(t, service, home)
	entered, release := make(chan struct{}), make(chan struct{})
	original := trustOps
	t.Cleanup(func() { trustOps = original })
	trustOps.RestoreCursorAccount = func(*ProxyService) error {
		close(entered)
		<-release
		return nil
	}

	done := make(chan error, 1)
	go func() {
		_, err := service.RestoreAllManaged(RestoreAllOptions{})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(restoreAllTimeout):
		t.Fatal("全部还原没有走到 Cursor 登录缓存还原")
	}
	if service.lifecycleMu.TryLock() {
		service.lifecycleMu.Unlock()
		close(release)
		t.Fatal("全部还原执行期间没有持有 lifecycleMu,会与启动/停止/退出交错")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	if !service.lifecycleMu.TryLock() {
		t.Fatal("全部还原返回后应释放 lifecycleMu")
	}
	service.lifecycleMu.Unlock()
}

// runningTakenOverService 造出「服务在运行、Claude Code 已接管」的现场。
func runningTakenOverService(t *testing.T) (*ProxyService, string) {
	t.Helper()
	service, home := residueTestService(t)
	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, takenOverOriginal)
	saved := saveEnabledClientConfig(t, service.store, serverconfig.ClientClaudeCode, func(cfg *serverconfig.Config) {
		cfg.BackendListenAddr = freeListenAddr(t)
		cfg.RelayListenAddr = freeListenAddr(t)
	})
	if err := clientsengine.Apply(serverconfig.ClientClaudeCode, saved.Clients[serverconfig.ClientClaudeCode], "http://"+saved.RelayListenAddr); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}
	service.backendHost, service.relayHost = newRunningBackendAndRelay(t, service.store)
	return service, claudePath
}

// 服务在运行时先走停止服务的同一套步骤;持锁时调用 StopProxy 会因锁不可重入而永久卡死。
func TestRestoreAllWhileRunningDoesNotDeadlock(t *testing.T) {
	service, claudePath := runningTakenOverService(t)
	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	if service.backendHost.IsRunning() || service.relayHost.IsRunning() {
		t.Fatal("服务在运行时,全部还原应先停掉服务")
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	if state := service.GetState(); state.LastError != "" {
		t.Fatalf("顺利还原后不应留下 LastError, got %q", state.LastError)
	}
}

// 停服那一步的客户端恢复失败(会记下 LastError)时,全部还原按快照条目再还原一次;重试成功就不能
// 留着那条已经过时的「客户端配置恢复失败」。
func TestRestoreAllClearsStopRestoreErrorAfterRetry(t *testing.T) {
	service, claudePath := runningTakenOverService(t)
	realInfo := clientSnapshotInfo
	t.Cleanup(func() { clientSnapshotInfo = realInfo })
	clientSnapshotInfo = func(string) (bool, int64, error) { return false, 0, errors.New("模拟 manifest 读取失败") }

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	if state := service.GetState(); state.LastError != "" {
		t.Fatalf("重试成功后不应留下停服时的 LastError, got %q", state.LastError)
	}
}

// homeFingerprint 记下主目录下每个文件的内容摘要与修改时间,用来证明「什么也没写」。
func homeFingerprint(t *testing.T, home string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		result[path] = fmt.Sprintf("%x@%d", sha256.Sum256(data), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatalf("遍历主目录失败: %v", err)
	}
	return result
}

// 退出已经还原过(C01 的 Forget 让条目清空),之后再全部还原必须是空操作:不写任何文件、不报错。
func TestRestoreAllIdempotent(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := takeOverClaude(t, service, home)
	service.ShutdownForQuit()
	assertFileContent(t, claudePath, takenOverOriginal)

	before := homeFingerprint(t, home)
	for round := 0; round < 2; round++ {
		if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
			t.Fatalf("第 %d 次全部还原: %v", round+1, err)
		}
	}
	after := homeFingerprint(t, home)
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("空操作的全部还原改动了文件:\nbefore %v\nafter  %v", before, after)
	}
}

// Wails 绑定调用会 recover 住 panic:全部还原中途 panic 时 lifecycleMu 必须照样释放,
// 否则之后的启动、停止、退出(ShutdownForQuit 等这把锁没有超时)全部卡死。
func TestRestoreAllReleasesLifecycleLockOnPanic(t *testing.T) {
	service, _ := residueTestService(t)
	original := trustOps
	t.Cleanup(func() { trustOps = original })
	trustOps.RestoreCursorAccount = func(*ProxyService) error { panic("模拟还原中途 panic") }

	func() {
		defer func() { _ = recover() }()
		_, _ = service.RestoreAllManaged(RestoreAllOptions{})
	}()
	if !service.lifecycleMu.TryLock() {
		t.Fatal("全部还原 panic 后 lifecycleMu 没有释放")
	}
	service.lifecycleMu.Unlock()
}

// 服务已停时,停服留下的「客户端配置恢复失败」同样会被全部还原的重试取代,成功后不能再挂在界面上。
func TestRestoreAllClearsStopRestoreErrorWhenStopped(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := takeOverClaude(t, service, home)
	realInfo := clientSnapshotInfo
	t.Cleanup(func() { clientSnapshotInfo = realInfo })
	clientSnapshotInfo = func(string) (bool, int64, error) { return false, 0, errors.New("模拟 manifest 读取失败") }
	// 钉住旧行为:停服留下的 LastError 文本逐字不变(只多记一个出处标记)。
	const stopRestoreError = "服务已停止，但客户端配置恢复失败: 模拟 manifest 读取失败"
	if _, err := service.StopProxy(); err == nil || service.GetState().LastError != stopRestoreError {
		t.Fatalf("前提:停服时客户端恢复失败应留下 LastError, err=%v got %q", err, service.GetState().LastError)
	}
	clientSnapshotInfo = realInfo

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	if state := service.GetState(); state.LastError != "" {
		t.Fatalf("全部还原成功后不应留下停服时的恢复失败, got %q", state.LastError)
	}
}

// 其它错误(例如自启被授权闸门拦下的原因)不归全部还原管:服务没在运行时照旧留着。
func TestRestoreAllKeepsUnrelatedLastErrorWhenStopped(t *testing.T) {
	service, _ := residueTestService(t)
	const startFailure = "尚未激活，请先输入激活码"
	service.setLastError(errors.New(startFailure))

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	if got := service.GetState().LastError; got != startFailure {
		t.Fatalf("与客户端恢复无关的 LastError 不应被清掉, got %q", got)
	}
}
