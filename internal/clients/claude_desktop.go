package clients

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	// claudeDesktopProfileID 是本应用专属固定 profile UUID:
	// 刻意与其他工具的 ID 不同,多工具共存时各自维护
	// 自己的 profile 互不覆盖(r2 §1.1)。
	// 该 UUID 是与品牌无关的固定身份值:profile 归属只按 ID 判定,改动它等于
	// 换一个身份,原来那份 profile 从此无人认领。故一经确定不再变更。
	claudeDesktopProfileID = "00000000-0000-4000-8000-004375480001"
	// claudeDesktopProfileName 只是 _meta.json 里的展示名,身份判定一律走 ID,
	// 所以可以随品牌改名。
	claudeDesktopProfileName = "VibeOne"
	claudeDesktopMetaFile    = "_meta.json"
	claudeDesktopConfigFile  = "claude_desktop_config.json"
)

// enterpriseCleanupKeys 是恢复官方时需从 3p 根配置 enterpriseConfig
// 精确摘除的键;其余用户键保留(r2 §1.5)。
var enterpriseCleanupKeys = []string{
	"disableDeploymentModeChooser",
	"inferenceGatewayApiKey",
	"inferenceGatewayAuthScheme",
	"inferenceGatewayBaseUrl",
	"inferenceProvider",
}

// ClaudeDesktopPaths 描述桌面 App 四个受管文件的位置;测试注入临时目录。
type ClaudeDesktopPaths struct {
	NormalConfig string // 正常版根配置 claude_desktop_config.json
	ThreePConfig string // 3p 版根配置 claude_desktop_config.json
	ProfileDir   string // 3p 版 configLibrary 目录
}

func (paths ClaudeDesktopPaths) profilePath() string {
	return filepath.Join(paths.ProfileDir, claudeDesktopProfileID+".json")
}

func (paths ClaudeDesktopPaths) metaPath() string {
	return filepath.Join(paths.ProfileDir, claudeDesktopMetaFile)
}

func (paths ClaudeDesktopPaths) managedFiles() []string {
	return []string{paths.NormalConfig, paths.ThreePConfig, paths.profilePath(), paths.metaPath()}
}

// DetectClaudeDesktopPaths 探测本机 Claude 桌面 App 数据目录。
// 仅 macOS/Windows 支持,Linux no-op;未安装(两个目录都不存在)返回
// ok=false,绝不为不存在的 App 凭空建目录(r2 §1.1)。
func DetectClaudeDesktopPaths() (ClaudeDesktopPaths, bool) {
	normalDir, threePDir := claudeDesktopDataDirs()
	if normalDir == "" || threePDir == "" {
		return ClaudeDesktopPaths{}, false
	}
	if !dirExists(normalDir) && !dirExists(threePDir) {
		return ClaudeDesktopPaths{}, false
	}
	return ClaudeDesktopPaths{
		NormalConfig: filepath.Join(normalDir, claudeDesktopConfigFile),
		ThreePConfig: filepath.Join(threePDir, claudeDesktopConfigFile),
		ProfileDir:   filepath.Join(threePDir, "configLibrary"),
	}, true
}

func claudeDesktopDataDirs() (string, string) {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", ""
		}
		support := filepath.Join(home, "Library", "Application Support")
		return filepath.Join(support, "Claude"), filepath.Join(support, "Claude-3p")
	case "windows":
		localAppData := os.Getenv("LOCALAPPDATA")
		if localAppData == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", ""
			}
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		return pickWindowsClaudeDir(localAppData, false), pickWindowsClaudeDir(localAppData, true)
	default:
		return "", ""
	}
}

