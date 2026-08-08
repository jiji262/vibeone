# 多客户端接入 V1 — Plan 4/5:本机账号渠道(后端)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把本机已登录的 Codex(ChatGPT 订阅)账号接入统一 Provider 池:配置层新增 `credentialSource` 字段全链路、请求体按私有端点白名单裁剪、URL 覆写到 `https://chatgpt.com/backend-api/codex/responses`、私有端点模型发现、401 `token_invalidated` 失效标记与渠道并发限制。凭据永不落盘、永不进前端、永不进日志。

**Architecture:** 本计划是纯请求链路后端计划。凭据的读取与持有由 Plan 2 交付的 `internal/codexauth`(包级单例)负责,本计划只**消费**其四个包级函数(`Load/Token/Status/MarkInvalid`);配置层只落一个无凭据的 `credentialSource: "local-codex"` 标记,沿「Provider 权威 → ModelAdapter 派生投影 → ResolvedChannel」全链路抄录到 router 注入点;请求整形(裁剪/URL 覆写/并发槽位)集中在 `internal/backend/agent/model/local_codex.go` 单文件,relay 路径经 `internal/backend/relay/local_codex.go` 复用同一套导出函数;模型发现在 `internal/client` 新增私有端点分支(响应结构 `{"models":[...]}` 独立解析)。上游端点无任何兼容性承诺,所有端点常量与白名单集中存放,便于随时修正。

**Tech Stack:** Go 1.25(模块名 `cursor`)、net/http、`cursor/internal/netproxy`、`cursor/internal/codexauth`(Plan 2 交付)、`gopkg.in/yaml.v3`(既有)。无新增第三方依赖。

**Roadmap 位置:** 本计划是 V1 五份计划中的第 4 份,依赖 Plan 1(relay 基座,已合入本分支)与 Plan 2(接管引擎 + `internal/codexauth`);Plan 3(协议转换)先于本计划执行,其对 `relay/forward.go` 的 watchdog 改写已在 Task 4 以语义锚点兼容。前端(置顶卡片、ModelEditor 变体、appState 镜像)由 Plan 5 承担,交接要求见文末「对 Plan 5 的交接契约」。设计真源:`docs/superpowers/specs/2026-08-08-local-account-provider-design.md`(下称设计 spec);行号锚点以 `.superpowers/research/plan234/r7-anchor-audit.md` 的本分支实证为准。

## Global Constraints

- `Config.Providers` 是权威状态,`ModelAdapters` 是派生投影,永远不是写入源(CLAUDE.md 铁律)。`credentialSource` 沿投影链全程抄录,漏一处即静默丢字段或整体保存失败。
- **凭据铁律**:OAuth token 永不进入 `Config`、永不进入 yaml、永不进入前端状态、永不进入日志与错误文案。错误文案一律经 `redactProviderDiscoverySecrets` 打码。任何把 token 混入 Provider/Channel hash 输入的写法都会引发 ID 漂移连环故障(设计 spec §4.2 三条理由),本计划通过「本机账号渠道 apiKey 恒空 + identityParts 加入 credentialSource」保证 ID 稳定。
- **codexauth 消费边界**:只调用 `codexauth.Load() / Token() / Status() / MarkInvalid()`;禁止读 `~/.codex/auth.json` 或接管快照文件、禁止解析 JWT、禁止刷新或轮换 token、禁止做本地过期预判(实测存在 JWT 未过期但服务端已作废的情况,设计 spec §3.3)。收到 401 `token_invalidated` 只标记不重试。
- **契约摘录(裁定版 2026-08-08,逐字采用,禁止改签名)**:

  ```go
  // internal/codexauth(Plan 2 交付;包级单例,RWMutex 保护)
  func Load() AccountState   // 重新读盘;任何失败降级 not-logged-in,绝不报错中断
  func Token() string        // 返回缓存的 access_token;无凭据返回 "";从未 Load 过时内部先 Load 一次
  func Status() AccountState // 返回缓存状态(不读盘;从未 Load 过时内部先 Load 一次)
  func MarkInvalid()         // 收到上游 401 token_invalidated 时调用
  // Status 常量:StatusNotLoggedIn / StatusOK / StatusExpired / StatusInvalidated
  // AccountState{Status, PlanType, AccountID, ExpiresAtUnix, Source} 不含任何 token 原文
  // 路径每次调用重新解析 HOME,可被 t.Setenv 测试

  // Plan 4 交付的 DTO/配置扩展(Plan 5 消费,契约先行定死):
  // ProviderConfig / ModelAdapterConfig 新增字段(全链路抄录):
  //   CredentialSource string `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
  //   // "" = 普通;"local-codex" = 本机 Codex 账号
  // ProviderModelDiscoveryRequest 新增 CredentialSource string `json:"credentialSource"`
  //   credentialSource=="local-codex" 时:忽略 APIKey 非空校验,走私有端点分支
  //   GET https://chatgpt.com/backend-api/codex/models?client_version=<ver>(响应 {"models":[...]} 独立解析),
  //   鉴权 codexauth.Token(),错误打码把 token 传入 redactProviderDiscoverySecrets。
  ```

- **命名禁令**:全部产物(Go/JS 代码、注释、测试名与测试数据、UI 文案、commit message、本计划文本)不得出现任何第三方配置切换工具的名称字样;需要指代该类工具时统一用「外部配置管理工具」。两份设计 spec 是历史决策记录,不修改、不清洗,其中的既有字样不许扩散。
- 测试**绝不碰真实 `~/.codex/auth.json` 与 `~/.claude.json`**:一律 `t.Setenv("HOME", t.TempDir())` + fixture;凭据用伪造 JWT(结构合法、签名随意)。唯一例外是 Task 6 的环境变量门禁真实账号 smoke,须用户知情同意后执行。
- 注释用简体中文,风格对齐现有代码(解释「为什么」);新增函数 ≤50 行;新建文件 ≤300 行;错误信息中文;gofmt 干净。
- Commit 规范:`<type>(scope): <中文摘要>`,**不加** Co-Authored-By / Generated-with 尾注;身份 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local 已配置)。
- 每个任务收尾跑 `go build ./... && go test ./...` 与 `git diff --check`,全绿才 commit。

## Non-Goals

- **不新建 `internal/codexauth`**(已归 Plan 2,与接管引擎同期落地;快照唯一权威读取方也是它)。
- **不做 Claude 侧只读识别**:`GetLocalAccountStatus`(含读 `~/.claude.json` 的 `oauthAccount` 元数据半边)由 Plan 2 交付,UI 由 Plan 5 Task 9 交付。本计划绝不解密 Keychain、绝不尝试复用 Claude 订阅令牌。
- 不做 token 刷新/轮换、不做本地过期预判、401 不重试。
- 不做任何前端改动(`appState.js` 对称改动归 Plan 5,见文末交接契约)。
- 不新增第三种 provider type(复用 `type: "openai"` + `credentialSource` 区分,理由见设计 spec §4.1)。
- 不做本机账号渠道的 chat/completions 形态支持:relay 收到该形态请求时明确报错,不进入 Plan 3 的转换分支(Codex CLI 只发 responses 形态,此约束不影响主场景)。
- relay 侧 SSE「200 开头但流内报错」不解析、不标记(无法重放,设计 spec §4.6;V1 只处理 HTTP 401 状态码)。
- `ProvidersFromModelAdapters`(types.go:392,legacy 迁移路径)不携带 `credentialSource`:legacy 数据不可能是本机账号渠道(锚点审计 #27)。

---

### Task 1: 配置层 credentialSource 全链路(三份拷贝、三道门禁、ID identity)

**Files:**
- Modify: `internal/backend/server/config/types.go`(ProviderConfig / ModelAdapterConfig / 两个 Normalize / EffectiveModelAdapters / buildProviderConfigID 调用点)
- Modify: `internal/backend/server/config/manager.go:144-177`(LegacyRuntimeSnapshot 逐字段拷贝)
- Modify: `internal/backend/server/config/legacy_runtime.go:15-39`(Store.LegacyRuntimeSnapshot 逐字段拷贝)
- Modify: `internal/backend/server/config/resolver.go:45-69`(resolveModelAdapterChannel 的 resolved 字面量)
- Modify: `internal/runtime/local_runtime.go`(ModelAdapterConfig / NormalizeModelAdapterConfigs / ResolvedChannel / FixedChannelService 的 resolved 字面量)
- Test: `internal/backend/server/config/credential_source_test.go`(新建)
- Test: `internal/runtime/credential_source_test.go`(新建)

**Interfaces:**
- Consumes: 既有 `NormalizeProviderConfigs`、`NormalizeModelAdapterConfigs`、`buildProviderConfigID`、`modelchannel.OpenAIEndpointResponses`。
- Produces(后续任务依赖的确切签名):
  - `const CredentialSourceLocalCodex = "local-codex"`(config 包)
  - `ProviderConfig.CredentialSource` / `ModelAdapterConfig.CredentialSource`(config 包,json/yaml tag `credentialSource,omitempty`)
  - `legacyruntime.ModelAdapterConfig.CredentialSource` / `legacyruntime.ResolvedChannel.CredentialSource`
  - 归一化保证:本机账号渠道 `APIKey` 恒空、每个模型 `OpenAIEndpoint` 恒为 `/v1/responses`、type 必须 openai、未知 credentialSource 显式报错(不静默抹除)。

背景(锚点审计 #24-#30-b):`config` 包与 `internal/runtime` 包各有一份**独立的** `ModelAdapterConfig` 逐字段重建 + apiKey 门禁,加上 `manager.go` 与 `legacy_runtime.go` 两份逐字段拷贝,共**三道 apiKey 门禁、三份重建/拷贝**。漏掉 `internal/runtime` 那份(spec §5 清单遗漏,审计 #28-b 补上)会导致本机账号渠道存在时整份 adapter 列表在请求路径上归一化报错——**所有渠道全部不可用**。`ResolvedChannel` 不加字段则 router 注入判据链断裂(审计 #30-b)。

- [ ] **Step 1: 写失败测试**

`internal/backend/server/config/credential_source_test.go`:

```go
package config

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// localCodexProviderFixture 是本机 Codex 账号渠道的最小合法配置:
// apiKey 恒空(凭据运行时注入,永不落盘),type 复用 openai。
func localCodexProviderFixture() ProviderConfig {
	return ProviderConfig{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: CredentialSourceLocalCodex,
		Models: []ProviderModelConfig{
			{ModelID: "gpt-5.6-luna", Enabled: true, OpenAIEndpoint: "/v1/responses"},
			{ModelID: "gpt-5.5", Enabled: true, OpenAIEndpoint: "/v1/responses"},
		},
	}
}

