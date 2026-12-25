package sharelink

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

const toolName = "cloudflared"

// usualPlaces 是各种装法会把 cloudflared 放到的位置。从访达、开始菜单打开的应用拿不到终端里的 PATH,
// 装好之后也不会马上看到新的 PATH,所以光靠 PATH 会误报没装。
func usualPlaces(goos, home string, env func(string) string) []string {
	switch goos {
	case "windows":
		return []string{
			filepath.Join(env("ProgramFiles"), toolName, toolName),
			filepath.Join(env("ProgramFiles(x86)"), toolName, toolName),
			filepath.Join(env("LOCALAPPDATA"), "Microsoft", "WinGet", "Links", toolName),
			filepath.Join(home, "scoop", "shims", toolName),
		}
	case "darwin":
		return []string{"/opt/homebrew/bin/" + toolName, "/usr/local/bin/" + toolName, "/opt/local/bin/" + toolName}
	default:
		return []string{"/usr/local/bin/" + toolName, "/usr/bin/" + toolName, "/home/linuxbrew/.linuxbrew/bin/" + toolName, filepath.Join(home, ".local", "bin", toolName)}
	}
}

func locate() (string, error) {
	home, _ := os.UserHomeDir()
	for _, candidate := range append([]string{toolName}, usualPlaces(runtime.GOOS, home, os.Getenv)...) {
		// 带路径的候选也交给 LookPath:它按各平台的规矩看能不能执行,Windows 上补 .exe。
		if path, err := exec.LookPath(candidate); err == nil && filepath.IsAbs(path) {
			return path, nil
		}
	}
	return "", errMissing
}
