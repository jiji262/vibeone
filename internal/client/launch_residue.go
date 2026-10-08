package client

import (
	"sync"

	"cursor/internal/logger"
)

// 启动残留的检测结果。空串表示还没检测(未知),不能当成「没有残留」。
const (
	launchResidueClean = "clean"
	launchResidueFound = "found"
)

// LaunchResidue 是应用启动时、自启之前拍下的「上次退出留下的改动」:异常退出或恢复失败后,
// 客户端仍指向本机中继、Cursor 仍带我方代理设置或假登录态。自启成功会按开关重新接管,
// 之后再看就分不清哪些是上次留下的,所以只拍一次,之后只读缓存。
type LaunchResidue struct {
	// State:""=还没检测,"clean"=没有遗留,"found"=有遗留。
	State string `json:"state"`
	// Footprint 是检测时刻的托管清单(不含证书状态);State 为空时为零值。
	Footprint ManagedFootprint `json:"footprint"`
}

// launchResidueState 缓存首次检测结果。
type launchResidueState struct {
	mu    sync.Mutex
	value LaunchResidue
}

// CaptureLaunchResidue 由 ApplicationStarted 回调在后台自启之前同步调用一次。只读几个小文件,
// 不读 config.yaml、不开 sqlite、不跑外部命令。已经拍过就什么也不做。
func (s *ProxyService) CaptureLaunchResidue() {
	s.launchResidue.mu.Lock()
	defer s.launchResidue.mu.Unlock()
	if s.launchResidue.value.State != "" {
		return
	}
	footprint := s.collectFootprint()
	state := launchResidueClean
	if footprint.Pending {
		state = launchResidueFound
		logger.Infof("检测到上次退出留下的改动 cursor_proxy=%s cursor_auth_backup=%t claude_vscode=%t claude_desktop=%t",
			footprint.CursorProxy, footprint.CursorAuthBackup, footprint.ClaudeVSCode, footprint.ClaudeDesktop)
	}
	s.launchResidue.value = LaunchResidue{State: state, Footprint: footprint}
}

// GetLaunchResidue 返回启动时拍下的结果;还没检测时 State 为空。
func (s *ProxyService) GetLaunchResidue() LaunchResidue {
	s.launchResidue.mu.Lock()
	defer s.launchResidue.mu.Unlock()
	return s.launchResidue.value
}
