package appdata

// SecureRemoveSocket exists so cross-platform cleanup can unlink a unix IPC
// endpoint. Windows uses a named pipe outside UsageDataRootPath, so nothing
// below the usage root is ever a socket and plain removal is correct here.
func SecureRemoveSocket(relativePath string) error {
	return SecureRemove(relativePath)
}