func TestLocalCodexProviderSurvivesNormalizeChain(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	provider := cfg.Providers[0]
	if provider.CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("credentialSource 丢失: %#v", provider)
	}
	if provider.APIKey != "" {
		t.Fatalf("本机账号渠道 apiKey 应恒空,得到 %q", provider.APIKey)
	}
	for _, model := range provider.Models {
		if model.OpenAIEndpoint != "/v1/responses" {
			t.Fatalf("模型 %s 端点应强制 /v1/responses,得到 %q", model.ModelID, model.OpenAIEndpoint)
		}
	}
	if len(cfg.ModelAdapters) != 2 {
		t.Fatalf("投影 adapter 数 = %d", len(cfg.ModelAdapters))
	}
	for _, adapter := range cfg.ModelAdapters {
		if adapter.CredentialSource != CredentialSourceLocalCodex || adapter.APIKey != "" {
			t.Fatalf("投影未携带 credentialSource 或泄漏 apiKey: %#v", adapter)
		}
	}
	// 二次归一化(保存→再读的等价路径)不得丢字段、不得漂移 Provider ID
	again, err := NormalizeConfig(cfg)
	if err != nil {
		t.Fatalf("二次 normalize: %v", err)
	}
	if again.Providers[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("二次归一化后 credentialSource 丢失")
	}
	if again.Providers[0].ID != provider.ID {
		t.Fatalf("Provider ID 漂移: %s → %s", provider.ID, again.Providers[0].ID)
	}
}

func TestLocalCodexProviderSurvivesYAMLRoundTrip(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var loaded Config
	if err := yaml.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if loaded.Providers[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("yaml 往返丢失 credentialSource: %s", string(data))
	}
	if strings.Contains(string(data), "credentialSource: \"\"") {
		t.Fatal("普通 Provider 的空 credentialSource 不应落盘(omitempty)")
	}
}

func TestNormalizeProvidersRejectsBadCredentialSource(t *testing.T) {
	unknown := localCodexProviderFixture()
	unknown.CredentialSource = "keychain"
	if _, err := NormalizeProviderConfigs([]ProviderConfig{unknown}); err == nil ||
		!strings.Contains(err.Error(), "credentialSource") {
		t.Fatalf("未知 credentialSource 应显式报错,得到 %v", err)
	}
	wrongType := localCodexProviderFixture()
	wrongType.Type = "anthropic"
	wrongType.Models = []ProviderModelConfig{{ModelID: "m", Enabled: true}}
	if _, err := NormalizeProviderConfigs([]ProviderConfig{wrongType}); err == nil {
		t.Fatal("anthropic 型不允许 local-codex")
	}
	regular := testProviderFixture()
	regular.APIKey = ""
	if _, err := NormalizeProviderConfigs([]ProviderConfig{regular}); err == nil ||
		!strings.Contains(err.Error(), "apiKey") {
		t.Fatalf("普通 Provider 仍必须校验 apiKey 非空,得到 %v", err)
	}
}

func TestLocalCodexProviderForcesEmptyAPIKey(t *testing.T) {
	provider := localCodexProviderFixture()
	provider.APIKey = "sk-user-mistake"
	normalized, err := NormalizeProviderConfigs([]ProviderConfig{provider})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if normalized[0].APIKey != "" {
		t.Fatalf("误填的静态 key 必须被清空,得到 %q", normalized[0].APIKey)
	}
}

func TestResolveModelAdapterChannelCarriesCredentialSource(t *testing.T) {
	cfg, err := NormalizeConfig(Config{Providers: []ProviderConfig{localCodexProviderFixture()}})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	adapters, err := NormalizeModelAdapterConfigs(cfg.ModelAdapters)
	if err != nil {
		t.Fatalf("adapters: %v", err)
	}
	resolved, err := resolveModelAdapterChannel(adapters, "gpt-5.6-luna")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.CredentialSource != CredentialSourceLocalCodex {
		t.Fatalf("ResolvedChannel 未携带 credentialSource: %#v", resolved)
	}
	if resolved.APIKey != "" {
		t.Fatalf("ResolvedChannel apiKey 应为空,得到 %q", resolved.APIKey)
	}
}

func TestLegacyRuntimeSnapshotsCarryCredentialSource(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "config.yaml"), dir)
	manager, err := NewManager(context.Background(), store)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	cfg := manager.Current()
	cfg.Providers = []ProviderConfig{localCodexProviderFixture()}
	if _, err := manager.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	managerSnapshot, err := manager.LegacyRuntimeSnapshot(context.Background())
	if err != nil {
		t.Fatalf("manager snapshot: %v", err)
	}
	if managerSnapshot.ModelAdapters[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("manager 拷贝丢失 credentialSource")
	}
	storeSnapshot, err := store.LegacyRuntimeSnapshot(context.Background())
	if err != nil {
		t.Fatalf("store snapshot: %v", err)
	}
	if storeSnapshot.ModelAdapters[0].CredentialSource != CredentialSourceLocalCodex {
		t.Fatal("store 拷贝丢失 credentialSource")
	}
}
```

`internal/runtime/credential_source_test.go`:

```go
package runtime

import (
	"context"
	"testing"
)

func localCodexAdapterFixture() ModelAdapterConfig {
	return ModelAdapterConfig{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: "local-codex",
		TooltipData:      "gpt-5.6-luna",
		ModelID:          "gpt-5.6-luna",
		ReasoningEffort:  "medium",
		OpenAIEndpoint:   "/v1/responses",
	}
}

func regularAdapterFixture() ModelAdapterConfig {
	return ModelAdapterConfig{
		DisplayName:     "普通渠道",
		Type:            "openai",
		BaseURL:         "https://api.example.com/v1",
		APIKey:          "sk-static",
		TooltipData:     "gpt-x",
		ModelID:         "gpt-x",
		ReasoningEffort: "medium",
		OpenAIEndpoint:  "/v1/responses",
	}
}

// 混合列表必须整体通过:第三道 apiKey 门禁若漏改,本机账号渠道会连坐
// 拖垮所有渠道(请求路径逐次全量归一化)。
func TestRuntimeNormalizeAllowsLocalCodexEmptyKey(t *testing.T) {
	normalized, err := NormalizeModelAdapterConfigs([]ModelAdapterConfig{
		localCodexAdapterFixture(),
		regularAdapterFixture(),
	})
	if err != nil {
		t.Fatalf("混合列表归一化失败: %v", err)
	}
	if normalized[0].CredentialSource != "local-codex" || normalized[0].APIKey != "" {
		t.Fatalf("runtime 重建丢字段: %#v", normalized[0])
	}
	if normalized[1].CredentialSource != "" {
		t.Fatalf("普通渠道不应携带 credentialSource: %#v", normalized[1])
	}
}

