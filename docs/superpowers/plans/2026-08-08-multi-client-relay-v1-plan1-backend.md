# 多客户端接入 V1 — Plan 1/3:服务端基座(配置层 + Relay Ingress)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 CursorHub 进程内新增第三个监听(默认 `127.0.0.1:18081`)的 OpenAI/Anthropic 兼容中继,按「客户端绑定 + 稳定别名档位映射」把 Claude Code / Codex 的请求路由到统一 Provider 池,并接入现有服务生命周期。

**Architecture:** 配置层在 `internal/backend/server/config` 扩展 `Config.Clients` 与 `Config.RelayListenAddr`(权威状态,遵循 providers 权威/adapters 派生铁律,客户端绑定按 providerID+modelID 直接寻址,不引入渠道 hash)。新包 `internal/backend/relay` 提供 Host(仿 `internal/backend/host.go` 的 Start/Stop/HealthCheck 模式),`/claude/*`、`/codex/*` 路径前缀标识客户端,JSON body 内模型别名重写为渠道真实模型 ID 后流式转发。生命周期挂进 `internal/client` 的 StartProxy/StopProxy/ShutdownForQuit。

**Tech Stack:** Go 1.25(模块名 `cursor`)、net/http、`cursor/internal/netproxy`(出站客户端)、`gopkg.in/yaml.v3`(既有)。无新增第三方依赖。

**Roadmap 位置:** 本计划是 V1 三份计划中的第 1 份(spec:`docs/superpowers/specs/2026-08-08-multi-client-relay-design.md`)。Plan 2(接管引擎 + responses↔chat 转换 + 联动开关)与 Plan 3(前端/托盘/i18n)在本计划落地后另行编写。

## Global Constraints

- `Config.Providers` 是权威状态,`ModelAdapters` 是派生投影,永远不是写入源(CLAUDE.md 铁律)。
- 新配置字段必须同时进 Go `Config` struct 与(Plan 3 的)`frontend/src/state/appState.js`;本计划只做 Go 侧,但字段名以 spec §5 为准:`relayListenAddr`、`clients.<id>.{enabled,primaryProviderId,tierOverrides,reasoningEffort,integrations}`。
- 客户端 ID 固定:`claude-code`、`codex`。档位:claude-code = `haiku/sonnet/opus/fable`,codex = `main`。别名前缀 `cursorhub-`(如 `cursorhub-sonnet`)。占位 key 常量 `cursorhub-relay`(Plan 2 使用,本计划仅定义)。
- Relay 默认监听 `127.0.0.1:18081`;`relayListenAddr` 变更需重启服务(与既有两个 listenAddr 一致)。
- 注释用简体中文,风格对齐现有代码(解释"为什么");函数 ≤50 行;错误信息中文。
- Commit 规范:`<type>(scope): <中文摘要>`,**不加** Co-Authored-By / Generated-with 尾注;身份 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local 已配置)。
- 每个任务收尾跑 `go build ./... && go test ./...`,全绿才 commit。

---

### Task 1: 配置层 — Clients 绑定与 relayListenAddr

**Files:**
- Modify: `internal/backend/server/config/types.go`
- Modify: `internal/backend/server/config/store.go:138-152`(shouldPersistNormalizedConfig)
- Test: `internal/backend/server/config/clients_test.go`(新建)

**Interfaces:**
- Consumes: 既有 `normalizeListenAddr`、`normalizeReasoningEffort`、`NormalizeProviderConfigs`。
- Produces(后续任务依赖的确切签名):
  - `const DefaultRelayListenAddr = "127.0.0.1:18081"`、`const ClientClaudeCode = "claude-code"`、`const ClientCodex = "codex"`、`const RelayPlaceholderKey = "cursorhub-relay"`
  - `type TierTargetConfig struct { ProviderID, ModelID string }`
  - `type ClientIntegrationsConfig struct { VSCodeExtension, DesktopApp, SkipOnboarding bool }`
  - `type ClientBindingConfig struct { Enabled bool; PrimaryProviderID string; TierOverrides map[string]TierTargetConfig; ReasoningEffort string; Integrations ClientIntegrationsConfig }`
  - `Config.RelayListenAddr string` + `Config.Clients map[string]ClientBindingConfig`
  - `func ClientTiers(clientID string) []string`、`func ClientProviderType(clientID string) string`、`func findProviderByID(providers []ProviderConfig, id string) (ProviderConfig, bool)`

- [ ] **Step 1: 写失败测试**

`internal/backend/server/config/clients_test.go`:

```go
package config

import (
	"strings"
	"testing"
)

func testProviderFixture() ProviderConfig {
	return ProviderConfig{
		DisplayName: "Sora",
		Type:        "anthropic",
		BaseURL:     "https://code.sora.locker",
		APIKey:      "sk-test",
		Models: []ProviderModelConfig{
			{ModelID: "claude-sonnet-4-6", Enabled: true},
			{ModelID: "claude-haiku-4-5", Enabled: true},
		},
	}
}

func TestNormalizeConfigFillsRelayDefaults(t *testing.T) {
	cfg, err := NormalizeConfig(Config{})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.RelayListenAddr != DefaultRelayListenAddr {
		t.Fatalf("relayListenAddr = %q, want %q", cfg.RelayListenAddr, DefaultRelayListenAddr)
	}
	if cfg.Clients == nil || len(cfg.Clients) != 0 {
		t.Fatalf("clients 应初始化为空 map,得到 %#v", cfg.Clients)
	}
}

func TestNormalizeClientsRejectsUnknownClient(t *testing.T) {
	input := Config{Clients: map[string]ClientBindingConfig{"grok": {}}}
	if _, err := NormalizeConfig(input); err == nil || !strings.Contains(err.Error(), "仅支持") {
		t.Fatalf("未知客户端应报错,得到 %v", err)
	}
}

func TestNormalizeClientsEnabledRequiresMatchingProvider(t *testing.T) {
	provider := testProviderFixture()
	// 场景 1:主 Provider 不存在
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {Enabled: true, PrimaryProviderID: "no-such-id"},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("悬空主 Provider 应报错")
	}
	// 场景 2:类型不匹配(codex 需要 openai 型)
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	input = Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientCodex: {Enabled: true, PrimaryProviderID: normalizedProviders[0].ID},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("codex 绑定 anthropic 型 Provider 应报错")
	}
}

func TestNormalizeClientsValidRoundTrip(t *testing.T) {
	provider := testProviderFixture()
	normalizedProviders, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("provider fixture: %v", err)
	}
	providerID := normalizedProviders[0].ID
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {
				Enabled:           true,
				PrimaryProviderID: providerID,
				TierOverrides: map[string]TierTargetConfig{
					"haiku": {ProviderID: providerID, ModelID: "claude-haiku-4-5"},
				},
			},
		},
	}
	cfg, err := NormalizeConfig(input)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	binding := cfg.Clients[ClientClaudeCode]
	if !binding.Enabled || binding.PrimaryProviderID != providerID {
		t.Fatalf("绑定丢失: %#v", binding)
	}
	if binding.TierOverrides["haiku"].ModelID != "claude-haiku-4-5" {
		t.Fatalf("覆写丢失: %#v", binding.TierOverrides)
	}
	// 禁用绑定允许悬空引用(用户删 Provider 后不阻塞保存)
	input.Clients[ClientClaudeCode] = ClientBindingConfig{Enabled: false, PrimaryProviderID: "gone"}
	if _, err := NormalizeConfig(input); err != nil {
		t.Fatalf("禁用绑定不应校验引用: %v", err)
	}
}

func TestNormalizeClientsInvalidTierRejected(t *testing.T) {
	provider := testProviderFixture()
	normalizedProviders, _ := NormalizeProviderConfigs([]ProviderConfig{provider})
	input := Config{
		Providers: []ProviderConfig{provider},
		Clients: map[string]ClientBindingConfig{
			ClientClaudeCode: {
				Enabled:           true,
				PrimaryProviderID: normalizedProviders[0].ID,
				TierOverrides:     map[string]TierTargetConfig{"main": {ProviderID: "x", ModelID: "y"}},
			},
		},
	}
	if _, err := NormalizeConfig(input); err == nil {
		t.Fatal("claude-code 不支持 main 档,应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/server/config/ -run 'TestNormalizeConfigFillsRelayDefaults|TestNormalizeClients' -v`
