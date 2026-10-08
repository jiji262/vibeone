# Silk 可复制功能 · 第 0 批 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 修掉 main 上两个未发布的回归（测速哈希两端不一致、config.yaml 出错清空 Provider），并补上两项零风险改进（Responses→Chat 剔除非 function 工具、Go 与前端客户端常量对齐测试）。

**Architecture:** 四个任务改动的文件互不重叠，可在独立 worktree 并行实现，最后合并到 `feat/silk-copy`。每个任务只改出错路径或只加测试，正常路径行为逐字节不变。

**Tech Stack:** Go 1.26（`go test`）、Vue 3 + node:test（`npm test`）、Wails v3 bindings。

**Spec:**
- `docs/superpowers/specs/2026-10-07-silk-copy-design.md`（执行约定）
- `docs/research/2026-10-07-silk-copy-plan.md` §3、§4 第 0 批（功能设计）

## Global Constraints

- 仓库根：`~/codes/vibeone`；分支 `feat/silk-copy`；Go 模块名 `cursor`。
- 提交身份用 repo-local 的 `jiji262 <168751+jiji262@users.noreply.github.com>`；提交格式 `<type>(scope): 中文摘要`（动词开头、≤50 字、不加句号）；**不加** `Co-Authored-By` 与任何 AI 署名；不推送。
- 编码上限：函数 ≤50 行，文件 ≤300 行，嵌套 ≤3，位置参数 ≤3；禁止魔法数字；注释用简体中文、简洁。
- 兼容红线：
  - config.yaml 不新增枚举值；
  - Provider ID、模型 ID、渠道 ID 的哈希输入不变；
  - Wails DTO 新字段一律 `omitempty`；
  - `catalog.json` 只能由 `npm run build` 生成，不手改。
- 前端测试文件 import 顺序固定：`node:test` → `node:assert/strict` → `./wailsSetup.mjs`（需要时）→ 业务模块。
- worktree 准备（前端测试需要）：
  ```bash
  ln -s ~/codes/vibeone/frontend/node_modules frontend/node_modules
  cp -R ~/codes/vibeone/frontend/bindings frontend/bindings
  ```
  `frontend/bindings` 是生成物，不提交。
- 关键修复要做变异检验：把修复改回旧写法，新测试必须变红；然后恢复。在报告里贴出变红那次的输出。

---

### Task 1: 测速 requestHash 前后端对齐（C20-0）

**问题**：前端 `frontend/src/state/appState.js:199-221` 的 `buildModelAdapterTestRequestHash` 比 Go `internal/client/model_adapter_benchmark.go:656-679` 多两段（`promptCacheMode`、`anthropicImagePlacement`，由 44d5539 加入），两端哈希永远不同；按哈希兜底找回测速结果的路径全部失效。测速请求不使用这两个字段，所以修法是前端删掉这两段，以 Go 为准（方案 A）。

**Files:**
- Create: `internal/client/testdata/request_hash_golden.json`（两端共用的夹具与期望值）
- Create: `internal/client/model_adapter_hash_golden_test.go`
- Create: `frontend/tests/requestHashGolden.test.mjs`
- Modify: `frontend/src/state/appState.js:199-221`

**Interfaces:**
- Consumes: Go `buildModelAdapterTestRequestHash(serverconfig.ModelAdapterConfig) string`（不改）；JS `buildModelAdapterTestRequestHash(source)`（export，签名不变）。
- Produces: 夹具文件格式 `{"cases":[{"name":string,"adapter":ModelAdapterConfig 的 JSON,"hash":string}]}`，字段名与 Go `json` tag 一致（camelCase）。

- [ ] **Step 1：写夹具。** 新建 `internal/client/testdata/request_hash_golden.json`，`hash` 先留空串（第 3 步回填）：

```json
{
  "cases": [
    {"name": "openai-defaults", "adapter": {"type": "openai", "baseURL": "https://api.example.com/v1", "apiKey": "sk-test-1", "modelID": "gpt-5.6-sol", "displayName": "GPT Sol", "openAIEndpoint": "/v1/responses"}, "hash": ""},
    {"name": "openai-ignores-cache-mode", "adapter": {"type": "openai", "baseURL": "https://api.example.com/v1", "apiKey": "sk-test-1", "modelID": "gpt-5.6-sol", "displayName": "GPT Sol", "openAIEndpoint": "/v1/responses", "promptCacheMode": "off"}, "hash": ""},
    {"name": "anthropic-extras", "adapter": {"type": "anthropic", "baseURL": "https://api.anthropic.com", "apiKey": "sk-ant-test", "modelID": "claude-opus-5", "displayName": "Opus", "anthropicExtraParamsEnabled": true, "anthropicExtraParamsJSON": "{\"top_k\":5}", "customHeadersEnabled": true, "customHeadersJSON": "{\"X-Test\":\"1\"}", "anthropicMaxTokens": 32000, "anthropicThinkingEffort": "high", "anthropicImagePlacement": "preserve"}, "hash": ""},
    {"name": "local-codex", "adapter": {"type": "openai", "baseURL": "https://chatgpt.com/backend-api/codex", "credentialSource": "local-codex", "modelID": "gpt-5.6-luna", "displayName": "gpt-5.6-luna", "reasoningEffort": "medium", "openAIEndpoint": "/v1/responses"}, "hash": ""}
  ]
}
```

  `preserve` 是 `ANTHROPIC_IMAGE_PLACEMENT_PRESERVE`（appState.js:50），非默认值。`openai-ignores-cache-mode` 与 `openai-defaults` 的期望哈希必须相同。

