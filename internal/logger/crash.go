package logger

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"cursor/internal/appdata"
)

// crashLogFileName 是 Go runtime 的 panic / fatal 唯一的落点。
// GUI 进程的 stderr 没有终端接收，不接管就等于崩溃现场直接丢弃，
// 用户能回传的只有一句"它突然消失了"。
const crashLogFileName = "crash.log"

var crashLogFile *os.File

// crashRedirectEnabled 决定 Init 是否接管 fd 2。go test 进程默认关闭:
// 接管后测试框架及其他测试写 stderr 的输出都会落进 crash.log。
var crashRedirectEnabled = !testing.Testing()

// redirectCrashOutput 把进程的 fd 2 接到 <logs>/crash.log，并打开全 goroutine 栈。
// 全程 fail-open：任何一步失败都只记一条日志，不影响应用启动。
func redirectCrashOutput() {
	path := filepath.Join(appdata.LogsRootPath(), crashLogFileName)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		// 这里在 Init 的 sync.Once 内部，不能再走 logger.Errorf（会自我递归死锁）。
		slog.Error(fmt.Sprintf("打开崩溃日志失败: %v", err))
		return
	}
	if err := redirectStderrTo(file); err != nil {
		_ = file.Close()
		slog.Error(fmt.Sprintf("接管崩溃输出失败: %v", err))
		return
	}
	// 句柄要一直活着：dup 之后关掉原文件在 Windows 上会连带失效。
	crashLogFile = file
	// 崩溃时只打印当前 goroutine 的栈，往往看不到真正卡住的那条。
	debug.SetTraceback("all")
}

// CrashLogPath 返回崩溃日志路径，供诊断与测试使用。
func CrashLogPath() string {
	return filepath.Join(appdata.LogsRootPath(), crashLogFileName)
}
