//go:build windows

package pricing

import "golang.org/x/sys/windows"

func atomicReplace(temporaryPath, targetPath string) error {
	return moveCatalogFile(temporaryPath, targetPath, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func atomicPublishNoReplace(temporaryPath, targetPath string) error {
	return moveCatalogFile(temporaryPath, targetPath, windows.MOVEFILE_WRITE_THROUGH)
}

func moveCatalogFile(temporaryPath, targetPath string, flags uint32) error {
	temporary, err := windows.UTF16PtrFromString(temporaryPath)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(targetPath)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(temporary, target, flags)
}
