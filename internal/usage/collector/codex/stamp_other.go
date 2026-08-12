//go:build !darwin && !linux && !windows

package codex

import (
	"fmt"
	"os"
)

func platformFileMetadata(path string, info os.FileInfo) (string, string) {
	return path, fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}
