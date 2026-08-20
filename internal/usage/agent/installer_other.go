//go:build !darwin && !windows

package agent

import "context"

type unsupportedInstaller struct{}

func newPlatformInstaller() platformInstaller { return unsupportedInstaller{} }

func (unsupportedInstaller) Install(context.Context, InstallSpec) error {
	return ErrInstallerUnsupported
}

func (unsupportedInstaller) Uninstall(context.Context) error { return nil }

func (unsupportedInstaller) IsInstalled(context.Context) (bool, error) { return false, nil }

// Restart 在不支持的平台上是 no-op，而不是像 Install 那样返回 ErrInstallerUnsupported。
//
// 两者的语义不同：Install 是用户主动要求注册后台 agent，做不到就必须如实报错；
// Restart 只在 restartStaleAgent 检测到可执行文件变化时被调用，而那需要先有一次
// 成功安装留下的 receipt —— 本平台的 Install 恒失败，永远不会有 receipt，
// 所以这条路径实际到不了。真到了也应当放行：让 reconcile 因「没有 agent 可重启」
// 而整体失败，对用户没有任何价值，与同文件 Uninstall 的处理一致。
func (unsupportedInstaller) Restart(context.Context) error { return nil }
