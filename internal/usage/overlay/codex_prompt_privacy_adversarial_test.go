package overlay

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"testing"
)

// 对抗式迁移验证:用与 applyCodex 相同的算法、只把写入表换成旧值(log_user_prompt = true),
// 真实生成「旧版本已生效」的 config.toml 与 manifest,再跑新版本的各条路径。

// 场景 1(根级点号键)与场景 2([otel] 表布局):新装、升级后直接停用、升级后 Enable 再停用,恢复逐字节一致。
func TestAdversarialLayoutMigration(t *testing.T) {
	flows := map[string]struct{ legacy, edit, enable bool }{
		"fresh edited": {false, true, true}, "legacy disable": {true, false, false}, "legacy edited disable": {true, true, false},
		"legacy enable disable": {true, false, true}, "legacy enable edited disable": {true, true, true},
	}
	for name, original := range adversarialOriginals {
		for flowName, flow := range flows {
			if flow.edit && !original.edited {
				continue
			}
			t.Run(name+"/"+flowName, func(t *testing.T) {
				manager, paths := newTestManager(t, nil)
				writeTestFile(t, paths.CodexConfig, []byte(original.data))
				if flow.legacy {
					writeLegacyCodexState(t, manager, paths, []byte(original.data), true)
				}
				if flow.enable {
					mustEnable(t, manager, Codex)
					assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
				}
				want := []byte(original.data)
				if flow.edit && flow.enable {
					requireNoError(t, manager.Compose(Codex, renameCodexModel))
				} else if flow.edit {
					edited, _ := renameCodexModel(readCodexConfig(t, paths.CodexConfig))
					writeTestFile(t, paths.CodexConfig, edited)
				}
				if flow.edit {
					want = renamedCodexOriginal(original.data)
				}
				requireNoError(t, manager.Disable(Codex))
				assertFileBytes(t, paths.CodexConfig, want)
				assertCodexOverlayCleared(t, paths.CodexManifest)
			})
		}
	}
}

// 表头带注释、点号写法混有非接管 otel 键这两种布局以前 Enable 直接拒绝,现在已支持,
// 往返用例见 codex_overlay_layouts_test.go(TestCodexHeaderCommentOriginalRoundTrips、TestCodexPreviouslyRejectedLayoutsRoundTrip)。