Expected: 编译失败(`DefaultRelayListenAddr`、`ClientBindingConfig` 未定义)。

- [ ] **Step 3: 实现配置类型与归一化**

在 `types.go` 常量块(第 18-25 行)追加:

```go
	DefaultRelayListenAddr = "127.0.0.1:18081"
	// ClientClaudeCode / ClientCodex 是客户端绑定的固定 key。
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	// RelayPlaceholderKey 写进被接管客户端配置的占位密钥,兼作「检测并修复」的识别标记。
	RelayPlaceholderKey = "cursorhub-relay"
```

在 `RoutingConfig` 定义之前追加类型:

```go
// TierTargetConfig 指向统一池中某个 Provider 的某个模型,relay 按 ID 直接寻址,
// 刻意不用渠道 hash:hash 随 url/key/名称漂移,而绑定要在改 key 后保持有效。
type TierTargetConfig struct {
	ProviderID string `json:"providerId" yaml:"providerId"`
	ModelID    string `json:"modelId" yaml:"modelId"`
}

// ClientIntegrationsConfig 是 Claude Code 专属的联动开关(Plan 2 消费)。
type ClientIntegrationsConfig struct {
	VSCodeExtension bool `json:"vscodeExtension" yaml:"vscodeExtension"`
	DesktopApp      bool `json:"desktopApp" yaml:"desktopApp"`
	SkipOnboarding  bool `json:"skipOnboarding" yaml:"skipOnboarding"`
}

// ClientBindingConfig 是「客户端接入」的每客户端权威状态。
type ClientBindingConfig struct {
	Enabled           bool                        `json:"enabled" yaml:"enabled"`
	PrimaryProviderID string                      `json:"primaryProviderId" yaml:"primaryProviderId"`
	TierOverrides     map[string]TierTargetConfig `json:"tierOverrides" yaml:"tierOverrides"`
	ReasoningEffort   string                      `json:"reasoningEffort,omitempty" yaml:"reasoningEffort,omitempty"`
	Integrations      ClientIntegrationsConfig    `json:"integrations" yaml:"integrations"`
}
```

`Config` struct(94-104 行)追加两个字段(放在 `Routing` 之前):

```go
	RelayListenAddr string                         `json:"relayListenAddr" yaml:"relayListenAddr"`
	Clients         map[string]ClientBindingConfig `json:"clients" yaml:"clients"`
```

`DefaultConfig()` 追加:

```go
		RelayListenAddr: DefaultRelayListenAddr,
		Clients:         map[string]ClientBindingConfig{},
```

`NormalizeConfig` 在 `output.ModelAdapters = adapters` 之前追加:

```go
	relayListenAddr, err := normalizeListenAddr(input.RelayListenAddr, DefaultRelayListenAddr, "relayListenAddr")
	if err != nil {
		return Config{}, err
	}
	output.RelayListenAddr = relayListenAddr
	clients, err := normalizeClients(input.Clients, output.Providers)
	if err != nil {
		return Config{}, err
	}
	output.Clients = clients
```

文件末尾追加实现:

