package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"cursor/internal/buildinfo"
	"cursor/internal/logger"
	"cursor/internal/netproxy"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type State string

const (
	StateIdle        State = "idle"
	StateChecking    State = "checking"
	StateDownloading State = "downloading"
	StateReady       State = "ready"
	StateInstalling  State = "installing"
	StateError       State = "error"
)

var errNoSupportedAsset = errors.New("no supported update asset for current platform")

type manifest struct {
	Version      string                      `json:"version"`
	ReleaseDate  string                      `json:"release_date"`
	ReleaseNotes string                      `json:"release_notes"`
	Platforms    map[string]manifestPlatform `json:"platforms"`
	Mandatory    bool                        `json:"mandatory"`
}

type manifestPlatform struct {
	URL      string `json:"url"`
	Size     int64  `json:"size"`
	Checksum string `json:"checksum"`
}

type UpdateInfo struct {
	Version      string
	ReleaseDate  string
	ReleaseNotes string
	Mandatory    bool
	PlatformKey  string
	Asset        manifestPlatform
}

type Manager struct {
	app            *application.App
	usageLifecycle UsageUpdateLifecycle

	client *http.Client
	ctx    context.Context
	cancel context.CancelFunc

	mu             sync.Mutex
	state          State
	currentInfo    *UpdateInfo
	readyInfo      *UpdateInfo
	downloadedPath string
}

func NewManager(app *application.App) *Manager {
	return NewManagerWithUsageLifecycle(app, nil)
}

func NewManagerWithUsageLifecycle(app *application.App, lifecycle UsageUpdateLifecycle) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		app:            app,
		usageLifecycle: lifecycle,
		client:         netproxy.NewHTTPClient(5 * time.Minute),
		ctx:            ctx,
		cancel:         cancel,
		state:          StateIdle,
	}
}

// Start 仅初始化空闲态，不再自动触发检查或轮询；更新检查完全由 CheckNow(manual) 手动驱动。
func (m *Manager) Start() {
	m.emitState(StateIdle, nil, "", "", false, "")
}

func (m *Manager) Shutdown() {
	m.cancel()
}

func (m *Manager) CheckNow(manual bool) {
	go m.checkNow(manual)
}

func (m *Manager) InstallReadyUpdate() error {
	return m.installReadyUpdate()
}

func (m *Manager) checkNow(manual bool) {
	if err := m.ctx.Err(); err != nil {
		return
	}
	if !m.beginCheck(manual) {
		return
	}
	m.runCheck(manual)
}

func (m *Manager) beginCheck(manual bool) bool {
	m.mu.Lock()
	switch m.state {
	case StateReady:
		info := m.readyInfo
		m.mu.Unlock()
		m.emitReady(info, true)
		return false
	case StateChecking, StateDownloading, StateInstalling:
		state := m.state
		info := m.currentInfo
		m.mu.Unlock()
		if manual {
			m.emitState(state, info, "", fmt.Sprintf("当前正在%s，请稍后再试。", stateLabel(state)), true, "idle")
		}
		return false
	default:
		m.state = StateChecking
		m.currentInfo = nil
		m.readyInfo = nil
		m.downloadedPath = ""
		m.mu.Unlock()
	}
	m.emitState(StateChecking, nil, "", "", false, "")
	return true
}

func (m *Manager) runCheck(manual bool) {
	ctx, cancel := context.WithTimeout(m.ctx, 90*time.Second)
	defer cancel()

	info, err := m.fetchUpdateInfo(ctx)
	if err != nil {
		logger.Errorf("检查更新失败: %v", err)
		m.setState(StateError, nil, "")
		m.emitError(nil, err.Error(), manual)
		return
	}
	if info == nil {
		m.setState(StateIdle, nil, "")
		m.emitState(StateIdle, nil, "", fmt.Sprintf("当前已是最新版本（v%s）。", buildinfo.CurrentVersion()), manual, "idle")
		return
	}

	logger.Infof("发现新版本：current=%s latest=%s platform=%s", buildinfo.CurrentVersion(), info.Version, info.PlatformKey)
	m.setState(StateDownloading, info, "")
	m.emitState(StateDownloading, info, "", "", false, "")

	archivePath, err := m.downloadUpdate(ctx, info)
	if err != nil {
		logger.Errorf("下载更新失败: %v", err)
		m.setState(StateError, info, "")
		m.emitError(info, err.Error(), manual)
		return
	}

	m.setState(StateReady, info, archivePath)
	m.emitState(StateReady, info, "", "", false, "")
	m.emitReady(info, true)
}

func (m *Manager) installReadyUpdate() error {
	m.mu.Lock()
	if m.state != StateReady || m.readyInfo == nil || m.downloadedPath == "" {
		m.mu.Unlock()
		return errors.New("当前没有可安装的更新")
	}
	info := m.readyInfo
	archivePath := m.downloadedPath
	m.state = StateInstalling
	m.mu.Unlock()
	m.emitState(StateInstalling, info, "", "", false, "")

	logger.Infof("开始安装更新：version=%s path=%s", info.Version, archivePath)

	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()
	err := prepareAndSpawnUsageUpdate(ctx, m.usageLifecycle, func(enabled bool) error {
		return m.spawnInstaller(archivePath, enabled)
	})
	if err != nil {
		m.setState(StateReady, info, archivePath)
		m.emitState(StateReady, info, "", "", false, "")
		m.emitError(info, err.Error(), true)
		return err
	}

	m.app.Quit()
	return nil
}

func (m *Manager) setState(state State, info *UpdateInfo, archivePath string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = state
	m.currentInfo = info
	m.readyInfo = info
	m.downloadedPath = archivePath
}

func stateLabel(state State) string {
	switch state {
	case StateChecking:
		return "检查更新"
	case StateDownloading:
		return "下载更新"
	case StateInstalling:
		return "安装更新"
	case StateError:
		return "更新失败"
	default:
		return string(state)
	}
}