- [ ] **Step 2：写 Go 黄金值测试。**

```go
package client

import (
	"encoding/json"
	"os"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

type requestHashGoldenFile struct {
	Cases []struct {
		Name    string                          `json:"name"`
		Adapter serverconfig.ModelAdapterConfig `json:"adapter"`
		Hash    string                          `json:"hash"`
	} `json:"cases"`
}

// TestRequestHashMatchesFrontendGolden 钉住前后端测速哈希一致:
// 前端 frontend/tests/requestHashGolden.test.mjs 读同一份夹具,任一端增删字段都会让其中一边变红。
func TestRequestHashMatchesFrontendGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/request_hash_golden.json")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	var golden requestHashGoldenFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("decode golden: %v", err)
	}
	for _, testCase := range golden.Cases {
		if got := buildModelAdapterTestRequestHash(testCase.Adapter); got != testCase.Hash {
			t.Errorf("%s: hash = %s, want %s", testCase.Name, got, testCase.Hash)
		}
	}
}
```

- [ ] **Step 3：运行并回填期望值。** 运行：`go test ./internal/client/ -run '^TestRequestHashMatchesFrontendGolden$' -v`。预期 FAIL，错误信息里给出每个 case 的实际哈希（Go 是基准实现）。把实际值填回 JSON 的 `hash`，再运行，预期 PASS。

- [ ] **Step 4：写 JS 黄金值测试（先红）。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import { buildModelAdapterTestRequestHash } from "../src/state/appState.js";

const golden = JSON.parse(
  readFileSync(new URL("../../internal/client/testdata/request_hash_golden.json", import.meta.url), "utf8"),
);

test("测速哈希与 Go 端黄金值一致", () => {
  for (const testCase of golden.cases) {
    assert.equal(buildModelAdapterTestRequestHash(testCase.adapter), testCase.hash, testCase.name);
  }
});
```

  运行：`cd frontend && node --test tests/requestHashGolden.test.mjs`。预期 FAIL（前端多两段）。

- [ ] **Step 5：修前端哈希。** 在 `appState.js` 的 `buildModelAdapterTestRequestHash` 数组里删除下面两行，其余顺序不动：

```js
    adapter.type === "openai" ? asString(adapter.promptCacheMode || PROMPT_CACHE_MODE_AUTO) : "",
    adapter.type === "anthropic" ? asString(adapter.anthropicImagePlacement || ANTHROPIC_IMAGE_PLACEMENT_AUTO) : "",