```go
// ClientTiers 返回客户端支持的档位;档位即写入客户端配置的稳定别名后缀。
func ClientTiers(clientID string) []string {
	switch clientID {
	case ClientClaudeCode:
		return []string{"haiku", "sonnet", "opus", "fable"}
	case ClientCodex:
		return []string{"main"}
	default:
		return nil
	}
}

// ClientProviderType 返回客户端可绑定的 Provider 协议类型(V1 无协议互转)。
func ClientProviderType(clientID string) string {
	switch clientID {
	case ClientClaudeCode:
		return "anthropic"
	case ClientCodex:
		return "openai"
	default:
		return ""
	}
}

func findProviderByID(providers []ProviderConfig, id string) (ProviderConfig, bool) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ProviderConfig{}, false
	}
	for _, provider := range providers {
		if provider.ID == trimmed {
			return provider, true
		}
	}
	return ProviderConfig{}, false
}

func normalizeClients(input map[string]ClientBindingConfig, providers []ProviderConfig) (map[string]ClientBindingConfig, error) {
	output := make(map[string]ClientBindingConfig, len(input))
	for clientID, binding := range input {
		if ClientProviderType(clientID) == "" {
			return nil, fmt.Errorf("clients 仅支持 %s 与 %s", ClientClaudeCode, ClientCodex)
		}
		next, err := normalizeClientBinding(clientID, binding, providers)
		if err != nil {
			return nil, err
		}
		output[clientID] = next
	}
	return output, nil
}

func normalizeClientBinding(clientID string, binding ClientBindingConfig, providers []ProviderConfig) (ClientBindingConfig, error) {
	next := ClientBindingConfig{
		Enabled:           binding.Enabled,
		PrimaryProviderID: strings.TrimSpace(binding.PrimaryProviderID),
		TierOverrides:     map[string]TierTargetConfig{},
		Integrations:      binding.Integrations,
	}
	if clientID == ClientCodex {
		next.ReasoningEffort = normalizeReasoningEffort(binding.ReasoningEffort)
		if next.ReasoningEffort == "" {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 的 reasoningEffort 仅支持 low、medium、high、xhigh、max", clientID)
		}
	} else {
		next.ReasoningEffort = ""
	}
	if clientID != ClientClaudeCode {
		next.Integrations = ClientIntegrationsConfig{}
	}
	if err := normalizeTierOverrides(clientID, binding.TierOverrides, providers, &next); err != nil {
		return ClientBindingConfig{}, err
	}
	// 禁用状态允许悬空引用:删除 Provider 不应被休眠中的绑定阻塞;
	// 启用时必须完整校验,避免 relay 在请求路径上才发现配置坏掉。
	if next.Enabled {
		provider, found := findProviderByID(providers, next.PrimaryProviderID)
		if !found {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 的主 Provider 不存在", clientID)
		}
		if provider.Type != ClientProviderType(clientID) {
			return ClientBindingConfig{}, fmt.Errorf("客户端 %s 仅支持 %s 型 Provider", clientID, ClientProviderType(clientID))
		}
	}
	return next, nil
}

func normalizeTierOverrides(clientID string, overrides map[string]TierTargetConfig, providers []ProviderConfig, next *ClientBindingConfig) error {
	validTiers := make(map[string]struct{})
	for _, tier := range ClientTiers(clientID) {
		validTiers[tier] = struct{}{}
	}
	for tier, target := range overrides {
		if _, ok := validTiers[tier]; !ok {
			return fmt.Errorf("客户端 %s 不支持档位 %q", clientID, tier)
		}
		normalizedTarget := TierTargetConfig{
			ProviderID: strings.TrimSpace(target.ProviderID),
			ModelID:    strings.TrimSpace(target.ModelID),
		}
		if normalizedTarget.ProviderID == "" && normalizedTarget.ModelID == "" {
			continue // 空覆写等同「跟随主 Provider」,不落盘
		}
		if next.Enabled {
			if err := validateTierTarget(clientID, tier, normalizedTarget, providers); err != nil {
				return err
			}
		}
		next.TierOverrides[tier] = normalizedTarget
	}
	return nil
}

func validateTierTarget(clientID string, tier string, target TierTargetConfig, providers []ProviderConfig) error {
	provider, found := findProviderByID(providers, target.ProviderID)
	if !found {
		return fmt.Errorf("客户端 %s 档位 %s 覆写指向的 Provider 不存在", clientID, tier)
	}
	if provider.Type != ClientProviderType(clientID) {
		return fmt.Errorf("客户端 %s 档位 %s 覆写仅支持 %s 型 Provider", clientID, tier, ClientProviderType(clientID))
	}
	for _, model := range provider.Models {
		if model.Enabled && model.ModelID == target.ModelID {
			return nil
		}
	}
	return fmt.Errorf("客户端 %s 档位 %s 覆写指向的模型未启用或不存在", clientID, tier)
}
```

- [ ] **Step 4: store.go 回写判定补 relayListenAddr**

`shouldPersistNormalizedConfig`(store.go:138)首个条件改为:

```go
	if !yamlHasKey(raw, "backendListenAddr") || !yamlHasKey(raw, "proxyListenAddr") || !yamlHasKey(raw, "relayListenAddr") {
		return true
	}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/backend/server/config/ -v`
Expected: 新增 5 个测试 PASS,既有测试无回归。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
git add internal/backend/server/config/types.go internal/backend/server/config/store.go internal/backend/server/config/clients_test.go
git commit -m "feat(config): 新增客户端绑定与 relay 监听地址配置层"
```

---

### Task 2: 档位解析 — 别名→渠道模型的纯函数

**Files:**
- Create: `internal/backend/server/config/clients_resolve.go`
- Test: `internal/backend/server/config/clients_resolve_test.go`

**Interfaces:**
- Consumes: Task 1 的 `ClientBindingConfig`、`ClientTiers`、`findProviderByID`。
- Produces:
  - `const TierAliasPrefix = "cursorhub-"`
  - `func TierAlias(tier string) string` → `"cursorhub-" + tier`
  - `func DefaultTier(clientID string) string` → claude-code=`sonnet`,codex=`main`
  - `func TierFromAlias(clientID string, modelValue string) string`
  - `func MatchTierModel(provider ProviderConfig, tier string) (ProviderModelConfig, bool)`
  - `func ResolveClientTierTarget(cfg Config, clientID string, tier string) (ProviderConfig, ProviderModelConfig, error)`

- [ ] **Step 1: 写失败测试**

`internal/backend/server/config/clients_resolve_test.go`:

```go
package config

import "testing"

func resolveFixtureConfig(t *testing.T) (Config, string) {
	t.Helper()
	cfg, err := NormalizeConfig(Config{
		Providers: []ProviderConfig{testProviderFixture()},
	})
	if err != nil {
		t.Fatalf("fixture normalize: %v", err)
	}
	providerID := cfg.Providers[0].ID
	cfg.Clients = map[string]ClientBindingConfig{
		ClientClaudeCode: {Enabled: true, PrimaryProviderID: providerID, TierOverrides: map[string]TierTargetConfig{}},
	}
	return cfg, providerID
}

func TestTierFromAlias(t *testing.T) {
	cases := []struct{ model, want string }{
		{"cursorhub-haiku", "haiku"},
		{"cursorhub-opus", "opus"},
		{"CURSORHUB-FABLE", "fable"},
		{"claude-sonnet-4-6", "sonnet"}, // 非别名回退默认档
		{"", "sonnet"},
	}
	for _, item := range cases {
		if got := TierFromAlias(ClientClaudeCode, item.model); got != item.want {
			t.Fatalf("TierFromAlias(%q) = %q, want %q", item.model, got, item.want)
		}
	}
	if got := TierFromAlias(ClientCodex, "anything"); got != "main" {
		t.Fatalf("codex 默认档应为 main,得到 %q", got)
	}
}

func TestMatchTierModelKeywordAndFallback(t *testing.T) {
	provider := ProviderConfig{Models: []ProviderModelConfig{
		{ModelID: "claude-sonnet-4-6", Enabled: true},
		{ModelID: "claude-haiku-4-5", Enabled: true},
	}}
	model, ok := MatchTierModel(provider, "haiku")
	if !ok || model.ModelID != "claude-haiku-4-5" {
		t.Fatalf("haiku 档应关键词命中,得到 %#v ok=%v", model, ok)
	}
	// opus 无关键词命中 → 回退首个启用模型
	model, ok = MatchTierModel(provider, "opus")
	if !ok || model.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("opus 档应回退首个启用模型,得到 %#v ok=%v", model, ok)
	}
}