// 场景 3:旧版本生效期间用户改了接管字段。
func TestAdversarialLegacyOwnedFieldEdit(t *testing.T) {
	for name, original := range codexPromptOriginals {
		setup := func(t *testing.T, key, line string) (*Manager, Paths) {
			manager, paths := newTestManager(t, nil)
			legacy := writeLegacyCodexState(t, manager, paths, []byte(original), true)
			writeTestFile(t, paths.CodexConfig, replaceCodexRootField(t, legacy, key, line))
			return manager, paths
		}
		t.Run(name+"/exporter edit disable keeps conflict", func(t *testing.T) {
			manager, paths := setup(t, "trace_exporter", "trace_exporter = \"none\"\n")
			requireNoError(t, manager.Disable(Codex))
			data := readCodexConfig(t, paths.CodexConfig)
			assertPromptValues(t, data, codexPromptValues(t, []byte(original))...)
			if !bytes.Contains(data, []byte(`trace_exporter = "none"`)) || bytes.Contains(data, []byte(testToken)) {
				t.Fatalf("用户改动丢失或本机 token 残留:\n%s", data)
			}
			assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
			if conflicts := readCodexManifest(t, paths).Conflicts; len(conflicts) != 1 {
				t.Fatalf("conflicts = %v, 只应有 otel.trace_exporter", conflicts)
			}
		})
		// 漂移拦下 Enable 时,旧版写入的 true 不能一直留着:单独降级成 false,漂移照常报告。
		t.Run(name+"/exporter edit enable still turns prompt off", func(t *testing.T) {
			manager, paths := setup(t, "trace_exporter", "trace_exporter = \"none\"\n")
			assertEnableDowngradesLegacyPrompt(t, manager, paths)
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
		})
		t.Run(name+"/prompt edit outside known values keeps conflict", func(t *testing.T) {
			manager, paths := setup(t, "log_user_prompt", "log_user_prompt = \"user-choice\"\n")
			requireNoError(t, manager.Disable(Codex))
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), `"user-choice"`)
			assertConflictState(t, paths.CodexManifest, "otel.log_user_prompt")
		})
		// 已知取舍(与矩阵第 7 行对称):旧版期间用户手动关掉,与新写入值不可区分:不算漂移,停用还原用户原值、不记冲突。
		t.Run(name+"/user set false during legacy restores original", func(t *testing.T) {
			manager, paths := setup(t, "log_user_prompt", "log_user_prompt = false\n")
			mustEnable(t, manager, Codex)
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
			requireNoError(t, manager.Disable(Codex))
			assertFileBytes(t, paths.CodexConfig, []byte(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
	}
}

// 场景 4:升级状态下的 Relay 变更(Compose / ComposeExternal)。
func TestAdversarialLegacyRelayComposeWritesFalse(t *testing.T) {
	const provider = "model_provider = \"relay\"\n"
	prepend := func(current []byte) ([]byte, error) { return append([]byte(provider), current...), nil }
	for name, original := range codexPromptOriginals {
		t.Run(name+"/compose", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeLegacyCodexState(t, manager, paths, []byte(original), true)
			requireNoError(t, manager.Compose(Codex, renameCodexModel))
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
			// 第二次 Compose 依赖 LastAppliedOwned 已刷新成新写入值。
			requireNoError(t, manager.Compose(Codex, prepend))
			requireNoError(t, manager.Disable(Codex))
			assertFileBytes(t, paths.CodexConfig, append([]byte(provider), renamedCodexOriginal(original)...))
		})
		t.Run(name+"/external", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeLegacyCodexState(t, manager, paths, []byte(original), true)
			var takeover fakeCodexTakeover
			requireNoError(t, takeover.enable(manager, paths.CodexConfig))
			if !bytes.Equal(takeover.original, []byte(original)) {
				t.Fatalf("Relay 底稿不是用户原值:\n%s", takeover.original)
			}
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
			requireNoError(t, manager.Disable(Codex))
			requireNoError(t, takeover.disable(manager, paths.CodexConfig))
			assertFileBytes(t, paths.CodexConfig, []byte(original))
		})
		// 旧版本在 Relay 接管中途崩溃:文件是底稿、manifest 标着 Suspended,新版本入口先 reconcile 续跑。
		t.Run(name+"/suspended", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeLegacyCodexState(t, manager, paths, []byte(original), true)
			state := readCodexManifest(t, paths)
			state.Suspended = true
			writeCodexManifest(t, paths, state)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			if enabled, err := manager.IsEnabled(Codex); err != nil || !enabled {
				t.Fatalf("enabled=%v err=%v", enabled, err)
			}
			assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
			requireNoError(t, manager.Disable(Codex))
			assertFileBytes(t, paths.CodexConfig, []byte(original))
		})
	}
}

// 场景 5:旧 manifest 的 LastAppliedOwned 缺失或键集合异常。发布过的版本写不出这种 manifest
// (overlay 包与 LastAppliedOwned 同一次提交引入,writeStateExpected 每次写满四个键),这里钉住 fail-closed。
func TestAdversarialLegacyManifestKeysetAnomalies(t *testing.T) {
	anomalies := map[string]func(map[string]string) map[string]string{
		"missing last applied": func(map[string]string) map[string]string { return nil },
		"missing prompt key":   func(m map[string]string) map[string]string { delete(m, "otel.log_user_prompt"); return m },
		"extra key":            func(m map[string]string) map[string]string { m["otel.environment"] = "x"; return m },
	}
	original := codexPromptOriginals["table false"]
	for name, mutate := range anomalies {
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			legacy := writeLegacyCodexState(t, manager, paths, []byte(original), true)
			state := readCodexManifest(t, paths)
			state.LastAppliedOwned = mutate(state.LastAppliedOwned)
			writeCodexManifest(t, paths, state)
			var drift *DriftError
			if err := manager.Enable(Codex); !errors.As(err, &drift) {
				t.Fatalf("enable error = %v", err)
			}
			if err := manager.Compose(Codex, renameCodexModel); !errors.As(err, &drift) {
				t.Fatalf("compose error = %v", err)
			}
			assertFileBytes(t, paths.CodexConfig, legacy)
			edited, _ := renameCodexModel(legacy)
			writeTestFile(t, paths.CodexConfig, edited)
			requireNoError(t, manager.Disable(Codex))
			assertFileBytes(t, paths.CodexConfig, renamedCodexOriginal(original))
			assertCodexOverlayCleared(t, paths.CodexManifest)
		})
	}
}

