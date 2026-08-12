//go:build !darwin && !linux && !windows

package claude

import "os"

func openedFileStamp(*os.File) string { return "" }