func TestResolveClientTierTarget(t *testing.T) {
	cfg, providerID := resolveFixtureConfig(t)
	provider, model, err := ResolveClientTierTarget(cfg, ClientClaudeCode, "haiku")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if provider.ID != providerID || model.ModelID != "claude-haiku-4-5" {
		t.Fatalf("解析结果不对: provider=%s model=%s", provider.ID, model.ModelID)
	}
	// 覆写优先于主 Provider 匹配
	cfg.Clients[ClientClaudeCode].TierOverrides["haiku"] = TierTargetConfig{ProviderID: providerID, ModelID: "claude-sonnet-4-6"}
	_, model, err = ResolveClientTierTarget(cfg, ClientClaudeCode, "haiku")
	if err != nil || model.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("覆写应优先: model=%s err=%v", model.ModelID, err)
	}
	// 未启用接管 → 报错
	binding := cfg.Clients[ClientClaudeCode]
	binding.Enabled = false
	cfg.Clients[ClientClaudeCode] = binding
	if _, _, err := ResolveClientTierTarget(cfg, ClientClaudeCode, "sonnet"); err == nil {
		t.Fatal("未启用接管应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/server/config/ -run 'TestTierFromAlias|TestMatchTierModel|TestResolveClientTierTarget' -v`
Expected: 编译失败(`TierFromAlias` 未定义)。

- [ ] **Step 3: 实现 clients_resolve.go**

```go
package config

import (
	"fmt"
	"strings"
)

// TierAliasPrefix 是写入客户端配置的稳定模型别名前缀。
// 别名永不随 Provider 切换变化,切换只改「别名→渠道模型」映射,这是免重启热切的关键。
const TierAliasPrefix = "cursorhub-"

// TierAlias 返回档位对应的稳定别名,如 cursorhub-sonnet。
func TierAlias(tier string) string {
	return TierAliasPrefix + tier
}

// DefaultTier 返回客户端的默认档位:非别名模型名一律落到默认档,
// 保证用户在客户端里手填任意模型名时请求仍可路由而不是 404。
func DefaultTier(clientID string) string {
	switch clientID {
	case ClientClaudeCode:
		return "sonnet"
	case ClientCodex:
		return "main"
	default:
		return ""
	}
}

// TierFromAlias 从请求体的 model 字段解析档位。
func TierFromAlias(clientID string, modelValue string) string {
	trimmed := strings.ToLower(strings.TrimSpace(modelValue))
	if candidate, ok := strings.CutPrefix(trimmed, TierAliasPrefix); ok {
		for _, tier := range ClientTiers(clientID) {
			if candidate == tier {
				return tier
			}
		}
	}
	return DefaultTier(clientID)
}

// MatchTierModel 在 Provider 已启用模型中按档位关键词匹配(spec §2:
// 模型 ID 含 haiku/sonnet/opus/fable 即命中),无命中回退首个启用模型。
func MatchTierModel(provider ProviderConfig, tier string) (ProviderModelConfig, bool) {
	var first *ProviderModelConfig
	for index := range provider.Models {
		model := provider.Models[index]
		if !model.Enabled {
			continue
		}
		if first == nil {
			first = &provider.Models[index]
		}
		if tier != "main" && strings.Contains(strings.ToLower(model.ModelID), tier) {
			return model, true
		}
	}
	if first != nil {
		return *first, true
	}
	return ProviderModelConfig{}, false
}

// ResolveClientTierTarget 把「客户端 + 档位」解析为渠道连接目标:
// 覆写优先,否则主 Provider + 关键词匹配。config 可能在请求间隙被改,
// 所有失败都返回明确错误由 relay 转成 503,不做静默降级。
func ResolveClientTierTarget(cfg Config, clientID string, tier string) (ProviderConfig, ProviderModelConfig, error) {
	binding, ok := cfg.Clients[clientID]
	if !ok || !binding.Enabled {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 未启用接管", clientID)
	}
	if target, exists := binding.TierOverrides[tier]; exists && target.ProviderID != "" {
		provider, found := findProviderByID(cfg.Providers, target.ProviderID)
		if !found {
			return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("档位 %s 覆写指向的 Provider 不存在", tier)
		}
		for _, model := range provider.Models {
			if model.Enabled && model.ModelID == target.ModelID {
				return provider, model, nil
			}
		}
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("档位 %s 覆写指向的模型不可用", tier)
	}
	provider, found := findProviderByID(cfg.Providers, binding.PrimaryProviderID)
	if !found {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 的主 Provider 不存在", clientID)
	}
	model, matched := MatchTierModel(provider, tier)
	if !matched {
		return ProviderConfig{}, ProviderModelConfig{}, fmt.Errorf("客户端 %s 的主 Provider 没有已启用模型", clientID)
	}
	return provider, model, nil
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/server/config/ -v`
Expected: 全部 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./...
git add internal/backend/server/config/clients_resolve.go internal/backend/server/config/clients_resolve_test.go
git commit -m "feat(config): 档位别名解析与客户端绑定寻址"
```

---

### Task 3: Relay Host 骨架(监听 + healthz + 生命周期)

**Files:**
- Create: `internal/backend/relay/host.go`
- Test: `internal/backend/relay/host_test.go`

**Interfaces:**
- Consumes: `serverconfig.Manager`(`Current()` 热加载)、`cursor/internal/netproxy.NewHTTPClient`、`cursor/internal/logger`。
- Produces(Task 6 依赖):
  - `func NewHost(configs *serverconfig.Manager) (*Host, error)`
  - `func (host *Host) Start() error` / `Stop(ctx context.Context) error` / `IsRunning() bool` / `ListenAddr() string` / `BaseURL() string` / `InProcessHealthCheck() error`
  - Task 4/5 依赖:`host.configs`、`host.upstream *http.Client`、`host.mux` 上通过 `registerRoutes` 挂载 handler。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/host_test.go`:

```go
package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// newTestManager 构造落在临时目录的配置管理器,避免测试污染 ~/.cursorhub。
func newTestManager(t *testing.T, mutate func(*serverconfig.Config)) *serverconfig.Manager {
	t.Helper()
	dir := t.TempDir()
	store := serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir)
	manager, err := serverconfig.NewManager(context.Background(), store)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if mutate != nil {
		cfg := manager.Current()
		mutate(&cfg)
		if _, err := manager.Save(context.Background(), cfg); err != nil {
			t.Fatalf("save config: %v", err)
		}
	}
	return manager
}

func TestHostHealthz(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "ok" {
		t.Fatalf("healthz = %d %q", recorder.Code, recorder.Body.String())
	}
	if err := host.InProcessHealthCheck(); err != nil {
		t.Fatalf("in-process health: %v", err)
	}
}

func TestHostStartStop(t *testing.T) {
	// 用 127.0.0.1:0 让内核分配端口,避免测试端口冲突。
	host, err := NewHost(newTestManager(t, func(cfg *serverconfig.Config) {
		cfg.RelayListenAddr = "127.0.0.1:0"
	}))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	if err := host.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !host.IsRunning() {
		t.Fatal("start 后应为 running")
	}
	response, err := http.Get(host.BaseURL() + "/healthz")
	if err != nil {
		t.Fatalf("loopback healthz: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", response.StatusCode)
	}
	if err := host.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if host.IsRunning() {
		t.Fatal("stop 后不应 running")
	}
}
```

注意:`normalizeListenAddr` 校验 port ≥1,`127.0.0.1:0` 会被拒——**本测试是发现该问题的哨兵**。实现步骤 3 需在 `Start()` 里直接使用 `cfg.RelayListenAddr`,而测试用例改为 Save 时先绕过:若 Save 报「port 必须在 1-65535」,把 `newTestManager` 的 mutate 改为不经 Save、仅用于 Start 前注入(见 Step 3 的 `startOnAddr` 测试钩子)。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -v`
Expected: 编译失败(包不存在)。

- [ ] **Step 3: 实现 host.go**

```go
// Package relay 提供 CLI 客户端(Claude Code / Codex)的本地中继入口。
// 与 18080(MITM 代理语义)/ 18090(Cursor 私有协议)隔离,独立监听,
// 客户端配置文件里写死的 URL 指向这里,切 Provider 只动内存映射。
package relay

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
	"cursor/internal/netproxy"
)

const healthPath = "/healthz"

type Host struct {
	configs  *serverconfig.Manager
	upstream *http.Client
	mux      http.Handler

	runMu      sync.RWMutex
	httpServer *http.Server
	listenAddr string
	lastRunErr error

	// startAddrOverride 仅供测试注入 127.0.0.1:0,绕过配置层端口校验。
	startAddrOverride string
}

func NewHost(configs *serverconfig.Manager) (*Host, error) {
	if configs == nil {
		return nil, fmt.Errorf("relay 需要配置管理器")
	}
	host := &Host{
		configs: configs,
		// 与 anthropic 出口适配器一致:无总超时,长流由空闲超时兜底。
		upstream:   netproxy.NewHTTPClient(0),
		listenAddr: configs.Current().RelayListenAddr,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(healthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	host.registerRoutes(mux)
	host.mux = mux
	return host, nil
}

// registerRoutes 挂载客户端路由;Task 4/5 在此追加 /claude/ 与 /codex/。
func (host *Host) registerRoutes(mux *http.ServeMux) {
}

func (host *Host) ListenAddr() string {
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.listenAddr
}

func (host *Host) BaseURL() string {
	listenAddr := strings.TrimSpace(host.ListenAddr())
	if listenAddr == "" {
		return ""
	}
	return "http://" + listenAddr
}

func (host *Host) IsRunning() bool {
	host.runMu.RLock()
	defer host.runMu.RUnlock()
	return host.httpServer != nil
}

func (host *Host) Start() error {
	if host == nil {
		return fmt.Errorf("relay host is nil")
	}
	addr := strings.TrimSpace(host.startAddrOverride)
	if addr == "" {
		addr = host.configs.Current().RelayListenAddr
	}
	host.runMu.Lock()
	defer host.runMu.Unlock()
	if host.httpServer != nil {
		return fmt.Errorf("relay 已在运行")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		host.lastRunErr = fmt.Errorf("监听中继地址 %s 失败: %w", addr, err)
		return host.lastRunErr
	}
	httpServer := &http.Server{
		Handler:           host.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	host.listenAddr = listener.Addr().String()
	host.httpServer = httpServer
	host.lastRunErr = nil
	logger.Infof("relay 监听成功 listen_addr=%s", host.listenAddr)
	go func(serverInstance *http.Server, serverListener net.Listener) {
		if err := serverInstance.Serve(serverListener); err != nil && err != http.ErrServerClosed {
			host.runMu.Lock()
			if host.httpServer == serverInstance {
				host.httpServer = nil
			}
			host.lastRunErr = fmt.Errorf("relay 在 %s 上异常退出: %w", serverListener.Addr().String(), err)
			host.runMu.Unlock()
			logger.Errorf("%v", host.lastRunErr)
		}
	}(httpServer, listener)
	return nil
}

func (host *Host) Stop(ctx context.Context) error {
	if host == nil {
		return nil
	}
	host.runMu.Lock()
	serverInstance := host.httpServer
	host.httpServer = nil
	host.runMu.Unlock()
	if serverInstance == nil {
		return nil
	}
	return serverInstance.Shutdown(ctx)
}

func (host *Host) InProcessHealthCheck() error {
	if host == nil || host.mux == nil {
		return fmt.Errorf("relay handler is nil")
	}
	request := httptest.NewRequest(http.MethodGet, "http://inprocess"+healthPath, nil)
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		return fmt.Errorf("relay in-process health status %d", recorder.Code)
	}
	return nil
}
```

同时把测试里 `newTestManager` 的 mutate 用法改为测试钩子注入:

```go
	host.startAddrOverride = "127.0.0.1:0"
```

(`TestHostStartStop` 不再 Save `127.0.0.1:0`,构造后直接设 override 再 Start。)

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: 2 个测试 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./...
git add internal/backend/relay/
git commit -m "feat(relay): 中继 Host 骨架与生命周期"
```

---

### Task 4: Claude 转发 handler(别名重写 + 流式直通)

**Files:**
- Create: `internal/backend/relay/claude.go`、`internal/backend/relay/forward.go`
- Modify: `internal/backend/relay/host.go`(registerRoutes 挂载 `/claude/`)
- Modify: `internal/backend/agent/model/anthropic.go`(导出端点拼接函数,+4 行)
- Test: `internal/backend/relay/claude_test.go`

**Interfaces:**
- Consumes: Task 2 的 `TierFromAlias/ResolveClientTierTarget`;`model.ApplyAnthropicCompatibleAuthHeaders(httpReq, apiKey)`(既有,anthropic.go:198,同时设 x-api-key 与 Bearer);新导出 `model.AnthropicEndpointURL(baseURL) string`。
- Produces: `func (host *Host) handleClaude(w, r)`;共享转发原语 `forward.go`:`func (host *Host) forward(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, writeError errorWriterFunc, applyAuth func(*http.Request))`、`type errorWriterFunc func(http.ResponseWriter, int, string)`、`func readLimitedBody(r *http.Request) ([]byte, bool, error)`(64MB 上限)。Task 5 复用 forward.go 全部。

- [ ] **Step 1: 在 model 包导出端点拼接**

`internal/backend/agent/model/anthropic.go` 的 `anthropicEndpointURL` 定义后追加:

```go
// AnthropicEndpointURL 导出给 relay 复用同一套 /v1/messages 端点拼接规则,
// 保证中继与 Cursor 路径对同一 BaseURL 打到同一上游端点。
func AnthropicEndpointURL(baseURL string) string {
	return anthropicEndpointURL(baseURL)
}
```

- [ ] **Step 2: 写失败测试**

`internal/backend/relay/claude_test.go`:

```go
package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// bindClaudeFixture 构造:统一池 1 个 anthropic Provider + claude-code 启用绑定,
// BaseURL 指向传入的假上游。
func bindClaudeFixture(t *testing.T, upstreamURL string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName: "Fake",
		Type:        "anthropic",
		BaseURL:     upstreamURL,
		APIKey:      "sk-upstream",
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "claude-sonnet-4-6", Enabled: true},
			{ModelID: "claude-haiku-4-5", Enabled: true},
		},
	}}
	cfg.Clients = map[string]serverconfig.ClientBindingConfig{}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save providers: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	host, err := NewHost(manager)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	return host
}

func TestClaudeRewritesAliasAndInjectsAuth(t *testing.T) {
	var gotModel, gotAPIKey, gotAuthorization, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		gotModel, _ = payload["model"].(string)
		gotAPIKey = r.Header.Get("x-api-key")
		gotAuthorization = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1"}`))
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-haiku","max_tokens":100,"messages":[]}`))
	request.Header.Set("Authorization", "Bearer cursorhub-relay") // 客户端占位 key 必须被剥离
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotModel != "claude-haiku-4-5" {
		t.Fatalf("model 应重写为真实 ID,得到 %q", gotModel)
	}
	if gotAPIKey != "sk-upstream" || gotAuthorization != "Bearer sk-upstream" {
		t.Fatalf("鉴权头注入错误: x-api-key=%q authorization=%q", gotAPIKey, gotAuthorization)
	}
	if gotPath != "/v1/messages" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
}

