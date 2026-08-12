//go:build !windows

package runtime

import (
	"os"

	"cursor/internal/usage/overlay"
)

func openOriginalTLSFile(path string) (*os.File, error) {
	return overlay.OpenOriginalExporterFile(path)
}
