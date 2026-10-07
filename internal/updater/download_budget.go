package updater

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

const (
	// update.json 只有几 KB，检查这一步必须短超时，卡住时用户还要等着看结果。
	manifestFetchTimeout = 30 * time.Second
	// 下载改用"静默超时"：活着的下载可以跑任意久，连接死了才在这个窗口后失败。
	defaultDownloadStallTimeout = 90 * time.Second
)

// stallGuard 把"总时长上限"换成"停顿上限"：每有字节写入就重置计时，
// 计时到点则取消下载 ctx，并把失败原因标成停顿而不是普通网络错误。
type stallGuard struct {
	timeout time.Duration
	timer   *time.Timer
	fired   atomic.Bool
}

func newStallGuard(timeout time.Duration, onStall func()) *stallGuard {
	guard := &stallGuard{timeout: timeout}
	guard.timer = time.AfterFunc(timeout, func() {
		guard.fired.Store(true)
		onStall()
	})
	return guard
}

func (g *stallGuard) keepAlive() {
	if g.fired.Load() {
		return
	}
	g.timer.Reset(g.timeout)
}

func (g *stallGuard) stop() {
	g.timer.Stop()
}

// wrap 让日志里能分清"网络报错"和"我们主动掐断的死连接"。
func (g *stallGuard) wrap(err error) error {
	if err == nil || !g.fired.Load() {
		return err
	}
	return classify(errDownloadStalled, fmt.Errorf("download stalled for %s: %w", g.timeout, err))
}

func (m *Manager) downloadStallTimeout() time.Duration {
	if m.stallTimeout > 0 {
		return m.stallTimeout
	}
	return defaultDownloadStallTimeout
}

func (m *Manager) downloadHTTPClient() *http.Client {
	if m.downloadClient != nil {
		return m.downloadClient
	}
	return m.client
}