// pickWindowsClaudeDir:精确目录不存在时扫描 Claude* 前缀目录,按 -3p 后缀
// 区分正常/3p 版并取排序后第一个,兼容带后缀的安装目录(r2 §1.1)。
func pickWindowsClaudeDir(localAppData string, threep bool) string {
	exact := filepath.Join(localAppData, "Claude")
	if threep {
		exact = filepath.Join(localAppData, "Claude-3p")
	}
	if dirExists(exact) {
		return exact
	}
	entries, err := os.ReadDir(localAppData)
	if err != nil {
		return exact
	}
	var candidates []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "Claude") {
			continue
		}
		if strings.Contains(name, "-3p") == threep {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return exact
	}
	sort.Strings(candidates)
	return filepath.Join(localAppData, candidates[0])
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ApplyClaudeDesktopGateway 把桌面 App 切到 3p 网关 profile,指向本地中继。
// 四个文件的写入是一个伪事务,任一步失败整体回滚。已是期望状态时短路,
// 零写盘零备份——本函数经 SaveUserConfig 钩子被每次配置保存触发,
// 没有短路则备份目录无限增长、受管文件 mtime 反复抖动。
func ApplyClaudeDesktopGateway(paths ClaudeDesktopPaths, backupDir string, gatewayBaseURL string, gatewayAPIKey string) error {
	if claudeDesktopGatewayInSync(paths, gatewayBaseURL, gatewayAPIKey) {
		return nil
	}
	return withRollback(paths.managedFiles(), backupDir, func() error {
		if err := writeDeploymentMode(paths, "3p"); err != nil {
			return err
		}
		if err := writeJSONObjectAtomic(paths.profilePath(), buildClaudeDesktopProfile(gatewayBaseURL, gatewayAPIKey)); err != nil {
			return err
		}
		return writeClaudeDesktopMeta(paths.metaPath(), true)
	})
}

// claudeDesktopGatewayInSync 判断桌面 App 是否已处于期望的网关接管状态:
// 双根配置 deploymentMode 均为 3p、profile 内容与期望构造语义一致、
// meta 含我们的 entry 且 appliedId 指向我们。任一条不满足都重新写入。
func claudeDesktopGatewayInSync(paths ClaudeDesktopPaths, gatewayBaseURL string, gatewayAPIKey string) bool {
	for _, configPath := range []string{paths.NormalConfig, paths.ThreePConfig} {
		if readJSONObjectLenient(configPath)["deploymentMode"] != "3p" {
			return false
		}
	}
	if !jsonObjectEquals(readJSONObjectLenient(paths.profilePath()), buildClaudeDesktopProfile(gatewayBaseURL, gatewayAPIKey)) {
		return false
	}
	meta := readJSONObjectLenient(paths.metaPath())
	if meta["appliedId"] != claudeDesktopProfileID {
		return false
	}
	entries, _ := meta["entries"].([]any)
	for _, raw := range entries {
		if entry, ok := raw.(map[string]any); ok && entry["id"] == claudeDesktopProfileID {
			return true
		}
	}
	return false
}

// RestoreClaudeDesktopOfficial 恢复桌面 App 官方模式:退 1p、清 enterpriseConfig
// 残留、删 profile、摘除 meta 里我们自己的 entry。
func RestoreClaudeDesktopOfficial(paths ClaudeDesktopPaths, backupDir string) error {
	return withRollback(paths.managedFiles(), backupDir, func() error {
		if err := writeDeploymentMode(paths, "1p"); err != nil {
			return err
		}
		if err := removeEnterpriseConfigKeys(paths.ThreePConfig); err != nil {
			return err
		}
		if err := removeFileNoFollow(paths.profilePath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return writeClaudeDesktopMeta(paths.metaPath(), false)
	})
}

// writeDeploymentMode 双根配置同写同一个值,只改这一个字段(r2 §1.2)。
func writeDeploymentMode(paths ClaudeDesktopPaths, mode string) error {
	for _, configPath := range []string{paths.NormalConfig, paths.ThreePConfig} {
		payload := readJSONObjectLenient(configPath)
		payload["deploymentMode"] = mode
		if err := writeJSONObjectAtomic(configPath, payload); err != nil {
			return err
		}
	}
	return nil
}

// removeEnterpriseConfigKeys 防御性清理:即便 profile 已删,3p 根配置里的
// 历史网关字段也要精确摘除;删空后连 enterpriseConfig 键一并删除。
func removeEnterpriseConfigKeys(threePConfigPath string) error {
	payload := readJSONObjectLenient(threePConfigPath)
	enterprise, ok := payload["enterpriseConfig"].(map[string]any)
	if !ok {
		return nil
	}
	for _, key := range enterpriseCleanupKeys {
		delete(enterprise, key)
	}
	if len(enterprise) == 0 {
		delete(payload, "enterpriseConfig")
	} else {
		payload["enterpriseConfig"] = enterprise
	}
	return writeJSONObjectAtomic(threePConfigPath, payload)
}
