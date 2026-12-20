package appdata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const appDirName = ".vibeone"

// RootDir 返回应用配置根目录。
func RootDir() string {
	return appRootDir(appDirName)
}

func appRootDir(dirName string) string {
	homeDir, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return dirName
	}
	guardTestHome(homeDir)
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

// ModelTestResultsFilePath 返回模型测速结果文件路径。独立于 config.yaml:只存终态与元数据,
// 删掉它就回到「重启后没有测速结果」的旧行为。
func ModelTestResultsFilePath() string {
	return filepath.Join(DataRootPath(), "model-tests.json")
}

// NetworkSettingsFilePath 返回应用内网络代理设置文件路径。独立于 config.yaml,
// 不进配置归一化与前端保存往返,旧版本会忽略它。
func NetworkSettingsFilePath() string {
	return filepath.Join(DataRootPath(), "network.json")
}

// CACertFilePath 返回注入给宿主的 CA 文件路径。
func CACertFilePath() string {
	return filepath.Join(DataRootPath(), "ca.crt")
}

// CAKeyFilePath 返回仅供本安装使用的 CA 私钥路径。
// 这把私钥永远只落在这里，不进仓库、不进安装包，权限固定 0600。
func CAKeyFilePath() string {
	return filepath.Join(DataRootPath(), "ca.key")
}

// UsageDataRootPath returns the private root for the local usage fact store.
func UsageDataRootPath() string {
	return filepath.Join(DataRootPath(), "usage")
}

// UsageDatabasePath 返回用量账本。它是调用记录的唯一副本,不能当缓存删掉重扫。
func UsageDatabasePath() string {
	return filepath.Join(UsageDataRootPath(), "ledger.db")
}

// UsageLegacyDatabasePath 返回旧布局的用量库:只作为账本的转换来源,转换后原样保留。
func UsageLegacyDatabasePath() string {
	return filepath.Join(UsageDataRootPath(), "usage.db")
}

func UsageDatabaseWALPath() string {
	return UsageDatabasePath() + "-wal"
}

func UsageDatabaseSHMPath() string {
	return UsageDatabasePath() + "-shm"
}

func UsageBlobsRootPath() string {
	return filepath.Join(UsageDataRootPath(), "blobs")
}

func UsageTempRootPath() string {
	return filepath.Join(UsageDataRootPath(), "tmp")
}

func UsageCaptureSpoolRootPath() string {
	return filepath.Join(UsageDataRootPath(), "capture-spool")
}

func UsageFanoutSpoolRootPath() string {
	return filepath.Join(UsageDataRootPath(), "fanout-spool")
}

func UsageClaudeRawBodyRootPath() string {
	return filepath.Join(UsageDataRootPath(), "claude-raw-bodies")
}

func UsageProducerStateRootPath() string {
	return filepath.Join(UsageDataRootPath(), "producer-state")
}

// UsageProducerStatePath returns a safe producer-owned state-file path.
func UsageProducerStatePath(producer string) (string, error) {
	if !isSafeUsageToken(producer) {
		return "", fmt.Errorf("invalid usage producer %q", producer)
	}
	return filepath.Join(UsageProducerStateRootPath(), producer+".json"), nil
}

// UsageBlobPath returns the sharded compressed CAS path for a SHA-256 hash.
func UsageBlobPath(hash string) (string, error) {
	hash = strings.TrimPrefix(hash, "sha256:")
	if !isSHA256Hash(hash) {
		return "", fmt.Errorf("invalid usage blob hash %q", hash)
	}
	return filepath.Join(UsageBlobsRootPath(), hash[:2], hash+".gz"), nil
}

func isSafeUsageToken(value string) bool {
	if value == "" || value == "." || value == ".." {
		return false
	}
	for _, char := range value {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' || char == '.') {
			return false
		}
	}
	return true
}

func isSHA256Hash(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}

// UsageBridgeCursorPath is the compatibility name for the bridge event cursor.
func UsageBridgeCursorPath() string { return UsageEventCursorPath() }

// UsageClaudeRawRootPath is the compatibility name for Claude raw payloads.
func UsageClaudeRawRootPath() string { return UsageClaudeRawBodyRootPath() }

// UsageRawRootPath returns the private raw evidence root.
func UsageRawRootPath() string { return UsageClaudeRawBodyRootPath() }

// UsageOverlayStatePath returns a safe per-tool overlay state path.
func UsageOverlayStatePath(tool string) (string, error) {
	if !isSafeUsageToken(tool) {
		return "", fmt.Errorf("invalid usage overlay tool %q", tool)
	}
	return filepath.Join(UsageDataRootPath(), "overlay-"+tool+".json"), nil
}

// UsageOverlayLockPath returns a safe per-tool overlay lock path.
func UsageOverlayLockPath(tool string) (string, error) {
	if !isSafeUsageToken(tool) {
		return "", fmt.Errorf("invalid usage overlay tool %q", tool)
	}
	return filepath.Join(UsageDataRootPath(), "overlay-"+tool+".lock"), nil
}

func UsageExportsRootPath() string {
	return filepath.Join(UsageDataRootPath(), "exports")
}

func UsageIPCTokenPath() string {
	return filepath.Join(UsageDataRootPath(), "ipc.token")
}

func UsageEventCursorPath() string {
	return filepath.Join(UsageDataRootPath(), "event-cursor.json")
}

func UsageOverlayPath() string {
	return filepath.Join(UsageDataRootPath(), "otel-overlay.json")
}

func UsageWindowsTaskXMLPath() string {
	return filepath.Join(UsageDataRootPath(), "usage-agent-task.xml")
}

func UsagePriceCatalogPath() string {
	return filepath.Join(UsageDataRootPath(), "price-catalog.json")
}

func UsagePriceCatalogTempPath() string {
	return filepath.Join(UsageTempRootPath(), "price-catalog.json.tmp")
}

// UsageAgentLockPath returns the private single-agent leader lock path.
func UsageAgentLockPath() string {
	return filepath.Join(UsageDataRootPath(), "usage-agent.lock")
}

// UsageFileMode is the owner-only permission mode for usage data files.
func UsageFileMode() os.FileMode {
	return 0o600
}
