// Package clients 实现 CLI 客户端(Claude Code / Codex)配置文件的接管引擎:
// 原始快照、写前备份、原子写、失败回滚、漂移检测。写盘设计移植自外部配置管理工具,
// 核心不变量是「最小侵入、绝不吞掉用户手改的内容」。
package clients

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// homeDir 每次调用都重新解析,保证测试用 t.Setenv("HOME", ...) 能生效。
func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("获取用户主目录失败: %w", err)
	}
	if strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("用户主目录为空")
	}
	absolute, err := filepath.Abs(filepath.Clean(home))
	if err != nil {
		return "", fmt.Errorf("解析用户主目录失败: %w", err)
	}
	return absolute, nil
}

func claudeDirPath() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	directory := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if directory == "" {
		return filepath.Join(home, ".claude"), nil
	}
	if directory == "~" {
		directory = home
	} else if strings.HasPrefix(directory, "~"+string(filepath.Separator)) {
		directory = filepath.Join(home, strings.TrimPrefix(directory, "~"+string(filepath.Separator)))
	}
	absolute, err := filepath.Abs(filepath.Clean(directory))
	if err != nil {
		return "", fmt.Errorf("解析 CLAUDE_CONFIG_DIR 失败: %w", err)
	}
	return absolute, nil
}

func claudeSettingsPath() (string, error) {
	dir, err := claudeDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

func codexDirPath() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}

func codexAuthPath() (string, error) {
	dir, err := codexDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "auth.json"), nil
}

func codexConfigPath() (string, error) {
	dir, err := codexDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

func clientDirPath(clientID string) (string, error) {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return claudeDirPath()
	case serverconfig.ClientCodex:
		return codexDirPath()
	default:
		return "", fmt.Errorf("未知客户端 %s", clientID)
	}
}

// originalDirPath / backupsDirPath 挂在应用数据目录下,跟随 appdata 目录迁移。
func originalDirPath() string {
	return appdata.UsageClientOriginalRootPath()
}

func backupsDirPath() string {
	return appdata.UsageClientBackupsRootPath()
}

func manifestPath() string {
	return filepath.Join(originalDirPath(), "manifest.json")
}

// managedFile 描述一个被接管的客户端配置文件。
type managedFile struct {
	// tag 是备份文件名前缀;snapshotName 是原始快照文件名。
	tag          string
	snapshotName string
	path         func() (string, error)
}

// OverlayConfigPaths returns the two live files composed with usage telemetry.
func OverlayConfigPaths() (claudeSettings string, codexConfig string, err error) {
	claudeSettings, err = claudeSettingsPath()
	if err != nil {
		return "", "", err
	}
	codexConfig, err = codexConfigPath()
	return claudeSettings, codexConfig, err
}

// clientFiles 是接管引擎的表驱动核心:每客户端一组受管文件,顺序即写入/恢复顺序。
func clientFiles(clientID string) []managedFile {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return []managedFile{
			{tag: "claude-settings", snapshotName: "claude-settings.json", path: claudeSettingsPath},
		}
	case serverconfig.ClientCodex:
		return []managedFile{
			{tag: "codex-auth", snapshotName: "codex-auth.json", path: codexAuthPath},
			{tag: "codex-config", snapshotName: "codex-config.toml", path: codexConfigPath},
		}
	default:
		return nil
	}
}
