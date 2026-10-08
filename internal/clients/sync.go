package clients

import (
	"errors"

	serverconfig "cursor/internal/backend/server/config"
)

// ClaudeIntegrationTargets 汇总三个联动开关涉及的落盘位置;测试注入临时目录。
// StatePath 是我方私有接管记录文件(Task 6),VS Code 标记删除的证据来源。
type ClaudeIntegrationTargets struct {
	VSCodeConfigPath string
	OnboardingPath   string
	Desktop          ClaudeDesktopPaths
	DesktopPresent   bool
	BackupDir        string
	StatePath        string
}

// DefaultClaudeIntegrationTargets 解析真实用户目录下的落盘位置。
// BackupDir 直接取同包接管引擎的 backupsDirPath()(Plan 2 Task 1),
// 与接管快照/备份统一落在 usage/clients 私有子树,不另设第二套备份目录;
// 装配层因此无需自拼备份路径。
func DefaultClaudeIntegrationTargets(statePath string) (ClaudeIntegrationTargets, error) {
	vscodePath, err := ClaudeVSCodeConfigPath()
	if err != nil {
		return ClaudeIntegrationTargets{}, err
	}
	onboardingPath, err := ClaudeOnboardingPath()
	if err != nil {
		return ClaudeIntegrationTargets{}, err
	}
	desktop, present := DetectClaudeDesktopPaths()
	return ClaudeIntegrationTargets{
		VSCodeConfigPath: vscodePath,
		OnboardingPath:   onboardingPath,
		Desktop:          desktop,
		DesktopPresent:   present,
		BackupDir:        backupsDirPath(),
		StatePath:        statePath,
	}, nil
}

// SyncClaudeIntegrations 把三个联动开关声明式同步到期望状态(幂等)。
// 统一判定源(修正外部工具「进程在跑」与「路由已接」两个信号不一致的缺陷,
// r2 §4.1):takeoverActive = 绑定启用 && 中继在跑,VS Code 与桌面 App 都用它;
// 跳过引导与接管状态解耦,纯开关直传。三个开关互不阻塞,错误聚合返回。
func SyncClaudeIntegrations(cfg serverconfig.Config, targets ClaudeIntegrationTargets, relayBaseURL string, relayRunning bool) error {
	binding := cfg.Clients[serverconfig.ClientClaudeCode]
	takeoverActive := binding.Enabled && relayRunning && relayBaseURL != ""
	var finalErr error
	managed := binding.Integrations.VSCodeExtension && takeoverActive
	if err := ApplyVSCodePrimaryAPIKey(targets.VSCodeConfigPath, targets.BackupDir, targets.StatePath, managed); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	if err := ApplyOnboardingSkip(targets.OnboardingPath, targets.BackupDir, binding.Integrations.SkipOnboarding); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	if err := syncClaudeDesktop(binding, targets, takeoverActive, relayBaseURL); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	return finalErr
}

// syncClaudeDesktop:开关开且接管生效→应用网关;否则仅当我们的 profile
// 存在(说明曾接管过)才恢复官方,从未 opt-in 的用户零写盘。
func syncClaudeDesktop(binding serverconfig.ClientBindingConfig, targets ClaudeIntegrationTargets, takeoverActive bool, relayBaseURL string) error {
	if !targets.DesktopPresent {
		return nil
	}
	if binding.Integrations.DesktopApp && takeoverActive {
		return ApplyClaudeDesktopGateway(targets.Desktop, targets.BackupDir,
			relayBaseURL+"/claude", serverconfig.RelayPlaceholderKey)
	}
	if !fileExists(targets.Desktop.profilePath()) {
		return nil
	}
	return RestoreClaudeDesktopOfficial(targets.Desktop, targets.BackupDir)
}

// ClaudeIntegrationsManaged 只读报告两项联动当前是否仍由我方写着(托管清单与启动残留检测用),
// 判据与还原一致——为真时 SyncClaudeIntegrations 的还原才会动文件:VS Code 的 primaryApiKey
// 仍是标记值且有我方接管记录;桌面 App 里我方 profile 仍在。跳过引导的标记不还原,不在此列。
func ClaudeIntegrationsManaged(targets ClaudeIntegrationTargets) (vscode bool, desktop bool) {
	marker, _ := readJSONObjectLenient(targets.StatePath)[integrationStateKeyVSCodeMarker].(bool)
	current, _ := readJSONObjectLenient(targets.VSCodeConfigPath)["primaryApiKey"].(string)
	desktop = targets.DesktopPresent && fileExists(targets.Desktop.profilePath())
	return marker && current == "any", desktop
}
