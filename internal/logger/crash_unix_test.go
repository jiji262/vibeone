//go:build darwin || linux

package logger

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// GUI 进程没人接 stderr，Go runtime 的 panic / fatal 是崩溃时唯一的证据。
// Init 之后写 fd 2 必须落进 crash.log，否则用户只能报告"它突然消失了"。
func TestInitRedirectsStderrIntoCrashLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	resetInitForTest(t)
	preserveStderr(t)
	previous := crashRedirectEnabled
	crashRedirectEnabled = true
	t.Cleanup(func() { crashRedirectEnabled = previous })

	Init()

	if _, err := os.Stderr.WriteString("runtime crash evidence\n"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".vibeone", "logs", "crash.log")
	if path != CrashLogPath() {
		t.Fatalf("CrashLogPath() = %q, want %q", CrashLogPath(), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read crash log: %v", err)
	}
	if !strings.Contains(string(data), "runtime crash evidence") {
		t.Fatalf("crash log = %q, stderr was not redirected", string(data))
	}
}

// go test 进程默认不接管 fd 2:否则测试框架与其他测试写 stderr 的输出会落进 crash.log。
func TestInitSkipsCrashRedirectUnderGoTest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	resetInitForTest(t)
	preserveStderr(t)

	Init()

	logs := filepath.Join(home, ".vibeone", "logs")
	if _, err := os.Stat(filepath.Join(logs, "app.log")); err != nil {
		t.Fatalf("app.log 仍应照常创建: %v", err)
	}
	if _, err := os.Stat(filepath.Join(logs, crashLogFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("测试进程不应创建 crash.log 并接管 fd 2, stat err=%v", err)
	}
}

// preserveStderr 保存 fd 2,测试结束后恢复,避免重定向泄漏到后续测试。
func preserveStderr(t *testing.T) {
	t.Helper()
	saved, err := unix.Dup(int(os.Stderr.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dupToStderr(saved)
		_ = unix.Close(saved)
	})
}

// resetInitForTest 让本测试重新走一遍 Init,结束后关闭本次打开的文件并恢复默认 logger。
func resetInitForTest(t *testing.T) {
	t.Helper()
	previous := slog.Default()
	initOnce = sync.Once{}
	t.Cleanup(func() {
		slog.SetDefault(previous)
		for _, file := range []*os.File{logFile, crashLogFile} {
			if file != nil {
				_ = file.Close()
			}
		}
		logFile, crashLogFile, logFilePath = nil, nil, ""
		initOnce = sync.Once{}
	})
}
