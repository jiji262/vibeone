package testhome

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// dataDirEnvs 是可单独指向真实主目录下数据的变量;继承时它们落在受保护根下即不可信。
var dataDirEnvs = []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"}

// owner 是临时主目录的属主记录。
type owner struct {
	pid   int
	nonce string
}

func writeOwner(dir string, record owner) error {
	return os.WriteFile(filepath.Join(dir, OwnerFile), fmt.Appendf(nil, "%d %s\n", record.pid, record.nonce), 0o600)
}

// readOwner 读取 dir 下的属主记录;没有记录或格式不符时返回 false。
func readOwner(dir string) (owner, bool) {
	data, err := os.ReadFile(filepath.Join(dir, OwnerFile))
	if err != nil {
		return owner{}, false
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 {
		return owner{}, false
	}
	pid, err := strconv.Atoi(fields[0])
	return owner{pid: pid, nonce: fields[1]}, err == nil && pid > 0
}

// inheritsParentIsolation 只信任仍然有效的标记:标记目录里的属主记录 nonce 与环境一致、属主进程仍在运行,
// 且当前主目录与数据目录都没有指向受保护的真实主目录。残留或伪造的标记会触发重新隔离。
func inheritsParentIsolation() bool {
	marker, nonce := os.Getenv(IsolatedHomeEnv), os.Getenv(NonceEnv)
	realHome := strings.TrimSpace(os.Getenv(RealHomeEnv))
	if marker == "" || nonce == "" || realHome == "" {
		return false
	}
	record, ok := readOwner(marker)
	if !ok || record.nonce != nonce || !processAlive(record.pid) {
		return false
	}
	return !touchesProtectedRoot(protectedRoots(realHome))
}

// protectedRoots 返回继承隔离时的受保护根:父进程记录的主目录,以及账户库主目录。
// 账户库结果与当前 $HOME 相同时可能只是 os/user 回退读 $HOME(临时目录),不采信。
func protectedRoots(realHome string) []string {
	roots := []string{realHome}
	home, _ := os.UserHomeDir()
	if current, err := user.Current(); err == nil && current.HomeDir != "" && !sameDir(current.HomeDir, home) {
		roots = append(roots, current.HomeDir)
	}
	return roots
}

// touchesProtectedRoot 报告当前主目录是否就是某个受保护根,或数据目录变量是否落在受保护根下。
// 临时目录下的路径不算真实数据:TMPDIR 本身可能位于主目录下。
func touchesProtectedRoot(roots []string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	for _, root := range roots {
		if sameDir(home, root) {
			return true
		}
		for _, key := range dataDirEnvs {
			value := os.Getenv(key)
			if value != "" && withinDir(value, root) && !withinDir(value, os.TempDir()) {
				return true
			}
		}
	}
	return false
}

// sameDir 按 inode 比较两个路径,覆盖大小写变体与 firmlink 别名;任一方不存在时退回规范化字符串比较。
func sameDir(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	return canonicalPath(a) == canonicalPath(b)
}

// withinDir 报告 path 是否就是 dir 或位于其下:逐级向上按 inode 比较,path 本身不必存在。
func withinDir(path, dir string) bool {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		if sameDir(current, dir) {
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
	}
}

// processAlive 报告 pid 对应的进程是否仍在运行;无法判定时按仍在运行处理,宁可不清理。
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		// Windows 上 FindProcess 会打开进程句柄:无权查询(例如对方是管理员进程)不代表已退出。
		return errors.Is(err, os.ErrPermission)
	}
	defer process.Release()
	if runtime.GOOS == "windows" {
		return true
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, os.ErrPermission)
}

// removeStaleHomes 清理属主进程已退出的遗留临时主目录(panic 或 -timeout 跳过了收尾删除)。
// 没有属主记录的目录——旧版本遗留,或其他进程刚创建尚未写入记录——一律不动。
func removeStaleHomes() {
	tempDir := os.TempDir()
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), homePrefix) {
			continue
		}
		dir := filepath.Join(tempDir, entry.Name())
		if record, ok := readOwner(dir); ok && record.pid != os.Getpid() && !processAlive(record.pid) {
			_ = removeHome(dir)
		}
	}
}
