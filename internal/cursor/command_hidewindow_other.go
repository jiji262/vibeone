//go:build !windows

package cursor

import "os/exec"

func applyHideWindow(*exec.Cmd) {}
