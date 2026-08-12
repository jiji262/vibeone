//go:build linux

package appdata

import "golang.org/x/sys/unix"

func renameAssistantDirectoryNoReplace(homeFD int, source, target string) error {
	return unix.Renameat2(homeFD, source, homeFD, target, unix.RENAME_NOREPLACE)
}