func TestClaudeStreamsSSE(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte("event: message_start\ndata: {}\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("event: message_stop\ndata: {}\n\n"))
		flusher.Flush()
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "message_stop") {
		t.Fatalf("SSE 未透传完整: %q", recorder.Body.String())
	}
	if recorder.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("Content-Type = %q", recorder.Header().Get("Content-Type"))
	}
}

func TestClaudeDisabledBindingReturns503(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("未启用接管应 503,得到 %d", recorder.Code)
	}
	var payload struct {
		Type  string `json:"type"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload.Type != "error" {
		t.Fatalf("错误应为 Anthropic 结构: %s", recorder.Body.String())
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -v`
Expected: 编译失败或 404(`/claude/` 未注册)。

- [ ] **Step 4: 实现 forward.go(共享转发原语)**

```go
package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	serverconfig "cursor/internal/backend/server/config"
)

// maxRelayBodyBytes 与 MITM 侧保持同级别的 64MB 请求体上限。
const maxRelayBodyBytes = 64 << 20

type errorWriterFunc func(http.ResponseWriter, int, string)

// hopByHopHeaders 逐跳头不转发;strippedAuthHeaders 剥离客户端占位鉴权。
var hopByHopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

var strippedAuthHeaders = []string{"Authorization", "X-Api-Key", "Api-Key"}

func readLimitedBody(r *http.Request) ([]byte, bool, error) {
	if r.Body == nil {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRelayBodyBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxRelayBodyBytes {
		return nil, true, nil
	}
	return data, false, nil
}

func copyForwardHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
	for _, key := range strippedAuthHeaders {
		dst.Del(key)
	}
	dst.Del("Host")
	dst.Del("Content-Length")
	// 交给 Go transport 自协商压缩,响应侧自动解压后透传,语义最稳。
	dst.Del("Accept-Encoding")
}

func copyResponseHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	for _, key := range hopByHopHeaders {
		dst.Del(key)
	}
}

// applyCustomHeaders 应用 Provider 级自定义请求头,最后执行以便覆盖默认值。
func applyCustomHeaders(req *http.Request, provider serverconfig.ProviderConfig) {
	if !provider.CustomHeadersEnabled {
		return
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(provider.CustomHeadersJSON), &headers); err != nil {
		return
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
}

// forward 发起上游请求并流式回写:每读一块立即 Flush,SSE 零缓冲。
func (host *Host) forward(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, writeError errorWriterFunc, applyAuth func(*http.Request)) {
	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyForwardHeaders(upstreamReq.Header, r.Header)
	applyAuth(upstreamReq)
	applyCustomHeaders(upstreamReq, provider)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, "请求上游失败: "+err.Error())
		return
	}
	defer response.Body.Close()
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	streamCopy(w, response.Body)
}

func streamCopy(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}
```

- [ ] **Step 5: 实现 claude.go**

```go
package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	"cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
)

// writeAnthropicError 按 Anthropic 错误结构返回,Claude Code 可解析展示 message。
func writeAnthropicError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "api_error", "message": message},
	})
}

func (host *Host) handleClaude(w http.ResponseWriter, r *http.Request) {
	cfg := host.configs.Current()
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeAnthropicError(w, http.StatusBadGateway, "读取请求体失败: "+err.Error())
		return
	}
	if tooLarge {
		writeAnthropicError(w, http.StatusRequestEntityTooLarge, "请求体超过 64MB 上限")
		return
	}
	var payload map[string]any
	hasJSONBody := len(rawBody) > 0 && json.Unmarshal(rawBody, &payload) == nil && payload != nil
	modelValue := ""
	if hasJSONBody {
		modelValue, _ = payload["model"].(string)
	}
	tier := serverconfig.TierFromAlias(serverconfig.ClientClaudeCode, modelValue)
	provider, target, err := serverconfig.ResolveClientTierTarget(cfg, serverconfig.ClientClaudeCode, tier)
	if err != nil {
		writeAnthropicError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/claude")
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		if strings.HasSuffix(rest, "/v1/messages") || rest == "/v1/messages" {
			applyAnthropicTuning(payload, target)
		}
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeAnthropicError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	host.forward(w, r, claudeUpstreamURL(provider.BaseURL, rest, r.URL.RawQuery), outBody, provider, writeAnthropicError, func(req *http.Request) {
		model.ApplyAnthropicCompatibleAuthHeaders(req, provider.APIKey)
		if strings.TrimSpace(req.Header.Get("anthropic-version")) == "" {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	})
}

// applyAnthropicTuning 应用渠道级调参:extra params 覆盖同名字段,
// AnthropicMaxTokens 作为 max_tokens 上限收紧(与 Cursor 路径语义一致)。
func applyAnthropicTuning(payload map[string]any, target serverconfig.ProviderModelConfig) {
	if target.AnthropicExtraParamsEnabled {
		var extras map[string]any
		if err := json.Unmarshal([]byte(target.AnthropicExtraParamsJSON), &extras); err == nil {
			for key, value := range extras {
				payload[key] = value
			}
		}
	}
	if target.AnthropicMaxTokens > 0 {
		limit := float64(target.AnthropicMaxTokens)
		current, ok := payload["max_tokens"].(float64)
		if !ok || current > limit {
			payload["max_tokens"] = target.AnthropicMaxTokens
		}
	}
}

// claudeUpstreamURL 拼接上游地址:/v1/messages 走与 Cursor 路径相同的端点规则,
// 其余子路径(count_tokens 等)在 messages 端点基础上追加。
func claudeUpstreamURL(baseURL string, rest string, rawQuery string) string {
	messagesURL := model.AnthropicEndpointURL(baseURL)
	target := ""
	switch {
	case rest == "/v1/messages" || rest == "/v1/messages/":
		target = messagesURL
	case strings.HasPrefix(rest, "/v1/messages/"):
		target = messagesURL + strings.TrimPrefix(rest, "/v1/messages")
	default:
		target = strings.TrimRight(baseURL, "/") + rest
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}
```

`host.go` 的 `registerRoutes` 改为:

```go
func (host *Host) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/claude/", host.handleClaude)
}
```

- [ ] **Step 6: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: Task 3 + Task 4 全部测试 PASS。

- [ ] **Step 7: 全量验证 + Commit**

```bash
go build ./... && go test ./...
git add internal/backend/relay/ internal/backend/agent/model/anthropic.go
git commit -m "feat(relay): Claude Code 中继转发(别名重写+流式直通)"
```

---

### Task 5: Codex 转发 handler(同形态直转)

**Files:**
- Create: `internal/backend/relay/codex.go`
- Modify: `internal/backend/relay/host.go`(registerRoutes 追加 `/codex/`)
- Test: `internal/backend/relay/codex_test.go`

**Interfaces:**
- Consumes: Task 4 的 `forward/readLimitedBody`;Task 2 的解析函数;`serverconfig.ClientCodex`。
- Produces: `func (host *Host) handleCodex(w, r)`、`func writeOpenAIError(w http.ResponseWriter, status int, message string)`。Plan 2 的 responses↔chat 转换将替换本任务中「形态不匹配→503」的分支。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/codex_test.go`:

```go
package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func bindCodexFixture(t *testing.T, upstreamURL string, endpoint string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName: "FakeOpenAI",
		Type:        "openai",
		BaseURL:     upstreamURL,
		APIKey:      "sk-openai",
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "gpt-5.3", Enabled: true, ReasoningEffort: "high", OpenAIEndpoint: endpoint},
		},
	}}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save providers: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientCodex: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID, ReasoningEffort: "high"},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	host, err := NewHost(manager)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	return host
}

