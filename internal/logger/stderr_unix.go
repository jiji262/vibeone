//go:build darwin || linux

package logger

import "os"

// redirectStderrTo 把 fd 2 指向 crash.log。dup 之后 os.Stderr（fd 2）本身不变，
// runtime 直接写 fd 2 的 panic / fatal 输出也一并落进文件。
func redirectStderrTo(file *os.File) error {
	return dupToStderr(int(file.Fd()))
}
