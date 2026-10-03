// Package testhome 把测试进程的用户主目录隔离到临时目录。
//
// 只供各包 _test.go 在 TestMain 中引用,生产代码不得 import。
package testhome

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// RealHomeAllowedEnv 的值等于某测试进程 pid 时,该进程的真实主目录守卫放行(见 RealHome)。
// internal/appdata 的运行时守卫读取同名变量(appdata 不能反向 import 本包)。
const RealHomeAllowedEnv = "VIBEONE_TEST_REAL_HOME_ALLOWED"

// IsolatedHomeEnv 记录本进程的临时主目录,供重入测试二进制的子进程识别「父进程已隔离」。
const IsolatedHomeEnv = "VIBEONE_TESTHOME_ISOLATED"

// RealHomeEnv 记录隔离前的主目录($HOME,生产代码据此定位 ~/.vibeone)。子进程的 HOME 已是临时目录,
// 无 cgo / osusergo 时 os/user 会回退读 $HOME,只能靠它知道真实主目录。
const RealHomeEnv = "VIBEONE_TESTHOME_REAL_HOME"

// NonceEnv 导出本进程写入 OwnerFile 的随机 nonce;子进程只在两者一致时继承隔离。
const NonceEnv = "VIBEONE_TESTHOME_NONCE"

// OwnerFile 是临时主目录里的属主记录「<pid> <nonce>」:子进程据此确认标记来自仍在运行的父进程,
// Main 启动时据此清理属主已退出的遗留目录。internal/appdata 读取同名文件。
const OwnerFile = ".vibeone-testhome-owner"

// homePrefix 是临时主目录名前缀。
const homePrefix = "vibeone-testhome-"

// savedValue 是隔离前某个环境变量的原值。
type savedValue struct {
	value string
	set   bool
}

// savedEnv 保存本进程隔离前的环境,供 RealHome 在探针内还原;本进程未亲自隔离时为 nil。
var savedEnv map[string]savedValue

// Main 在 TestMain 中调用:隔离主目录后运行全部测试,再以其退出码结束进程。
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	removeStaleHomes()
	if inheritsParentIsolation() {
		// 父测试进程已隔离:子进程沿用父进程给定的环境(常是刻意共享的临时 HOME),守卫照常生效。
		return m.Run()
	}
	home, err := isolateHome()
	if err != nil {
		return reportSetupError(err)
	}
	code := m.Run()
	if err := removeHome(home); err != nil {
		fmt.Fprintf(os.Stderr, "testhome: 删除临时主目录 %s 失败: %v\n", home, err)
	}
	return code
}

// isolateHome 创建临时主目录并改写主目录相关环境变量,返回该目录。
func isolateHome() (string, error) {
	created, err := os.MkdirTemp("", homePrefix)
	if err != nil {
		return "", fmt.Errorf("创建临时主目录: %w", err)
	}
	// macOS 的 /var 是指向 /private/var 的软链,otel rawbody 等测试会拒绝软链路径。
	home, err := filepath.EvalSymlinks(created)
	if err != nil {
		_ = os.RemoveAll(created)
		return "", fmt.Errorf("解析临时主目录软链: %w", err)
	}
	nonce := rand.Text()
	if err := writeOwner(home, owner{pid: os.Getpid(), nonce: nonce}); err != nil {
		_ = os.RemoveAll(home)
		return "", fmt.Errorf("写入属主记录: %w", err)
	}
	// 工具链默认值依赖改写前的主目录,必须先算。
	env := goToolchainEnv()
	maps.Copy(env, isolatedEnv(home, lookupRealHome(), nonce))
	savedEnv = saveEnv(env)
	for key, value := range env {
		if err := os.Setenv(key, value); err != nil {
			_ = os.RemoveAll(home)
			return "", fmt.Errorf("设置 %s: %w", key, err)
		}
	}
	return home, nil
}

// isolatedEnv 列出隔离要写入的主目录类变量与标记。APPDATA / LOCALAPPDATA 在 Windows 上
// 优先于主目录决定 Cursor、Claude Desktop 的数据位置,其他平台设置也无害。
func isolatedEnv(home, realHome, nonce string) map[string]string {
	return map[string]string{
		"HOME":              home,
		"USERPROFILE":       home,
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		"CODEX_HOME":        filepath.Join(home, ".codex"),
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"APPDATA":           filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(home, "AppData", "Local"),
		IsolatedHomeEnv:     home,
		RealHomeEnv:         realHome,
		NonceEnv:            nonce,
	}
}

// saveEnv 记录 env 中每个变量在改写前的值。
func saveEnv(env map[string]string) map[string]savedValue {
	saved := make(map[string]savedValue, len(env))
	for key := range env {
		value, set := os.LookupEnv(key)
		saved[key] = savedValue{value: value, set: set}
	}
	return saved
}

// lookupRealHome 在改写环境变量之前解析真实主目录:优先 $HOME(生产 RootDir 的来源),其次账户库。
func lookupRealHome() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return canonicalPath(home)
	}
	if current, err := user.Current(); err == nil && strings.TrimSpace(current.HomeDir) != "" {
		return canonicalPath(current.HomeDir)
	}
	return ""
}

func canonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// removeHome 删除临时主目录;go 模块缓存等只读目录会让首次删除失败,放开属主写权限后重试一次。
func removeHome(home string) error {
	if err := os.RemoveAll(home); err == nil {
		return nil
	}
	_ = filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		// 只改目录:删除条目只需父目录可写;WalkDir 不跟随软链,不会改到树外。
		if err == nil && entry.IsDir() {
			if info, infoErr := entry.Info(); infoErr == nil {
				_ = os.Chmod(path, info.Mode().Perm()|0o700)
			}
		}
		return nil
	})
	return os.RemoveAll(home)
}

func reportSetupError(err error) int {
	fmt.Fprintf(os.Stderr, "testhome: %v\n", err)
	return 1
}
