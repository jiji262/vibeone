//go:build darwin

package appdata

import "golang.org/x/sys/unix"

func renameAssistantDirectoryNoReplace(homeFD int, source, target string) error {
	return unix.RenameatxNp(homeFD, source, homeFD, target, unix.RENAME_EXCL)
}