```

  删除后，在函数上方加一行注释：「段序与 Go buildModelAdapterTestRequestHash 一一对应，由 requestHashGolden 测试钉住」。如果 `PROMPT_CACHE_MODE_AUTO` 或 `ANTHROPIC_IMAGE_PLACEMENT_AUTO` 因此在本文件里不再被引用，保留其 export，不要删除常量。

- [ ] **Step 6：验证。**
  - `cd frontend && node --test tests/requestHashGolden.test.mjs`：预期 PASS。
  - `npm test`：全部 PASS，包括 `modelEditorLocalAccount.test.mjs`。
  - `go test ./internal/client/ -run 'RequestHash'`：PASS。
  - 若还有其他 case 两端不一致（不止这两段），停下来报告差异，不要扩大修改范围。
  - 变异检验：恢复删除的任一行，JS 测试必须变红。

- [ ] **Step 7：提交。** `git add internal/client/testdata/request_hash_golden.json internal/client/model_adapter_hash_golden_test.go frontend/tests/requestHashGolden.test.mjs frontend/src/state/appState.js && git commit -m "fix(models): 对齐前后端测速哈希并加黄金值测试"`

---

### Task 2: config.yaml 出错时保留上次有效配置（C23）

**问题**：`internal/backend/server/config/store.go:118-125` 在解析失败或 `NormalizeConfig` 失败时调用 `recoverCorruptLocked`，先把原文件改名，再写回默认配置。于是热重载（`manager.go:199-233`）下一个周期加载到默认配置，运行中的全部 Provider 被清空，界面零提示。另外 `SaveLastAgentModelHash` 会在用户改文件的中途用旧配置覆盖它。

**目标行为**：
1. 加载失败时**不改原文件、不写默认值**，只另存一份内容去重的 `.corrupt-<纳秒>` 副本；
2. 热重载失败时保留内存中上次有效的配置；启动期失败时以默认配置运行，并标记为降级态；
3. 降级态下，后台写入（`SaveLastAgentModelHash`）只改内存、不写盘；用户显式保存照常写盘，写盘前确保磁盘上无法加载的原文已有副本；
4. 用户修正文件后，热重载自动恢复并清除降级态；
5. 降级态经 `ProxyState` 的 omitempty 字段下发，前端在主布局顶部显示一条警告横幅。

**Files:**
- Create: `internal/backend/server/config/store_corrupt.go`（副本写入与去重，控制 store.go 行数）
- Modify: `internal/backend/server/config/store.go`（删除 `recoverCorruptLocked`，改调新函数；更新 `CorruptConfigError` 文案与注释）
- Modify: `internal/backend/server/config/manager.go`（降级态、失败指纹、`Health()`）
- Create: `internal/backend/server/config/manager_health_test.go`
- Modify: `internal/backend/server/config/store_permissions_test.go`（`TestLoadQuarantinesCorruptConfig` 改为断言原文不变）
- Modify: `internal/backend/host.go`（新增 `ConfigHealth()` 透传）
- Modify: `internal/client/lifecycle.go`、`internal/client/lifecycle_state.go`（`ProxyState` 三个 omitempty 字段）
- Create: `frontend/src/state/configHealth.js`（纯函数）、`frontend/tests/configHealth.test.mjs`
- Create: `frontend/src/components/ConfigHealthBanner.vue`
- Modify: `frontend/src/state/appState.js`（在应用 proxy state 的地方，约 :1151，写入 `appState.configHealth`）、`frontend/src/layouts/MainLayout.vue`（挂横幅）
- Modify: `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json`；`catalog.json` 由 `npm run build` 生成

**Interfaces:**
- Produces（Go）：
  - `type ConfigHealth struct { Degraded bool; Error string; BackupPath string }`（json 小驼峰）；
  - `func (m *Manager) Health() ConfigHealth`；
  - `func (s *Store) ArchiveIfUnloadable() (string, error)`；
  - `func (h *backend.Host) ConfigHealth() serverconfig.ConfigHealth`。
- Produces（ProxyState）：
  - `ConfigDegraded bool json:"configDegraded,omitempty"`
  - `ConfigError string json:"configError,omitempty"`
  - `ConfigBackupPath string json:"configBackupPath,omitempty"`
- Produces（前端）：`configHealthFromState(state) → { degraded, error, backupPath }`。

- [ ] **Step 1：写 store 失败测试。** 在 `store_permissions_test.go` 改写 `TestLoadQuarantinesCorruptConfig`，并新增两条测试：

```go
// TestLoadQuarantinesCorruptConfig 钉住:加载失败只另存副本,原文件逐字节不变、不写默认值,
// 用户修正原文件后即可直接生效。
func TestLoadQuarantinesCorruptConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "providers: [not-a-mapping\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, err := NewStore(path, "").Load(context.Background())
	var corrupt *CorruptConfigError
	if !errors.As(err, &corrupt) {
		t.Fatalf("期望 CorruptConfigError,实际 %v", err)
	}
	if cfg.BackendListenAddr != DefaultConfig().BackendListenAddr {
		t.Fatalf("加载失败应返回默认配置,实际 %+v", cfg)
	}
	if !strings.HasPrefix(corrupt.BackupPath, path+".corrupt-") {
		t.Fatalf("副本路径不符: %q", corrupt.BackupPath)
	}
	for _, target := range []string{corrupt.BackupPath, path} {
		saved, readErr := os.ReadFile(target)
		if readErr != nil || string(saved) != original {
			t.Fatalf("%s 应与原文逐字节相同: %v / %q", target, readErr, string(saved))
		}
	}
	assertOwnerOnly(t, corrupt.BackupPath)
}

// TestRepeatedCorruptLoadKeepsSingleCopy 钉住:Store.Load 被高频调用,同一内容只能留一份副本。
func TestRepeatedCorruptLoadKeepsSingleCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("providers: [x\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := NewStore(path, "")
	for range 3 {
		_, _ = store.Load(context.Background())
	}
	copies, _ := filepath.Glob(path + ".corrupt-*")
	if len(copies) != 1 {
		t.Fatalf("同一内容应只有 1 份副本,实际 %d: %v", len(copies), copies)
	}
}

// TestSemanticInvalidConfigIsPreservedToo 钉住:语义校验失败(未知 client)同样不改原文。
func TestSemanticInvalidConfigIsPreservedToo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	original := "clients:\n  not-a-client:\n    enabled: true\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := NewStore(path, "").Load(context.Background())
	var corrupt *CorruptConfigError
	if !errors.As(err, &corrupt) {
		t.Fatalf("期望 CorruptConfigError,实际 %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != original {
		t.Fatalf("原文被改动: %q", string(saved))
	}
}
```

  先确认 `clients: not-a-client` 确实会让 `NormalizeConfig` 报错（见 `types_client_binding.go` 中对未知 client 的校验）。如果不会，换成另一个必然触发语义错误的最小 YAML。运行：`go test ./internal/backend/server/config/ -run 'Corrupt|Semantic'`，预期 FAIL。

- [ ] **Step 2：实现副本写入（store_corrupt.go）并替换 recoverCorruptLocked。**

```go
package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"
)

