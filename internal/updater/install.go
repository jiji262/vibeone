package updater

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"cursor/internal/buildinfo"
)

// installerReport 是安装脚本唯一的对外通道：日志给人看，回执给下次启动读。
type installerReport struct {
	logPath     string
	resultPath  string
	fromVersion string
	toVersion   string
}

func (m *Manager) installerReport() installerReport {
	report := installerReport{
		logPath:     updateLogPath(),
		resultPath:  updateResultPath(),
		fromVersion: buildinfo.CurrentVersion(),
	}
	m.mu.Lock()
	if m.readyInfo != nil {
		report.toVersion = m.readyInfo.Version
	}
	m.mu.Unlock()
	return report
}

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

	scriptPath, err := writeHelperScript("vibeone-update-*.sh", darwinInstallerScript)
	if err != nil {
		return err
	}

	report := m.installerReport()
	cmd := exec.Command(
		"/bin/sh",
		scriptPath,
		fmt.Sprintf("%d", os.Getpid()),
		archivePath,
		appBundlePath,
		executablePath,
		updateBoolFlag(usageAgentEnabled),
		report.logPath,
		report.resultPath,
		report.fromVersion,
		report.toVersion,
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

	scriptPath, err := writeHelperScript("vibeone-update-*.ps1", windowsInstallerScript)
	if err != nil {
		return err
	}

	report := m.installerReport()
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
		"-LogPath",
		report.logPath,
		"-ResultPath",
		report.resultPath,
		"-FromVersion",
		report.fromVersion,
		"-ToVersion",
		report.toVersion,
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

	scriptPath, err := writeHelperScript("vibeone-update-*.sh", linuxInstallerScript)
	if err != nil {
		return err
	}

	report := m.installerReport()
	cmd := exec.Command(
		"/bin/sh",
		scriptPath,
		fmt.Sprintf("%d", os.Getpid()),
		archivePath,
		executablePath,
		updateBoolFlag(usageAgentEnabled),
		report.logPath,
		report.resultPath,
		report.fromVersion,
		report.toVersion,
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

	probe, err := os.CreateTemp(dir, ".vibeone-writecheck-*")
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
