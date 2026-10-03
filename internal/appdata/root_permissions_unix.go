//go:build !windows

package appdata

import "golang.org/x/sys/unix"

// tightenRootPermissions 把应用根目录收紧为 owner-only。
// 根目录本身由 openOrCreateDirsNoChmod 以 0755 建出(usage 子树另有 ensureDirsAt
// 保证 0700),而 config.yaml 就直接躺在根下、装着全部渠道 API Key 明文。
// 用 O_NOFOLLOW 打开后 Fchmod,不新增按路径 chmod 的符号链接窗口。
func tightenRootPermissions() error {
	fd, err := openNoFollowDir(RootDir())
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fchmod(fd, 0o700)
}
