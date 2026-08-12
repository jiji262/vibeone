package updater

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func (m *Manager) spawnInstaller(archivePath string, usageAgentEnabled bool) error {
	switch runtime.GOOS {
	case "darwin":
		return m.spawnDarwinInstaller(archivePath, usageAgentEnabled)
	case "linux":
		return m.spawnLinuxInstaller(archivePath, usageAgentEnabled)
	case "windows":
		return m.spawnWindowsInstaller(archivePath, usageAgentEnabled)
	default:
		return fmt.Errorf("unsupported updater platform: %s", runtime.GOOS)
	}
}

func (m *Manager) spawnDarwinInstaller(archivePath string, usageAgentEnabled bool) error {
	executablePath, err := os.Executable()
	if err != nil {
		return err
	}
	executablePath, err = filepath.Abs(executablePath)
	if err != nil {
		return err
	}

	appBundlePath, err := resolveMacBundlePath(executablePath)
	if err != nil {
		return err
	}

	scriptPath, err := writeHelperScript("cursorhub-update-*.sh", darwinInstallerScript)
	if err != nil {
		return err
	}

	cmd := exec.Command(
		"/bin/sh",
		scriptPath,
		fmt.Sprintf("%d", os.Getpid()),
		archivePath,
		appBundlePath,
		executablePath,
		updateBoolFlag(usageAgentEnabled),
	)
	return cmd.Start()
}

func (m *Manager) spawnWindowsInstaller(archivePath string, usageAgentEnabled bool) error {
	executablePath, err := os.Executable()
	if err != nil {
		return err
	}
	executablePath, err = filepath.Abs(executablePath)
	if err != nil {
		return err
	}

	scriptPath, err := writeHelperScript("cursorhub-update-*.ps1", windowsInstallerScript)
	if err != nil {
		return err
	}

	cmd := exec.Command(
		"powershell",
		"-NoProfile",
		"-ExecutionPolicy",
		"Bypass",
		"-WindowStyle",
		"Hidden",
		"-File",
		scriptPath,
		"-PidToWait",
		fmt.Sprintf("%d", os.Getpid()),
		"-ArchivePath",
		archivePath,
		"-TargetExecutable",
		executablePath,
		"-UsageAgentEnabled",
		updateBoolFlag(usageAgentEnabled),
	)
	return cmd.Start()
}

func (m *Manager) spawnLinuxInstaller(archivePath string, usageAgentEnabled bool) error {
	executablePath, err := os.Executable()
	if err != nil {
		return err
	}
	executablePath, err = filepath.Abs(executablePath)
	if err != nil {
		return err
	}

	if err := ensureWritableDirectory(filepath.Dir(executablePath)); err != nil {
		return fmt.Errorf("当前 Linux 安装目录不可写，无法执行原地更新: %w", err)
	}

	scriptPath, err := writeHelperScript("cursorhub-update-*.sh", linuxInstallerScript)
	if err != nil {
		return err
	}

	cmd := exec.Command(
		"/bin/sh",
		scriptPath,
		fmt.Sprintf("%d", os.Getpid()),
		archivePath,
		executablePath,
		updateBoolFlag(usageAgentEnabled),
	)
	return cmd.Start()
}

func updateBoolFlag(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func resolveMacBundlePath(executablePath string) (string, error) {
	contentsDir := filepath.Dir(filepath.Dir(executablePath))
	if filepath.Base(contentsDir) != "Contents" {
		return "", errors.New("当前 macOS 运行环境不是 .app 包，无法执行原地更新")
	}
	appBundlePath := filepath.Dir(contentsDir)
	if filepath.Ext(appBundlePath) != ".app" {
		return "", errors.New("无法定位 macOS 应用包路径")
	}
	return appBundlePath, nil
}

func writeHelperScript(pattern, content string) (string, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	if err := os.Chmod(file.Name(), 0o700); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func ensureWritableDirectory(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("target directory is empty")
	}

	probe, err := os.CreateTemp(dir, ".cursorhub-writecheck-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Remove(name)
}