// preserveUnloadableLocked 处理无法加载的配置:另存一份内容去重的副本,但不改原文件、不写默认值。
// 原文件保持原样,用户修正后热重载即可生效;副本只是保险,防止之后的显式保存覆盖掉用户唯一的一份配置。
func (store *Store) preserveUnloadableLocked(data []byte, cause error) (Config, error) {
	backupPath, err := store.writeCorruptCopyLocked(data)
	if err != nil {
		backupPath = ""
	}
	return DefaultConfig(), &CorruptConfigError{BackupPath: backupPath, Err: cause}
}

// writeCorruptCopyLocked 写一份 .corrupt-<纳秒> 副本;已有相同内容的副本时直接复用,
// 因为 Store.Load 会被高频调用,不去重就会无限堆积文件。
func (store *Store) writeCorruptCopyLocked(data []byte) (string, error) {
	existing, _ := filepath.Glob(store.path + ".corrupt-*")
	for _, candidate := range existing {
		if saved, err := os.ReadFile(candidate); err == nil && bytes.Equal(saved, data) {
			return candidate, nil
		}
	}
	backupPath := fmt.Sprintf("%s.corrupt-%d", store.path, time.Now().UnixNano())
	if err := os.WriteFile(backupPath, data, configFileMode); err != nil {
		return "", fmt.Errorf("另存无法加载的配置失败: %w", err)
	}
	return backupPath, nil
}

// ArchiveIfUnloadable 在显式保存覆盖磁盘之前调用:磁盘上的原文无法加载时,先确保它有一份副本。
func (store *Store) ArchiveIfUnloadable() (string, error) {
	if store == nil {
		return "", nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	data, err := os.ReadFile(store.path)
	if err != nil {
		return "", nil
	}
	var current Config
	if yaml.Unmarshal(data, &current) == nil {
		if _, normalizeErr := NormalizeConfig(current); normalizeErr == nil {
			return "", nil
		}
	}
	return store.writeCorruptCopyLocked(data)
}
```

  在 `store.go`：
  - `Load` 中两处 `store.recoverCorruptLocked(...)` 改为 `store.preserveUnloadableLocked(data, ...)`；
  - 删除 `recoverCorruptLocked`；
  - 更新 `CorruptConfigError` 的注释与 `Error()` 文案：有副本时为「用户配置无法加载,原文件未改动(副本: %s),修正前沿用上次可用的配置: %v」；无副本时为「用户配置无法加载,原文件未改动,修正前沿用上次可用的配置: %v」。
  - 检查 store.go 中 `time` 包是否仍被使用，未使用则删除 import。

  运行 Step 1 的测试，预期 PASS。

- [ ] **Step 3：写 manager 失败测试（manager_health_test.go）。**

```go
package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// healthTestProviderYAML 是能通过 NormalizeConfig、且含 1 个 Provider 的最小配置(已在 HEAD 上实测可加载)。
const healthTestProviderYAML = `providers:
  - displayName: Probe
    type: openai
    baseURL: https://api.example.com/v1
    apiKey: sk-probe
    models:
      - modelID: gpt-probe
        displayName: gpt-probe
        enabled: true
`

func writeConfigFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	// 热重载按 (size, mtime) 判断变化,显式推进 mtime 避免同一时间粒度内写两次被视为未变。
	future := time.Now().Add(time.Duration(len(body)) * time.Second)
	_ = os.Chtimes(path, future, future)
}

func forceReload(manager *Manager) {
	manager.reloadMu.Lock()
	manager.lastReload = time.Time{}
	manager.reloadMu.Unlock()
}

// TestHotReloadFailureKeepsLastGoodConfig 钉住:运行中把 config.yaml 写坏,跨两个热重载周期
// Provider 不变、磁盘原文不变、进入降级态;修正后恢复并清除降级态。
func TestHotReloadFailureKeepsLastGoodConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	before := manager.Current()
	if len(before.Providers) != 1 {
		t.Fatalf("夹具应含 1 个 Provider,实际 %d", len(before.Providers))
	}
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	for range 2 {
		forceReload(manager)
		if got := manager.Current(); len(got.Providers) != 1 {
			t.Fatalf("热重载失败后 Provider 被清空")
		}
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("磁盘原文被改动: %q", string(saved))
	}
	if health := manager.Health(); !health.Degraded || health.BackupPath == "" {
		t.Fatalf("应进入降级态并给出副本路径: %+v", health)
	}
	writeConfigFile(t, path, healthTestProviderYAML)
	forceReload(manager)
	_ = manager.Current()
	if manager.Health().Degraded {
		t.Fatalf("修正后应清除降级态")
	}
}

