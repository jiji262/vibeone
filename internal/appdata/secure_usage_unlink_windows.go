package appdata

// SecureUnlink 在 Windows 上就是 SecureRemove:usage 根下不存在 unix 的悬空符号链接 /
// fifo / socket 这类非 regular 残留,SecureRemove 的删除路径对这里的所有条目都成立。
func SecureUnlink(relativePath string) error {
	return SecureRemove(relativePath)
}
