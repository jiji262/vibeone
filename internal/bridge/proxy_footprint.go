package bridge

import "cursor/internal/client"

// ManagedFootprint 是「VibeOne 改过的地方」只读清单 DTO。
type ManagedFootprint = client.ManagedFootprint

// LaunchResidue 是启动时拍下的上次退出遗留 DTO。
type LaunchResidue = client.LaunchResidue

// RestoreAllOptions 是「全部还原」的选项 DTO。
type RestoreAllOptions = client.RestoreAllOptions

// CaptureLaunchResidue 在后台自启之前拍一次启动残留;已经拍过时什么也不做。只由后端在
// ApplicationStarted 里调用,所以写成包级函数:ProxyService 的导出方法都会成为前端绑定。
func CaptureLaunchResidue(s *ProxyService) {
	s.core.CaptureLaunchResidue()
}

// GetLaunchResidue 返回启动时拍下的结果;还没检测时 state 为空(未知)。
func (s *ProxyService) GetLaunchResidue() LaunchResidue {
	return s.core.GetLaunchResidue()
}

// GetManagedFootprint 返回当前的托管清单(只读,不读配置、不触发证书探针)。
func (s *ProxyService) GetManagedFootprint() ManagedFootprint {
	return s.core.GetManagedFootprint()
}

// RestoreAllManaged 全部还原;opts.DisableBindings 对应「卸载前清理」。不经授权闸门,从不移除证书。
func (s *ProxyService) RestoreAllManaged(opts RestoreAllOptions) (ManagedFootprint, error) {
	return s.core.RestoreAllManaged(opts)
}
