package client

import (
	"os"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/cursor"
	"cursor/internal/logger"
	"cursor/internal/usage/overlay"
)

// Cursor 代理设置在托管清单里的三种状态。
const (
	footprintOn      = "on"
	footprintOff     = "off"
	footprintUnknown = "unknown"
)

// ManagedFootprint 是「VibeOne 改过的地方」只读清单(设置页抽屉、激活页还原入口、启动残留检测共用)。
// 只汇总现有状态函数:不读 config.yaml、不开 sqlite、不跑外部命令,证书状态只取缓存值。
type ManagedFootprint struct {
	// Clients 是 Claude Code / Codex 的接管探测结果(不比对漂移,所以 Drift 恒为假);
	// SnapshotStale 标出陈旧条目,它不算待还原项。
	Clients []ClientTakeoverState `json:"clients"`
	// CursorProxy 是 Cursor settings.json 里我方代理设置的状态:on / off / unknown(读不了或解析失败)。
	CursorProxy string `json:"cursorProxy"`
	// CursorAuthBackup 表示 Cursor 登录缓存被我方覆盖过、备份还在(还原后删除)。
	CursorAuthBackup bool `json:"cursorAuthBackup"`
	// ClaudeVSCode / ClaudeDesktop 表示两项 Claude 联动仍由我方写着。
	ClaudeVSCode  bool `json:"claudeVSCode"`
	ClaudeDesktop bool `json:"claudeDesktop"`
	// ClaudeOTel / CodexOTel 是用量统计写进客户端配置的导出设置:on / off / unknown,usage 组件
	// 没就绪时为空。它们由用量统计自己管理,全部还原不动,不算待还原项。
	ClaudeOTel string `json:"claudeOTel,omitempty"`
	CodexOTel  string `json:"codexOTel,omitempty"`
	// CursorCAState 是证书状态的缓存值,本进程还没探测过时为空。证书只能由用户单独移除。
	CursorCAState CursorCAState `json:"cursorCAState,omitempty"`
	// DataDir 是数据目录,卸载时由用户自己删除。
	DataDir string `json:"dataDir"`
	// Pending 表示还有「全部还原」能处理的改动(不含证书与数据目录)。
	Pending bool `json:"pending"`
}

// GetManagedFootprint 返回当前的托管清单(只读)。
func (s *ProxyService) GetManagedFootprint() ManagedFootprint {
	footprint := s.collectFootprint()
	footprint.CursorCAState = s.cachedCAState()
	return footprint
}

func (s *ProxyService) collectFootprint() ManagedFootprint {
	footprint := ManagedFootprint{
		Clients:          detectClientFootprints(),
		CursorProxy:      cursorProxyFootprint(s.cursorProxyListenAddr()),
		CursorAuthBackup: pathExists(cursorAuthBackupPath()),
		DataDir:          appdata.RootDir(),
	}
	footprint.ClaudeVSCode, footprint.ClaudeDesktop = claudeIntegrationFootprint()
	footprint.ClaudeOTel, footprint.CodexOTel = s.otelFootprint(overlay.Claude), s.otelFootprint(overlay.Codex)
	footprint.Pending = footprint.hasPending()
	return footprint
}

// hasPending:陈旧条目(live 已不含我方值)不算待还原项——它也不是上次退出留下的改动。
func (footprint ManagedFootprint) hasPending() bool {
	for _, state := range footprint.Clients {
		if state.Managed || state.SnapshotBroken || (state.SnapshotCaptured && !state.SnapshotStale) {
			return true
		}
	}
	return footprint.CursorProxy == footprintOn || footprint.CursorAuthBackup ||
		footprint.ClaudeVSCode || footprint.ClaudeDesktop
}

// detectClientFootprints 用零值绑定探测:不需要读配置,也就不比对漂移。另标出陈旧条目。
func detectClientFootprints() []ClientTakeoverState {
	states := make([]ClientTakeoverState, 0, len(managedClientIDs()))
	for _, clientID := range managedClientIDs() {
		state, err := clientsengine.Detect(clientID, serverconfig.ClientBindingConfig{}, "")
		if err != nil {
			logger.Errorf("托管清单探测 %s 失败 err=%v", clientID, err)
			state = ClientTakeoverState{ClientID: clientID}
		}
		state.SnapshotStale = state.SnapshotCaptured && clientsengine.SnapshotStale(clientID)
		states = append(states, state)
	}
	return states
}

func cursorProxyFootprint(listenAddr string) string {
	found, err := cursor.HasInjectedProxySettings(listenAddr)
	return footprintState(found, err, "Cursor 设置")
}

// overlayActivityReader 是 usage composer 的可选只读能力(生产即 overlay.Manager)。
type overlayActivityReader interface {
	ManifestActive(overlay.Source) (bool, error)
}

// 生产 composer(overlay.Manager)必须提供只读能力,否则清单永远看不到导出设置。
var _ overlayActivityReader = (*overlay.Manager)(nil)

// otelFootprint 只读 overlay manifest;composer 没注入或不提供只读能力时为空(不报「未生效」)。
func (s *ProxyService) otelFootprint(source overlay.Source) string {
	composer, err := s.getClientOverlayComposer()
	reader, ok := composer.(overlayActivityReader)
	if err != nil || !ok {
		return ""
	}
	active, err := reader.ManifestActive(source)
	return footprintState(active, err, string(source)+" 导出设置")
}

func footprintState(found bool, err error, what string) string {
	switch {
	case err != nil:
		logger.Errorf("托管清单读取%s失败 err=%v", what, err)
		return footprintUnknown
	case found:
		return footprintOn
	default:
		return footprintOff
	}
}

func claudeIntegrationFootprint() (bool, bool) {
	targets, err := clientsengine.DefaultClaudeIntegrationTargets(appdata.UsageClientIntegrationStatePath())
	if err != nil {
		logger.Errorf("托管清单定位 Claude 联动文件失败 err=%v", err)
		return false, false
	}
	return clientsengine.ClaudeIntegrationsManaged(targets)
}

// cursorProxyListenAddr 是我方写进 Cursor settings.json 的代理端口来源:MITM 实例的监听地址,
// 还没有实例时取默认值。
// 已知限制:启动时 s.proxy 一律按默认端口构造,自启成功后才换成 config.yaml 的 proxyListenAddr。
// 手工改过这个端口的用户,在自启之前(启动残留检测)与自启失败后(服务没运行时的全部还原),
// 认不出指向自定义端口的 Cursor 代理残留:只会漏报、漏清,不会误删。不为此读 config.yaml——
// 读取会在文件缺失、写坏或需要规整时写盘,托管清单与全部还原的主路径不碰它。
func (s *ProxyService) cursorProxyListenAddr() string {
	if s != nil && s.proxy != nil {
		if addr := s.proxy.Snapshot().ListenAddr; addr != "" {
			return addr
		}
	}
	return serverconfig.DefaultProxyListenAddr
}

// cachedCAState 只取证书状态缓存,绝不触发 security / certutil 探针。
func (s *ProxyService) cachedCAState() CursorCAState {
	s.caStatusMu.Lock()
	defer s.caStatusMu.Unlock()
	if s.caStatusCache == nil {
		return ""
	}
	return DeriveCursorCAState(*s.caStatusCache)
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
