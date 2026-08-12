//go:build darwin

package overlay

import "golang.org/x/sys/unix"

func renameNoReplace(fromParent int, from string, toParent int, to string) error {
	return unix.RenameatxNp(fromParent, from, toParent, to, unix.RENAME_EXCL)
}
