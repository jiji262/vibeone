package clients

import (
	"os"
	"slices"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func restoreWithPolicyT(t *testing.T, clientID string, policy RestorePolicy) RestoreSummary {
	t.Helper()
	summary, err := RestoreWithPolicy(clientID, policy)
	if err != nil {
		t.Fatalf("restore %s policy=%s: %v", clientID, policy, err)
	}
	return summary
}

func claudeEnvT(t *testing.T) map[string]any {
	t.Helper()
	settings, err := readClaudeSettings()
	if err != nil {
		t.Fatal(err)
	}
	env, _ := settings["env"].(map[string]any)
	return env
}

// prepareClaudeExternalEdit 接管后模拟外部工具改掉受管的 BASE_URL,并新增 hooks 与 permissions。
func prepareClaudeExternalEdit(t *testing.T, original string) string {
	t.Helper()
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, original)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(settings map[string]any, env map[string]any) {
		env["ANTHROPIC_BASE_URL"] = "https://gateway.example"
		settings["hooks"] = map[string]any{"Stop": []any{}}
		settings["permissions"] = map[string]any{"allow": []any{"Bash"}}
	})
	return path
}

// TestRestoreDefaultPolicyKeepsExternalEdit 钉住旧行为:旧入口 Restore 与空策略都按「保留外部修改」恢复,
// 与停服恢复同一结论;摘要如实列出保留下来的受管键。
func TestRestoreDefaultPolicyKeepsExternalEdit(t *testing.T) {
	const original = `{"env":{"ANTHROPIC_BASE_URL":"https://orig.example","FOO":"bar"}}`
	assertKept := func(t *testing.T) {
		t.Helper()
		if env := claudeEnvT(t); env["ANTHROPIC_BASE_URL"] != "https://gateway.example" || env["FOO"] != "bar" {
			t.Fatalf("默认策略必须保留外部写入的受管键: %v", env)
		}
	}
	prepareClaudeExternalEdit(t, original)
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	assertKept(t)
	defaultPolicy, err := ParseRestorePolicy("")
	if err != nil {
		t.Fatal(err)
	}
	prepareClaudeExternalEdit(t, original)
	summary := restoreWithPolicyT(t, serverconfig.ClientClaudeCode, defaultPolicy)
	assertKept(t)
	if summary.Mode != RestoreModeField || !slices.Equal(summary.KeptExternalKeys, []string{"env.ANTHROPIC_BASE_URL"}) {
		t.Fatalf("摘要不对: %+v", summary)
	}
	if slices.Contains(summary.RestoredKeys, "env.ANTHROPIC_BASE_URL") || !slices.Contains(summary.RestoredKeys, "env.ANTHROPIC_AUTH_TOKEN") {
		t.Fatalf("还原项应是仍为我方值的受管键: %+v", summary)
	}
}

// TestRestoreSnapshotPolicyRevertsExternalEdit:选择「恢复接管前的值」时,被外部改过的受管键换回快照值
// (快照里没有就删掉),摘要里不再有保留项。
func TestRestoreSnapshotPolicyRevertsExternalEdit(t *testing.T) {
	prepareClaudeExternalEdit(t, `{"env":{"ANTHROPIC_BASE_URL":"https://orig.example"}}`)
	summary := restoreWithPolicyT(t, serverconfig.ClientClaudeCode, RestoreSnapshotValues)
	if env := claudeEnvT(t); env["ANTHROPIC_BASE_URL"] != "https://orig.example" {
		t.Fatalf("应换回接管前的值: %v", env)
	}
	if len(summary.KeptExternalKeys) != 0 || !slices.Contains(summary.RestoredKeys, "env.ANTHROPIC_BASE_URL") {
		t.Fatalf("摘要不对: %+v", summary)
	}
	prepareClaudeExternalEdit(t, `{"env":{"FOO":"bar"}}`)
	restoreWithPolicyT(t, serverconfig.ClientClaudeCode, RestoreSnapshotValues)
	if env := claudeEnvT(t); env["FOO"] != "bar" || env["ANTHROPIC_BASE_URL"] != nil {
		t.Fatalf("快照里没有的受管键应删掉: %v", env)
	}
}

