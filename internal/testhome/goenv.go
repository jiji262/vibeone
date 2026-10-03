package testhome

import (
	"os"
	"path/filepath"
	"strings"
)

// goTelemetryChildEnv 为 "2" 时 go 命令不再派生遥测上传子进程。该子进程脱离测试进程独立运行,
// 会在 Main 删除临时主目录之后按 $HOME 重新建出遥测目录,造成泄漏。
const goTelemetryChildEnv = "GO_TELEMETRY_CHILD"

// goToolchainEnv 在改写主目录之前固定 go 工具链中默认值依赖主目录的变量,使测试里 exec 的 go 命令
// 沿用开发者原有的构建缓存、模块缓存与 go env -w 配置,而不是在临时主目录里冷启动。
//
// 已由环境变量或 go env 文件决定的不补。GOMODCACHE 不单独补:它默认取 GOPATH 下的 pkg/mod,
// GOPATH 固定后自然正确;若按主目录硬补,反而会覆盖 go env -w GOPATH 推导出的位置。
func goToolchainEnv() map[string]string {
	env := map[string]string{}
	goenvFile := os.Getenv("GOENV")
	if goenvFile == "" {
		if configDir, err := os.UserConfigDir(); err == nil {
			goenvFile = filepath.Join(configDir, "go", "env")
			env["GOENV"] = goenvFile
		}
	}
	configured := goEnvFileKeys(goenvFile)
	defaults := map[string]func() (string, error){
		"GOCACHE": func() (string, error) { return joinDir(os.UserCacheDir, "go-build") },
		"GOPATH":  func() (string, error) { return joinDir(os.UserHomeDir, "go") },
	}
	for key, resolve := range defaults {
		if os.Getenv(key) != "" || configured[key] {
			continue
		}
		if value, err := resolve(); err == nil {
			env[key] = value
		}
	}
	if os.Getenv(goTelemetryChildEnv) == "" {
		env[goTelemetryChildEnv] = "2"
	}
	return env
}

func joinDir(base func() (string, error), name string) (string, error) {
	dir, err := base()
	return filepath.Join(dir, name), err
}

// goEnvFileKeys 返回 go env 文件里取非空值的变量名(与 go 命令的解析规则一致:空值等同未设置)。
func goEnvFileKeys(path string) map[string]bool {
	keys := map[string]bool{}
	data, err := os.ReadFile(path)
	if err != nil {
		return keys
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(value) != "" {
			keys[strings.TrimSpace(key)] = true
		}
	}
	return keys
}
