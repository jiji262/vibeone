package overlay

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// codexPromptOriginals 是用户接管前的 config.toml:覆盖「没有 [otel]」「[otel] 里自己开/关」
// 与「根级点号键」(走 RootOwnedAssignments 路径)三类形态。
var codexPromptOriginals = map[string]string{
	"no otel":           "model = \"gpt\"\n",
	"table true":        "model = \"gpt\"\n\n[otel]\nenvironment = \"prod\"\nlog_user_prompt = true\n",
	"table false":       "model = \"gpt\"\n\n[otel]\nenvironment = \"prod\"\nlog_user_prompt = false\n",
	"dotted root true":  "model = \"gpt\"\notel.log_user_prompt = true\n",
	"dotted root false": "model = \"gpt\"\notel.log_user_prompt = false\n",
}

var codexPromptLine = regexp.MustCompile(`(?m)^log_user_prompt = (true|false)\n`)

// 非接管字段的改动:让 Disable 绕开 OverlayFingerprint 快路径,真正走 restoreCodex。
func renameCodexModel(current []byte) ([]byte, error) {
	return bytes.Replace(current, []byte(`model = "gpt"`), []byte(`model = "gpt-5"`), 1), nil
}

func renamedCodexOriginal(original string) []byte {
	return []byte(strings.Replace(original, `model = "gpt"`, `model = "gpt-5"`, 1))
}

