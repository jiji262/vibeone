package client

import (
	"os"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// lanRelayListenAddr 模拟 config.yaml 手改成局域网地址的中继监听(normalizeListenAddr 接受任意 host)。
const lanRelayListenAddr = "192.168.1.5:18081"

func useLANRelay(cfg *serverconfig.Config) {
	cfg.RelayListenAddr = lanRelayListenAddr
}

// TestNonLoopbackRelayStopRestoresByteExact 钉住旧行为:中继监听在非回环地址时,
// 接管→停服恢复后 settings.json 逐字节等于原文。
func TestNonLoopbackRelayStopRestoresByteExact(t *testing.T) {
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	original, _ := os.ReadFile(settings)
	cfg := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, useLANRelay)
	if err := service.applyEnabledClients(cfg); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(settings); !strings.Contains(string(data), "http://"+lanRelayListenAddr+"/claude") {
		t.Fatalf("前置条件:接管应写入非回环中继地址: %s", data)
	}
	if err := service.restoreCapturedClients(cfg, restoreCauseStop); err != nil {
		t.Fatal(err)
	}
	assertFileEqual(t, settings, original)
}

// TestRestoreClientTakeoverNoEntryStripsNonLoopbackRelayURL:没有快照条目时停用接管,
// 等于当前中继地址的非回环 BASE_URL 要和占位 key、别名一起剥掉,用户设置保留。
func TestRestoreClientTakeoverNoEntryStripsNonLoopbackRelayURL(t *testing.T) {
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, useLANRelay)
	writeLiveFile(t, settings, `{"env":{"FOO":"bar","ANTHROPIC_BASE_URL":"http://`+lanRelayListenAddr+
		`/claude","ANTHROPIC_AUTH_TOKEN":"vibeone-relay","ANTHROPIC_MODEL":"vibeone-sonnet"},"hooks":{}}`)
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(settings)
	text := string(data)
	if strings.Contains(text, "192.168.1.5") || strings.Contains(text, "vibeone-") || !strings.Contains(text, "FOO") || !strings.Contains(text, "hooks") {
		t.Fatalf("无快照时应剥掉当前中继地址并保留用户设置: %s", text)
	}
}