func TestCodexResponsesPassthrough(t *testing.T) {
	var gotModel, gotAuthorization, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		gotModel, _ = payload["model"].(string)
		gotAuthorization = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotModel != "gpt-5.3" {
		t.Fatalf("model 应重写为真实 ID,得到 %q", gotModel)
	}
	if gotAuthorization != "Bearer sk-openai" {
		t.Fatalf("Authorization = %q", gotAuthorization)
	}
	if gotPath != "/v1/responses" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
}

func TestCodexShapeMismatchReturns503(t *testing.T) {
	// 渠道是 chat 形态,请求是 responses 形态 → Plan 2 之前直接 503。
	host := bindCodexFixture(t, "https://example.invalid", "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("形态不匹配应 503,得到 %d", recorder.Code)
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload.Error.Message == "" {
		t.Fatalf("错误应为 OpenAI 结构: %s", recorder.Body.String())
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run TestCodex -v`
Expected: 404(`/codex/` 未注册)。

- [ ] **Step 3: 实现 codex.go**

```go
package relay

import (
	"encoding/json"
	"net/http"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// writeOpenAIError 按 OpenAI 错误结构返回,Codex CLI 可解析展示 message。
func writeOpenAIError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": "api_error", "message": message},
	})
}

func (host *Host) handleCodex(w http.ResponseWriter, r *http.Request) {
	cfg := host.configs.Current()
	rawBody, tooLarge, err := readLimitedBody(r)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "读取请求体失败: "+err.Error())
		return
	}
	if tooLarge {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "请求体超过 64MB 上限")
		return
	}
	var payload map[string]any
	hasJSONBody := len(rawBody) > 0 && json.Unmarshal(rawBody, &payload) == nil && payload != nil
	modelValue := ""
	if hasJSONBody {
		modelValue, _ = payload["model"].(string)
	}
	tier := serverconfig.TierFromAlias(serverconfig.ClientCodex, modelValue)
	provider, target, err := serverconfig.ResolveClientTierTarget(cfg, serverconfig.ClientCodex, tier)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/codex")
	shape := incomingOpenAIShape(rest)
	// V1 仅同形态直转;responses↔chat 转换由 Plan 2 在此分支接入。
	if shape != "" && target.OpenAIEndpoint != "/custom" && target.OpenAIEndpoint != shape {
		writeOpenAIError(w, http.StatusServiceUnavailable,
			"渠道端点形态("+target.OpenAIEndpoint+")与请求("+shape+")不一致,responses↔chat 转换将在后续版本支持")
		return
	}
	outBody := rawBody
	if hasJSONBody && modelValue != "" {
		payload["model"] = target.ModelID
		if shape != "" && target.OpenAIExtraParamsEnabled {
			var extras map[string]any
			if err := json.Unmarshal([]byte(target.OpenAIExtraParamsJSON), &extras); err == nil {
				for key, value := range extras {
					payload[key] = value
				}
			}
		}
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	host.forward(w, r, openAIUpstreamURL(provider.BaseURL, target.OpenAIEndpoint, rest, r.URL.RawQuery), outBody, provider, writeOpenAIError, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+provider.APIKey)
	})
}

