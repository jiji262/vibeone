package appdata

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 以下名称与 internal/testhome 的同名导出常量一致;本包不能 import testhome。
const (
	// realHomeAllowedEnv 的值等于本进程 pid 时放行守卫。
	realHomeAllowedEnv = "VIBEONE_TEST_REAL_HOME_ALLOWED"
	// isolatedHomeEnv 是父测试进程的临时主目录,存在即表示本进程由已隔离的测试进程派生。
	isolatedHomeEnv = "VIBEONE_TESTHOME_ISOLATED"
	// realHomeEnv 是父测试进程隔离前记录的主目录。
	realHomeEnv = "VIBEONE_TESTHOME_REAL_HOME"
	// nonceEnv 是父测试进程写入属主记录的 nonce。
	nonceEnv = "VIBEONE_TESTHOME_NONCE"
	// ownerFileName 是父测试进程临时主目录里的属主记录「<pid> <nonce>」。
	ownerFileName = ".vibeone-testhome-owner"
)

// protectedRoots 是测试进程启动时确定的真实主目录(非测试进程恒为空)。
// 必须在 init 捕获:TestMain 随后会改写 $HOME,无 cgo 时 os/user 也会回退读 $HOME。
var protectedRoots []string

func init() {
	if testing.Testing() {
		home, _ := os.UserHomeDir()
		protectedRoots = captureProtectedRoots(lookupAccountHome(), home, inheritedRealHome())
	}
}

// captureProtectedRoots 同时保护账户库主目录与启动时的 $HOME(生产 RootDir 的来源,CI、sudo -E
// 等场景下两者不同)。继承父进程隔离时 $HOME 是父进程的临时目录,改用父进程记录的主目录;
// 此时账户库结果若与 $HOME 相同,只可能是 os/user 回退读了 $HOME,不采信。
func captureProtectedRoots(account, home, inherited string) []string {
	if inherited != "" {
		if sameDir(account, home) {
			account = ""
		}
		home = inherited
	}
	var roots []string
	for _, root := range []string{home, account} {
		if strings.TrimSpace(root) != "" && (len(roots) == 0 || !sameDir(roots[0], root)) {
			roots = append(roots, canonicalHome(root))
		}
	}
	return roots
}

// inheritedRealHome 返回父测试进程记录的主目录;只有标记目录里属主记录的 nonce 与环境一致时才采信,
// 残留或伪造的标记变量返回空串。
func inheritedRealHome() string {
	marker, nonce := os.Getenv(isolatedHomeEnv), os.Getenv(nonceEnv)
	inherited := strings.TrimSpace(os.Getenv(realHomeEnv))
	if marker == "" || nonce == "" || inherited == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(marker, ownerFileName))
	if fields := strings.Fields(string(data)); err != nil || len(fields) != 2 || fields[1] != nonce {
		return ""
	}
	return inherited
}

func lookupAccountHome() string {
	current, err := user.Current()
	if err != nil {
		return ""
	}
	return current.HomeDir
}

func canonicalHome(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// sameDir 按 inode 比较两个路径,覆盖 macOS 大小写变体与 /System/Volumes/Data firmlink 别名;
// 任一方无法 stat 时退回规范化字符串比较。
func sameDir(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	return canonicalHome(a) == canonicalHome(b)
}

// guardTestHome 阻止未隔离的测试把应用目录解析到真实主目录。
func guardTestHome(homeDir string) {
	if len(protectedRoots) == 0 || !testing.Testing() || realHomeAllowed() {
		return
	}
	for _, root := range protectedRoots {
		if sameDir(homeDir, root) {
			panic(fmt.Sprintf("测试解析到真实主目录 %s：在该包 TestMain 中调用 testhome.Main（见 internal/testhome）", homeDir))
		}
	}
}

// realHomeAllowed 只认本进程 pid:子进程继承或 shell 残留的放行值不生效。
func realHomeAllowed() bool {
	return os.Getenv(realHomeAllowedEnv) == strconv.Itoa(os.Getpid())
}
