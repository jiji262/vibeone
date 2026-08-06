package appdata

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	appDirName = ".cursorhub"
	// legacyAppDirNames 按由新到旧排列。首次启动时会把其中第一个存在的目录
	// 整体迁移过来，因此改名不会丢配置、历史会话、CA 证书与激活凭据。
	legacyV2AppDirName = ".cursor-local-assistant-v2"
	legacyV1AppDirName = ".cursor-local-assistant"
)

// RootDir 返回应用配置根目录。
func RootDir() string {
	return appRootDir(appDirName)
}

// legacyRootDirs 返回历史数据目录，由新到旧。
func legacyRootDirs() []string {
	return []string{appRootDir(legacyV2AppDirName), appRootDir(legacyV1AppDirName)}
}

func appRootDir(dirName string) string {
	homeDir, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return dirName
	}
	return filepath.Join(homeDir, dirName)
}

// ConfigFilePath 返回统一用户配置文件路径。
func ConfigFilePath() string {
	return filepath.Join(RootDir(), "config.yaml")
}

func DataRootPath() string {
	return filepath.Join(RootDir(), "data")
}

func HistoryRootPath() string {
	return filepath.Join(RootDir(), "history")
}

func UsageFilePath() string {
	return filepath.Join(HistoryRootPath(), "usage.json")
}

func CodebaseIndexRootPath() string {
	return filepath.Join(DataRootPath(), "codebase-index")
}

func DocsIndexRootPath() string {
	return filepath.Join(DataRootPath(), "docs-index")
}

func RulesRootPath() string {
	return filepath.Join(RootDir(), "rules")
}

// LogsRootPath 返回统一日志根目录路径。
func LogsRootPath() string {
	return filepath.Join(RootDir(), "logs")
}

// LicenseFilePath 返回激活凭据文件路径。凭据独立存放，不混入 config.yaml，
// 因为配置加载时会做归一化回写，未知字段会在往返中丢失。
func LicenseFilePath() string {
	return filepath.Join(DataRootPath(), "license.json")
}

// CACertFilePath 返回注入给宿主的 CA 文件路径。
func CACertFilePath() string {
	return filepath.Join(DataRootPath(), "ca.crt")
}
