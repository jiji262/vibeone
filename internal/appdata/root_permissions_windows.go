//go:build windows

package appdata

// tightenRootPermissions 在 Windows 上是 no-op:这里没有 chmod 语义,
// 访问控制由 usage 子树的 DACL 路径(restrictUsagePathToCurrentUser)负责。
func tightenRootPermissions() error { return nil }
