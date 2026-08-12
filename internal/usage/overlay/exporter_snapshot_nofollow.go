package overlay

import "os"

// OpenOriginalExporterFile opens a user-owned exporter dependency without
// following a reparse point or symlink in the trusted path walk.
func OpenOriginalExporterFile(path string) (*os.File, error) {
	return openRegularNoFollow(path)
}