// TestSnapshotPolicyKeepsHooksAddedDuringTakeover:「恢复接管前的值」只换受管键,接管期间新增的 hooks、
// permissions 照样保留(不退化成整份回滚),并作为保留的修改列进摘要。
func TestSnapshotPolicyKeepsHooksAddedDuringTakeover(t *testing.T) {
	prepareClaudeExternalEdit(t, `{"env":{"FOO":"bar"}}`)
	summary := restoreWithPolicyT(t, serverconfig.ClientClaudeCode, RestoreSnapshotValues)
	settings, err := readClaudeSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["hooks"] == nil || settings["permissions"] == nil {
		t.Fatalf("接管期间新增的设置不能被回滚: %v", settings)
	}
	if !slices.Equal(summary.PreservedEdits, []string{"hooks", "permissions"}) {
		t.Fatalf("保留的修改应列出 hooks 与 permissions: %+v", summary)
	}
}

// TestRestoreSummaryWholeFileWhenLiveUnparseable:live 无法按对象解析时整份写回(旧行为),摘要标为 whole-file。
func TestRestoreSummaryWholeFileWhenLiveUnparseable(t *testing.T) {
	setTempHome(t)
	path := applyClaudeForTest(t)
	writeFileT(t, path, `{broken`)
	summary := restoreWithPolicyT(t, serverconfig.ClientClaudeCode, RestoreSnapshotValues)
	if summary.Mode != RestoreModeWholeFile || len(summary.KeptExternalKeys) != 0 {
		t.Fatalf("摘要应标为整份恢复: %+v", summary)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("捕获时不存在的文件整份恢复后应删除: %v", err)
	}
}

// TestRestoreSummaryListsBackupFiles:摘要带回恢复前写下的备份文件,内容是恢复前的 live。
func TestRestoreSummaryListsBackupFiles(t *testing.T) {
	path := prepareClaudeExternalEdit(t, `{"env":{"FOO":"bar"}}`)
	before := mustReadT(t, path)
	summary := restoreWithPolicyT(t, serverconfig.ClientClaudeCode, RestoreKeepExternal)
	if len(summary.BackupFiles) != 1 || mustReadT(t, summary.BackupFiles[0]) != before {
		t.Fatalf("摘要应列出恢复前的备份: %+v", summary)
	}
}

// TestRestoreConflictsPreviewWritesNothing:预演只读,返回默认策略下会保留的外部修改;没有快照条目时为空。
func TestRestoreConflictsPreviewWritesNothing(t *testing.T) {
	path := prepareClaudeExternalEdit(t, `{"env":{"FOO":"bar"}}`)
	before := mustReadT(t, path)
	manifestBefore := mustReadT(t, manifestPath())
	backups, _ := os.ReadDir(backupsDirPath())
	kept, err := RestoreConflicts(serverconfig.ClientClaudeCode)
	if err != nil || !slices.Equal(kept, []string{"env.ANTHROPIC_BASE_URL"}) {
		t.Fatalf("预演结果 = %q err=%v", kept, err)
	}
	after, _ := os.ReadDir(backupsDirPath())
	if mustReadT(t, path) != before || mustReadT(t, manifestPath()) != manifestBefore || len(after) != len(backups) {
		t.Fatal("预演不得写任何文件")
	}
	if kept, err := RestoreConflicts(serverconfig.ClientCodex); err != nil || kept != nil {
		t.Fatalf("没有快照条目时应为空: %q err=%v", kept, err)
	}
}

// TestParseRestorePolicyRejectsUnknown:未知策略报错,调用方据此在动任何东西之前拒绝。
func TestParseRestorePolicyRejectsUnknown(t *testing.T) {
	for value, want := range map[string]RestorePolicy{"": RestoreKeepExternal, "keep-external": RestoreKeepExternal,
		"snapshot": RestoreSnapshotValues} {
		if got, err := ParseRestorePolicy(value); err != nil || got != want {
			t.Fatalf("%q → %q err=%v", value, got, err)
		}
	}
	if _, err := ParseRestorePolicy("whole-file"); err == nil {
		t.Fatal("未知策略应报错")
	}
}
