//go:build windows

package cursor

import "os/exec"

func applyHideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = hideWindow()
}