// incomingOpenAIShape 判断请求路径的端点形态;非补全类路径返回空串走透传。
func incomingOpenAIShape(rest string) string {
	trimmed := strings.TrimRight(rest, "/")
	switch {
	case strings.HasSuffix(trimmed, "/responses"):
		return "/v1/responses"
	case strings.HasSuffix(trimmed, "/chat/completions"):
		return "/v1/chat/completions"
	default:
		return ""
	}
}

// openAIUpstreamURL:补全类请求按渠道 endpoint 拼接(/custom 表示 BaseURL 即完整地址),
// 其余路径原样追加到 BaseURL。
func openAIUpstreamURL(baseURL string, endpoint string, rest string, rawQuery string) string {
	target := ""
	switch {
	case incomingOpenAIShape(rest) == "":
		target = strings.TrimRight(baseURL, "/") + rest
	case endpoint == "/custom":
		target = strings.TrimSpace(baseURL)
	default:
		target = strings.TrimRight(baseURL, "/") + endpoint
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}
```

`host.go` 的 `registerRoutes` 追加:

```go
	mux.HandleFunc("/codex/", host.handleCodex)
```

实现时检查 `internal/modelchannel/identity.go` 与 openai 出口适配器:若已有导出的「BaseURL+endpoint 拼接」helper(处理 BaseURL 自带 /v1 的场景),用它替换 `openAIUpstreamURL` 的 default 分支并在测试中补一个 `BaseURL=".../v1"` 的用例;若没有,保留上述实现。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: 全部 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./...
git add internal/backend/relay/
git commit -m "feat(relay): Codex 中继转发(同形态直转)"
```

---

### Task 6: 生命周期接线(StartProxy/StopProxy/State)

**Files:**
- Modify: `internal/client/service.go`(ProxyService 字段 + ensureRelayHost)
- Modify: `internal/client/lifecycle.go`(StartProxy/StopProxy/ShutdownForQuit/GetState/ProxyState)
- Test: 无独立单测(纯装配),验证靠 `go build` + Step 5 的 smoke 手册

**Interfaces:**
- Consumes: Task 3 的 `relay.NewHost/Start/Stop/IsRunning/ListenAddr`;`backendHost.ConfigManager()`(host.go:74)。
- Produces: `ProxyState.RelayListenAddr string` / `ProxyState.RelayRunning bool`(Plan 3 前端消费,JSON 字段 `relayListenAddr` / `relayRunning`)。

- [ ] **Step 1: service.go 加字段与构造**

`ProxyService` struct(service.go:35)在 `backendHost` 字段后追加:

```go
	// relayHost 表示 CLI 客户端中继服务(Claude Code / Codex 入口)。
	relayHost *relay.Host
```

import 块追加 `"cursor/internal/backend/relay"`。文件末尾追加:

```go
func (s *ProxyService) ensureRelayHost() error {
	if s == nil || s.relayHost != nil {
		return nil
	}
	if err := s.ensureBackendHost(); err != nil {
		return err
	}
	host, err := relay.NewHost(s.backendHost.ConfigManager())
	if err != nil {
		return err
	}
	s.relayHost = host
	return nil
}
```

- [ ] **Step 2: lifecycle.go 接线启动/停止/状态**

`StartProxy` 在 `waitForBackend` 成功日志(lifecycle.go:88)之后、`ensureProxy` 之前插入:

```go
	if err := s.ensureRelayHost(); err != nil {
		return fail("ensure_relay_host", err)
	}
	if s.relayHost != nil && !s.relayHost.IsRunning() {
		logger.Infof("starting relay listen_addr=%s", s.relayHost.ListenAddr())
		if err := s.relayHost.Start(); err != nil {
			return fail("start_relay", err)
		}
	}
```

`StopProxy` 在 `ClearCursorSettings` 之前插入:

```go
	if s.relayHost != nil && s.relayHost.IsRunning() {
		logger.Infof("stopping relay listen_addr=%s", s.relayHost.ListenAddr())
		if err := s.relayHost.Stop(ctx); err != nil {
			return fail("stop_relay", err)
		}
	}
```

`ShutdownForQuit` 在 backendHost.Stop 之前插入:

```go
	if s.relayHost != nil {
		if err := s.relayHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
			finalErr = errors.Join(finalErr, err)
		}
	}
```

`ProxyState`(lifecycle.go:20)追加字段:

```go
	// RelayListenAddr 表示 CLI 客户端中继监听地址。
	RelayListenAddr string `json:"relayListenAddr"`
	// RelayRunning 表示 CLI 客户端中继是否已启动。
	RelayRunning bool `json:"relayRunning"`
```

`GetState` 在构造返回值前追加:

```go
	relayListenAddr := ""
	relayRunning := false
	if s.relayHost != nil {
		relayListenAddr = s.relayHost.ListenAddr()
		relayRunning = s.relayHost.IsRunning()
	}
```

并在返回的 `ProxyState{...}` 字面量中加 `RelayListenAddr: relayListenAddr, RelayRunning: relayRunning,`。

- [ ] **Step 3: 编译与既有测试**

Run: `go build ./... && go test ./...`
Expected: 全绿。

- [ ] **Step 4: Commit**

```bash
git add internal/client/service.go internal/client/lifecycle.go
git commit -m "feat(client): relay 接入服务生命周期与状态上报"
```

---

### Task 7: 端到端 smoke 验证(证据收集)

**Files:** 无代码改动;产出验证记录。

- [ ] **Step 1: 构造 smoke 配置并启动纯后端链路**

不必启动完整 Wails 应用:写一个一次性 Go 测试驱动(或直接用 relay 包测试已覆盖的路径)。推荐用真实配置目录做一次手动验证:

```bash
# 1) 备份并编辑 ~/.cursorhub/config.yaml,追加(providerId 取自现有 providers 段某 anthropic Provider 的 id):
#    clients:
#      claude-code:
#        enabled: true
#        primaryProviderId: <现有 anthropic provider 的 id>
# 2) 启动应用(或 task dev),确认服务启动日志含 "relay 监听成功 listen_addr=127.0.0.1:18081"
```

- [ ] **Step 2: curl 三连验证**

```bash
curl -s http://127.0.0.1:18081/healthz
```

Expected: `ok`

```bash
curl -s -X POST http://127.0.0.1:18081/claude/v1/messages \
  -H 'content-type: application/json' \
  -H 'authorization: Bearer cursorhub-relay' \
  -d '{"model":"cursorhub-sonnet","max_tokens":32,"messages":[{"role":"user","content":"Hi"}]}'
```

Expected: 真实上游的 JSON 回包(`"type":"message"`),model 字段为渠道真实模型 ID。

```bash
curl -s -N -X POST http://127.0.0.1:18081/claude/v1/messages \
  -H 'content-type: application/json' \
  -d '{"model":"cursorhub-sonnet","max_tokens":32,"stream":true,"messages":[{"role":"user","content":"Hi"}]}' | head -5
```

Expected: SSE 事件逐行到达(`event: message_start` …),首字延迟明显小于总时长(证明流式直通)。

- [ ] **Step 3: 验证基线 + 恢复配置**

```bash
go build ./... && go test ./... && git diff --check
# 恢复第 1 步备份的 config.yaml(或保留 clients 段供后续开发)
```

- [ ] **Step 4: 记录证据**

把 Step 2 的三条输出(截断敏感值)贴进任务完成报告;不产生 commit。

---

## Self-Review 记录

- **Spec 覆盖**:本计划覆盖 spec §1(端口)、§2(概念模型数据面)、§4.1(别名)、§4.2(relay ingress 行)、§4.4(路由解析)、§5(数据模型 Go 侧)。§4.2 接管行/§4.3(wire_api 转换)/§4.5(apply/restore)→ Plan 2;§3(UI)/§5 前端镜像/§6(i18n)→ Plan 3。spec §4.5-1「启动时对 enabled 客户端重新 apply」依赖 Plan 2 的接管引擎,Plan 2 接线时回改 Task 6 的 StartProxy 插入点。
- **占位符扫描**:Task 5 Step 3 末尾的「检查既有 helper」是带完整默认实现的替换建议,非占位;其余无 TBD/TODO。
- **类型一致性**:`ClientBindingConfig`/`TierTargetConfig`/`ResolveClientTierTarget` 签名在 Task 1/2/4/5 间一致;`errorWriterFunc` 在 forward.go 定义、claude/codex 复用;`RelayPlaceholderKey` 本计划仅定义(测试中作为被剥离的占位鉴权出现),Plan 2 写盘时消费。