func TestRuntimeResolvedChannelCarriesCredentialSource(t *testing.T) {
	service := NewConfigurableChannelService(func(context.Context) (RuntimeConfigSnapshot, error) {
		return RuntimeConfigSnapshot{
			ModelAdapters: []ModelAdapterConfig{localCodexAdapterFixture()},
		}, nil
	}, "")
	resolved, err := service.SelectChannelForModel(context.Background(), "gpt-5.6-luna")
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if resolved.CredentialSource != "local-codex" {
		t.Fatalf("ResolvedChannel 未携带 credentialSource: %#v", resolved)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/server/config/ ./internal/runtime/ -run 'CredentialSource|LocalCodex' -v`
Expected: 编译失败(`CredentialSourceLocalCodex`、`ProviderConfig.CredentialSource`、`ModelAdapterConfig.CredentialSource`、`ResolvedChannel.CredentialSource` 未定义)。

- [ ] **Step 3: config 包实现**

`types.go` 常量块(18-31 行)追加:

```go
	// CredentialSourceLocalCodex 标记本机 Codex 账号渠道:凭据由 internal/codexauth
	// 运行时注入,配置里 apiKey 恒空。空串 = 普通 Provider(静态 apiKey)。
	CredentialSourceLocalCodex = "local-codex"
```

`ProviderConfig`(80-90 行)在 `APIKey` 字段之后插入:

```go
	CredentialSource     string                `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
```

`ModelAdapterConfig`(33-54 行)在 `APIKey` 字段之后插入:

```go
	CredentialSource            string `json:"credentialSource,omitempty" yaml:"credentialSource,omitempty"`
```

`types.go` 文件尾部追加归一化函数:

```go
// normalizeCredentialSource 归一化凭据来源。未知取值显式报错而非静默抹除:
// 静默抹除会让渠道悄悄退化成「apiKey 为空的普通 Provider」,报错信息与真实
// 原因不符,极难排查(设计 spec §4.1 的教训)。
func normalizeCredentialSource(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "", CredentialSourceLocalCodex:
		return normalized, nil
	default:
		return "", fmt.Errorf("credentialSource 仅支持留空或 %s", CredentialSourceLocalCodex)
	}
}
```

`NormalizeProviderConfigs`(204 行起)三处修改。其一,`next := ProviderConfig{...}` 字面量(221-231 行)之前解析、字面量内抄录:

```go
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, fmt.Errorf("Provider %d: %w", providerIndex+1, err)
		}
		next := ProviderConfig{
			ID:                   strings.TrimSpace(item.ID),
			DisplayName:          strings.TrimSpace(item.DisplayName),
			Type:                 providerType,
			BaseURL:              baseURL,
			ModelsURL:            modelsURL,
			APIKey:               strings.TrimSpace(item.APIKey),
			CredentialSource:     credentialSource,
			CustomHeadersEnabled: item.CustomHeadersEnabled,
			CustomHeadersJSON:    strings.TrimSpace(item.CustomHeadersJSON),
			Models:               make([]ProviderModelConfig, 0, len(item.Models)),
		}
		if next.CredentialSource == CredentialSourceLocalCodex {
			// 凭据铁律:本机账号渠道 apiKey 恒空。误填的静态 key(乃至误贴的 token)
			// 在进入校验与 ID hash 之前清空,保证既不落盘也不影响 ID 稳定。
			next.APIKey = ""
		}
```

其二,校验 switch(原 232-243 行)的 apiKey 分支放开并新增 type 约束(保持 case 顺序:type 校验之后、CustomHeaders 校验之前):

```go
		switch {
		case next.DisplayName == "":
			return nil, fmt.Errorf("Provider %d 的 displayName 不能为空", providerIndex+1)
		case next.Type == "":
			return nil, fmt.Errorf("Provider %d 的 type 仅支持 openai 或 anthropic", providerIndex+1)
		case next.CredentialSource == CredentialSourceLocalCodex && next.Type != "openai":
			return nil, fmt.Errorf("Provider %d 使用本机 Codex 账号时 type 必须为 openai", providerIndex+1)
		case next.APIKey == "" && next.CredentialSource != CredentialSourceLocalCodex:
			return nil, fmt.Errorf("Provider %d 的 apiKey 不能为空", providerIndex+1)
		case next.CustomHeadersEnabled:
			if err := validateHeadersJSON(next.CustomHeadersJSON); err != nil {
				return nil, err
			}
		}
```

其三,ID 生成(244-246 行)identityParts 追加 credentialSource(空 key + 固定 baseURL 的两个 Provider 若无此项极易撞 ID),以及模型循环(255 行起)内在 `normalizeProviderModelConfig` 成功后强制端点形态:

```go
		if next.ID == "" {
			next.ID = buildProviderConfigID(next.Type, next.BaseURL, next.DisplayName, next.APIKey, next.ModelsURL, next.CustomHeadersJSON, next.CredentialSource)
		}
```

```go
			if next.CredentialSource == CredentialSourceLocalCodex {
				// 私有端点只有 responses 形态,强制归一,杜绝 /custom 或
				// chat/completions 误配导致请求打到不存在的路径。
				normalizedModel.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses
			}
```

(插入位置:`normalizedModel, err := normalizeProviderModelConfig(...)` 的 err 检查之后、`seenModelIDs` 查重之前。)

`EffectiveModelAdapters` 投影字面量(366-386 行)在 `APIKey: provider.APIKey,` 之后抄录:

```go
				CredentialSource:            provider.CredentialSource,
```

`NormalizeModelAdapterConfigs`(495 行起)对称修改:`next := ModelAdapterConfig{...}`(508-521 行)之前解析、字面量抄录、强制清洗、门禁放开:

```go
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, err
		}
```

字面量内 `APIKey: strings.TrimSpace(item.APIKey),` 之后加 `CredentialSource: credentialSource,`;字面量之后(`if next.Type == "openai" {` 之前)加:

```go
		if next.CredentialSource == CredentialSourceLocalCodex {
			next.APIKey = ""
			next.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses
		}
```

校验 switch(532-561 行)中 `case next.APIKey == "":`(537 行)改为:

```go
		case next.APIKey == "" && next.CredentialSource != CredentialSourceLocalCodex:
```

`manager.go` LegacyRuntimeSnapshot(144-177 行)与 `legacy_runtime.go`(15-39 行)两份逐字段拷贝,各自在 `APIKey: item.APIKey,` 之后加:

```go
			CredentialSource:            item.CredentialSource,
```

`resolver.go` 的 resolved 字面量(45-69 行)在 `APIKey:` 行之后加:

```go
		CredentialSource:            strings.TrimSpace(matched.CredentialSource),
```

- [ ] **Step 4: internal/runtime 包实现(第三份重建 + 第三道门禁)**

`local_runtime.go` 的 `ModelAdapterConfig`(37-77 行)在 `APIKey` 之后插入:

```go
	// CredentialSource 标记凭据来源:"" = 静态 apiKey;"local-codex" = 本机 Codex 账号,
	// 凭据由 internal/codexauth 运行时注入,APIKey 恒空。
	CredentialSource string `json:"credentialSource,omitempty"`
```

`ResolvedChannel`(246-293 行)在 `APIKey` 之后插入:

```go
	// CredentialSource 透传渠道凭据来源,router 据此决定是否运行时注入凭据。
	CredentialSource string
```

`NormalizeModelAdapterConfigs`(96-170 行):`next := ModelAdapterConfig{...}`(108-121 行)之前与字面量、清洗、门禁:

```go
		credentialSource, err := normalizeCredentialSource(item.CredentialSource)
		if err != nil {
			return nil, err
		}
```

字面量 `APIKey:` 行之后加 `CredentialSource: credentialSource,`;字面量之后加与 config 包相同的清洗块(`next.APIKey = ""` + `next.OpenAIEndpoint = modelchannel.OpenAIEndpointResponses`);门禁(137-138 行)改为 `case next.APIKey == "" && next.CredentialSource != "local-codex":`。

文件尾部(normalizeModelAdapterType 附近)追加与 config 包同语义的归一化函数:

```go
// normalizeCredentialSource 与 config 包同语义:未知取值显式报错,不静默抹除。
func normalizeCredentialSource(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "", "local-codex":
		return normalized, nil
	default:
		return "", fmt.Errorf("credentialSource 仅支持留空或 local-codex")
	}
}
```

`FixedChannelService.SelectChannelForModel` 的 resolved 字面量(406-429 行)在 `APIKey:` 行之后加:

```go
			CredentialSource:            strings.TrimSpace(adapter.CredentialSource),
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/backend/server/config/ ./internal/runtime/ -v`
Expected: 新增 8 个测试 PASS,既有测试(含 clients_test.go、local_runtime_test.go)无回归。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
gofmt -l internal/ && git diff --check
git add internal/backend/server/config/ internal/runtime/
git commit -m "feat(config): 本机账号渠道 credentialSource 字段全链路"
```

---

### Task 2: 请求体白名单裁剪与私有端点 URL 覆写(agent 路径整形)

**Files:**
- Create: `internal/backend/agent/model/local_codex.go`
- Modify: `internal/backend/agent/model/types.go`(StreamRequest 加字段)
- Modify: `internal/backend/agent/model/router.go:53` 附近(透传 credentialSource)
- Modify: `internal/backend/agent/model/openai.go`(streamResponses 两处 hook)
- Test: `internal/backend/agent/model/local_codex_test.go`(新建)

**Interfaces:**
- Consumes: 既有 `OpenAIEndpointURL`、`ApplyOpenAIExtraParams`、`requestBodyToMap`。**本任务不依赖 codexauth**(注入在 Task 3)。
- Produces(Task 3/4 依赖):
  - `const LocalCodexCredentialSource = "local-codex"`、`const LocalCodexResponsesURL = "https://chatgpt.com/backend-api/codex/responses"`
  - `func SanitizeCodexResponsesBody(body map[string]any)`(导出,relay 复用)
  - `func isLocalCodexRequest(req StreamRequest) bool`、`func resolveResponsesRequestURL(req StreamRequest, baseURL string) string`
  - `StreamRequest.CredentialSource string`

裁剪规则(设计 spec §3.2 实测白名单):删 `temperature` / `top_p` / `max_output_tokens` / `metadata` / `previous_response_id`(各自单独传入即 400);强制 `store=false`、`stream=true`(传反即 400);`input` 数组中 `role:"system"` 改写为 `"developer"`(system 即 400)。另剥 `prompt_cache_key`:`openAIModelSupportsPromptCacheKey`(openai.go:182-184)会给 `gpt-5.6-*` 注入该字段,私有端点是否接受**未实测**(spec §4.3 附带项),按白名单原则先剥除,Task 6 smoke 实测通过后可再放开。`shouldSendOpenAIMaxOutputTokens`(openai.go:1888-1890)对不含 gpt 的 `codex-auto-review` 会发送 `max_output_tokens`,裁剪不依赖「模型名含 gpt 恰好不发」的巧合,一律删除。

hook 点(设计 spec §4.3 + 锚点审计 #14,行号本分支实证):`streamResponses` 中 `requestBodyToMap`(962)已把「原生构造」与「`RequestBodyOverride` 直连透传」两条路径统一为同一个 map,裁剪插在 `ApplyOpenAIExtraParams`(969)之后、`body = bodyMap`(974)之前——用户 extra params 里的违禁字段同样被剥;override 路径完全跳过 926-958 构造块,`store`/`stream` 保持来路原值,必须在此汇合点强制覆写。URL 覆写替换 976 行的 `OpenAIEndpointURL` 推导(其兜底规则会拼出 `.../codex/v1/responses`,实测 404,审计 #17)。

- [ ] **Step 1: 写失败测试**

`internal/backend/agent/model/local_codex_test.go`:

```go
package modeladapter

import "testing"

func TestSanitizeCodexResponsesBodyStripsForbiddenParams(t *testing.T) {
	body := map[string]any{
		"model":                "codex-auto-review",
		"temperature":          0.7,
		"top_p":                0.9,
		"max_output_tokens":    1024,
		"metadata":             map[string]any{"a": "b"},
		"previous_response_id": "resp_1",
		"prompt_cache_key":     "cursor:c1",
		"store":                true,
		"stream":               false,
		"input": []any{
			map[string]any{"role": "system", "content": "系统指令"},
			map[string]any{"role": "user", "content": "你好"},
		},
	}
	SanitizeCodexResponsesBody(body)
	for _, key := range []string{"temperature", "top_p", "max_output_tokens", "metadata", "previous_response_id", "prompt_cache_key"} {
		if _, exists := body[key]; exists {
			t.Fatalf("违禁参数 %s 应被剥除", key)
		}
	}
	if body["store"] != false {
		t.Fatalf("store 必须强制 false,得到 %v", body["store"])
	}
	if body["stream"] != true {
		t.Fatalf("stream 必须强制 true,得到 %v", body["stream"])
	}
	input := body["input"].([]any)
	if role := input[0].(map[string]any)["role"]; role != "developer" {
		t.Fatalf("system 应改写为 developer,得到 %v", role)
	}
	if role := input[1].(map[string]any)["role"]; role != "user" {
		t.Fatalf("user 不应被改写,得到 %v", role)
	}
}

func TestSanitizeCodexResponsesBodyToleratesMissingFields(t *testing.T) {
	body := map[string]any{"model": "gpt-5.5"}
	SanitizeCodexResponsesBody(body)
	if body["store"] != false || body["stream"] != true {
		t.Fatalf("空体也要覆写 store/stream: %#v", body)
	}
	SanitizeCodexResponsesBody(nil) // 不 panic
}

func TestResolveResponsesRequestURLOverridesLocalCodex(t *testing.T) {
	local := StreamRequest{CredentialSource: LocalCodexCredentialSource, OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(local, "https://chatgpt.com/backend-api/codex"); got != LocalCodexResponsesURL {
		t.Fatalf("本机账号渠道应恒用固定端点,得到 %q", got)
	}
	regular := StreamRequest{OpenAIEndpoint: "/v1/responses"}
	if got := resolveResponsesRequestURL(regular, "https://api.example.com/v1"); got != "https://api.example.com/v1/responses" {
		t.Fatalf("普通渠道应走既有推导,得到 %q", got)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/agent/model/ -run 'SanitizeCodexResponsesBody|ResolveResponsesRequestURL' -v`
Expected: 编译失败(`SanitizeCodexResponsesBody`、`LocalCodexCredentialSource`、`StreamRequest.CredentialSource` 未定义)。

- [ ] **Step 3: 实现 local_codex.go(本任务部分)**

```go
// local_codex.go 收敛本机 Codex 账号渠道(ChatGPT 订阅私有端点)的请求整形逻辑。
// 该端点无任何官方兼容性承诺(设计 spec §3),端点常量与参数白名单全部集中在
// 本文件,上游变化时只改这里。
package modeladapter

import "strings"

const (
	// LocalCodexCredentialSource 与 serverconfig.CredentialSourceLocalCodex 同值;
	// modeladapter 不引入 config 包依赖,以镜像常量解耦(改一处必须同步另一处)。
	LocalCodexCredentialSource = "local-codex"
	// LocalCodexResponsesURL 是私有推理端点,注意无 /v1 前缀(设计 spec §3.1 实测);
	// OpenAIEndpointURL 的兜底推导会拼出 .../codex/v1/responses(404),必须绕过。
	LocalCodexResponsesURL = "https://chatgpt.com/backend-api/codex/responses"
)

// codexResponsesForbiddenKeys 是实测会被私有端点 400 拒绝的参数(设计 spec §3.2)。
// prompt_cache_key 未经实测验证是否被接受,按白名单原则一并剥除。
var codexResponsesForbiddenKeys = []string{
	"temperature", "top_p", "max_output_tokens", "metadata", "previous_response_id",
	"prompt_cache_key",
}

// isLocalCodexRequest 判断流请求是否走本机 Codex 账号渠道。
func isLocalCodexRequest(req StreamRequest) bool {
	return strings.TrimSpace(req.CredentialSource) == LocalCodexCredentialSource
}

// SanitizeCodexResponsesBody 按私有端点白名单裁剪请求体。调用时机必须在
// ApplyOpenAIExtraParams 之后:用户 extra params 里的违禁参数同样会被剥掉。
func SanitizeCodexResponsesBody(body map[string]any) {
	if body == nil {
		return
	}
	for _, key := range codexResponsesForbiddenKeys {
		delete(body, key)
	}
	// RequestBodyOverride 直连透传路径完全跳过原生构造块,store/stream 会保持
	// 来路原值(传反即 400),必须在汇合点无条件覆写。
	body["store"] = false
	body["stream"] = true
	input, ok := body["input"].([]any)
	if !ok {
		return
	}
	for _, item := range input {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := message["role"].(string); strings.EqualFold(strings.TrimSpace(role), "system") {
			// 私有端点拒绝 system 角色,实测 developer 等效可用(设计 spec §3.2)。
			message["role"] = "developer"
		}
	}
}

// resolveResponsesRequestURL 决定 responses 请求最终 URL:
// 本机账号渠道恒用固定私有端点,普通渠道走既有端点推导。
func resolveResponsesRequestURL(req StreamRequest, baseURL string) string {
	if isLocalCodexRequest(req) {
		return LocalCodexResponsesURL
	}
	return OpenAIEndpointURL(baseURL, req.OpenAIEndpoint)
}
```

- [ ] **Step 4: StreamRequest 加字段 + router 透传 + streamResponses 接线**

`types.go` 的 `StreamRequest`(64 行起)在 `APIKey` 字段之后插入:

```go
	// CredentialSource 标记渠道凭据来源:"" = 静态 APIKey;"local-codex" = 本机
	// Codex 账号,APIKey 由 router 从 codexauth 运行时注入。
	CredentialSource string
```

`router.go` 的 `Stream`(53 行 `resolved.APIKey = strings.TrimSpace(channel.APIKey)` 之后)插入:

```go
	resolved.CredentialSource = strings.TrimSpace(channel.CredentialSource)
```

`openai.go` 的 `streamResponses` 两处修改。其一,969-974 行之间(`ApplyOpenAIExtraParams` 的 err 检查块之后、`body = bodyMap` 之前)插入:

```go
	if isLocalCodexRequest(req) {
		SanitizeCodexResponsesBody(bodyMap)
	}
```

其二,976 行 `requestURL := OpenAIEndpointURL(baseURL, req.OpenAIEndpoint)` 替换为:

```go
	requestURL := resolveResponsesRequestURL(req, baseURL)
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/backend/agent/model/ -v`
Expected: 新增 3 个测试 PASS,既有测试无回归。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
gofmt -l internal/ && git diff --check
git add internal/backend/agent/model/
git commit -m "feat(model): 本机 Codex 渠道请求体裁剪与私有端点覆写"
```

---

### Task 3: 凭据运行时注入 + agent 路径 401/400 处理 + 并发槽位

**Files:**
- Modify: `internal/backend/agent/model/router.go`(注入 codexauth.Token())
- Modify: `internal/backend/agent/model/local_codex.go`(并发槽位 + 错误标注)
- Modify: `internal/backend/agent/model/openai.go`(streamResponses 槽位获取 + 非 2xx 标注)
- Test: `internal/backend/agent/model/local_codex_test.go`(追加)

**Interfaces:**
- Consumes: `codexauth.Token()`、`codexauth.MarkInvalid()`、`codexauth.Load()`(测试)、`codexauth.Status()`(测试断言),签名见 Global Constraints 契约摘录。
- Produces(Task 4 依赖):
  - `func AcquireLocalCodexSlot(ctx context.Context) (func(), error)`(导出,relay 复用;释放函数幂等)
  - `func annotateLocalCodexHTTPError(statusCode int, err error) error`(包内)

设计要点:注入点在 router 层(router.go:53 附近),**必须早于** `openai.go:413` 的 `apiKey := strings.TrimSpace(req.APIKey)` 空值校验(否则本机账号渠道恒空的 APIKey 会在任何 Codex 专用逻辑之前直接报错返回,设计 spec §4.2)。401 不重试、不刷新——快照是死数据、本地无法预判服务端作废(spec §3.3),命中 `token_invalidated` 只调 `codexauth.MarkInvalid()` 标记并引导重新登录。并发槽位(spec §3.4:快速连发偶发 400)容量 2,持有期覆盖整个上游请求含流式响应——一致语义优先于吞吐微调,relay 与 agent 两条路径共用;偶发 400 与字段级参数错误 400 以响应体特征区分,前者在错误文案标注「可稍后重试」。

- [ ] **Step 1: 写失败测试(追加到 local_codex_test.go)**

```go
// —— 以下为 Task 3 追加 ——

// fakeCodexJWT 构造结构合法、签名随意的 JWT,exp 与 chatgpt_plan_type 放在
// 嵌套 auth claim 下,与真实 token 布局一致。测试绝不使用真实凭据。
func fakeCodexJWT(t *testing.T, exp int64, planType string) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload, err := json.Marshal(map[string]any{
		"exp": exp,
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": planType},
	})
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".fake-signature"
}

// writeCodexAuthFixture 在临时 HOME 下伪造 ~/.codex/auth.json(0600)。
func writeCodexAuthFixture(t *testing.T, home string, accessToken string) {
	t.Helper()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	payload := map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      "fake-id-token",
			"access_token":  accessToken,
			"refresh_token": "fake-refresh-token",
			"account_id":    "acct_fixture",
		},
		"last_refresh": "2026-08-01T00:00:00Z",
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), data, 0o600); err != nil {
		t.Fatalf("write auth: %v", err)
	}
}

type captureModelAdapter struct {
	req    StreamRequest
	called bool
}

func (adapter *captureModelAdapter) Stream(_ context.Context, req StreamRequest, _ func(ModelEvent) error) error {
	adapter.req = req
	adapter.called = true
	return nil
}

type fakeChannelResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver *fakeChannelResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return resolver.channel, nil
}

func (resolver *fakeChannelResolver) ProviderStreamIdleTimeout(context.Context) time.Duration {
	return time.Minute
}

func localCodexTestRouter(capture *captureModelAdapter) *Router {
	return &Router{
		openai:    capture,
		anthropic: &captureModelAdapter{},
		resolver: &fakeChannelResolver{channel: &legacyruntime.ResolvedChannel{
			Provider:         "openai",
			BaseURL:          "https://chatgpt.com/backend-api/codex",
			APIKey:           "",
			CredentialSource: "local-codex",
			Model:            "gpt-5.6-luna",
			OpenAIEndpoint:   "/v1/responses",
		}},
	}
}

func TestRouterInjectsLocalCodexToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()

	capture := &captureModelAdapter{}
	router := localCodexTestRouter(capture)
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "gpt-5.6-luna"}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !capture.called {
		t.Fatal("openai 适配器未被调用")
	}
	if capture.req.APIKey != token {
		t.Fatalf("APIKey 应注入 codexauth token,得到 %q", capture.req.APIKey)
	}
	if capture.req.CredentialSource != LocalCodexCredentialSource {
		t.Fatalf("credentialSource 未透传: %q", capture.req.CredentialSource)
	}
}

func TestRouterRejectsLocalCodexWithoutLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()

	capture := &captureModelAdapter{}
	router := localCodexTestRouter(capture)
	err := router.Stream(context.Background(), StreamRequest{ModelID: "gpt-5.6-luna"}, func(ModelEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("无登录态应引导 codex login,得到 %v", err)
	}
	if capture.called {
		t.Fatal("无凭据不应发起上游调用")
	}
}

func TestAnnotateLocalCodexHTTPErrorMarksInvalidated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeCodexAuthFixture(t, home, fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro"))
	codexauth.Load()

	upstreamErr := errors.New(`openai adapter status=401 body={"detail":"token_invalidated"}`)
	annotated := annotateLocalCodexHTTPError(401, upstreamErr)
	if !strings.Contains(annotated.Error(), "codex login") {
		t.Fatalf("401 应引导重新登录: %v", annotated)
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestAnnotateLocalCodexHTTPErrorFlagsSporadic400(t *testing.T) {
	sporadic := annotateLocalCodexHTTPError(400, errors.New("openai adapter status=400 body=internal error"))
	if !strings.Contains(sporadic.Error(), "可稍后重试") {
		t.Fatalf("无字段特征的 400 应标注偶发限流: %v", sporadic)
	}
	fieldLevel := annotateLocalCodexHTTPError(400, errors.New(`openai adapter status=400 body={"detail":"Field required: input"}`))
	if strings.Contains(fieldLevel.Error(), "可稍后重试") {
		t.Fatalf("字段级 400 不应标注偶发限流: %v", fieldLevel)
	}
}

func TestAcquireLocalCodexSlotLimitsConcurrency(t *testing.T) {
	releaseFirst, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	releaseSecond, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	blockedCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := AcquireLocalCodexSlot(blockedCtx); err == nil {
		t.Fatal("第三个并发应被阻塞直至超时")
	}
	releaseFirst()
	releaseFirst() // 释放幂等,不 panic、不重复归还
	releaseThird, err := AcquireLocalCodexSlot(context.Background())
	if err != nil {
		t.Fatalf("释放后应可再获取: %v", err)
	}
	releaseThird()
	releaseSecond()
}
```

同文件 import 块需要追加:`"context"`、`"encoding/base64"`、`"encoding/json"`、`"errors"`、`"os"`、`"path/filepath"`、`"strings"`、`"time"`、`"cursor/internal/codexauth"`、`legacyruntime "cursor/internal/runtime"`。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/agent/model/ -run 'LocalCodex|AnnotateLocalCodex|RouterInjects|RouterRejects' -v`
Expected: 编译失败(`AcquireLocalCodexSlot`、`annotateLocalCodexHTTPError` 未定义;router 未注入时 `TestRouterInjectsLocalCodexToken` 断言 APIKey 为空失败)。

- [ ] **Step 3: local_codex.go 追加实现**

import 块扩为:

```go
import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"cursor/internal/codexauth"
)
```

文件尾部追加:

```go
// localCodexMaxConcurrentRequests 限制该渠道并发:实测快速连发会偶发 400
// (设计 spec §3.4)。容量 2 兼顾 Cursor 常见的双流并行。
const localCodexMaxConcurrentRequests = 2

var localCodexSlots = make(chan struct{}, localCodexMaxConcurrentRequests)

// AcquireLocalCodexSlot 获取本机账号渠道的并发槽位,持有期覆盖整个上游请求
// (含流式响应),relay 与 agent 两条路径共用同一限制。返回幂等的释放函数。
func AcquireLocalCodexSlot(ctx context.Context) (func(), error) {
	select {
	case localCodexSlots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-localCodexSlots }) }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("等待本机 Codex 渠道并发槽位被中断: %w", ctx.Err())
	}
}

// annotateLocalCodexHTTPError 对私有端点错误做两类处理:
// 401 → 标记本机凭据失效(命中 token_invalidated 时置状态;不重试、不刷新,
// 设计 spec §3.3)并引导重新登录;400 且无字段级错误特征 → 标注可能为偶发
// 限流(spec §3.4 要求区分两类 400)。其余原样返回。
func annotateLocalCodexHTTPError(statusCode int, err error) error {
	if err == nil {
		return nil
	}
	if statusCode == http.StatusUnauthorized {
		if strings.Contains(strings.ToLower(err.Error()), "token_invalidated") {
			codexauth.MarkInvalid()
		}
		return fmt.Errorf("本机 Codex 登录态已失效，请重新运行 codex login 后重新检测: %w", err)
	}
	if statusCode == http.StatusBadRequest && !looksLikeFieldLevelBadRequest(err.Error()) {
		return fmt.Errorf("本机 Codex 渠道偶发 400（快速连发所致），可稍后重试: %w", err)
	}
	return err
}

// looksLikeFieldLevelBadRequest 依实测特征判断 400 是否为字段级参数错误:
// 该类响应体含明确的字段信息(如 Field required / unsupported parameter)。
func looksLikeFieldLevelBadRequest(message string) bool {
	lowered := strings.ToLower(message)
	for _, marker := range []string{"field", "param", "invalid type", "unsupported"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}
```

- [ ] **Step 4: router 注入 + streamResponses 接线**

`router.go` 中 Task 2 加入的 `resolved.CredentialSource = ...` 行之后插入(import 块追加 `"cursor/internal/codexauth"`):

```go
	if resolved.CredentialSource == LocalCodexCredentialSource {
		// 凭据铁律:本机账号渠道 APIKey 恒空,凭据由 codexauth 运行时注入;
		// 注入必须发生在 openai.go 的 APIKey 非空校验之前,即 router 层。
		resolved.APIKey = codexauth.Token()
		if resolved.APIKey == "" {
			return fmt.Errorf("本机 Codex 登录态不可用，请先运行 codex login")
		}
	}
```

`openai.go` 的 `streamResponses` 两处修改。其一,`defer streamIdle.Stop()`(987 行)之后、`buildHTTPRequest` 定义之前插入:

```go
	if isLocalCodexRequest(req) {
		release, slotErr := AcquireLocalCodexSlot(streamCtx)
		if slotErr != nil {
			finishedAt = time.Now().UTC()
			recordLLMSummaryArtifact(req, buildLLMSummaryPayload(req, "openai", modelID, startedAt, time.Time{}, finishedAt, "", 0, 0, 0, 0, slotErr))
			return slotErr
		}
		defer release()
	}
```

其二,非 2xx 处理块(1015-1019 行)的 `err = buildHTTPStatusError("openai adapter", resp)` 之后插入:

```go
		if isLocalCodexRequest(req) {
			err = annotateLocalCodexHTTPError(resp.StatusCode, err)
		}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/backend/agent/model/ -v`
Expected: 本任务新增 5 个测试 PASS(注入、拒绝、401 标记、400 区分、并发槽位),既有测试无回归。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
gofmt -l internal/ && git diff --check
git add internal/backend/agent/model/
git commit -m "feat(model): 本机 Codex 凭据运行时注入与 401 失效标记"
```

---

### Task 4: relay 路径本机账号支持(注入 / 覆写 / 裁剪复用 / 401 拦截)

**Files:**
- Create: `internal/backend/relay/local_codex.go`
- Modify: `internal/backend/relay/codex.go`(handleCodex 加本机账号分支)
- Modify: `internal/backend/relay/forward.go`(401 拦截点)
- Test: `internal/backend/relay/local_codex_test.go`(新建)

**Interfaces:**
- Consumes: Task 1 的 `serverconfig.CredentialSourceLocalCodex`;Task 2/3 的 `modeladapter.SanitizeCodexResponsesBody`、`modeladapter.LocalCodexResponsesURL`、`modeladapter.AcquireLocalCodexSlot`;`codexauth.Token()/MarkInvalid()`。
- Produces: `func (host *Host) forwardLocalCodex(...)`(包内)、`func interceptLocalCodexUnauthorized(w http.ResponseWriter, response *http.Response)`(包内)。

背景(锚点审计 #23-b):relay 的 `handleCodex` 用 `provider.APIKey` 拼 Bearer(codex.go:63),本机账号渠道 APIKey 恒空会发出空 Bearer。审计给出二选一,本计划选**relay 侧按 credentialSource 走 codexauth**(而非禁止绑定):Codex CLI 经 relay 消费官方额度是设计 spec §2.3 认可的场景。401 判定必须插在 `host.upstream.Do` 返回之后、`WriteHeader` 之前(forward.go:92-99;一旦响应头发出即不可改写,spec §4.6);SSE 流内错误不解析不标记(Non-Goals)。

**与 Plan 3 的合并注意**:Plan 3 Task 1 会改写 `forward` 接入 stream-idle watchdog、Task 5 会把 handleCodex 的形态不一致 503 分支替换为转换分支。本任务的两处插入以**语义锚点**为准:forward 的拦截插在「`Do` 成功返回、`defer response.Body.Close()` 之后、写响应头之前」;handleCodex 的本机账号分支插在「provider/target 解析完成之后、形态检查/转换分支之前」——本机账号请求整体短路,不进入转换分支。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/local_codex_test.go`(`fakeCodexJWT` / `writeCodexAuthFixture` 与 Task 3 同实现,因跨包不可复用,在本包 _test 中重复一份;代码与 Task 3 Step 1 完全一致,此处不再重复罗列,落文件时原样粘贴并把包名改为 `relay`):

```go
package relay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
)

// （此处粘贴与 Task 3 Step 1 相同的 fakeCodexJWT / writeCodexAuthFixture 两个 helper）

// bindLocalCodexFixture 构造:本机 Codex 账号 Provider + codex 客户端启用绑定,
// 并把私有端点根覆写到假上游。
func bindLocalCodexFixture(t *testing.T, upstreamURL string) *Host {
	t.Helper()
	manager := newTestManager(t, nil)
	cfg := manager.Current()
	cfg.Providers = []serverconfig.ProviderConfig{{
		DisplayName:      "本机 Codex 账号",
		Type:             "openai",
		BaseURL:          "https://chatgpt.com/backend-api/codex",
		APIKey:           "",
		CredentialSource: serverconfig.CredentialSourceLocalCodex,
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "gpt-5.6-luna", Enabled: true, OpenAIEndpoint: "/v1/responses"},
		},
	}}
	saved, err := manager.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save provider: %v", err)
	}
	saved.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientCodex: {Enabled: true, PrimaryProviderID: saved.Providers[0].ID},
	}
	if _, err := manager.Save(context.Background(), saved); err != nil {
		t.Fatalf("save binding: %v", err)
	}
	host, err := NewHost(manager)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	localCodexAPIRootOverride = upstreamURL
	t.Cleanup(func() { localCodexAPIRootOverride = "" })
	return host
}

func loginLocalCodexFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()
	return token
}

func TestCodexLocalAccountInjectsTokenAndSanitizes(t *testing.T) {
	token := loginLocalCodexFixture(t)
	var gotAuth, gotPath string
	var gotBody map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","temperature":0.7,"store":true,"input":[{"role":"system","content":"x"}]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("鉴权头应注入 codexauth token,得到 %q", gotAuth)
	}
	if gotPath != "/responses" {
		t.Fatalf("上游路径 = %q", gotPath)
	}
	if gotBody["model"] != "gpt-5.6-luna" {
		t.Fatalf("model 应重写为真实 ID,得到 %v", gotBody["model"])
	}
	if _, exists := gotBody["temperature"]; exists {
		t.Fatal("temperature 应被裁剪")
	}
	if gotBody["store"] != false || gotBody["stream"] != true {
		t.Fatalf("store/stream 未强制覆写: %#v", gotBody)
	}
	input := gotBody["input"].([]any)
	if role := input[0].(map[string]any)["role"]; role != "developer" {
		t.Fatalf("system 应改写为 developer,得到 %v", role)
	}
}

func TestCodexLocalAccountWithoutLoginReturns503(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	host := bindLocalCodexFixture(t, "http://127.0.0.1:0")
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "codex login") {
		t.Fatalf("无登录态应 503 并引导 codex login: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestCodexLocalAccount401MarksInvalidated(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"token_invalidated"}`))
	}))
	defer upstream.Close()

	host := bindLocalCodexFixture(t, upstream.URL)
	request := httptest.NewRequest(http.MethodPost, "/codex/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("401 应透传给客户端,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "token_invalidated") {
		t.Fatalf("错误体应透传: %s", recorder.Body.String())
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestCodexLocalAccountRejectsChatCompletionsShape(t *testing.T) {
	loginLocalCodexFixture(t)
	host := bindLocalCodexFixture(t, "http://127.0.0.1:0")
	request := httptest.NewRequest(http.MethodPost, "/codex/chat/completions",
		strings.NewReader(`{"model":"cursorhub-main","messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat/completions 形态应明确拒绝,得到 %d %s", recorder.Code, recorder.Body.String())
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run 'CodexLocalAccount' -v`
Expected: 编译失败(`localCodexAPIRootOverride`、`serverconfig.CredentialSourceLocalCodex` 引用编译通过但 handler 分支不存在时,首个测试因空 Bearer / URL 推导错误而断言失败;若 fixture Save 因 Task 1 未合入报「apiKey 不能为空」则说明任务顺序错误,先完成 Task 1)。

- [ ] **Step 3: 实现 relay/local_codex.go**

```go
// local_codex.go 是本机 Codex 账号渠道在 relay 路径上的适配:
// 凭据运行时注入、请求体白名单裁剪、固定私有端点覆写、401 失效标记。
// 整形规则本体在 modeladapter(local_codex.go),此处只做接线。
package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
)

// maxLocalCodexErrorBodyBytes 是 401 拦截时错误体读取上限,私有端点错误体极小。
const maxLocalCodexErrorBodyBytes = 64 * 1024

// localCodexAPIRootOverride 仅供测试注入假上游;生产恒为空,使用固定私有端点。
var localCodexAPIRootOverride = ""

func localCodexAPIRoot() string {
	if localCodexAPIRootOverride != "" {
		return localCodexAPIRootOverride
	}
	return strings.TrimSuffix(modeladapter.LocalCodexResponsesURL, "/responses")
}

// localCodexRelayURL 计算上游地址:补全类请求恒用固定私有端点(绕过通用端点
// 推导,其兜底规则会拼出 /v1 前缀,实测 404),其余路径原样追加到私有 API 根。
func localCodexRelayURL(requestPath string, rawQuery string, shape string) string {
	target := localCodexAPIRoot() + "/responses"
	if shape == "" {
		target = localCodexAPIRoot() + strings.TrimPrefix(requestPath, "/codex")
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target
}

// forwardLocalCodex 处理本机 Codex 账号渠道的转发。chat/completions 形态明确
// 拒绝(私有端点仅 responses 形态,且不进入协议转换分支)。
func (host *Host) forwardLocalCodex(w http.ResponseWriter, r *http.Request, provider serverconfig.ProviderConfig, target serverconfig.ProviderModelConfig, payload map[string]any, hasJSONBody bool, rawBody []byte, shape string) {
	if shape == "/v1/chat/completions" {
		writeOpenAIError(w, http.StatusServiceUnavailable, "本机 Codex 账号渠道仅支持 responses 形态请求")
		return
	}
	if strings.TrimSpace(codexauth.Token()) == "" {
		writeOpenAIError(w, http.StatusServiceUnavailable, "本机 Codex 登录态不可用，请先运行 codex login")
		return
	}
	outBody := rawBody
	if hasJSONBody && shape != "" {
		payload["model"] = target.ModelID
		applyOpenAIExtraParams(payload, shape, target)
		modeladapter.SanitizeCodexResponsesBody(payload)
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+encodeErr.Error())
			return
		}
		outBody = encoded
	}
	release, slotErr := modeladapter.AcquireLocalCodexSlot(r.Context())
	if slotErr != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, slotErr.Error())
		return
	}
	defer release()
	host.forward(w, r, localCodexRelayURL(r.URL.Path, r.URL.RawQuery, shape), outBody, provider, writeOpenAIError, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+codexauth.Token())
	})
}

// interceptLocalCodexUnauthorized 在 WriteHeader 之前拦截 401:命中
// token_invalidated 时标记本机凭据失效(不重试、不刷新,设计 spec §3.3),
// 随后把原始错误体透传给客户端。
func interceptLocalCodexUnauthorized(w http.ResponseWriter, response *http.Response) {
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxLocalCodexErrorBodyBytes))
	if bytes.Contains(bytes.ToLower(body), []byte("token_invalidated")) {
		codexauth.MarkInvalid()
	}
	copyResponseHeaders(w.Header(), response.Header)
	// 错误体已整体读入,长度可能与上游 Content-Length 不一致,删掉让 net/http 重算。
	w.Header().Del("Content-Length")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write(body)
}
```

- [ ] **Step 4: codex.go 与 forward.go 接线**

`codex.go` 的 `handleCodex`:在 `shape := incomingOpenAIShape(rest)`(45 行)之后、既有形态检查(46-50 行;Plan 3 落地后为转换分支入口)**之前**插入:

```go
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex {
		host.forwardLocalCodex(w, r, provider, target, payload, hasJSONBody, rawBody, shape)
		return
	}
```

`forward.go` 的 `forward`:在 `defer response.Body.Close()`(97 行)之后、`copyResponseHeaders(w.Header(), response.Header)`(98 行)之前插入(若 Plan 3 已改写 forward,插入点同语义:`Do` 成功、defer Close 之后、写响应头之前):

```go
	if provider.CredentialSource == serverconfig.CredentialSourceLocalCodex && response.StatusCode == http.StatusUnauthorized {
		// 401 判定必须早于 WriteHeader:响应头一旦发出便不可改写(设计 spec §4.6)。
		interceptLocalCodexUnauthorized(w, response)
		return
	}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: 本任务新增 4 个测试 PASS,Plan 1(及 Plan 3)既有 relay 测试无回归(claude 路径 provider.CredentialSource 恒空,不受拦截分支影响)。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
gofmt -l internal/ && git diff --check
git add internal/backend/relay/
git commit -m "feat(relay): 中继路径支持本机 Codex 账号渠道"
```

---

### Task 5: 模型发现私有端点分支 + ProviderModelDiscoveryRequest.CredentialSource

**Files:**
- Modify: `internal/client/provider_models.go`(DTO 加字段 + 早退分支)
- Create: `internal/client/provider_models_local_codex.go`
- Test: `internal/client/provider_models_local_codex_test.go`(新建)

**Interfaces:**
- Consumes: `codexauth.Token()/MarkInvalid()`;既有 `readLimitedProviderDiscoveryBody`、`providerDiscoveryErrorMessage`、`redactProviderDiscoverySecrets`、`providerModelDiscoveryHTTPError`、`netproxy.NewHTTPClient`。
- Produces(Plan 5 消费,契约已定死):
  - `ProviderModelDiscoveryRequest.CredentialSource string`(json tag `credentialSource`;bridge 侧 `internal/bridge/proxy.go:22` 是类型别名,自动透传,**无需改 bridge**)
  - `credentialSource == "local-codex"` 时:忽略 APIKey 非空校验,GET `https://chatgpt.com/backend-api/codex/models?client_version=<ver>`,响应 `{"models":[...]}` 独立解析,鉴权 `codexauth.Token()`,错误打码把 token 传入 `redactProviderDiscoverySecrets`。

背景(锚点审计 #18-#22):现有两条路径都走不通——`providerModelsEndpoint` 第 293 行显式 `parsed.RawQuery = ""` 必丢 `client_version`(缺失即 400 `Field required`);响应结构在 51-59 行写死 `{"data":[...]}` 且 222-223 行硬校验 `payload.Data == nil`。故走独立分支、独立解析。插入点在 `DiscoverProviderModels` 的 providerType 归一化(77-80 行)之后、apiKey 非空校验(81-84 行)**之前**——同时绕开「访问密钥不能为空」报错。76 行的 `_ = s` 保留:codexauth 是包级单例,无需依赖注入(审计表最后一行,推翻 spec §4.5 的注入设想)。私有端点模型条目的字段名无公开契约,解析做宽松兼容(字符串条目直接作 ID;对象条目按 id/slug/model/name 取首个非空),Task 6 用真实账号 smoke 验证。

- [ ] **Step 1: 写失败测试**

`internal/client/provider_models_local_codex_test.go`(文件头部同样粘贴 Task 3 Step 1 的 `fakeCodexJWT` / `writeCodexAuthFixture` 两个 helper,包名 `client`):

```go
package client

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/codexauth"
)

// （此处粘贴与 Task 3 Step 1 相同的 fakeCodexJWT / writeCodexAuthFixture 两个 helper）

func loginLocalCodexFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()
	return token
}

func TestDiscoverLocalCodexSkipsAPIKeyCheckAndGuidesLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("未登录应引导 codex login 而非报密钥为空,得到 %v", err)
	}
	_, err = service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "anthropic", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "openai") {
		t.Fatalf("anthropic + local-codex 应拒绝,得到 %v", err)
	}
}

func TestDiscoverLocalCodexFetchesPrivateEndpoint(t *testing.T) {
	token := loginLocalCodexFixture(t)
	var gotAuth, gotVersion string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.URL.Query().Get("client_version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.6-luna","display_name":"GPT-5.6 Luna"},{"id":"gpt-5.5"},"gpt-5.4"]}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	result, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("鉴权头 = %q", gotAuth)
	}
	if gotVersion == "" {
		t.Fatal("client_version 参数不能缺失(缺失上游即 400)")
	}
	ids := make([]string, 0, len(result.Models))
	for _, model := range result.Models {
		ids = append(ids, model.ID)
	}
	// 按 displayName 小写排序:gpt-5.4 < gpt-5.5 < gpt-5.6 luna
	want := []string{"gpt-5.4", "gpt-5.5", "gpt-5.6-luna"}
	for index := range want {
		if ids[index] != want[index] {
			t.Fatalf("模型解析/排序不对: %v", ids)
		}
	}
}

func TestDiscoverLocalCodex401MarksInvalidated(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"token_invalidated"}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("401 应引导重新登录,得到 %v", err)
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestDiscoverLocalCodexRedactsTokenInErrors(t *testing.T) {
	token := loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"forbidden for bearer ` + token + `"}}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil {
		t.Fatal("403 应报错")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("错误文案泄漏 token: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("错误文案应打码: %v", err)
	}
}

func TestParseLocalCodexModelListToleratesShapes(t *testing.T) {
	models, err := parseLocalCodexModelList([]byte(
		`{"models":["gpt-5.4",{"slug":"gpt-5.5"},{"id":"gpt-5.5"},{"note":"无可识别字段"},{"model":"m1","title":"M One"}]}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// gpt-5.5 去重、无可识别字段条目跳过 → 3 条
	if len(models) != 3 {
		t.Fatalf("models = %#v", models)
	}
	if _, err := parseLocalCodexModelList([]byte(`{"data":[]}`)); err == nil {
		t.Fatal("缺少 models 数组应报错")
	}
	if _, err := parseLocalCodexModelList([]byte(`{"models":[]}`)); err == nil {
		t.Fatal("空模型列表应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/client/ -run 'LocalCodex' -v`
Expected: 编译失败(`ProviderModelDiscoveryRequest.CredentialSource`、`localCodexModelsURLOverride`、`parseLocalCodexModelList` 未定义)。

- [ ] **Step 3: provider_models.go 两处修改**

`ProviderModelDiscoveryRequest`(29-36 行)追加字段:

```go
	CredentialSource     string `json:"credentialSource"`
```

`DiscoverProviderModels`(75 行起)在 providerType 校验(78-80 行)之后、`apiKey := strings.TrimSpace(input.APIKey)`(81 行)**之前**插入:

```go
	if strings.TrimSpace(input.CredentialSource) == localCodexCredentialSource {
		// 本机账号渠道无静态密钥,绕开 apiKey 非空校验,走私有端点独立分支。
		if providerType != "openai" {
			return ProviderModelDiscoveryResult{}, errors.New("本机 Codex 账号渠道仅支持 openai 类型")
		}
		return discoverLocalCodexModels()
	}
```

- [ ] **Step 4: 实现 provider_models_local_codex.go**

```go
// provider_models_local_codex.go 实现本机 Codex 账号(ChatGPT 订阅)的模型发现。
// 私有端点响应结构是 {"models":[...]} 而非标准 {"data":[...]},且必须携带
// client_version 查询参数(缺失即 400),故独立于通用发现路径实现。
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"cursor/internal/codexauth"
	"cursor/internal/netproxy"
)

const (
	// localCodexCredentialSource 与 serverconfig.CredentialSourceLocalCodex 同值。
	localCodexCredentialSource = "local-codex"
	localCodexModelsURL        = "https://chatgpt.com/backend-api/codex/models"
	// localCodexClientVersion:端点要求该参数存在(缺失 → 400 Field required),
	// 取值采用实测通过的 Codex CLI 版本号(设计 spec §3.3 UA 实测),语义未见约束。
	localCodexClientVersion = "0.146.0"
)

// localCodexModelsURLOverride 仅供测试注入假上游;生产恒为空。
var localCodexModelsURLOverride = ""

// localCodexModelEntry 覆盖私有端点模型条目可能出现的字段名。该端点无公开
// 契约,字段按宽松兼容处理,真实响应以 Task 6 smoke 实测为准。
type localCodexModelEntry struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Model       string `json:"model"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Title       string `json:"title"`
}

func discoverLocalCodexModels() (ProviderModelDiscoveryResult, error) {
	token := codexauth.Token()
	if strings.TrimSpace(token) == "" {
		return ProviderModelDiscoveryResult{}, errors.New("未检测到本机 Codex 登录，请先运行 codex login")
	}
	endpoint := localCodexModelsURL
	if localCodexModelsURLOverride != "" {
		endpoint = localCodexModelsURLOverride
	}
	endpoint += "?client_version=" + localCodexClientVersion
	ctx, cancel := context.WithTimeout(context.Background(), providerModelDiscoveryTimeout)
	defer cancel()
	models, err := fetchLocalCodexModels(ctx, netproxy.NewHTTPClient(providerModelDiscoveryTimeout), endpoint, token)
	if err != nil {
		return ProviderModelDiscoveryResult{}, err
	}
	return ProviderModelDiscoveryResult{Endpoint: endpoint, Models: models}, nil
}

func fetchLocalCodexModels(ctx context.Context, client *http.Client, endpoint string, token string) ([]ProviderModelOption, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("创建模型列表请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("拉取模型列表超时")
		}
		return nil, fmt.Errorf("拉取模型列表失败: %w", err)
	}
	defer response.Body.Close()
	body, err := readLimitedProviderDiscoveryBody(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, buildLocalCodexModelsError(response.StatusCode, body, token)
	}
	return parseLocalCodexModelList(body)
}

// buildLocalCodexModelsError 处理非 2xx:401 标记失效并引导重新登录;
// 其余错误文案一律经 redactProviderDiscoverySecrets 打码(凭据铁律)。
func buildLocalCodexModelsError(statusCode int, body []byte, token string) error {
	if statusCode == http.StatusUnauthorized {
		if strings.Contains(strings.ToLower(string(body)), "token_invalidated") {
			codexauth.MarkInvalid()
		}
		return &providerModelDiscoveryHTTPError{
			statusCode: statusCode,
			message:    "本机 Codex 登录态已失效，请重新运行 codex login 后重试",
		}
	}
	message := providerDiscoveryErrorMessage(body)
	if message == "" {
		message = http.StatusText(statusCode)
	}
	message = redactProviderDiscoverySecrets(message, token, nil)
	return &providerModelDiscoveryHTTPError{statusCode: statusCode, message: message}
}

func parseLocalCodexModelList(body []byte) ([]ProviderModelOption, error) {
	var payload struct {
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("模型列表接口未返回兼容的 JSON 数据")
	}
	if payload.Models == nil {
		return nil, errors.New("模型列表响应缺少 models 数组")
	}
	models := make([]ProviderModelOption, 0, len(payload.Models))
	seen := make(map[string]struct{}, len(payload.Models))
	for _, raw := range payload.Models {
		option, ok := parseLocalCodexModelEntry(raw)
		if !ok {
			continue
		}
		if _, exists := seen[option.ID]; exists {
			continue
		}
		seen[option.ID] = struct{}{}
		models = append(models, option)
	}
	if len(models) == 0 {
		return nil, errors.New("模型列表响应未包含可识别的模型条目")
	}
	sort.SliceStable(models, func(left int, right int) bool {
		leftName := strings.ToLower(models[left].DisplayName)
		rightName := strings.ToLower(models[right].DisplayName)
		if leftName == rightName {
			return models[left].ID < models[right].ID
		}
		return leftName < rightName
	})
	return models, nil
}

func parseLocalCodexModelEntry(raw json.RawMessage) (ProviderModelOption, bool) {
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		id := strings.TrimSpace(asString)
		if id == "" {
			return ProviderModelOption{}, false
		}
		return ProviderModelOption{ID: id, DisplayName: id}, true
	}
	var entry localCodexModelEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return ProviderModelOption{}, false
	}
	id := firstNonEmptyString(entry.ID, entry.Slug, entry.Model, entry.Name)
	if id == "" {
		return ProviderModelOption{}, false
	}
	return ProviderModelOption{ID: id, DisplayName: firstNonEmptyString(entry.DisplayName, entry.Title, id)}, true
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/client/ -v`
Expected: 本任务新增 5 个测试 PASS,既有 provider_models 测试无回归(普通渠道路径未动)。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./...
gofmt -l internal/ && git diff --check
git add internal/client/
git commit -m "feat(client): 本机 Codex 账号私有端点模型发现"
```

---

### Task 6: 全链路验证、禁令扫描与真实账号 smoke(须用户知情)

**Files:**
- Create: `internal/client/local_codex_smoke_test.go`(环境变量门禁)
- Create: `internal/backend/agent/model/local_codex_smoke_test.go`(环境变量门禁)

- [ ] **Step 1: 添加环境变量门禁的真实账号 smoke 测试**

`internal/client/local_codex_smoke_test.go`(只读 models 端点,**不消耗推理配额**;使用真实 HOME,故不设 t.Setenv):

```go
package client

import (
	"os"
	"testing"

	"cursor/internal/codexauth"
)

// TestLocalCodexRealModelsSmoke 用真实本机凭据验证私有 models 端点契约
// (client_version 必需、{"models":[...]} 结构、条目字段名)。只读请求,
// 不消耗推理配额,但仍须用户知情:设置环境变量方可执行。
func TestLocalCodexRealModelsSmoke(t *testing.T) {
	if os.Getenv("CURSORHUB_LOCAL_CODEX_SMOKE") == "" {
		t.Skip("真实账号 smoke:须用户知情并设置 CURSORHUB_LOCAL_CODEX_SMOKE=1")
	}
	state := codexauth.Load()
	if state.Status != codexauth.StatusOK {
		t.Skipf("本机 Codex 登录态不可用: %s", state.Status)
	}
	result, err := discoverLocalCodexModels()
	if err != nil {
		t.Fatalf("真实模型发现失败: %v", err)
	}
	if len(result.Models) == 0 {
		t.Fatal("真实端点未返回模型")
	}
	for _, model := range result.Models {
		t.Logf("model: id=%s display=%s", model.ID, model.DisplayName)
	}
}
```

`internal/backend/agent/model/local_codex_smoke_test.go`(**消耗少量推理配额**,独立环境变量门禁):

```go
package modeladapter

import (
	"context"
	"os"
	"testing"
	"time"

	"cursor/internal/codexauth"
)

// TestLocalCodexRealResponsesSmoke 用真实凭据验证 responses 私有端点全链路:
// 裁剪(故意携带违禁参数)、URL 覆写、SSE 解析。消耗少量真实订阅配额,
// 须用户明确同意后设置环境变量执行。
func TestLocalCodexRealResponsesSmoke(t *testing.T) {
	if os.Getenv("CURSORHUB_LOCAL_CODEX_SMOKE_RESPONSES") == "" {
		t.Skip("真实推理 smoke:消耗订阅配额,须用户同意并设置 CURSORHUB_LOCAL_CODEX_SMOKE_RESPONSES=1")
	}
	state := codexauth.Load()
	if state.Status != codexauth.StatusOK {
		t.Skipf("本机 Codex 登录态不可用: %s", state.Status)
	}
	adapter := NewOpenAIAdapter()
	req := StreamRequest{
		Provider:                  "openai",
		BaseURL:                   "https://chatgpt.com/backend-api/codex",
		APIKey:                    codexauth.Token(),
		ModelID:                   "gpt-5.5",
		ProviderModelID:           "gpt-5.5",
		OpenAIEndpoint:            "/v1/responses",
		CredentialSource:          LocalCodexCredentialSource,
		ProviderStreamIdleTimeout: 2 * time.Minute,
		RequestBodyOverride: map[string]any{
			"model": "gpt-5.5",
			"input": []any{map[string]any{
				"role":    "user",
				"content": []any{map[string]any{"type": "input_text", "text": "仅回复 pong"}},
			}},
			// 故意携带违禁参数与错误的 store/stream:验证裁剪与覆写后仍 200。
			"temperature": 0.7,
			"store":       true,
			"stream":      false,
		},
	}
	var eventCount int
	err := adapter.Stream(context.Background(), req, func(ModelEvent) error {
		eventCount++
		return nil
	})
	if err != nil {
		t.Fatalf("真实推理请求失败: %v", err)
	}
	if eventCount == 0 {
		t.Fatal("未收到任何模型事件")
	}
	t.Logf("smoke 通过,收到 %d 个模型事件", eventCount)
}
```

- [ ] **Step 2: 全量验证基线(收集证据,不凭感觉)**

```bash
go build ./... && go test ./...
gofmt -l internal/
git diff --check
cd frontend && npm run build && cd ..
```

Expected: 全绿;`gofmt -l` 无输出;前端构建通过(本计划未动前端,此项是回归确认)。把每条命令的实际输出记录进任务汇报。

- [ ] **Step 3: 命名禁令与 commit 规范扫描**

```bash
grep -rniE 'z[-_]?switch' internal/ frontend/src/ docs/superpowers/plans/2026-08-08-multi-client-relay-v1-plan4-local-account.md
git log --format='%an <%ae> %s' -8
git log -8 --format=%B | grep -iE 'co-authored|generated'
```

Expected: 第一条命令无任何输出(两份设计 spec 不在扫描范围,属历史记录);第二条全部为 `jiji262 <168751+jiji262@users.noreply.github.com>` 且摘要符合 `<type>(scope): 中文摘要`;第三条无输出(无署名尾注)。

- [ ] **Step 4: 凭据泄漏抽查**

```bash
grep -rn "access_token\|refresh_token\|id_token" internal/backend/server/config/ internal/backend/relay/*.go internal/client/provider_models*.go | grep -v _test.go
grep -rn "codexauth.Token()" internal/ | grep -v _test.go
```

Expected: 第一条仅命中注释(若有);第二条的每个命中点逐一确认 token 只进入 `Authorization` 头或 `resolved.APIKey`,绝无进入日志、错误文案拼接、Config 写入。核对结论记录进任务汇报。

- [ ] **Step 5: 真实账号 smoke(前置:向用户说明并获同意)**

执行前**必须停下向用户说明**:models smoke 只读不耗配额;responses smoke 会消耗少量真实 ChatGPT 订阅配额;两者都要求本机已 `codex login`。用户同意后执行:

```bash
CURSORHUB_LOCAL_CODEX_SMOKE=1 go test ./internal/client/ -run TestLocalCodexRealModelsSmoke -v
CURSORHUB_LOCAL_CODEX_SMOKE_RESPONSES=1 go test ./internal/backend/agent/model/ -run TestLocalCodexRealResponsesSmoke -v
```

Expected: 两个测试 PASS,models smoke 的 `t.Logf` 输出真实模型清单(与设计 spec §3.5 的 9 模型清单对照,条目字段名若与宽松解析假设不符,回 Task 5 修正 `localCodexModelEntry` 后重跑)。用户拒绝或本机无登录态时:记录「未执行 + 原因」,完成度表述降级为「单测全绿、真实端点未验证」,**不得声称全链路已验证**。

- [ ] **Step 6: Commit**

```bash
git add internal/client/local_codex_smoke_test.go internal/backend/agent/model/local_codex_smoke_test.go
git commit -m "test(model,client): 本机 Codex 渠道环境变量门禁真实账号 smoke"
```

---

## 对 Plan 5 的交接契约(本计划不实现,列此定界)

Plan 5 Task 9(本机账号置顶卡片与 ModelEditor 变体)消费本计划交付物时,前端侧须完成以下对称改动(锚点为 `frontend/src/state/appState.js` 本分支实证行号,审计 #31-#33):

1. `normalizeProvider`(487-502 行):apiKey 旁新增 `credentialSource: asString(raw.credentialSource)`;**不得**把 credentialSource 写进任何持久化的凭据字段。
2. 两处 apiKey 非空校验(581-583 行 `validateProviders`、645-647 行 `validateModelAdapters`)同步放开:`credentialSource === "local-codex"` 时允许 apiKey 为空;`flattenProvidersToModelAdapters`(611 行)须透传 credentialSource,否则第二处校验放不开。
3. `buildModelAdapterIdentityKey`(163-171 行)与 `buildModelAdapterTestRequestHash`(183-204 行)把 apiKey 编进 key(167、188 行):本机账号渠道以 credentialSource 替代空 apiKey 参与 hash,否则测速缓存/去重 key 碰撞。
4. 模型发现调用:`DiscoverProviderModels` 请求体带 `credentialSource: "local-codex"`、`apiKey: ""`;错误文案直接展示(后端已打码)。
5. 「已启用」态判定:`appState.providers` 中存在 `credentialSource === "local-codex"` 的 Provider(canonical contract 前端消费铁律)。
6. 本机账号状态展示走 Plan 2 的 `GetLocalAccountStatus`(Codex 半边 `LocalCodexAccountState`,Claude 半边 `LocalClaudeAccountInfo`),与本计划无接口。

## Self-Review 记录

- 锚点逐条对照 r7-anchor-audit.md 复核:types.go 全部采用漂移后行号(221/237/245/366/537/562);runtime 第三道门禁(#28-b)、ResolvedChannel 判据链(#30-b)、relay 空 Bearer(#23-b)三个 spec 遗漏项均已入任务。
- 契约核对:codexauth 四函数签名、AccountState 字段、DTO `CredentialSource` json tag、私有端点 URL 与响应结构,均与裁定版契约逐字一致;未发明 canonical contract 之外的服务方法。
- 凭据铁律核对:token 仅出现在 `Authorization` 头、`resolved.APIKey`(内存)与打码函数入参;config/yaml/日志/错误文案无泄漏路径;identityParts 与 ChannelID hash 输入均不含 token(apiKey 恒空 + credentialSource 参与 identity)。
- 任务依赖:T1 → T2 → T3 → T4/T5(T4、T5 均只依赖 T1-T3,彼此独立)→ T6;每任务收尾可编译、测试自洽,无循环依赖。