// 场景 6:反复 Enable/Disable 5 次(奇数轮夹一次非接管改动走慢路径),从新装与旧版生效两种起点出发。
func TestAdversarialRepeatedToggleIsByteStable(t *testing.T) {
	originals := map[string]string{"missing file": ""}
	for name, value := range codexPromptOriginals {
		originals[name] = value
	}
	for _, name := range []string{"comments", "crlf", "after subtable", "decoys"} {
		originals[name] = adversarialOriginals[name].data
	}
	for name, original := range originals {
		for _, start := range []string{"fresh", "legacy"} {
			t.Run(name+"/"+start, func(t *testing.T) {
				manager, paths := newTestManager(t, nil)
				exists := name != "missing file"
				if exists {
					writeTestFile(t, paths.CodexConfig, []byte(original))
				}
				if start == "legacy" {
					writeLegacyCodexState(t, manager, paths, []byte(original), exists)
				}
				for cycle := 0; cycle < 5; cycle++ {
					mustEnable(t, manager, Codex)
					current := readCodexConfig(t, paths.CodexConfig)
					assertPromptValues(t, current, "false")
					want := []byte(original)
					if exists && cycle%2 == 1 {
						want = renamedCodexOriginal(original)
						edited, _ := renameCodexModel(current)
						writeTestFile(t, paths.CodexConfig, edited)
					}
					requireNoError(t, manager.Disable(Codex))
					if _, err := os.Stat(paths.CodexConfig); !exists && !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("cycle %d: 原本不存在的 config.toml 停用后仍在(err=%v)", cycle, err)
					}
					if exists {
						assertFileBytes(t, paths.CodexConfig, want)
						writeTestFile(t, paths.CodexConfig, []byte(original))
					}
				}
				assertCodexOverlayCleared(t, paths.CodexManifest)
			})
		}
	}
}

// 场景 7:用户原值为 false 时,新版本全程(含交给 Relay 的底稿)不出现 true;升级后的第一个操作同样如此。
func TestAdversarialUserFalseNeverSeesTrue(t *testing.T) {
	originals := map[string]string{"table false": codexPromptOriginals["table false"],
		"dotted false": codexPromptOriginals["dotted false"], "quoted key": adversarialOriginals["quoted key"].data}
	takeoverOff := promptStep{"takeover off", func(m *Manager, p Paths, tk *fakeCodexTakeover) error { return tk.disable(m, p.CodexConfig) }}
	lifecycle := []promptStep{promptSteps[0], promptSteps[1], promptSteps[2], promptSteps[0], promptSteps[3], takeoverOff}
	for name, original := range originals {
		t.Run(name+"/lifecycle", func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			writeTestFile(t, paths.CodexConfig, []byte(original))
			var takeover fakeCodexTakeover
			for _, step := range lifecycle {
				requireNoError(t, step.run(manager, paths, &takeover))
				assertNoPromptTrue(t, step.name, readCodexConfig(t, paths.CodexConfig))
			}
			assertNoPromptTrue(t, "relay base", takeover.original)
			assertFileBytes(t, paths.CodexConfig, renamedCodexOriginal(original))
		})
		for _, step := range promptSteps {
			t.Run(name+"/legacy first "+step.name, func(t *testing.T) {
				manager, paths := newTestManager(t, nil)
				writeLegacyCodexState(t, manager, paths, []byte(original), true)
				var takeover fakeCodexTakeover
				requireNoError(t, step.run(manager, paths, &takeover))
				assertNoPromptTrue(t, step.name, readCodexConfig(t, paths.CodexConfig))
				assertNoPromptTrue(t, "relay base", takeover.original)
			})
		}
	}
	// 冲突路径:用户改了别的接管字段,提示词仍还原成原值 false。
	t.Run("table false/conflict", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		writeTestFile(t, paths.CodexConfig, []byte(codexPromptOriginals["table false"]))
		mustEnable(t, manager, Codex)
		edited := replaceCodexRootField(t, readCodexConfig(t, paths.CodexConfig), "trace_exporter", "trace_exporter = \"none\"\n")
		writeTestFile(t, paths.CodexConfig, edited)
		requireNoError(t, manager.Disable(Codex))
		assertPromptValues(t, readCodexConfig(t, paths.CodexConfig), "false")
		assertConflictState(t, paths.CodexManifest, "otel.trace_exporter")
	})
}