// TestHotReloadFailureSkipsLastAgentModelHashWrite 钉住:降级态下后台写入只改内存,不覆盖用户正在改的文件。
func TestHotReloadFailureSkipsLastAgentModelHashWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	forceReload(manager)
	_ = manager.Current()
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("save hash: %v", err)
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("降级态下后台写入覆盖了用户文件: %q", string(saved))
	}
	if manager.LastAgentModelHash() != "hash-1" {
		t.Fatalf("内存中的 LastAgentModelHash 应已更新")
	}
}

// TestStartupWithUnloadableConfigRunsDegraded 钉住:启动期无法加载时 NewManager 不失败,
// 以默认配置运行并标记降级态,原文件不变。
func TestStartupWithUnloadableConfigRunsDegraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("启动期无法加载不应让 NewManager 失败: %v", err)
	}
	if !manager.Health().Degraded {
		t.Fatalf("应标记降级态")
	}
	if saved, _ := os.ReadFile(path); string(saved) != broken {
		t.Fatalf("原文被改动: %q", string(saved))
	}
}
```

  注意：首次 Load 会把补全默认值后的配置写回磁盘（`shouldPersistNormalizedConfig`），所以 NewManager 之后再写坏文件即可。运行：`go test ./internal/backend/server/config/ -run 'HotReload|Startup'`，预期 FAIL（`Health` 未定义）。

- [ ] **Step 4：实现 manager 降级态。** 在 `manager.go`：

```go
// ConfigHealth 描述磁盘上的 config.yaml 当前能否加载。
// Degraded 时内存里跑的是上次有效配置(启动期为默认配置),原文件保持不动。
type ConfigHealth struct {
	Degraded   bool   `json:"degraded"`
	Error      string `json:"error,omitempty"`
	BackupPath string `json:"backupPath,omitempty"`
}
```

  Manager 新增字段 `health ConfigHealth` 与 `failedSnapshot fileSnapshot`，都受 `reloadMu` 保护。

  - **`NewManager`**：`store.Load` 返回 `*CorruptConfigError`（用 `errors.As` 判断）时不返回错误，以默认配置建 manager；`snapshot` 与 `failedSnapshot` 都设为当前文件快照，`health` 设为降级态；记一行 `log.Printf`。其他错误照旧返回。
  - **`reloadIfChanged`**：
    - 快照等于 `manager.snapshot` 或 `manager.failedSnapshot` 时直接返回，避免对同一份坏文件每 500ms 重复读盘；
    - Load 返回 `*CorruptConfigError` 时：保留 current，设置 `health`，`failedSnapshot = nextSnapshot`，日志仍按 `reloadError` 去重；
    - 其他错误维持原逻辑；
    - 成功时清空 `health` 与 `failedSnapshot`。
  - **`Health()`**：在 `reloadMu` 下返回副本。
  - **`Save`**：若当前降级，先调用 `manager.store.ArchiveIfUnloadable()`（失败只记日志）；写盘成功后清空 `health` 与 `failedSnapshot`。
  - **`SaveLastAgentModelHash`**：若 `manager.Health().Degraded`，只更新内存（`current.LastAgentModelHash = normalizedValue; manager.setCurrent(current)`），返回 nil，不调用 Save。

  运行 Step 3 的测试与 `go test ./internal/backend/server/config/`，预期全部 PASS。

- [ ] **Step 5：经 ProxyState 下发。**
  - `internal/backend/host.go`：新增方法，`host == nil || host.configs == nil` 时返回零值。

    ```go
    func (host *Host) ConfigHealth() serverconfig.ConfigHealth {
        if host == nil || host.configs == nil {
            return serverconfig.ConfigHealth{}
        }
        return host.configs.Health()
    }
    ```

  - `internal/client/lifecycle.go`：给 `ProxyState` 末尾加三个字段（带中文注释）：

    ```go
    // ConfigDegraded 表示 config.yaml 当前无法加载,内存中沿用上次有效配置(启动期为默认配置)。
    ConfigDegraded bool `json:"configDegraded,omitempty"`
    // ConfigError 是 config.yaml 的加载失败原因。
    ConfigError string `json:"configError,omitempty"`
    // ConfigBackupPath 是无法加载时另存的副本路径。
    ConfigBackupPath string `json:"configBackupPath,omitempty"`
    ```

  - `internal/client/lifecycle_state.go` 的 `GetState`：`s.backendHost != nil` 时取 `ConfigHealth()` 填入这三个字段。
  - 加一条 `internal/client` 测试：用 `t.TempDir()` 构造一份坏配置的 Store，经 `backend.NewHost` 建 host 并挂到 service，断言 `GetState().ConfigDegraded == true`。照抄同包现有测试的构造方式，并确认包里已有 `testhome.Main`。若构造成本过高，改为测试 `Host.ConfigHealth()`（`internal/backend` 包）。
  - 运行：`go test ./internal/backend/ ./internal/client/`，预期 PASS。

- [ ] **Step 6：前端纯函数与测试。** `frontend/src/state/configHealth.js`：

```js
// 把 ProxyState 中 config.yaml 的健康字段整理成横幅需要的形状;字段缺失视为健康(旧后端不下发)。
export function configHealthFromState(state) {
  const source = state && typeof state === "object" ? state : {};
  return {
    degraded: source.configDegraded === true,
    error: typeof source.configError === "string" ? source.configError : "",
    backupPath: typeof source.configBackupPath === "string" ? source.configBackupPath : "",
  };
}
```

  `frontend/tests/configHealth.test.mjs`：

```js
import test from "node:test";
import assert from "node:assert/strict";
import { configHealthFromState } from "../src/state/configHealth.js";

