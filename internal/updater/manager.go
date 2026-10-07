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

// 校验和缺失一律拒绝：自动更新拿不到 sha256 就等于跳过完整性校验。
var errAssetChecksumMissing = errors.New("update manifest is missing the sha256 checksum")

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
	// events 非空时代替 app.Event 接收事件，只在测试里设置。
	events func(event string, payload any)

	client *http.Client
	// downloadClient 不设 Timeout：下载的时间约束由 stallGuard 负责。
	downloadClient *http.Client
	stallTimeout   time.Duration
	ctx            context.Context
	cancel         context.CancelFunc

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
		client:         netproxy.NewHTTPClient(manifestFetchTimeout),
		downloadClient: netproxy.NewHTTPClient(0),
		ctx:            ctx,
		cancel:         cancel,
		state:          StateIdle,
	}
}

// Start 仅初始化空闲态，不再自动触发检查或轮询；更新检查完全由 CheckNow(manual) 手动驱动。
// 顺带消费上一轮安装脚本的回执：脚本在应用退出后才跑，失败时只有这里能说出口。
func (m *Manager) Start() {
	m.emitState(StateIdle, nil, "", "", false, "")
	m.reportPreviousUpdate(updateResultPath())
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
	// manifest 与下载的预算必须分开：以前共用一个 90s ctx，稍大的更新包
	// 在慢网上永远下不完。
	manifestCtx, cancelManifest := context.WithTimeout(m.ctx, manifestFetchTimeout)
	info, err := m.fetchUpdateInfo(manifestCtx)
	cancelManifest()
	if err != nil {
		logger.Errorf("检查更新失败: %v", err)
		m.setState(StateError, nil, "")
		m.emitError(nil, err, manual)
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

	archivePath, err := m.downloadUpdate(m.ctx, info)
	if err != nil {
		logger.Errorf("下载更新失败: %v", err)
		m.setState(StateError, info, "")
		m.emitError(info, err, manual)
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
		err = classify(errInstallSpawnFailed, err)
		m.setState(StateReady, info, archivePath)
		m.emitState(StateReady, info, "", "", false, "")
		m.emitError(info, err, true)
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
