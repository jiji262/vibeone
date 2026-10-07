package clients

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// 中继监听在非回环地址(config.yaml 手改 relayListenAddr 为 0.0.0.0、局域网 IP 等)时,
// 接管写进 ANTHROPIC_BASE_URL 的是监听地址本身,「回环 + /claude」的通用判据认不出它。
var nonLoopbackRelays = []string{"http://0.0.0.0:18081", "http://192.168.1.5:18081", "http://[::]:18081"}

func applyClaudeWithRelayT(t *testing.T, relay string) {
	t.Helper()
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	if err := Apply(serverconfig.ClientClaudeCode, binding, relay); err != nil {
		t.Fatalf("apply %s: %v", relay, err)
	}
}

// TestRestoreClaudeByteExactWithNonLoopbackRelay 钉住旧行为:非回环中继地址下,
// 接管期间没人动过文件时恢复结果逐字节等于原文(C01 之前整份写回天然成立)。
func TestRestoreClaudeByteExactWithNonLoopbackRelay(t *testing.T) {
	for _, relay := range nonLoopbackRelays {
		t.Run(relay, func(t *testing.T) {
			setTempHome(t)
			path, _ := claudeSettingsPath()
			original := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-user"},"hooks":{}}`
			writeFileT(t, path, original)
			applyClaudeWithRelayT(t, relay)
			if err := Restore(serverconfig.ClientClaudeCode); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got := mustReadT(t, path); got != original {
				t.Fatalf("非回环中继下未改动的恢复必须逐字节:\n got=%s\nwant=%s", got, original)
			}
		})
	}
}

// TestRestoreClaudeSlowPathRemovesNonLoopbackRelayURL:接管期间用户改了别的设置(走慢路径),
// 我方写入的非回环 BASE_URL 仍要换回快照原值,不能当成第三方改动留下来。
func TestRestoreClaudeSlowPathRemovesNonLoopbackRelayURL(t *testing.T) {
	for _, relay := range nonLoopbackRelays {
		t.Run(relay, func(t *testing.T) {
			setTempHome(t)
			path, _ := claudeSettingsPath()
			writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://orig.example","ANTHROPIC_AUTH_TOKEN":"sk-user"}}`)
			applyClaudeWithRelayT(t, relay)
			editClaudeLive(t, path, func(settings map[string]any, _ map[string]any) {
				settings["hooks"] = map[string]any{}
			})
			entry := loadClaudeEntryT(t)
			conflicts, err := restoreClaude(clientFiles(serverconfig.ClientClaudeCode)[0], entry)
			if err != nil {
				t.Fatalf("restore: %v", err)
			}
			if len(conflicts) != 0 {
				t.Fatalf("我方写入的 BASE_URL 不是冲突: %v", conflicts)
			}
			settings, _ := readClaudeSettings()
			env, _ := settings["env"].(map[string]any)
			if env["ANTHROPIC_BASE_URL"] != "https://orig.example" || env["ANTHROPIC_AUTH_TOKEN"] != "sk-user" {
				t.Fatalf("受管键应换回快照原值: %v", env)
			}
			if _, ok := settings["hooks"]; !ok {
				t.Fatalf("接管期间新增的 hooks 被回滚: %v", settings)
			}
		})
	}
}

// TestRestoreClaudeKeepsOtherNonLoopbackClaudeURL:只认本会话确实写入过的地址。第三方在接管
// 期间改成另一个非回环 /claude 地址时仍按冲突保留(防止判据被放宽成「任何 /claude 都算我方」)。
func TestRestoreClaudeKeepsOtherNonLoopbackClaudeURL(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-user"}}`)
	applyClaudeWithRelayT(t, "http://192.168.1.5:18081")
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) {
		env["ANTHROPIC_BASE_URL"] = "http://192.168.1.9:3000/claude"
	})
	conflicts, err := restoreClaude(clientFiles(serverconfig.ClientClaudeCode)[0], loadClaudeEntryT(t))
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if len(conflicts) != 1 || conflicts[0] != "env.ANTHROPIC_BASE_URL" {
		t.Fatalf("第三方改写的 BASE_URL 应记为冲突: %v", conflicts)
	}
	if got := mustReadT(t, path); !strings.Contains(got, "192.168.1.9:3000/claude") {
		t.Fatalf("第三方改写的 BASE_URL 应保留: %s", got)
	}
}

// TestNonLoopbackRelayURLNeverCapturedIntoNextSession:Apply→Restore→Forget→Apply,
// 第二会话的快照不能把上一会话写入的中继地址当成用户原值。
func TestNonLoopbackRelayURLNeverCapturedIntoNextSession(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-user"}}`
	writeFileT(t, path, original)
	relay := "http://[::]:18081"
	for session := 0; session < 2; session++ {
		applyClaudeWithRelayT(t, relay)
		if snap := snapshotBytesT(t, "claude-settings.json"); strings.Contains(snap, "18081/claude") {
			t.Fatalf("第 %d 会话快照含本应用中继地址: %s", session+1, snap)
		}
		if err := Restore(serverconfig.ClientClaudeCode); err != nil {
			t.Fatal(err)
		}
		if err := ForgetSnapshot(serverconfig.ClientClaudeCode); err != nil {
			t.Fatal(err)
		}
		if got := mustReadT(t, path); got != original {
			t.Fatalf("第 %d 会话停服后 live 应逐字节还原: %s", session+1, got)
		}
	}
}

