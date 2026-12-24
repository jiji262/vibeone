package cursor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"cursor/internal/appdata"
)

const nodeCAEnv = "NODE_EXTRA_CA_CERTS"

// 登录会话与当前进程可能不一致。清理前分别确认归属。
func sessionNodeCA() (string, error) {
	out, err := runCommand(context.Background(), "launchctl", "getenv", nodeCAEnv)
	value := strings.TrimSpace(string(out))
	if err != nil {
		// launchctl 查询未设置的变量时可能以 1 退出且没有输出。
		var exit interface{ ExitCode() int }
		if value == "" && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil
		}
		return "", fmt.Errorf("读取 macOS 用户环境变量失败: %w", err)
	}
	if strings.Contains(value, "Usage:") {
		return "", errors.New("无法确认 macOS 用户环境变量，已保留原设置")
	}
	return value, nil
}

func changeSessionNodeCA(action string, args ...string) error {
	out, err := runCommand(context.Background(), "launchctl", args...)
	if err != nil {
		return fmt.Errorf("%s macOS 用户环境变量失败: %v: %s", action, err, strings.TrimSpace(string(out)))
	}
	if strings.Contains(string(out), "Usage:") {
		return fmt.Errorf("%s macOS 用户环境变量失败，命令参数不受支持", action)
	}
	return nil
}

// SetSystemNodeExtraCACerts 返回只撤销本次改动的回调，供配置保存失败时使用。
func SetSystemNodeExtraCACerts(caCertPath string) (func() error, error) {
	caCertPath = strings.TrimSpace(caCertPath)
	if caCertPath == "" {
		return nil, errors.New("CA 证书路径为空")
	}
	previous, existed := os.LookupEnv(nodeCAEnv)
	if previous != "" && !samePath(previous, caCertPath) {
		return nil, errors.New("当前进程已有独立的 NODE_EXTRA_CA_CERTS，已保留原设置")
	}
	sessionChanged, err := setSessionNodeCA(caCertPath)
	if err != nil {
		return nil, err
	}
	undo := func() error {
		var sessionErr error
		if sessionChanged {
			sessionErr = clearSessionNodeCA(caCertPath)
		}
		if os.Getenv(nodeCAEnv) != caCertPath {
			return sessionErr
		}
		if existed {
			return errors.Join(sessionErr, os.Setenv(nodeCAEnv, previous))
		}
		return errors.Join(sessionErr, os.Unsetenv(nodeCAEnv))
	}
	if err := os.Setenv(nodeCAEnv, caCertPath); err != nil {
		return nil, errors.Join(err, undo())
	}
	return undo, nil
}

func setSessionNodeCA(caCertPath string) (bool, error) {
	switch runtime.GOOS {
	case "linux":
		return false, nil
	case "darwin":
	default:
		return false, fmt.Errorf("不支持的系统: %s", runtime.GOOS)
	}
	current, err := sessionNodeCA()
	if err != nil || samePath(current, caCertPath) {
		return false, err
	}
	if current != "" {
		return false, errors.New("macOS 登录会话已有独立的 NODE_EXTRA_CA_CERTS，已保留原设置")
	}
	err = changeSessionNodeCA("写入", "setenv", nodeCAEnv, caCertPath)
	return err == nil, err
}

// ClearSystemNodeExtraCACerts 只清理仍指向本应用 CA 的变量。
func ClearSystemNodeExtraCACerts() error {
	owned := appdata.CACertFilePath()
	switch runtime.GOOS {
	case "darwin":
		if err := clearSessionNodeCA(owned); err != nil {
			return err
		}
	case "linux":
	default:
		return fmt.Errorf("不支持的系统: %s", runtime.GOOS)
	}
	if samePath(os.Getenv(nodeCAEnv), owned) {
		return os.Unsetenv(nodeCAEnv)
	}
	return nil
}

func clearSessionNodeCA(owned string) error {
	current, err := sessionNodeCA()
	if err != nil || !samePath(current, owned) {
		return err
	}
	return changeSessionNodeCA("清理", "unsetenv", nodeCAEnv)
}
