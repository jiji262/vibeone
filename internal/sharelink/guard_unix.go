//go:build !windows

package sharelink

import (
	"os"
	"os/exec"
	"syscall"
)

// 应用怎么没的都要带走隧道,崩溃和强制退出也一样。管道的写端只在应用手里:应用一没,读端就到头,
// 守在旁边的子 shell 随即结束整个进程组。cloudflared 接替外层 shell,进程号、退出码都是它自己的。
const guardScript = `{ read -r _ <&3; kill -KILL 0; } </dev/null >/dev/null 2>&1 &
exec "$@" 3<&-`

// startGuarded 启动 command,保证它活不过本进程。release 在它退出之后调用。
func startGuarded(command *exec.Cmd) (release func(), err error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	command.Args = append([]string{"sh", "-c", guardScript, "sh", command.Path}, command.Args[1:]...)
	command.Path = "/bin/sh"
	command.ExtraFiles = []*os.File{reader}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	if err := command.Start(); err != nil {
		_ = writer.Close()
		return nil, err
	}
	return func() { _ = writer.Close() }, nil
}
