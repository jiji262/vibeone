//go:build !windows

package sharelink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cursor/internal/testhome"
)

// hangGuard 只用于「必须完成」:真卡住了才会等这么久。
const hangGuard = 10 * time.Second

// helperEnv 让测试程序自己扮成一个开着链接的应用,用来试它被强制结束以后剩下什么。
const helperEnv = "VIBEONE_SHARELINK_HELPER"

func TestMain(m *testing.M) {
	if tool := os.Getenv(helperEnv); tool != "" {
		runHelper(tool)
		return
	}
	testhome.Main(m)
}

func runHelper(tool string) {
	manager := NewManager(context.Background(), func(string, ...any) {})
	manager.find = func() (string, error) { return tool, nil }
	if _, err := manager.Publish(testPage("回顾")); err != nil {
		panic(err)
	}
	fmt.Println("started")
	select {}
}

// fakeTool 是假的 cloudflared:记下收到的参数和环境,把 output 写到标准错误,然后按 ending 收尾。
// 记的几个文件都是写完整了才放出来:它随时会被停掉,停在半路上就不该看得到。
func fakeTool(t *testing.T, output, ending string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloudflared")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %[1]q.new && mv %[1]q.new %[1]q.args\nenv > %[1]q.new && mv %[1]q.new %[1]q.env\necho $$ > %[1]q.new && mv %[1]q.new %[1]q.pid\ncat >&2 <<'END'\n%[2]s\nEND\n%[3]s\n", path, output, ending)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	staysOpen = "exec sleep 600"
	// 不理会请它退出的信号
	stubborn = "trap '' TERM\nwhile :; do sleep 1; done"
	// 包了一层的启动脚本:真正干活的是子进程,它也握着输出
	wrapped = "sleep 600"
)

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(hangGuard); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("等不到:%s", what)
}

func toolPID(t *testing.T, tool string) int {
	t.Helper()
	var pid int
	eventually(t, "假 cloudflared 启动", func() bool {
		content, err := os.ReadFile(tool + ".pid")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(content)))
		return err == nil && pid > 0
	})
	return pid
}

func alive(pid int) bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// groupAlive 连同守在旁边的子 shell 一起看:cloudflared 是进程组的组长。
func groupAlive(pid int) bool { return !errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) }

var quickTiming = timing{
	connect: hangGuard, quiet: time.Millisecond, edgeEvery: time.Millisecond, edgeFor: hangGuard, settle: time.Millisecond,
	recheckEvery: time.Millisecond, recheckFor: hangGuard, lifetime: time.Hour, clockEvery: time.Millisecond,
}

func newTestManager(t *testing.T, tool string) *Manager {
	t.Helper()
	manager := NewManager(context.Background(), t.Logf)
	manager.timing = quickTiming
	manager.find = func() (string, error) { return tool, nil }
	manager.probe = func(context.Context, string, bool) bool { return true }
	t.Cleanup(func() { manager.Stop() })
	return manager
}

func publish(t *testing.T, manager *Manager, title string) Status {
	t.Helper()
	status, err := manager.Publish(testPage(title))
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func awaitStatus(t *testing.T, manager *Manager, what string, good func(Status) bool) Status {
	t.Helper()
	eventually(t, what, func() bool { return good(manager.Status()) })
	return manager.Status()
}

func open(status Status) bool { return status.State == StateOpen }

// pageOn 把外网地址换成本机端口上的同一个网页。
func pageOn(t *testing.T, tool string, status Status) string {
	t.Helper()
	return originOf(t, tool) + status.URL[strings.LastIndex(status.URL, "/"):]
}

func stopInBackground(manager *Manager) <-chan struct{} {
	stopped := make(chan struct{})
	go func() { manager.Stop(); close(stopped) }()
	return stopped
}

func awaitClosed(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(hangGuard):
		t.Fatalf("卡住了:%s", what)
	}
}

// originOf 从假 cloudflared 收到的参数里取出它被指向哪里。
func originOf(t *testing.T, tool string) string {
	t.Helper()
	content, err := os.ReadFile(tool + ".args")
	if err != nil {
		t.Fatal(err)
	}
	arguments := strings.Split(strings.TrimSpace(string(content)), "\n")
	for index, argument := range arguments {
		if argument == "--url" {
			return arguments[index+1]
		}
	}
	t.Fatalf("没有 --url: %q", arguments)
	return ""
}

func fetch(address string) (int, string) {
	response, err := http.Get(address)
	if err != nil {
		return 0, err.Error()
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}