test("旧后端不下发字段时视为健康", () => {
  assert.deepEqual(configHealthFromState({ running: true }), { degraded: false, error: "", backupPath: "" });
});

test("降级态带出原因与副本路径", () => {
  const view = configHealthFromState({ configDegraded: true, configError: "解析失败", configBackupPath: "/tmp/c.corrupt-1" });
  assert.deepEqual(view, { degraded: true, error: "解析失败", backupPath: "/tmp/c.corrupt-1" });
});
```

  运行：`cd frontend && node --test tests/configHealth.test.mjs`，预期 PASS。

- [ ] **Step 7：横幅与挂载。**
  - `appState.js`：初始状态加 `configHealth: { degraded: false, error: "", backupPath: "" }`（**不进** localStorage 缓存）；在应用 proxy state 的函数里（`appState.serviceLastError = asString(state.lastError)` 附近）加 `appState.configHealth = configHealthFromState(state)`。
  - 新建 `ConfigHealthBanner.vue`：`v-if="appState.configHealth.degraded"`，样式照抄 `TakeoverClient.vue:94` 的警告框（`rounded-lg border border-warn bg-warn-tint px-4 py-3 text-[13.5px] text-warn-ink`），不加阴影、不用裸 hex。内容三行：
    - 标题「config.yaml 无法加载，正沿用上次可用的配置运行」；
    - 说明「原文件没有改动，修正后会自动生效。」，有副本时追加「副本：{backupPath}」；
    - 失败原因（`text-[12.5px]`，等宽字体 class 照抄现有 model id 的写法）。
  - 再加一个「打开设置目录」文字按钮：复用 `Settings.vue` 的 `openConfigWindow`（从 `@/state/appState` 导入，见 Settings.vue:11、:81-87），失败时用 `showModal` 提示，不新建后端方法。
  - 文案按项目 i18n 写法（照抄 `Relay.vue` 的 `t(...)`/`$t(...)` 用法）。
  - `MainLayout.vue`：在 `router-view` 之前挂 `<ConfigHealthBanner />`，不改 router-view 的 key 或包裹结构。
  - 在 `en-US.json`、`ja-JP.json`、`ru-RU.json` 补齐新增文案的翻译；运行 `cd frontend && npm run build`，让它重新生成 `catalog.json`。

- [ ] **Step 8：验证。**
  - `go test ./internal/backend/server/config/ ./internal/backend/ ./internal/client/`：PASS。
  - `cd frontend && wails3 generate bindings -clean=true`（在仓库根执行，命令以 `build/Taskfile.yml` 为准）；然后 `npm run build && npm test`：PASS，`i18nLocales.test.mjs` 通过。
  - 变异检验：把 `reloadIfChanged` 里 `failedSnapshot` 的提前返回删掉，`TestHotReloadFailureKeepsLastGoodConfig` 应仍绿（它测语义）；再把 `preserveUnloadableLocked` 改回「rename + 写默认」，`TestHotReloadFailureKeepsLastGoodConfig` 与 `TestLoadQuarantinesCorruptConfig` 必须变红。贴出变红输出。

- [ ] **Step 9：提交。** 分两个提交：
  1. `fix(config): 加载失败时保留原文与上次有效配置`：Go 侧改动与测试。
  2. `feat(ui): 配置无法加载时在主界面提示`：ProxyState 字段、前端横幅、i18n、catalog。

---

### Task 3: Responses→Chat 剔除非 function 工具并告知（C10）

**问题**：`internal/backend/relay/openai_convert_request.go:256-280` 的 `chatToolsFromResponsesTools` 遇到 `web_search` 等非 function 工具直接返回错误，`codex_convert_forward.go:41-44` 回 400。结果 Codex 接 chat-only 渠道时，只要 Codex 发出内置工具，每轮都失败。

**Files:**
- Modify: `internal/backend/relay/openai_convert_request.go`
- Modify: `internal/backend/relay/codex_convert_forward.go:41-60`
- Create: `internal/backend/relay/dropped_tools.go`（警告头与节流日志，控制文件行数）
- Modify: `internal/backend/relay/openai_convert_request_test.go:158-166`（改写旧测试）
- Test: 同文件新增测试；`internal/backend/relay/codex_convert_test.go` 新增一条端到端测试

**Interfaces:**
- Produces：
  - `func convertResponsesRequestToChatDetailed(payload map[string]any) (map[string]any, []string, error)`：第二个返回值是被剔除的工具 type，已排序、去重。
  - `convertResponsesRequestToChat` 保留原签名，内部调用 Detailed 并丢弃第二个返回值（现有测试不动）。
  - 响应头常量 `relayWarningHeader = "X-VibeOne-Warning"`。

- [ ] **Step 1：写失败测试。** 把 `TestConvertResponsesRequestRejectsNonFunctionTool` 整体替换为：

```go
// TestConvertResponsesRequestDropsNonFunctionToolWithWarning 钉住:非 function 工具剔除而不是整轮失败,
// 并把被剔除的 type 交给调用方告知用户;tools 清空时一并删除 tool_choice 与 parallel_tool_calls,
// 否则部分 chat 厂商会因「有 tool_choice 无 tools」或空 tools 数组回 400。
func TestConvertResponsesRequestDropsNonFunctionToolWithWarning(t *testing.T) {
	input := map[string]any{
		"input":               "hi",
		"tools":               []any{map[string]any{"type": "web_search"}},
		"tool_choice":         "required",
		"parallel_tool_calls": true,
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("非 function 工具不应让转换失败: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "web_search" {
		t.Fatalf("dropped = %v, want [web_search]", dropped)
	}
	for _, key := range []string{"tools", "tool_choice", "parallel_tool_calls"} {
		if _, ok := output[key]; ok {
			t.Fatalf("tools 被全部剔除后不应保留 %s: %#v", key, output[key])
		}
	}
}

// TestConvertResponsesRequestKeepsFunctionToolsWhenMixed 钉住:混合时只剔除非 function,function 照常转换。
func TestConvertResponsesRequestKeepsFunctionToolsWhenMixed(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{
			map[string]any{"type": "web_search"},
			map[string]any{"type": "function", "name": "read_file", "parameters": map[string]any{"type": "object"}},
		},
		"tool_choice": map[string]any{"type": "web_search"},
	}
	output, dropped, err := convertResponsesRequestToChatDetailed(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	tools, _ := output["tools"].([]any)
	if len(tools) != 1 || len(dropped) != 1 {
		t.Fatalf("tools=%#v dropped=%v", tools, dropped)
	}
	if _, ok := output["tool_choice"]; ok {
		t.Fatalf("指向被剔除工具类型的 tool_choice 应删除: %#v", output["tool_choice"])
	}
}

// TestConvertResponsesRequestStillRejectsMalformedTools 钉住:结构错误(非对象、function 缺 name)仍然报错。
func TestConvertResponsesRequestStillRejectsMalformedTools(t *testing.T) {
	for name, tools := range map[string][]any{
		"non-object":         {"web_search"},
		"function-sans-name": {map[string]any{"type": "function"}},
	} {
		if _, _, err := convertResponsesRequestToChatDetailed(map[string]any{"input": "hi", "tools": tools}); err == nil {
			t.Fatalf("%s 应报错", name)
		}
	}
}
```

  运行：`go test ./internal/backend/relay/ -run 'ConvertResponsesRequest'`，预期编译失败或 FAIL。

- [ ] **Step 2：实现转换。** 在 `openai_convert_request.go` 中：
  - `chatToolsFromResponsesTools` 改为返回 `([]any, []string, error)`：非 function 工具记录 type（空 type 记为 `"unknown"`）后 `continue`；非对象元素、function 缺 name 仍报错。更新函数注释，说明为何剔除而不报错。
  - 新增 `convertResponsesRequestToChatDetailed`：主体即原 `convertResponsesRequestToChat` 的逻辑，在 tools 转换后：
    - `dropped` 非空且转换后为空：删除 `output["tools"]`、`output["tool_choice"]`、`output["parallel_tool_calls"]`；
    - 否则写回 `output["tools"] = converted`；
    - 在 `convertResponsesScalarsToChat` 之后：若 `output["tool_choice"]` 是 map 且其 `type` 不是 `"function"`，删除它；
    - `dropped` 用 `sort.Strings` 排序并去重后返回。
  - 原 `convertResponsesRequestToChat` 改为：

    ```go
    func convertResponsesRequestToChat(payload map[string]any) (map[string]any, error) {
        output, _, err := convertResponsesRequestToChatDetailed(payload)
        return output, err
    }
    ```

  运行 Step 1 的测试与 `go test ./internal/backend/relay/`，预期全部 PASS（包括 `TestConvertResponsesRequestToolsAndChoice`）。

- [ ] **Step 3：告知用户（dropped_tools.go）。**

```go
package relay

import (
	"strings"
	"sync"

	"cursor/internal/logger"
)

// relayWarningHeader 承载 VibeOne 对本次请求做过的降级说明;客户端会忽略未知响应头,
// 用户排障时可在抓包或日志里看到。
const relayWarningHeader = "X-VibeOne-Warning"

// droppedToolsLogged 让同一组被剔除的工具类型在进程内只记一次日志,避免 Codex 每轮都刷屏。
var droppedToolsLogged sync.Map

func noteDroppedTools(header interface{ Set(string, string) }, dropped []string) {
	if len(dropped) == 0 {
		return
	}
	joined := strings.Join(dropped, ",")
	header.Set(relayWarningHeader, "dropped-tools="+joined)
	if _, seen := droppedToolsLogged.LoadOrStore(joined, struct{}{}); !seen {
		logger.Infof("relay: chat 渠道不支持的工具已剔除 types=%s", joined)
	}
}
```

  在 `forwardCodexConverted` 中改用 `convertResponsesRequestToChatDetailed`，转换成功后调用 `noteDroppedTools(options.writer.Header(), dropped)`，必须在 `host.forwardConverted(...)` 之前。日志只记工具 type，不记参数和正文。

- [ ] **Step 4：端到端测试。** 在 `codex_convert_test.go` 中，照抄同文件现有的 chat-only 渠道测试搭建方式（httptest 上游 + Host），新增 `TestCodexConvertDropsWebSearchToolAndWarns`：

  ```go
  // TestCodexConvertDropsWebSearchToolAndWarns 钉住:chat-only 渠道上带 web_search 的 Codex 请求
  // 不再 400;上游收到的请求体里没有 tools,响应带 X-VibeOne-Warning。
  ```

  - 请求体：`{"model":"vibeone-main","input":"hi","tools":[{"type":"web_search"}]}`；
  - 断言：响应状态 200；`Header().Get("X-VibeOne-Warning") == "dropped-tools=web_search"`；上游收到的 JSON 不含 `tools` 键。

  运行：`go test ./internal/backend/relay/ -run 'CodexConvert'`，预期 PASS。

- [ ] **Step 5：验证。**
  - `go test ./internal/backend/relay/`：PASS。
  - 变异检验：把 `continue` 改回 `return nil, nil, fmt.Errorf(...)`，Step 1 与 Step 4 的测试必须变红。贴出输出。

- [ ] **Step 6：提交。** `git add internal/backend/relay/ && git commit -m "fix(relay): chat 渠道剔除不支持的工具而非整轮失败"`

---

### Task 4: Go 与前端客户端常量对齐测试（takeover-new-1）

**问题**：客户端 ID、档位、协议类型、默认档、别名前缀、占位 key、Codex 推理强度集合在 Go（`internal/backend/server/config/`）与前端（`frontend/src/state/clientBindings.js`）各写一份，文件头注释写着「双侧镜像铁律」，但没有测试守护。借 Silk v1.2「Rust 枚举 ⊆ SQL CHECK 对齐测试」的手法补一条。

**Files:**
- Create: `internal/backend/server/config/client_bindings_mirror_test.go`

**Interfaces:**
- Consumes：Go 常量与函数 `ClientClaudeCode`、`ClientCodex`、`RelayPlaceholderKey`、`TierAliasPrefix`、`ClientTiers`、`ClientProviderType`、`DefaultTier`，以及 Codex 推理强度归一化函数（`types.go` 中的 `normalizeReasoningEffort`；先确认 `normalizeClientBinding` 对 Codex 用的是哪一个）。
- Produces：无。

- [ ] **Step 1：写测试。**

```go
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
```

  第二个测试里 Go 的集合 `{"low","medium","high","xhigh","max"}` 先对照 `normalizeReasoningEffort`（`types.go:199`）核实；如果 Codex 绑定用的是另一个函数，改成那个函数及其集合。

- [ ] **Step 2：运行。** `go test ./internal/backend/server/config/ -run 'Mirror'`。两端当前一致时应直接 PASS（这是守护测试，不是修 bug）。

- [ ] **Step 3：变异检验。** 临时把 `clientBindings.js` 里 `"fable"` 改成 `"fable2"`，测试必须变红；再临时删掉前端的 `"max"`，第二个测试必须变红。恢复后再跑一次确认 PASS，贴出两次变红的输出。

- [ ] **Step 4：提交。** `git add internal/backend/server/config/client_bindings_mirror_test.go && git commit -m "test(config): 钉住 Go 与前端客户端常量一致"`

---

## 合并与批次门禁（主线程执行）

1. 依次 `git merge --no-ff` 四个任务的分支到 `feat/silk-copy`。Task 1 与 Task 2 都改 `appState.js`，改动区域不同；冲突时保留两边。
2. 在仓库根运行：
   - `wails3 generate bindings -clean=true`；
   - `cd frontend && npm run build`：重新生成 `catalog.json`，若有变化单独提交 `chore(i18n): 重新生成文案目录`。
3. 全量基线：
   - `go build ./... && go test ./...`；
   - `GOOS=linux go build ./internal/usage/... ./internal/cursor/ ./internal/certs/`；
   - `GOOS=windows go build ./internal/cursor/ ./internal/certs/`；
   - `cd frontend && npm run build && npm test`；
   - `git diff --check main...HEAD`。
4. 独立代码审查（superpowers:requesting-code-review），处理意见。
5. 向用户交付第 0 批：每项「现在能做到什么」、验证输出、变异检验结果。