func TestCodexPromptPrivacyAppliesFalseAndRestoresOriginal(t *testing.T) {
	for name, original := range codexPromptOriginals {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			mustEnable(t, manager, Codex)
			assertCodexPromptLoggingOff(t, paths.CodexConfig)
			if err := manager.Compose(Codex, renameCodexModel); err != nil {
				t.Fatal(err)
			}
			assertCodexPromptLoggingOff(t, paths.CodexConfig)
			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, renamedCodexOriginal(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
	}
}

// 旧版本生效后直接升级,新版本启动时的 Enable 要把 true 换成 false,且不能报 DriftError。
func TestCodexPromptPrivacyUpgradeEnableSwitchesLegacyTrueToFalse(t *testing.T) {
	for name, original := range codexPromptOriginals {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			enableAsLegacyCodexOverlay(t, manager, paths)

			mustEnable(t, manager, Codex)
			assertCodexPromptLoggingOff(t, paths.CodexConfig)
			// LastAppliedOwned 没刷新的话,这里的漂移检测会报 DriftError。
			if err := manager.Compose(Codex, renameCodexModel); err != nil {
				t.Fatal(err)
			}
			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, renamedCodexOriginal(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
	}
}

// 旧版本生效期间强退,新版本启动后先停用:旧写入的 true 要认作「我们的」,
// 整份还原用户原值,不记冲突、不留下 true。
func TestCodexPromptPrivacyUpgradeDisableRestoresOriginalOverLegacyTrue(t *testing.T) {
	for name, original := range codexPromptOriginals {
		t.Run(name+"/edited", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			legacy := enableAsLegacyCodexOverlay(t, manager, paths)
			// 旧版本生效期间用户改过非接管字段,文件已不等于 OverlayFingerprint。
			edited, _ := renameCodexModel(legacy)
			writeTestFile(t, paths.CodexConfig, edited)

			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, renamedCodexOriginal(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
		t.Run(name+"/unedited", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			enableAsLegacyCodexOverlay(t, manager, paths)

			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			assertFileBytes(t, paths.CodexConfig, []byte(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
	}
}

// 升级后先切 Relay 接管:ComposeExternal 要把旧 true 认作我们的,交给 Relay 的底稿是用户原值。
func TestCodexPromptPrivacyUpgradeRelayTakeoverSeesUserOriginal(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := codexPromptOriginals["table false"]
	writeTestFile(t, paths.CodexConfig, []byte(original))
	legacy := enableAsLegacyCodexOverlay(t, manager, paths)
	edited, _ := renameCodexModel(legacy)
	writeTestFile(t, paths.CodexConfig, edited)

	var takeover fakeCodexTakeover
	if err := takeover.enable(manager, paths.CodexConfig); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(takeover.original, renamedCodexOriginal(original)) {
		t.Fatalf("Relay 底稿不是用户原值:\n%s", takeover.original)
	}
	assertCodexPromptLoggingOff(t, paths.CodexConfig)
}

// 用户把提示词开关改成既非 false 也非旧值 true 的样子:仍记冲突、保留用户改动。
func TestCodexPromptPrivacyUserEditOutsideKnownValuesStaysConflict(t *testing.T) {
	edits := map[string]struct {
		replacement string
		kept        string
	}{
		// "user-choice" 不是 Codex 合法的布尔值,只用来测冲突机制;真实场景由「删掉这一行」的用例覆盖。
		"other value": {replacement: "log_user_prompt = \"user-choice\"\n", kept: `log_user_prompt = "user-choice"`},
		"deleted":     {replacement: "", kept: ""},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(codexPromptOriginals["table true"]))
			mustEnable(t, manager, Codex)
			current, _ := os.ReadFile(paths.CodexConfig)
			writeTestFile(t, paths.CodexConfig, replaceCodexPromptLine(t, current, edit.replacement))

			var drift *DriftError
			if err := manager.Compose(Codex, renameCodexModel); !errors.As(err, &drift) {
				t.Fatalf("compose error = %v", err)
			}
			if err := manager.Disable(Codex); err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(paths.CodexConfig)
			if edit.kept != "" && !bytes.Contains(data, []byte(edit.kept)) {
				t.Fatalf("用户改动丢失:\n%s", data)
			}
			if edit.kept == "" && bytes.Contains(data, []byte("log_user_prompt")) {
				t.Fatalf("用户删掉的字段被还原:\n%s", data)
			}
			assertConflictState(t, paths.CodexManifest, "otel.log_user_prompt")
		})
	}
}

// 已知取舍:生效期间手动改成 true 与旧值不可区分,Disable 偏向隐私还原用户原值;
// Enable / Compose 的漂移检测照常拦截。
func TestCodexPromptPrivacyManualTrueIsDriftButRestoresOriginal(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(codexPromptOriginals["table false"])
	writeTestFile(t, paths.CodexConfig, original)
	mustEnable(t, manager, Codex)
	current, _ := os.ReadFile(paths.CodexConfig)
	manual := replaceCodexPromptLine(t, current, "log_user_prompt = true\n")
	writeTestFile(t, paths.CodexConfig, manual)

	var drift *DriftError
	if err := manager.Compose(Codex, renameCodexModel); !errors.As(err, &drift) {
		t.Fatalf("compose error = %v", err)
	}
	if err := manager.Enable(Codex); !errors.As(err, &drift) {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.CodexConfig, manual)
	if err := manager.Disable(Codex); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.CodexConfig, original)
	assertCodexOverlayCleared(t, paths.CodexManifest)
}

// 升级夹具本身要等于旧版本真实写出的字节,否则升级用例证明不了什么。
func TestCodexPromptPrivacyLegacyFixtureMatchesOldRelease(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.CodexConfig, []byte("model = \"gpt\"\n"))
	legacy := enableAsLegacyCodexOverlay(t, manager, paths)
	exporter := func(path string) string {
		return `{ otlp-http = { endpoint = "http://127.0.0.1:18082` + path +
			`", protocol = "binary", headers = { "X-VibeOne-Usage-Token" = "` + testToken + `" } } }`
	}
	oldRelease := "model = \"gpt\"\n\n[otel]\n" +
		"exporter = " + exporter("/v1/logs") + "\n" +
		"trace_exporter = " + exporter("/v1/traces") + "\n" +
		"metrics_exporter = " + exporter("/v1/metrics") + "\n" +
		"log_user_prompt = true\n"
	if string(legacy) != oldRelease {
		t.Fatalf("升级夹具与旧版本输出不一致:\n%s\nwant:\n%s", legacy, oldRelease)
	}
	enabled, err := manager.IsEnabled(Codex)
	if err != nil || !enabled {
		t.Fatalf("旧版本 manifest 不可用: enabled=%v err=%v", enabled, err)
	}
}

// enableAsLegacyCodexOverlay 构造「旧版本(log_user_prompt 强制 true)已生效」的落盘状态。
// 旧版 apply 与当前只差 [otel] 里提示词那一行;manifest 里随 overlay 输出变化的只有
// LastAppliedOwned 与 OverlayFingerprint(OriginalOwned* 只取决于用户原文件)。
// 所以用当前版本 Enable,把那一行换回旧值,再按旧文件重算这两个字段。
// 与旧版本输出逐字节一致由 TestCodexPromptPrivacyLegacyFixtureMatchesOldRelease 钉住。
func enableAsLegacyCodexOverlay(t *testing.T, manager *Manager, paths Paths) []byte {
	t.Helper()
	mustEnable(t, manager, Codex)
	current, err := os.ReadFile(paths.CodexConfig)
	if err != nil {
		t.Fatal(err)
	}
	legacy := replaceCodexPromptLine(t, current, "log_user_prompt = true\n")
	stateBytes, err := os.ReadFile(paths.CodexManifest)
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodeManifestSnapshot(Codex, fileSnapshot{Exists: true, Data: stateBytes})
	if err != nil {
		t.Fatal(err)
	}
	if state.LastAppliedOwned, err = ownedFingerprints(Codex, legacy); err != nil {
		t.Fatal(err)
	}
	state.OverlayFingerprint = fingerprint(legacy)
	encoded, err := encodeManifest(state)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.CodexConfig, legacy)
	writeTestFile(t, paths.CodexManifest, encoded)
	return legacy
}

func replaceCodexPromptLine(t *testing.T, data []byte, replacement string) []byte {
	t.Helper()
	if count := len(codexPromptLine.FindAllIndex(data, -1)); count != 1 {
		t.Fatalf("测试前提不成立:提示词行数量 = %d:\n%s", count, data)
	}
	return codexPromptLine.ReplaceAll(data, []byte(replacement))
}

func assertCodexPromptLoggingOff(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("\nlog_user_prompt = false\n")) || bytes.Contains(data, []byte("log_user_prompt = true")) {
		t.Fatalf("生效期间提示词记录未关闭:\n%s", data)
	}
}

func assertCodexOverlayCleared(t *testing.T, manifestPath string) {
	t.Helper()
	if data, err := os.ReadFile(manifestPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("停用后仍有 manifest(记了冲突?): err=%v\n%s", err, data)
	}
}
