package config

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// frontendClientBindingsPath 是前端镜像文件;它的文件头写明与本包「双侧镜像铁律」。
const frontendClientBindingsPath = "../../../../frontend/src/state/clientBindings.js"

func readFrontendClientBindings(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(frontendClientBindingsPath)
	if err != nil {
		t.Fatalf("read %s: %v", frontendClientBindingsPath, err)
	}
	return string(raw)
}

// jsStringConst 取 `export const NAME = "value";` 的 value。
func jsStringConst(t *testing.T, source, name string) string {
	t.Helper()
	match := regexp.MustCompile(`export const ` + name + ` = "([^"]*)";`).FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("前端未找到常量 %s", name)
	}
	return match[1]
}

// jsClientMap 取 `export const NAME = { [CLIENT_X]: <value>, ... };` 的每个值原文。
func jsClientMap(t *testing.T, source, name string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)export const ` + name + ` = \{(.*?)\n\};`).FindStringSubmatch(source)
	if block == nil {
		t.Fatalf("前端未找到映射 %s", name)
	}
	result := map[string]string{}
	for _, entry := range regexp.MustCompile(`\[(CLIENT_[A-Z_]+)\]:\s*([^\n]+?),?\n`).FindAllStringSubmatch(block[1]+"\n", -1) {
		result[jsStringConst(t, source, entry[1])] = strings.TrimSpace(entry[2])
	}
	return result
}

func jsStringList(raw string) []string {
	var values []string
	for _, match := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(raw, -1) {
		values = append(values, match[1])
	}
	return values
}

// TestFrontendClientBindingsMirrorGo 钉住 Go 与前端的客户端常量逐项一致。
func TestFrontendClientBindingsMirrorGo(t *testing.T) {
	source := readFrontendClientBindings(t)
	if got := jsStringConst(t, source, "CLIENT_CLAUDE_CODE"); got != ClientClaudeCode {
		t.Errorf("CLIENT_CLAUDE_CODE = %q, Go = %q", got, ClientClaudeCode)
	}
	if got := jsStringConst(t, source, "CLIENT_CODEX"); got != ClientCodex {
		t.Errorf("CLIENT_CODEX = %q, Go = %q", got, ClientCodex)
	}
	if got := jsStringConst(t, source, "TIER_ALIAS_PREFIX"); got != TierAliasPrefix {
		t.Errorf("TIER_ALIAS_PREFIX = %q, Go = %q", got, TierAliasPrefix)
	}
	if got := jsStringConst(t, source, "RELAY_PLACEHOLDER_KEY"); got != RelayPlaceholderKey {
		t.Errorf("RELAY_PLACEHOLDER_KEY = %q, Go = %q", got, RelayPlaceholderKey)
	}
	tiers := jsClientMap(t, source, "CLIENT_TIERS")
	providerTypes := jsClientMap(t, source, "CLIENT_PROVIDER_TYPE")
	defaults := jsClientMap(t, source, "CLIENT_DEFAULT_TIER")
	for _, clientID := range []string{ClientClaudeCode, ClientCodex} {
		if got := jsStringList(tiers[clientID]); !slices.Equal(got, ClientTiers(clientID)) {
			t.Errorf("%s tiers: 前端 %v, Go %v", clientID, got, ClientTiers(clientID))
		}
		if got := jsStringList(providerTypes[clientID]); len(got) != 1 || got[0] != ClientProviderType(clientID) {
			t.Errorf("%s provider type: 前端 %v, Go %q", clientID, got, ClientProviderType(clientID))
		}
		if got := jsStringList(defaults[clientID]); len(got) != 1 || got[0] != DefaultTier(clientID) {
			t.Errorf("%s default tier: 前端 %v, Go %q", clientID, got, DefaultTier(clientID))
		}
	}
}

// TestFrontendCodexReasoningEffortsMirrorGo 钉住前端 CLIENT_REASONING_EFFORTS 与 Go 接受的推理强度集合一致。
// 只比较集合,不比较默认值:Codex 写盘默认与前端默认语义不同,见 internal/clients/codex.go。
func TestFrontendCodexReasoningEffortsMirrorGo(t *testing.T) {
	source := readFrontendClientBindings(t)
	match := regexp.MustCompile(`CLIENT_REASONING_EFFORTS = new Set\(\[([^\]]*)\]\)`).FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("前端未找到 CLIENT_REASONING_EFFORTS")
	}
	for _, effort := range jsStringList(match[1]) {
		if normalizeReasoningEffort(effort) != effort {
			t.Errorf("前端允许 %q,Go 不接受", effort)
		}
	}
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		if !slices.Contains(jsStringList(match[1]), effort) {
			t.Errorf("Go 接受 %q,前端未列出", effort)
		}
	}
}