// TestRelayURLChangedWithinSessionStillRecognized:未启动服务时先「接管」(写入配置推算的地址),
// 启动后再按实际监听地址重放(0.0.0.0 监听上报为 [::])。两次写入都要被认作我方值。
func TestRelayURLChangedWithinSessionStillRecognized(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-user"}}`
	writeFileT(t, path, original)
	applyClaudeWithRelayT(t, "http://0.0.0.0:18081")
	applyClaudeWithRelayT(t, "http://[::]:18081")
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if got := mustReadT(t, path); got != original {
		t.Fatalf("会话内换过中继地址后恢复仍应逐字节: %s", got)
	}
}

// TestStaleCheckRecognizesRecordedRelayURL:live 里只剩本会话写入的非回环 BASE_URL
// (token 与别名被别人改掉)时,条目不能当成陈旧条目重拍,否则中继地址会进入快照。
func TestStaleCheckRecognizesRecordedRelayURL(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"ANTHROPIC_AUTH_TOKEN":"sk-user"}}`
	writeFileT(t, path, original)
	applyClaudeWithRelayT(t, "http://192.168.1.5:18081")
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) {
		for _, key := range claudeManagedEnvKeys {
			if key != "ANTHROPIC_BASE_URL" {
				delete(env, key)
			}
		}
		env["ANTHROPIC_AUTH_TOKEN"] = "sk-other"
	})
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if got := snapshotBytesT(t, "claude-settings.json"); got != original {
		t.Fatalf("live 仍有本会话写入的地址,快照不能重拍: %s", got)
	}
}

// TestRestoreWithoutSnapshotStripsNonLoopbackRelayURL:没有快照条目、live 有接管证据时,
// 等于当前中继地址的 BASE_URL 同样剥掉。
func TestRestoreWithoutSnapshotStripsNonLoopbackRelayURL(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	relay := "http://[::]:18081"
	if err := applyClaude(relay); err != nil {
		t.Fatal(err)
	}
	editClaudeLive(t, path, func(settings map[string]any, _ map[string]any) {
		settings["hooks"] = map[string]any{}
	})
	if err := RestoreWithoutSnapshot(serverconfig.ClientClaudeCode, relay); err != nil {
		t.Fatalf("无快照恢复: %v", err)
	}
	text := mustReadT(t, path)
	if strings.Contains(text, "18081") || strings.Contains(text, "vibeone-") || !strings.Contains(text, "hooks") || !strings.Contains(text, "FOO") {
		t.Fatalf("剥离结果不对: %s", text)
	}
}

// TestLoopbackRelayManifestFormatUnchanged 钉住旧行为:默认回环中继下 manifest 条目只有
// capturedAt 与 files 两个字段,与 C01 之前的格式一致。
func TestLoopbackRelayManifestFormatUnchanged(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	applyClaudeWithRelayT(t, restoreTestRelay)
	applyClaudeWithRelayT(t, "http://localhost:18081")
	var raw struct {
		Clients map[string]map[string]json.RawMessage `json:"clients"`
	}
	data, err := os.ReadFile(manifestPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	entry := raw.Clients[serverconfig.ClientClaudeCode]
	if len(entry) != 2 || entry["capturedAt"] == nil || entry["files"] == nil {
		t.Fatalf("回环中继下 manifest 条目格式应与旧版一致: %s", data)
	}
}

// TestRememberClaudeBaseURLRules:回环地址、空串与已记过的不记;超过上限只留最近几条。
func TestRememberClaudeBaseURLRules(t *testing.T) {
	for _, skipped := range []string{"", "http://127.0.0.1:18081/claude", "http://localhost:9/claude"} {
		if got, changed := rememberClaudeBaseURL(nil, skipped); changed || got != nil {
			t.Fatalf("%q 不应记录: %v", skipped, got)
		}
	}
	var recorded []string
	for port := 1; port <= claudeBaseURLHistoryLimit+1; port++ {
		recorded, _ = rememberClaudeBaseURL(recorded, fmt.Sprintf("http://192.168.1.5:%d/claude", port))
	}
	if len(recorded) != claudeBaseURLHistoryLimit || recorded[0] != "http://192.168.1.5:2/claude" {
		t.Fatalf("超过上限应只留最近 %d 条: %v", claudeBaseURLHistoryLimit, recorded)
	}
	if _, changed := rememberClaudeBaseURL(recorded, recorded[1]); changed {
		t.Fatal("已记过的地址不应重复记录")
	}
}

func loadClaudeEntryT(t *testing.T) manifestClientState {
	t.Helper()
	manifest, err := loadManifest()
	if err != nil {
		t.Fatal(err)
	}
	return manifest.Clients[serverconfig.ClientClaudeCode]
}
