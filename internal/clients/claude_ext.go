package clients

import (
	"os"
	"path/filepath"
)

// ClaudeVSCodeConfigPath 返回 VS Code 扩展鉴权标记文件 ~/.claude/config.json。
func ClaudeVSCodeConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "config.json"), nil
}

// ClaudeOnboardingPath 返回引导标记文件 ~/.claude.json(注意与上者是两个文件)。
func ClaudeOnboardingPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude.json"), nil
}

// integrationStateKeyVSCodeMarker 是我方私有状态文件里「VS Code 标记曾由
// CursorHub 写入」的记录键。它是删除标记的必要证据:"any" 不是 CursorHub
// 专属值(外部配置管理工具写的也是它,r2 §2),没有这条记录就没有删除的权利——
// 与桌面 App 用 profile 文件存在性做接管证据同一原则。
const integrationStateKeyVSCodeMarker = "vscodeMarkerManaged"

// ApplyVSCodePrimaryAPIKey 写/删 ~/.claude/config.json 的 primaryApiKey。
// managed=true 写 "any" 放行 VS Code Claude Code 扩展的独立鉴权门槛,并在
// statePath 落接管记录;false 时需双重证据(现值恰为 "any" 且接管记录存在)
// 才删除:只看现值会把外部工具用户的同值标记误删(声明式同步在启停/保存
// 配置的每个时点都会跑到这里)。键与文件都不存在时 no-op,不凭空建文件(r2 §2)。
func ApplyVSCodePrimaryAPIKey(configPath string, backupDir string, statePath string, managed bool) error {
	payload, exists, err := readJSONObjectStrict(configPath)
	if err != nil {
		return err
	}
	state := readJSONObjectLenient(statePath)
	stateManaged, _ := state[integrationStateKeyVSCodeMarker].(bool)
	if !managed {
		current, _ := payload["primaryApiKey"].(string)
		if !stateManaged || current != "any" {
			return nil // 无接管记录(可能是外部配置管理工具写的)或值已非标记:零写盘
		}
		delete(payload, "primaryApiKey")
		if err := withRollback([]string{configPath}, backupDir, func() error {
			return writeJSONObjectAtomic(configPath, payload)
		}); err != nil {
			return err
		}
		delete(state, integrationStateKeyVSCodeMarker)
		return writeJSONObjectAtomic(statePath, state)
	}
	if current, _ := payload["primaryApiKey"].(string); exists && current == "any" {
		if stateManaged {
			return nil // 幂等:已是期望状态,不产生多余写盘与备份
		}
		// 值已在(他方写入)但记录缺失:用户此刻显式开启了我们的开关,
		// 只补接管记录不重写用户文件——后续关闭时按用户声明的意图删除。
		state[integrationStateKeyVSCodeMarker] = true
		return writeJSONObjectAtomic(statePath, state)
	}
	payload["primaryApiKey"] = "any"
	if err := withRollback([]string{configPath}, backupDir, func() error {
		return writeJSONObjectAtomic(configPath, payload)
	}); err != nil {
		return err
	}
	state[integrationStateKeyVSCodeMarker] = true
	return writeJSONObjectAtomic(statePath, state)
}

// ApplyOnboardingSkip 开关开时写 hasCompletedOnboarding=true;关时刻意 no-op——
// 该标记也会被 Claude Code 自身在完成引导后写入,声明式同步无法区分
// 「用户关开关」与「用户真实完成过引导」,删除会把用户打回引导流程。
func ApplyOnboardingSkip(claudeJSONPath string, backupDir string, enabled bool) error {
	if !enabled {
		return nil
	}
	payload, exists, err := readJSONObjectStrict(claudeJSONPath)
	if err != nil {
		return err
	}
	if flag, _ := payload["hasCompletedOnboarding"].(bool); exists && flag {
		return nil
	}
	payload["hasCompletedOnboarding"] = true
	return withRollback([]string{claudeJSONPath}, backupDir, func() error {
		return writeJSONObjectAtomic(claudeJSONPath, payload)
	})
}
