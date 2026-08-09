# 多客户端接入 V1 — Plan 5:前端「客户端接入」界面 + 本机账号卡片 + 托盘子菜单 + Provider 预设目录 + i18n

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 Plan 1/2/3 与 Plan 4(本机账号渠道)落地的服务端能力提供完整用户界面:新增「03 客户端接入」列表页与 `/client-editor` 详情页(主 Provider 一键切换 + 档位映射覆写 + 首次接管三步向导 + 外部漂移处理),「02 模型接入」新增 Provider 预设下拉与本机账号置顶卡片(含 ModelEditor 本机账号变体、credentialSource 前端镜像),托盘增加每客户端 Provider 勾选子菜单,总览页 A·CLIENT 改多客户端聚合,状态条展示中继地址,新增文案补齐 en-US/ja-JP/ru-RU 三语翻译。

**Architecture:** 前端状态遵循「双侧镜像铁律」:新增零依赖纯函数层 `frontend/src/state/clientBindings.js`,与 Go 侧 `internal/backend/server/config` 的 `normalizeClients`/`clients_resolve.go` 一一对应(归一化、启用态校验、档位解析),`appState.js` 只做接线(reactive 字段、保存动作、ProxyState relay 字段)。Go 侧仅新增两块**非接管逻辑**:relay 请求活跃度时间戳(`internal/backend/relay`)+ 客户端安装探测(`internal/client/clients_ui.go`,经 `internal/bridge/proxy.go` 暴露),以及托盘子菜单(`internal/app/tray_clients.go`,复用既有 `LoadUserConfig`/`SaveUserConfig`,保存自动广播 `user-config:changed` 驱动重建)。接管引擎(apply/restore/漂移探测/现有配置收录)一律消费 Plan 2 暴露的桥接方法(`ListClientStates/ApplyClientTakeover/RestoreClientTakeover/DetectClientDrift/ImportClientProviderDraft`),`frontend/src/services/clientApi.js` 是唯一适配点。本机账号置顶卡片与 ModelEditor 变体(Task 9)只消费 Plan 2 的 `GetLocalAccountStatus` 与 Plan 4(本机账号渠道)的 credentialSource 字段(appState 全链路镜像),前端不读任何凭据文件。

**Tech Stack:** Vue 3 `<script setup>` + Tailwind(纸墨双主题 token,禁止裸 hex)、vue-router hash 路由、Wails v3 bindings(`wails3 generate bindings` 重新生成)、Node 22 内置 `node --test`(纯函数层单测)、构建期静态 i18n(`npm run build --scan` 重扫 catalog)。Go 1.25(模块名 `cursor`),无新增第三方依赖。

**Roadmap 位置:** 本计划是 V1 的第 5 份计划(前置:Plan 1/2/3 已合入,Plan 4(本机账号渠道)后端已合入;spec:`docs/superpowers/specs/2026-08-08-multi-client-relay-design.md` 与 `docs/superpowers/specs/2026-08-08-local-account-provider-design.md`)。本计划不写任何 Go 侧接管/协议转换/本机账号凭据逻辑,只调用它们暴露的方法。

## Global Constraints

- **双侧镜像铁律**:`clients` / `relayListenAddr` 的前端归一化与校验必须与 Go 侧 `internal/backend/server/config/types.go`(`normalizeClientBinding`,736 行起)、`clients_resolve.go` 语义一致;改一侧必须对照另一侧。`Config.Providers` 是权威状态,`ModelAdapters` 是派生投影,永远不是写入源。
- 客户端 ID 固定 `claude-code` / `codex`(`serverconfig.ClientClaudeCode/ClientCodex`);档位 claude-code = `haiku/sonnet/opus/fable`、codex = `main`;别名前缀 `cursorhub-`(`serverconfig.TierAliasPrefix`);默认档 claude-code=`sonnet`、codex=`main`(`serverconfig.DefaultTier`);codex 的 `reasoningEffort` 空值归一为 `medium`(Go `normalizeReasoningEffort`)。
- **前端测试策略**:仓库无前端测试框架;纯函数层放 `frontend/src/state/` 与 `frontend/src/data/` 的零依赖模块,测试放 `frontend/tests/*.test.mjs`(**不在 `src/` 内**,避免被 i18n 扫描器收录),用 `node --test` 跑(Node 22 内置)。Vue 装配层任务以 `npm run build` + 手动 smoke 清单验证(与 Plan 1 Task 6「纯装配」同一豁免逻辑)。
- **GUI smoke 验证豁免政策**:本计划各任务的「手动 smoke」清单均要求交互式 `wails3 dev` 桌面 GUI,在无头 agent 沙箱(无显示环境、不能操作真实桌面窗口)中**不可执行**。执行者在该类环境下允许降级为「静态验证」——`npm run build` 构建通过 + 对照 Interfaces 段声明的依赖签名逐一核对调用点/字段名——并须在对应 Step 的清单下方如实记录「验证豁免记录」与未跑清单项,不得虚构已执行的 GUI 操作或截图。降级后的静态验证**不能替代**真机验证:所有此类任务在合并主分支前,必须由具备 GUI 环境的人工(或后续专门的真机验证任务)按清单补跑一次,并将截图/终端输出作为证据归档;补跑前该任务在 Change Delivery Gate 中只计入「静态验证通过」,不计入「smoke 验证通过」。
- **i18n**:新增界面文案直接写中文字面量,不手写 `$ls()`;任何跑过 `cd frontend && npm run build` 的任务,必须把再生成的 `src/i18n/generated/catalog.json` 与 `src/i18n/locales/*.json` 一并提交(catalog 是纯生成物,禁止手改);en-US/ja-JP/ru-RU 空翻译在 Task 10 统一补齐(当前基线:三个文件 `grep -c '": ""'` 均为 0,收尾必须回到 0)。托盘文案不走前端 i18n,在 Go 侧按 `en-US → ja-JP → ru-RU → 默认 zh-CN` 的 if/else 链写(对照 `internal/app/runner.go:201-255`)。
- **样式**:新界面全部走 CSS 变量 token;方角(不写 `rounded-*`)、卡片 `border border-edge-strong bg-surface shadow-print`、状态脊线 `bg-ok/bg-danger/bg-edge-strong`、等宽展示字 `font-num`(序号/地址/模型 ID/别名,中文不用)。
- 注释简体中文(解释"为什么");函数 ≤50 行;新文件 ≤300 行(对既有超限文件如 `runner.go`/`appState.js` 只做外科手术式插入,不顺手重构);嵌套 ≤3;gofmt 干净(`gofmt -l internal/` 输出为空)。
- Commit 规范:`<type>(scope): <中文摘要>`,**禁止** Co-Authored-By / Generated-with 等任何尾注;身份 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local 已配置)。
- 每任务收尾验证基线:`go build ./... && go test ./...`(涉 Go 时)、`cd frontend && npm run build`(涉前端时)、`git diff --check`,全绿才 commit。
- 本计划不触碰用户主目录任何文件:安装探测是只读 `os.Stat`,且单测一律用 `t.TempDir()` 临时目录,禁止读写真实 `~/.claude` / `~/.codex`;接管写盘(快照→备份→原子写→失败回滚)全部在 Plan 2 引擎内,前端只调方法。
- 本分支导航现为 2 项(`01 总览 / 02 模型接入`,MainLayout.vue:28-31),**不存在**「功能介绍」页(About.vue 仅存在于主 checkout 的未提交改动中)。本计划落地 `03 客户端接入` 后导航为 3 项;About 合入后由该侧改动把「功能介绍」顺延为 04,本计划不预留占位。

## 跨计划契约:Plan 2 交付的桥接方法(Task 8/9 消费)

下列签名逐字取自 `plan2-takeover.md` Task 5/6(State/ProviderDraft 定义与 bridge 转发)与本机账号状态方法;**执行 Task 8 第 1 步时仍必须打开 `internal/bridge/proxy.go` 与生成的 `frontend/bindings/cursor/internal/bridge/proxyservice.js` 核对合入代码**(Task 9 消费的 `GetLocalAccountStatus` 同此规则)。若合入代码与此不符,只允许修改 `clientApi.js` 这一个适配点与调用处的字段读取,不得改动其余 UI 逻辑;若 Plan 2 尚未合入或方法缺失,Task 8/9 必须暂停上报,不得自行实现接管引擎或本机账号探测。

```go
// internal/bridge/proxy.go(Plan 2 Task 6 交付)
type ClientTakeoverState = client.ClientTakeoverState
// JSON 字段:clientId string / installed bool / managed bool / drift bool /
//   snapshotCaptured bool / snapshotCapturedAt int64(Unix 毫秒,0 = 无快照)/
//   snapshotBroken bool / codexLoginMaterial bool
type ClientProviderDraft = client.ClientProviderDraft
// JSON 字段:clientId string / found bool / providerType string / baseURL string / apiKey string

func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error)                   // 数组,非 map;clientApi 层转 map[clientId]
func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error)   // 前置:绑定已保存为启用(先 saveClientBinding 再调)
func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error) // 引擎内「先关持久化开关,再恢复 live」,前端不得再预先保存 enabled=false
func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error)     // 单客户端重新探测
func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error) // 只读收录草稿(apiKey 明文,前端不落 console)

// ---------- 本机账号状态(Plan 2 交付,Task 9 消费) ----------
type LocalCodexAccountState = codexauth.AccountState
type LocalAccountStatus = client.LocalAccountStatus
// JSON 字段:codex{ status("not-logged-in"|"ok"|"expired"|"invalidated") /
//   planType(JWT claim chatgpt_plan_type,pro/plus/...;先取顶层,再取嵌套 "https://api.openai.com/auth" 下同名键,解析失败为空)/
//   accountId(tokens.account_id)/ expiresAtUnix(access_token 的 JWT exp,Unix 秒,0 = 未知)/
//   source("live" | "snapshot" | "",凭据读取来源) }
// + claude{ detected(~/.claude.json 存在且含 oauthAccount 对象)/
//   organizationType(oauthAccount.organizationType,如 claude_pro / claude_max;缺失为空) }
// AccountState 不含任何 token 原文,可安全经 bridge 过桥到前端。

func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus // 每次调用重新探测:Codex 半边 = codexauth.Load(),Claude 半边 = ~/.claude.json 宽松读取;无 error 返回值,失败降级零值
```

消费约定(Task 8 各步骤据此起草,不得自行发明字段):

1. **没有 `RepairClientTakeover`**。Plan 2 把残留清洗内化在 Apply/快照路径,并在 `DetectClientDrift` 注释中明确分工:「检测半边 = DetectClientDrift;修复半边 = ApplyClientTakeover 重放或 RestoreClientTakeover 恢复」。前端「检测并修复」按此组合实现(见 Task 8 Step 3 `handleRepair`);`snapshotBroken=true` 时「检测并修复」不做自动动作,展示手工出路(manifest 路径 `~/.cursorhub/clients/original/manifest.json` + 备份目录 `~/.cursorhub/clients/backups/`,见 Task 8 TakeoverControls 增补)。
2. **接管态字段是 `managed` / `drift`**(不存在 `applied` / `drifted`);启用绑定 + `drift=true` 即「配置被外部修改/接管异常」。
3. **`snapshotCapturedAt` 是 Unix 毫秒**(引擎 `time.Now().UnixMilli()`),展示前必须 `dayjs(snapshotCapturedAt).format("YYYY-MM-DD HH:mm")`,禁止直接插值裸数字。
4. **OAuth 警示读 `State.codexLoginMaterial`**(状态 DTO,`DetectClientDrift`/`ListClientStates` 返回),不在收录草稿 DTO 里;收录第一步消费 `ImportClientProviderDraft` 的 `found/providerType/baseURL/apiKey`。
5. **Apply 失败语义**:Plan 2 契约注明「写盘失败开关仍为开、状态以 Drift 呈现,用户可重试或停用」——前端开启失败时**不回滚开关**,交由漂移横幅提供「重新应用 / 停用接管」。
6. **Restore 语义**:引擎自己关开关并 SaveUserConfig(广播 `user-config:changed`);前端停用路径只调 `RestoreClientTakeover` 一个方法,完成后 `reloadUserConfig()` 刷新 `appState.clients`。
7. **本机账号卡片「已启用」态由前端自行判定**(`appState.providers` 中存在 `credentialSource === "local-codex"` 的 Provider),状态端点不重复该信息;`codex.status` 四态 `not-logged-in/ok/expired/invalidated` 映射卡片四态,「重新检测」按钮 = 再调一次 `GetLocalAccountStatus`(方法内部即重新 Load)。
8. **Plan 4(本机账号渠道)交付 `ProviderModelDiscoveryRequest.credentialSource` 字段与 `ProviderConfig.credentialSource` 字段**(`credentialSource=="local-codex"` 时忽略 APIKey 非空校验、走私有端点模型发现分支);新增 Task 9 消费,Task 8 不受影响。

Task 1-7 **不依赖**上述契约,可在 Plan 2 合入前完成;Task 9 前置 Plan 2(`GetLocalAccountStatus`)与 Plan 4(本机账号渠道,credentialSource 字段)均已合入;Task 10 不依赖契约。

---

### Task 1: 前端纯函数层 — clients 归一化/校验/档位解析镜像

**Files:**
- Create: `frontend/src/state/clientBindings.js`
- Test: `frontend/tests/clientBindings.test.mjs`(新建 `frontend/tests/` 目录)

**Interfaces:**
- Consumes: 无(刻意零依赖,可被 `node --test` 直接加载)。
- Produces(后续任务依赖的确切签名):
  - `const CLIENT_CLAUDE_CODE = "claude-code"` / `const CLIENT_CODEX = "codex"` / `const CLIENT_IDS = [CLIENT_CLAUDE_CODE, CLIENT_CODEX]`
  - `const CLIENT_TIERS = { "claude-code": ["haiku","sonnet","opus","fable"], codex: ["main"] }`
  - `const CLIENT_PROVIDER_TYPE = { "claude-code": "anthropic", codex: "openai" }`
  - `const CLIENT_DEFAULT_TIER = { "claude-code": "sonnet", codex: "main" }`
  - `const TIER_ALIAS_PREFIX = "cursorhub-"` / `function tierAlias(tier): string`
  - `function createEmptyClientBinding(clientID): object`
  - `function normalizeClientBinding(clientID, source): object`(镜像 Go `normalizeClientBinding`)
  - `function normalizeClients(source): object`(恒返回两个固定客户端的完整绑定)
  - `function validateClients(clientsSource, providers): string`(空串 = 通过,镜像 Go 启用态校验)
  - `function matchTierModel(provider, tier): model | null`(镜像 Go `MatchTierModel`)
  - `function resolveTierTarget(providers, binding, tier): { provider, model, overridden } | null`(展示解析,不校验 enabled)

- [ ] **Step 1: 写失败测试**

`frontend/tests/clientBindings.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import {
  CLIENT_CLAUDE_CODE,
  CLIENT_CODEX,
  CLIENT_IDS,
  matchTierModel,
  normalizeClients,
  resolveTierTarget,
  tierAlias,
  validateClients,
} from "../src/state/clientBindings.js";

function anthropicProvider() {
  return {
    id: "p1",
    type: "anthropic",
    displayName: "Sora",
    baseURL: "https://code.sora.locker",
    models: [
      { modelID: "claude-sonnet-4-6", enabled: true },
      { modelID: "claude-haiku-4-5", enabled: true },
      { modelID: "claude-opus-4-x", enabled: false },
    ],
  };
}

test("normalizeClients 恒返回两个固定客户端并丢弃未知 key", () => {
  const clients = normalizeClients({ grok: { enabled: true }, [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: " p1 " } });
  assert.deepEqual(Object.keys(clients).sort(), [...CLIENT_IDS].sort());
  assert.equal(clients[CLIENT_CLAUDE_CODE].enabled, true);
  assert.equal(clients[CLIENT_CLAUDE_CODE].primaryProviderId, "p1");
  assert.equal(clients[CLIENT_CODEX].enabled, false);
  assert.equal(clients[CLIENT_CODEX].reasoningEffort, "medium");
});

test("normalizeClients 丢弃空覆写并归一 codex reasoningEffort", () => {
  const clients = normalizeClients({
    [CLIENT_CLAUDE_CODE]: { tierOverrides: { haiku: { providerId: "", modelId: "" }, sonnet: { providerId: "p1", modelId: "m" }, main: { providerId: "x", modelId: "y" } } },
    [CLIENT_CODEX]: { reasoningEffort: "TURBO" },
  });
  assert.deepEqual(clients[CLIENT_CLAUDE_CODE].tierOverrides, { sonnet: { providerId: "p1", modelId: "m" } });
  assert.equal(clients[CLIENT_CODEX].reasoningEffort, "medium");
  // claude-code 之外的客户端 integrations 恒为全 false(镜像 Go 清空语义)
  assert.deepEqual(clients[CLIENT_CODEX].integrations, { vscodeExtension: false, desktopApp: false, skipOnboarding: false });
});

test("validateClients 仅在启用态校验引用与类型", () => {
  const providers = [anthropicProvider()];
  // 禁用绑定允许悬空引用
  assert.equal(validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: false, primaryProviderId: "gone" } }, providers), "");
  // 启用 + 主 Provider 不存在
  assert.match(validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "gone" } }, providers), /不存在/);
  // codex 绑定 anthropic 型
  assert.match(validateClients({ [CLIENT_CODEX]: { enabled: true, primaryProviderId: "p1" } }, providers), /openai/);
  // 覆写指向未启用模型
  assert.match(
    validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "p1", tierOverrides: { opus: { providerId: "p1", modelId: "claude-opus-4-x" } } } }, providers),
    /未启用或不存在/,
  );
  // 合法组合通过
  assert.equal(
    validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "claude-haiku-4-5" } } } }, providers),
    "",
  );
});

test("matchTierModel 关键词命中、跳过未启用、无命中回退首个启用", () => {
  const provider = anthropicProvider();
  assert.equal(matchTierModel(provider, "haiku").modelID, "claude-haiku-4-5");
  // opus 模型未启用 → 回退首个启用模型
  assert.equal(matchTierModel(provider, "opus").modelID, "claude-sonnet-4-6");
  assert.equal(matchTierModel(provider, "main").modelID, "claude-sonnet-4-6");
  assert.equal(matchTierModel({ models: [] }, "sonnet"), null);
});

test("resolveTierTarget 覆写优先且标记 overridden", () => {
  const providers = [anthropicProvider()];
  const binding = { primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "claude-sonnet-4-6" } } };
  const overridden = resolveTierTarget(providers, binding, "haiku");
  assert.equal(overridden.model.modelID, "claude-sonnet-4-6");
  assert.equal(overridden.overridden, true);
  const followed = resolveTierTarget(providers, binding, "sonnet");
  assert.equal(followed.model.modelID, "claude-sonnet-4-6");
  assert.equal(followed.overridden, false);
  // 覆写指向不可用模型 → null(不静默降级)
  assert.equal(resolveTierTarget(providers, { primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "gone" } } }, "haiku"), null);
  assert.equal(resolveTierTarget(providers, { primaryProviderId: "" }, "sonnet"), null);
});

test("tierAlias 拼接稳定别名前缀", () => {
  assert.equal(tierAlias("sonnet"), "cursorhub-sonnet");
  assert.equal(tierAlias("main"), "cursorhub-main");
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && node --test tests/`
Expected: `Cannot find module '.../src/state/clientBindings.js'` 加载失败。

- [ ] **Step 3: 实现 clientBindings.js**

```js
// 客户端绑定纯函数层:与 Go 侧 internal/backend/server/config 的
// normalizeClients / normalizeClientBinding(types.go)与 clients_resolve.go 一一对应镜像。
// 本文件刻意零依赖(不 import wails / appState / vue),保证可被 node --test 直接单测;
// 双侧镜像铁律:改这里必须对照 Go 侧同名逻辑。

export const CLIENT_CLAUDE_CODE = "claude-code";
export const CLIENT_CODEX = "codex";
export const CLIENT_IDS = [CLIENT_CLAUDE_CODE, CLIENT_CODEX];

export const CLIENT_TIERS = {
  [CLIENT_CLAUDE_CODE]: ["haiku", "sonnet", "opus", "fable"],
  [CLIENT_CODEX]: ["main"],
};

export const CLIENT_PROVIDER_TYPE = {
  [CLIENT_CLAUDE_CODE]: "anthropic",
  [CLIENT_CODEX]: "openai",
};

export const CLIENT_DEFAULT_TIER = {
  [CLIENT_CLAUDE_CODE]: "sonnet",
  [CLIENT_CODEX]: "main",
};

export const TIER_ALIAS_PREFIX = "cursorhub-";
export const RELAY_PLACEHOLDER_KEY = "cursorhub-relay";

const CLIENT_REASONING_EFFORTS = new Set(["low", "medium", "high", "xhigh", "max"]);

function textOf(value) {
  return typeof value === "string" ? value.trim() : "";
}

function boolOf(value) {
  return value === true;
}

// tierAlias 返回写入客户端配置的稳定别名,如 cursorhub-sonnet。
export function tierAlias(tier) {
  return TIER_ALIAS_PREFIX + tier;
}

export function createEmptyClientBinding(clientID) {
  return {
    enabled: false,
    primaryProviderId: "",
    tierOverrides: {},
    reasoningEffort: clientID === CLIENT_CODEX ? "medium" : "",
    integrations: { vscodeExtension: false, desktopApp: false, skipOnboarding: false },
  };
}

// normalizeClientBinding 与 Go normalizeClientBinding 同构:
// codex 归一 reasoningEffort(非法/空 → medium),claude-code 之外清空 integrations,
// providerId 与 modelId 都为空的覆写视为「跟随主 Provider」不落盘。
export function normalizeClientBinding(clientID, source) {
  const raw = source && typeof source === "object" ? source : {};
  const next = createEmptyClientBinding(clientID);
  next.enabled = boolOf(raw.enabled);
  next.primaryProviderId = textOf(raw.primaryProviderId);
  const overrides = raw.tierOverrides && typeof raw.tierOverrides === "object" ? raw.tierOverrides : {};
  for (const tier of CLIENT_TIERS[clientID] || []) {
    const target = overrides[tier];
    if (!target || typeof target !== "object") continue;
    const providerId = textOf(target.providerId);
    const modelId = textOf(target.modelId);
    if (!providerId && !modelId) continue;
    next.tierOverrides[tier] = { providerId, modelId };
  }
  if (clientID === CLIENT_CODEX) {
    const effort = textOf(raw.reasoningEffort).toLowerCase();
    next.reasoningEffort = CLIENT_REASONING_EFFORTS.has(effort) ? effort : "medium";
  }
  if (clientID === CLIENT_CLAUDE_CODE) {
    const integrations = raw.integrations && typeof raw.integrations === "object" ? raw.integrations : {};
    next.integrations = {
      vscodeExtension: boolOf(integrations.vscodeExtension),
      desktopApp: boolOf(integrations.desktopApp),
      skipOnboarding: boolOf(integrations.skipOnboarding),
    };
  }
  return next;
}

// normalizeClients 恒返回两个固定客户端的完整绑定(未知 key 丢弃):
// UI 层始终能安全读 appState.clients["claude-code"] 而无需判空;
// 保存时两个 key 都会回传,Go 侧对禁用绑定不做引用校验,语义等价。
export function normalizeClients(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  const result = {};
  for (const clientID of CLIENT_IDS) {
    result[clientID] = normalizeClientBinding(clientID, raw[clientID]);
  }
  return result;
}

function findProviderById(providers, providerId) {
  const id = textOf(providerId);
  if (!id) return null;
  return (Array.isArray(providers) ? providers : []).find((provider) => provider?.id === id) ?? null;
}

function hasEnabledModel(provider, modelId) {
  return (provider?.models ?? []).some((model) => model?.enabled && model?.modelID === modelId);
}

// validateClients 把 Go 侧启用态校验前移到保存前,避免 SaveUserConfig 才报错;
// 错误文案与 Go 侧保持同义,便于用户对照。空串表示通过。
export function validateClients(clientsSource, providers) {
  const clients = normalizeClients(clientsSource);
  for (const clientID of CLIENT_IDS) {
    const binding = clients[clientID];
    if (!binding.enabled) continue;
    const wantType = CLIENT_PROVIDER_TYPE[clientID];
    const provider = findProviderById(providers, binding.primaryProviderId);
    if (!provider) return `客户端 ${clientID} 的主 Provider 不存在`;
    if (provider.type !== wantType) return `客户端 ${clientID} 仅支持 ${wantType} 型 Provider`;
    for (const [tier, target] of Object.entries(binding.tierOverrides)) {
      const overrideProvider = findProviderById(providers, target.providerId);
      if (!overrideProvider) return `客户端 ${clientID} 档位 ${tier} 覆写指向的 Provider 不存在`;
      if (overrideProvider.type !== wantType) return `客户端 ${clientID} 档位 ${tier} 覆写仅支持 ${wantType} 型 Provider`;
      if (!hasEnabledModel(overrideProvider, target.modelId)) return `客户端 ${clientID} 档位 ${tier} 覆写指向的模型未启用或不存在`;
    }
  }
  return "";
}

// matchTierModel 与 Go MatchTierModel 同构:已启用模型中按档位关键词命中
// (模型 ID 含 haiku/sonnet/opus/fable),无命中回退首个启用模型。
export function matchTierModel(provider, tier) {
  const models = provider?.models ?? [];
  let first = null;
  for (const model of models) {
    if (!model?.enabled) continue;
    if (!first) first = model;
    if (tier !== "main" && String(model.modelID || "").toLowerCase().includes(tier)) {
      return model;
    }
  }
  return first;
}

// resolveTierTarget 是「档位实际指向」的展示解析(不校验 enabled,供编辑态预览):
// 覆写优先,否则主 Provider 关键词匹配;任何一步解析失败返回 null,不静默降级。
export function resolveTierTarget(providers, binding, tier) {
  const normalized = binding && typeof binding === "object" ? binding : {};
  const override = normalized.tierOverrides?.[tier];
  if (override && textOf(override.providerId)) {
    const provider = findProviderById(providers, override.providerId);
    if (!provider) return null;
    const model = (provider.models ?? []).find((item) => item?.enabled && item?.modelID === override.modelId);
    return model ? { provider, model, overridden: true } : null;
  }
  const provider = findProviderById(providers, normalized.primaryProviderId);
  if (!provider) return null;
  const model = matchTierModel(provider, tier);
  return model ? { provider, model, overridden: false } : null;
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && node --test tests/`
Expected: 6 个测试全部 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git add frontend/src/state/clientBindings.js frontend/tests/clientBindings.test.mjs frontend/src/i18n
git commit -m "feat(frontend): 客户端绑定纯函数镜像层"
```

注:`npm run build` 会把本文件中的中文错误文案扫进 catalog 与 locales(en/ja/ru 先落空串,Task 10 统一补齐),生成物随本次提交。

---

### Task 2: appState.js 接线 — clients 镜像、保存动作、ProxyState relay 字段

**Files:**
- Modify: `frontend/src/state/appState.js`(import 块 27 行后;`normalizeConfig` 752-780 行;`applyConfigToState` 830-844 行;`persistConfigPayload` 850-891 行;`applyProxyState` 893-911 行;reactive 定义 1073-1130 行;`persistUserConfig` 1387-1401 行;文件尾新增导出)

**Interfaces:**
- Consumes: Task 1 的 `CLIENT_IDS` / `normalizeClients` / `normalizeClientBinding` / `validateClients`;既有 `loadPersistedUserConfig` / `persistConfigPayload` / `applyConfigToState`。
- Produces(后续任务依赖):
  - `appState.clients`(reactive,恒含两个固定 key 的完整绑定)
  - `appState.relayListenAddr: string` / `appState.relayRunning: boolean`(来自 ProxyState,`proxy:state` 事件与轮询自动刷新)
  - `export async function saveClientBinding(clientID, binding): Promise<{ ok, error }>`(整体覆盖单客户端绑定,走非 `modelAdaptersOnly` 路径以回写 `appState.clients`)
  - 保存前置校验:`persistConfigPayload` 内新增 `validateClients` 检查,所有保存入口(含 Provider 删除)自动生效

- [ ] **Step 1: import 与 normalizeConfig 接入镜像**

import 块(第 27 行 `} from "@/services/clientApi";` 之后)追加:

```js
import {
  CLIENT_IDS,
  normalizeClientBinding,
  normalizeClients,
  validateClients,
} from "@/state/clientBindings";
```

`normalizeConfig` 中(758-762 行)把「原样透传」块:

```js
  // clients / relayListenAddr 是 Plan 1 引入的客户端绑定权威状态，前端尚未提供编辑
  // 界面（Plan 3 的范围），此处只原样透传后端读回的值，避免保存时把它们置空。
  const clients = raw.clients && typeof raw.clients === "object" && !Array.isArray(raw.clients)
    ? raw.clients
    : {};
```

替换为:

```js
  // clients 是客户端绑定权威状态,此处镜像 Go 侧归一化(clientBindings.js 与
  // types.go normalizeClients 一一对应),保证 UI 可安全读取两个固定客户端的完整结构。
  const clients = normalizeClients(raw.clients);
```

- [ ] **Step 2: applyConfigToState / applyProxyState / reactive 字段**

`applyConfigToState`(830-844 行)非 `modelAdaptersOnly` 分支、`appState.routingMode = ...` 之前插入一行:

```js
  appState.clients = normalized.clients;
```

`applyProxyState`(893-911 行)在 `appState.cursorSettingsApplied = ...` 之后插入:

```js
  appState.relayListenAddr = asString(state.relayListenAddr);
  appState.relayRunning = asBoolean(state.relayRunning);
```

reactive 定义(1073 行起):`modelAdapters: cachedConfig.modelAdapters,` 之后加 `clients: cachedConfig.clients,`;`proxyListenAddr: asString(cachedState.proxyListenAddr),` 之后加:

```js
  // relay 运行态刻意不进 localStorage:键名与 config 的 relayListenAddr 冲突,
  // 且首个 syncServiceState 心跳即可回填,冷启动短暂空白可接受。
  relayListenAddr: "",
  relayRunning: false,
```

- [ ] **Step 3: 保存校验与保存动作**

`persistConfigPayload`(850 行起)在 `providerValidationError` 检查之后、`validateModelAdapters` 检查之前插入:

```js
  const clientsValidationError = validateClients(payload.clients, payload.providers);
  if (clientsValidationError) {
    return {
      ok: false,
      error: clientsValidationError,
    };
  }
```

`persistUserConfig`(1387-1401 行)payload 中 `modelAdapters: ...` 行后加:

```js
    clients: normalizeClients(appState.clients),
```

文件尾(`openLicenseRenewalPage` 之后)新增导出:

```js
// saveClientBinding 整体覆盖单个客户端绑定并持久化。
// 必须走非 modelAdaptersOnly 路径:applyConfigToState 只在该路径回写 appState.clients。
export async function saveClientBinding(clientID, binding) {
  if (!CLIENT_IDS.includes(clientID)) {
    return { ok: false, error: "不支持的客户端" };
  }
  const currentConfig = await loadPersistedUserConfig();
  const nextClients = normalizeClients(currentConfig.clients);
  nextClients[clientID] = normalizeClientBinding(clientID, binding);
  return persistConfigPayload({
    ...currentConfig,
    clients: nextClients,
  });
}
```

- [ ] **Step 4: 回归确认纯函数层无破坏**

Run: `cd frontend && node --test tests/`
Expected: Task 1 的 6 个测试仍 PASS。

- [ ] **Step 5: 构建验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/state/appState.js frontend/src/i18n
git commit -m "feat(frontend): appState 接入 clients 镜像与保存动作"
```

Smoke 备忘(可延后到 Task 6 一起做):`wails3 dev` 打开应用 → DevTools console 执行 `localStorage.getItem("cursor-client:runtime-state:v2")`,确认 JSON 中 `clients` 含 `claude-code`/`codex` 两个完整结构。

---

### Task 3: Go 侧 UI 支撑 — relay 活跃度 + 安装探测 + bindings 生成

**Files:**
- Modify: `internal/backend/relay/host.go`(Host struct 23-35 行加活跃度字段;NewHost 41-47 行初始化;文件尾加方法)
- Modify: `internal/backend/relay/claude.go`(`handleClaude` 首行,22 行 `cfg := host.configs.Current()` 之前)
- Modify: `internal/backend/relay/codex.go`(`handleCodex` 首行,同样位置)
- Create: `internal/client/clients_ui.go`
- Modify: `internal/bridge/proxy.go`(DTO 别名区 + 方法转发)
- Modify: `frontend/src/services/clientApi.js`(import + 导出包装)
- Regenerate: `frontend/bindings/cursor/internal/bridge/*.js`(生成物,随提交)
- Test: `internal/backend/relay/activity_test.go`、`internal/client/clients_ui_test.go`

**Interfaces:**
- Consumes: relay 包既有 `newTestManager`(host_test.go)、`handleClaude`/`handleCodex`;`serverconfig.ClientClaudeCode/ClientCodex`;`ProxyService.relayHost`(service.go,Plan 1)。
- Produces:
  - `func (host *relay.Host) LastRequestUnix(clientID string) int64`(0 = 尚无请求)
  - `internal/client`:`type ClientUIStatus struct { ClientID string "json:\"clientId\""; Installed bool "json:\"installed\""; LastRelayRequestUnix int64 "json:\"lastRelayRequestUnix\"" }`、`func (s *ProxyService) GetClientUIStatus() []ClientUIStatus`、内部纯函数 `clientInstalled(homeDir, clientID string) bool`
  - bridge:`type ClientUIStatus = client.ClientUIStatus`、`func (s *ProxyService) GetClientUIStatus() []ClientUIStatus`
  - clientApi:`export function getClientUIStatus()`(Task 6 消费)

- [ ] **Step 1: 写失败测试(relay 活跃度)**

`internal/backend/relay/activity_test.go`:

```go
package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestRelayMarksClientActivity(t *testing.T) {
	host, err := NewHost(newTestManager(t, nil))
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	if got := host.LastRequestUnix(serverconfig.ClientClaudeCode); got != 0 {
		t.Fatalf("初始活跃时间应为 0,得到 %d", got)
	}
	// 未启用接管会得到 503,但活跃度必须在解析之前记录:
	// 界面要展示「有请求打进来但配置坏了」这一事实。
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages", strings.NewReader(`{}`))
	host.mux.ServeHTTP(httptest.NewRecorder(), request)
	if got := host.LastRequestUnix(serverconfig.ClientClaudeCode); got == 0 {
		t.Fatal("handleClaude 应记录活跃时间")
	}
	if got := host.LastRequestUnix(serverconfig.ClientCodex); got != 0 {
		t.Fatalf("codex 未收请求不应有活跃时间,得到 %d", got)
	}
	request = httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(`{}`))
	host.mux.ServeHTTP(httptest.NewRecorder(), request)
	if got := host.LastRequestUnix(serverconfig.ClientCodex); got == 0 {
		t.Fatal("handleCodex 应记录活跃时间")
	}
}
```

- [ ] **Step 2: 写失败测试(安装探测)**

`internal/client/clients_ui_test.go`:

```go
package client

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// TestClientInstalledProbesHomeDir 用临时目录探测,绝不触碰真实 ~/.claude / ~/.codex。
func TestClientInstalledProbesHomeDir(t *testing.T) {
	home := t.TempDir()
	if clientInstalled(home, serverconfig.ClientClaudeCode) {
		t.Fatal("目录不存在时应返回未安装")
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if !clientInstalled(home, serverconfig.ClientClaudeCode) {
		t.Fatal(".claude 目录存在时应返回已安装")
	}
	if clientInstalled(home, serverconfig.ClientCodex) {
		t.Fatal(".codex 不存在时应返回未安装")
	}
	if clientInstalled(home, "grok") || clientInstalled("", serverconfig.ClientCodex) {
		t.Fatal("未知客户端或空 home 应返回未安装")
	}
	// 同名普通文件不算安装
	if err := os.WriteFile(filepath.Join(home, ".codex"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if clientInstalled(home, serverconfig.ClientCodex) {
		t.Fatal(".codex 是普通文件时应返回未安装")
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ ./internal/client/ -run 'TestRelayMarksClientActivity|TestClientInstalledProbesHomeDir' -v`
Expected: 编译失败(`LastRequestUnix`、`clientInstalled` 未定义)。

- [ ] **Step 4: 实现 relay 活跃度**

`internal/backend/relay/host.go`,Host struct(23-35 行)`startAddrOverride` 字段之前追加:

```go
	// activityMu/lastRequestUnix 记录每客户端最近一次请求时间(Unix 秒),
	// 供「客户端接入」界面展示中继活跃度;与 runMu 分锁,避免请求路径争用启停锁。
	activityMu      sync.RWMutex
	lastRequestUnix map[string]int64
```

`NewHost`(41-47 行)构造字面量中 `listenAddr: ...` 行后追加:

```go
		lastRequestUnix: map[string]int64{},
```

文件尾追加方法:

```go
// markClientRequest 记录客户端最近一次经过中继的请求时间。
func (host *Host) markClientRequest(clientID string) {
	host.activityMu.Lock()
	host.lastRequestUnix[clientID] = time.Now().Unix()
	host.activityMu.Unlock()
}

// LastRequestUnix 返回客户端最近一次请求的 Unix 秒;0 表示尚无请求。
func (host *Host) LastRequestUnix(clientID string) int64 {
	if host == nil {
		return 0
	}
	host.activityMu.RLock()
	defer host.activityMu.RUnlock()
	return host.lastRequestUnix[clientID]
}
```

`claude.go` 的 `handleClaude` 首行(`cfg := host.configs.Current()` 之前)插入:

```go
	host.markClientRequest(serverconfig.ClientClaudeCode)
```

`codex.go` 的 `handleCodex` 首行同样插入:

```go
	host.markClientRequest(serverconfig.ClientCodex)
```

- [ ] **Step 5: 实现 clients_ui.go 与 bridge 转发**

`internal/client/clients_ui.go`:

```go
package client

import (
	"os"
	"path/filepath"

	serverconfig "cursor/internal/backend/server/config"
)

// ClientUIStatus 是「客户端接入」界面所需的只读事实:安装探测 + 中继活跃度。
// 接管态(applied/漂移)由接管引擎(Plan 2)单独上报,这里刻意不重复。
type ClientUIStatus struct {
	// ClientID 表示客户端固定标识(claude-code / codex)。
	ClientID string `json:"clientId"`
	// Installed 表示本机探测到客户端配置目录(~/.claude 或 ~/.codex)。
	Installed bool `json:"installed"`
	// LastRelayRequestUnix 表示该客户端最近一次经过中继的请求时间;0 = 尚无请求。
	LastRelayRequestUnix int64 `json:"lastRelayRequestUnix"`
}

// clientHomeDirName 返回客户端配置目录名,用于安装探测。
func clientHomeDirName(clientID string) string {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return ".claude"
	case serverconfig.ClientCodex:
		return ".codex"
	default:
		return ""
	}
}

// clientInstalled 探测 homeDir 下是否存在客户端配置目录(只读,不写任何文件)。
func clientInstalled(homeDir string, clientID string) bool {
	name := clientHomeDirName(clientID)
	if homeDir == "" || name == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(homeDir, name))
	return err == nil && info.IsDir()
}

// GetClientUIStatus 返回全部受支持客户端的界面只读状态。
func (s *ProxyService) GetClientUIStatus() []ClientUIStatus {
	homeDir, _ := os.UserHomeDir()
	statuses := make([]ClientUIStatus, 0, 2)
	for _, clientID := range []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex} {
		status := ClientUIStatus{
			ClientID:  clientID,
			Installed: clientInstalled(homeDir, clientID),
		}
		if s != nil && s.relayHost != nil {
			status.LastRelayRequestUnix = s.relayHost.LastRequestUnix(clientID)
		}
		statuses = append(statuses, status)
	}
	return statuses
}
```

`internal/bridge/proxy.go`:DTO 别名区(`CursorAccountStatus` 别名之后)追加:

```go
// ClientUIStatus 是客户端接入界面的安装探测与中继活跃度状态。
type ClientUIStatus = client.ClientUIStatus
```

方法区(`DiscoverProviderModels` 之后)追加:

```go
// GetClientUIStatus 返回客户端接入界面所需的安装探测与中继活跃度。
func (s *ProxyService) GetClientUIStatus() []ClientUIStatus {
	return s.core.GetClientUIStatus()
}
```

- [ ] **Step 6: 跑测试确认通过 + 生成 bindings**

```bash
go build ./... && go test ./internal/backend/relay/ ./internal/client/ -v
wails3 generate bindings -f '' -clean=true
```

Expected: 新增 2 测试 PASS,relay 既有测试无回归;`frontend/bindings/cursor/internal/bridge/proxyservice.js` 出现 `GetClientUIStatus` 导出。

- [ ] **Step 7: clientApi.js 包装**

`frontend/src/services/clientApi.js`:import 块(第 1-19 行)按字母序加入 `GetClientUIStatus`;`getProxyState` 导出之后追加:

```js
export function getClientUIStatus() {
  return withApiLogging("GetClientUIStatus", undefined, () => GetClientUIStatus());
}
```

- [ ] **Step 8: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/
cd frontend && npm run build && cd ..
git diff --check
git add internal/backend/relay/ internal/client/clients_ui.go internal/client/clients_ui_test.go internal/bridge/proxy.go frontend/bindings/ frontend/src/services/clientApi.js frontend/src/i18n
git commit -m "feat(client): 客户端安装探测与中继活跃度上报"
```

---

### Task 4: 托盘每客户端 Provider 切换子菜单

**Files:**
- Create: `internal/app/tray_clients.go`
- Modify: `internal/app/runner.go`(菜单构造区 183-198 行插入子菜单;`updateTrayLabels` 之后定义重建闭包;事件订阅区 269-276 行;初始化 316 行)
- Test: `internal/app/tray_clients_test.go`

**Interfaces:**
- Consumes: `bridge.ProxyService.LoadUserConfig/SaveUserConfig`(proxy.go:88/93;Save 自动 emit `user-config:changed`,见 internal/client/config.go:58-68);`serverconfig.ClientClaudeCode/ClientCodex/ClientProviderType`;Wails v3 alpha.74 已验证 API:`Menu.AddSubmenu(string) *Menu`、`Menu.AddCheckbox(string, bool) *MenuItem`、`Menu.Clear()`、`MenuItem.OnClick/SetEnabled`、`SystemTray.SetMenu(*Menu)`。
- Produces:
  - `func rebuildTrayClientSubmenus(proxyService *bridge.ProxyService, submenus map[string]*application.Menu, locale string)`
  - `func compatibleProviders(providers []serverconfig.ProviderConfig, clientID string) []serverconfig.ProviderConfig`
  - `func trayNoProviderLabel(locale string) string`

- [ ] **Step 1: 写失败测试**

`internal/app/tray_clients_test.go`:

```go
package app

import (
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCompatibleProvidersFiltersByClientType(t *testing.T) {
	providers := []serverconfig.ProviderConfig{
		{ID: "a", Type: "anthropic", DisplayName: "A"},
		{ID: "o", Type: "openai", DisplayName: "O"},
		{ID: "o2", Type: "openai", DisplayName: "O2"},
	}
	claude := compatibleProviders(providers, serverconfig.ClientClaudeCode)
	if len(claude) != 1 || claude[0].ID != "a" {
		t.Fatalf("claude-code 应只见 anthropic 型,得到 %#v", claude)
	}
	codex := compatibleProviders(providers, serverconfig.ClientCodex)
	if len(codex) != 2 || codex[0].ID != "o" || codex[1].ID != "o2" {
		t.Fatalf("codex 应只见 openai 型且保序,得到 %#v", codex)
	}
	if got := compatibleProviders(providers, "grok"); len(got) != 0 {
		t.Fatalf("未知客户端应无兼容 Provider,得到 %#v", got)
	}
}

func TestTrayNoProviderLabelCoversLocales(t *testing.T) {
	seen := map[string]bool{}
	for _, locale := range []string{"zh-CN", "en-US", "ja-JP", "ru-RU", ""} {
		label := trayNoProviderLabel(locale)
		if label == "" {
			t.Fatalf("locale %q 缺文案", locale)
		}
		seen[label] = true
	}
	// zh-CN 与空 locale 走同一兜底,其余三语各不相同 → 至少 4 种文案
	if len(seen) < 4 {
		t.Fatalf("四语言文案应互不相同,得到 %v", seen)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/app/ -run 'TestCompatibleProviders|TestTrayNoProviderLabel' -v`
Expected: 编译失败(`compatibleProviders` 未定义)。

- [ ] **Step 3: 实现 tray_clients.go**

```go
package app

import (
	serverconfig "cursor/internal/backend/server/config"
	bridge "cursor/internal/bridge"
	"cursor/internal/logger"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// compatibleProviders 过滤客户端可绑定的协议兼容 Provider(V1 无协议互转)。
func compatibleProviders(providers []serverconfig.ProviderConfig, clientID string) []serverconfig.ProviderConfig {
	wantType := serverconfig.ClientProviderType(clientID)
	if wantType == "" {
		return nil
	}
	matched := make([]serverconfig.ProviderConfig, 0, len(providers))
	for _, provider := range providers {
		if provider.Type == wantType {
			matched = append(matched, provider)
		}
	}
	return matched
}

// trayNoProviderLabel 返回「无兼容 Provider」占位项的四语言文案。
// 客户端名与 Provider 显示名是专有名词/用户自由文本,不做翻译。
func trayNoProviderLabel(locale string) string {
	if locale == "en-US" {
		return "No compatible provider"
	} else if locale == "ja-JP" {
		return "互換プロバイダーなし"
	} else if locale == "ru-RU" {
		return "Нет совместимых провайдеров"
	}
	return "暂无兼容 Provider"
}

// rebuildTrayClientSubmenus 按最新配置重建每客户端的 Provider 勾选子菜单。
// 整组重建而非逐项 SetChecked:切换要同时取消旧选中项,重建最不易漏态;
// 点击即改 PrimaryProviderID 并保存,relay 按 ID 寻址,下一请求即走新渠道(热切)。
func rebuildTrayClientSubmenus(proxyService *bridge.ProxyService, submenus map[string]*application.Menu, locale string) {
	cfg, err := proxyService.LoadUserConfig()
	if err != nil {
		logger.Errorf("托盘读取配置失败: %v", err)
		return
	}
	for clientID, submenu := range submenus {
		submenu.Clear()
		binding := cfg.Clients[clientID]
		providers := compatibleProviders(cfg.Providers, clientID)
		if len(providers) == 0 {
			submenu.Add(trayNoProviderLabel(locale)).SetEnabled(false)
			continue
		}
		for _, provider := range providers {
			providerID := provider.ID
			targetClientID := clientID
			item := submenu.AddCheckbox(provider.DisplayName, providerID == binding.PrimaryProviderID)
			item.OnClick(func(_ *application.Context) {
				switchTrayClientPrimary(proxyService, targetClientID, providerID)
			})
		}
	}
}

// switchTrayClientPrimary 把客户端主 Provider 切到指定 ID 并保存。
// SaveUserConfig 会广播 user-config:changed,runner 的订阅随之重建子菜单刷新勾选。
func switchTrayClientPrimary(proxyService *bridge.ProxyService, clientID string, providerID string) {
	cfg, err := proxyService.LoadUserConfig()
	if err != nil {
		logger.Errorf("托盘切换读取配置失败: %v", err)
		return
	}
	if cfg.Clients == nil {
		cfg.Clients = map[string]serverconfig.ClientBindingConfig{}
	}
	binding := cfg.Clients[clientID]
	binding.PrimaryProviderID = providerID
	cfg.Clients[clientID] = binding
	if err := proxyService.SaveUserConfig(cfg); err != nil {
		logger.Errorf("托盘切换主 Provider 失败 client=%s err=%v", clientID, err)
	}
}
```

- [ ] **Step 4: runner.go 接线**

菜单构造区:`updateItem := menu.Add("检查更新")...` 块(183-185 行)之后、既有 `menu.AddSeparator()`(186 行)之前插入:

```go
	menu.AddSeparator()
	// 客户端子菜单标题是产品名,不随 locale 变化。
	claudeSubmenu := menu.AddSubmenu("Claude Code")
	codexSubmenu := menu.AddSubmenu("Codex")
```

`updateTrayLabels` 定义结束(255 行)之后、`refreshTray` 定义之前插入:

```go
	clientSubmenus := map[string]*application.Menu{
		serverconfig.ClientClaudeCode: claudeSubmenu,
		serverconfig.ClientCodex:      codexSubmenu,
	}
	rebuildClientSubmenus := func() {
		rebuildTrayClientSubmenus(proxyService, clientSubmenus, currentLocale)
		// SetMenu 是本仓库已验证的原生菜单刷新路径(见 systray.OnClick 一行)。
		systray.SetMenu(menu)
	}
```

事件订阅区(269-276 行):
1. `locale:changed` 回调里 `updateTrayLabels(locale)` 之后追加 `rebuildClientSubmenus()`;
2. `app.Event.On("proxy:state", ...)` 订阅之后新增:

```go
	app.Event.On("user-config:changed", func(event *application.CustomEvent) {
		// Provider 增删、界面/托盘切换主 Provider 都汇到这里,勾选态跟着配置走。
		rebuildClientSubmenus()
	})
```

初始化:`refreshTray()`(316 行)之后追加一行 `rebuildClientSubmenus()`。

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/app/ -v`
Expected: 2 个新测试 PASS,包编译通过。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/
git diff --check
git add internal/app/tray_clients.go internal/app/tray_clients_test.go internal/app/runner.go
git commit -m "feat(app): 托盘每客户端 Provider 切换子菜单"
```

Smoke 备忘(与 Task 6 合并执行):`wails3 dev` → 托盘出现 Claude Code / Codex 子菜单;在界面新增 anthropic Provider 后子菜单自动出现该项;点击勾选项后 `~/.cursorhub/config.yaml` 的 `clients.<id>.primaryProviderId` 变更且勾选迁移。

---

### Task 5: Provider 预设目录 — 静态数据 + ModelEditor 预设下拉

**Files:**
- Create: `frontend/src/data/providerPresets.js`(数据源:`.superpowers/research/plan234/r6-provider-presets.json`,58 条,落库为前端静态模块)
- Modify: `frontend/src/views/ModelEditor.vue`(script imports 2-24 行;state 定义 50-60 行;新增 computed/函数;模板 ① 连接分组 264-279 行)
- Test: `frontend/tests/providerPresets.test.mjs`

**Interfaces:**
- Consumes: `Select.vue`(既有,`modelValue/options/placeholder` + `update:modelValue`);ModelEditor 既有 `handleProviderTypeChange(type)`(117-131 行)。
- Produces(Task 8 向导依赖):
  - `export const PROVIDER_PRESETS = [{ id, name, type, baseURL, region }]`(type 仅 `openai`/`anthropic`;region 仅 `global`/`cn`/`relay`)
  - `export function findPresetByBaseURL(baseURL): preset | null`(忽略大小写与尾斜杠)
  - `export function presetHasPlaceholder(preset): boolean`(baseURL 含 `{...}` 占位符)

- [ ] **Step 1: 写失败测试**

`frontend/tests/providerPresets.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import { findPresetByBaseURL, presetHasPlaceholder, PROVIDER_PRESETS } from "../src/data/providerPresets.js";

test("预设目录数据完整性:58 条、id 唯一、字段枚举合法", () => {
  assert.equal(PROVIDER_PRESETS.length, 58);
  const ids = new Set();
  for (const preset of PROVIDER_PRESETS) {
    assert.ok(preset.id && !ids.has(preset.id), `id 重复或为空: ${preset.id}`);
    ids.add(preset.id);
    assert.ok(["openai", "anthropic"].includes(preset.type), `type 非法: ${preset.id}`);
    assert.ok(["global", "cn", "relay"].includes(preset.region), `region 非法: ${preset.id}`);
    assert.ok(preset.baseURL.startsWith("https://"), `baseURL 非 https: ${preset.id}`);
  }
});

test("findPresetByBaseURL 忽略大小写与尾斜杠", () => {
  assert.equal(findPresetByBaseURL("https://api.openai.com/v1/").id, "openai");
  assert.equal(findPresetByBaseURL("HTTPS://API.OPENAI.COM/v1").id, "openai");
  assert.equal(findPresetByBaseURL("https://unknown.example.com"), null);
  assert.equal(findPresetByBaseURL(""), null);
});

test("presetHasPlaceholder 识别厂商占位符", () => {
  assert.equal(presetHasPlaceholder(findPresetByBaseURL("https://openrouter.ai/api/v1")), false);
  const azure = PROVIDER_PRESETS.find((preset) => preset.id === "azure-openai");
  assert.equal(presetHasPlaceholder(azure), true);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && node --test tests/providerPresets.test.mjs`
Expected: 模块不存在,加载失败。

- [ ] **Step 3: 实现 providerPresets.js**

文件头与工具函数如下;`PROVIDER_PRESETS` 数组从 `.superpowers/research/plan234/r6-provider-presets.json` **逐条搬入**(58 条,去掉恒为 null 的 `modelsURL`/`docsURL` 两字段,其余字段与顺序原样保留,不增删改任何一条——该文件已完成 EasyAIConfig 目录的类型映射/剔除/拆分,见 r6 报告):

```js
// Provider 预设目录:源自 EasyAIConfig provider-catalog(58 条,纯静态数据搬运)。
// baseURL 中的 {resource}/{host}/{workspace}/{account_id} 是厂商分配的占位符,
// 选中此类预设后必须提示用户替换再保存。region: global(国际)/ cn(国内)/ relay(中转)。
export const PROVIDER_PRESETS = [
  { id: "openai", name: "OpenAI", type: "openai", baseURL: "https://api.openai.com/v1", region: "global" },
  { id: "anthropic", name: "Anthropic", type: "anthropic", baseURL: "https://api.anthropic.com", region: "global" },
  { id: "google-gemini", name: "Google Gemini (OpenAI-compatible)", type: "openai", baseURL: "https://generativelanguage.googleapis.com/v1beta/openai", region: "global" },
  { id: "azure-openai", name: "Azure OpenAI", type: "openai", baseURL: "https://{resource}.openai.azure.com/openai/v1", region: "global" },
  { id: "azure-ai-foundry", name: "Azure AI Foundry", type: "openai", baseURL: "https://{resource}.services.ai.azure.com/models", region: "global" },
  { id: "openrouter", name: "OpenRouter", type: "openai", baseURL: "https://openrouter.ai/api/v1", region: "global" },
  { id: "groq", name: "Groq", type: "openai", baseURL: "https://api.groq.com/openai/v1", region: "global" },
  { id: "together", name: "Together AI", type: "openai", baseURL: "https://api.together.xyz/v1", region: "global" },
  { id: "fireworks", name: "Fireworks AI", type: "openai", baseURL: "https://api.fireworks.ai/inference/v1", region: "global" },
  { id: "mistral", name: "Mistral AI", type: "openai", baseURL: "https://api.mistral.ai/v1", region: "global" },
  { id: "cohere", name: "Cohere", type: "openai", baseURL: "https://api.cohere.com/compatibility/v1", region: "global" },
  { id: "perplexity", name: "Perplexity", type: "openai", baseURL: "https://api.perplexity.ai", region: "global" },
  { id: "xai", name: "xAI", type: "openai", baseURL: "https://api.x.ai/v1", region: "global" },
  { id: "deepseek", name: "DeepSeek", type: "openai", baseURL: "https://api.deepseek.com/v1", region: "cn" },
  { id: "siliconflow", name: "SiliconFlow", type: "openai", baseURL: "https://api.siliconflow.cn/v1", region: "cn" },
  { id: "zhipu", name: "Zhipu GLM", type: "openai", baseURL: "https://open.bigmodel.cn/api/paas/v4", region: "cn" },
  { id: "moonshot", name: "Moonshot Kimi", type: "openai", baseURL: "https://api.moonshot.cn/v1", region: "cn" },
  { id: "volcengine-ark", name: "Volcengine Ark", type: "openai", baseURL: "https://ark.cn-beijing.volces.com/api/v3", region: "cn" },
  { id: "dashscope", name: "Alibaba DashScope", type: "openai", baseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", region: "cn" },
  { id: "tencent-hunyuan", name: "Tencent Hunyuan", type: "openai", baseURL: "https://api.hunyuan.cloud.tencent.com/v1", region: "cn" },
  { id: "baidu-qianfan", name: "Baidu Qianfan", type: "openai", baseURL: "https://qianfan.baidubce.com/v2", region: "cn" },
  { id: "baichuan", name: "Baichuan", type: "openai", baseURL: "https://api.baichuan-ai.com/v1", region: "cn" },
  { id: "yi", name: "01.AI Yi", type: "openai", baseURL: "https://api.lingyiwanwu.com/v1", region: "cn" },
  { id: "minimax", name: "MiniMax", type: "openai", baseURL: "https://api.minimax.chat/v1", region: "cn" },
  { id: "stepfun", name: "StepFun", type: "openai", baseURL: "https://api.stepfun.com/v1", region: "cn" },
  { id: "sensenova", name: "SenseNova", type: "openai", baseURL: "https://api.sensenova.cn/compatible-mode/v1", region: "cn" },
  { id: "modelscope", name: "ModelScope", type: "openai", baseURL: "https://api-inference.modelscope.cn/v1", region: "cn" },
  { id: "infiniai", name: "InfiniAI", type: "openai", baseURL: "https://cloud.infini-ai.com/maas/v1", region: "cn" },
  { id: "aihubmix-openai", name: "AiHubMix (OpenAI)", type: "openai", baseURL: "https://aihubmix.com/v1", region: "relay" },
  { id: "aihubmix-anthropic", name: "AiHubMix (Anthropic)", type: "anthropic", baseURL: "https://aihubmix.com/v1", region: "relay" },
  { id: "newapi-openai", name: "New API (OpenAI)", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "newapi-anthropic", name: "New API (Anthropic)", type: "anthropic", baseURL: "https://{host}/v1", region: "relay" },
  { id: "one-api", name: "One API", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "litellm-openai", name: "LiteLLM Proxy (OpenAI)", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "litellm-anthropic", name: "LiteLLM Proxy (Anthropic)", type: "anthropic", baseURL: "https://{host}/v1", region: "relay" },
  { id: "portkey-openai", name: "Portkey (OpenAI)", type: "openai", baseURL: "https://api.portkey.ai/v1", region: "relay" },
  { id: "portkey-anthropic", name: "Portkey (Anthropic)", type: "anthropic", baseURL: "https://api.portkey.ai/v1", region: "relay" },
  { id: "helicone-openai", name: "Helicone AI Gateway (OpenAI)", type: "openai", baseURL: "https://oai.helicone.ai/v1", region: "relay" },
  { id: "helicone-anthropic", name: "Helicone AI Gateway (Anthropic)", type: "anthropic", baseURL: "https://oai.helicone.ai/v1", region: "relay" },
  { id: "requesty", name: "Requesty", type: "openai", baseURL: "https://router.requesty.ai/v1", region: "relay" },
  { id: "novita", name: "Novita AI", type: "openai", baseURL: "https://api.novita.ai/v3/openai", region: "global" },
  { id: "lepton", name: "Lepton AI", type: "openai", baseURL: "https://{workspace}.lepton.run/api/v1", region: "global" },
  { id: "replicate", name: "Replicate", type: "openai", baseURL: "https://api.replicate.com/v1", region: "global" },
  { id: "huggingface", name: "Hugging Face Inference", type: "openai", baseURL: "https://router.huggingface.co/v1", region: "global" },
  { id: "cerebras", name: "Cerebras", type: "openai", baseURL: "https://api.cerebras.ai/v1", region: "global" },
  { id: "sambanova", name: "SambaNova Cloud", type: "openai", baseURL: "https://api.sambanova.ai/v1", region: "global" },
  { id: "nebius", name: "Nebius AI Studio", type: "openai", baseURL: "https://api.studio.nebius.ai/v1", region: "global" },
  { id: "lambda", name: "Lambda Cloud", type: "openai", baseURL: "https://api.lambda.ai/v1", region: "global" },
  { id: "nvidia-nim", name: "NVIDIA NIM", type: "openai", baseURL: "https://integrate.api.nvidia.com/v1", region: "global" },
  { id: "friendli", name: "FriendliAI", type: "openai", baseURL: "https://api.friendli.ai/serverless/v1", region: "global" },
  { id: "deepinfra", name: "DeepInfra", type: "openai", baseURL: "https://api.deepinfra.com/v1/openai", region: "global" },
  { id: "anyscale", name: "Anyscale Endpoints", type: "openai", baseURL: "https://api.endpoints.anyscale.com/v1", region: "global" },
  { id: "hyperbolic", name: "Hyperbolic", type: "openai", baseURL: "https://api.hyperbolic.xyz/v1", region: "global" },
  { id: "parasail", name: "Parasail", type: "openai", baseURL: "https://api.parasail.io/v1", region: "global" },
  { id: "crusoe", name: "Crusoe Cloud", type: "openai", baseURL: "https://api.crusoe.ai/v1", region: "global" },
  { id: "github-models", name: "GitHub Models", type: "openai", baseURL: "https://models.github.ai/inference", region: "global" },
  { id: "vercel-ai-gateway", name: "Vercel AI Gateway", type: "openai", baseURL: "https://ai-gateway.vercel.sh/v1", region: "relay" },
  { id: "cloudflare-workers-ai", name: "Cloudflare Workers AI", type: "openai", baseURL: "https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1", region: "global" },
];

function normalizeURLKey(value) {
  return String(value || "").trim().replace(/\/+$/, "").toLowerCase();
}

// findPresetByBaseURL 按 BaseURL 反查预设(服务收录流程的命名预填)。
export function findPresetByBaseURL(baseURL) {
  const key = normalizeURLKey(baseURL);
  if (!key) return null;
  return PROVIDER_PRESETS.find((preset) => normalizeURLKey(preset.baseURL) === key) ?? null;
}

// presetHasPlaceholder 判断预设 baseURL 是否含厂商占位符(需要用户手工替换)。
export function presetHasPlaceholder(preset) {
  return Boolean(preset && preset.baseURL.includes("{"));
}
```

落库后与研究产出交叉核对(防手误):

```bash
python3 - <<'EOF'
import json, re
src = json.load(open(".superpowers/research/plan234/r6-provider-presets.json"))
text = open("frontend/src/data/providerPresets.js").read()
rows = re.findall(r'\{ id: "([^"]+)", name: "([^"]+)", type: "([^"]+)", baseURL: "([^"]+)", region: "([^"]+)" \}', text)
assert len(rows) == len(src) == 58, (len(rows), len(src))
for got, want in zip(rows, src):
    assert got == (want["id"], want["name"], want["type"], want["baseURL"], want["region"]), got
print("58 条逐字段一致")
EOF
```

Expected: 输出 `58 条逐字段一致`。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && node --test tests/`
Expected: 3 个新测试 + Task 1 的 6 个测试全部 PASS。

- [ ] **Step 5: ModelEditor.vue 预设下拉**

script:import 区(第 24 行 `} from "@/state/appState";` 后)加:

```js
import { findPresetByBaseURL, presetHasPlaceholder, PROVIDER_PRESETS } from "@/data/providerPresets";
```

state 区(`const saveError = ref("");` 之后,60 行附近)加:

```js
const selectedPresetId = ref("");

const presetRegionLabels = { global: "国际", cn: "国内", relay: "中转" };

const presetOptions = computed(() =>
  PROVIDER_PRESETS.map((preset) => ({
    label: `${preset.name} · ${presetRegionLabels[preset.region]}`,
    value: preset.id,
  })),
);

const presetPlaceholderHint = computed(() => {
  const preset = PROVIDER_PRESETS.find((item) => item.id === selectedPresetId.value);
  return presetHasPlaceholder(preset)
    ? "该预设地址含 {} 占位符,请替换为厂商分配的值再保存。"
    : "";
});

// applyPreset:预设自动填类型与 BaseURL,用户只需填 Key(spec §3.6)。
function applyPreset(presetId) {
  selectedPresetId.value = presetId;
  const preset = PROVIDER_PRESETS.find((item) => item.id === presetId);
  if (!preset) return;
  if (draft.type !== preset.type) {
    handleProviderTypeChange(preset.type);
  }
  draft.baseURL = preset.baseURL;
  if (!draft.displayName) {
    draft.displayName = preset.name;
  }
}
```

模板:① 连接分组内、`Provider 类型` 字段(268-274 行 SegmentedControl 块)**之前**插入(仅新增模式显示):

```vue
            <label v-if="editorIndex < 0" class="flex flex-col gap-1.5">
              <span class="text-[12.5px] font-semibold text-ink-mute">从预设开始 <span class="font-normal text-ink-faint">可选</span></span>
              <Select
                :model-value="selectedPresetId"
                :options="presetOptions"
                placeholder="选择常用厂商 / 中转站…"
                aria-label="Provider 预设"
                @update:model-value="applyPreset"
              />
              <span v-if="presetPlaceholderHint" class="text-[11px] text-warn">{{ presetPlaceholderHint }}</span>
            </label>
```

- [ ] **Step 6: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/data/providerPresets.js frontend/tests/providerPresets.test.mjs frontend/src/views/ModelEditor.vue frontend/src/i18n
git commit -m "feat(frontend): Provider 预设目录与新增预设下拉"
```

Smoke:新增 Provider 页选择「Anthropic · 国际」→ 类型切到 Anthropic、BaseURL 自动填 `https://api.anthropic.com`、显示名预填;选择 Azure OpenAI → 出现占位符替换提示。

---

### Task 6: 路由 + 导航 + 「客户端接入」列表页

**Files:**
- Create: `frontend/src/components/clients/clientMeta.js`(客户端静态元数据,列表页/详情页/向导共用)
- Create: `frontend/src/views/ClientConfig.vue`
- Modify: `frontend/src/router/index.js`(routes 数组 10-15 行)
- Modify: `frontend/src/layouts/MainLayout.vue`(navItems 28-31 行;状态条 262 行)

**Interfaces:**
- Consumes: Task 2 的 `appState.clients/relayListenAddr/relayRunning`、`saveClientBinding`;Task 3 的 `getClientUIStatus`;Task 1 的 `CLIENT_IDS/CLIENT_TIERS/resolveTierTarget/tierAlias`;`@wailsio/runtime` 的 `Browser.OpenURL(url)`(已验证存在);既有 `showModal/reloadUserConfig/syncServiceState/toUserError`。
- Produces(Task 7/8 依赖):
  - `clientMeta.js`:`export const CLIENT_META = { "claude-code": { name, icon, installURL, relayPath }, codex: {...} }`、`export const REASONING_EFFORT_OPTIONS = [{ label, value } × 5]`
  - 路由 `/client-config`(列表页)与导航项 `03 客户端接入`(match 同时含 `/client-editor`)
  - 任务边界约定:`/client-editor` 路由与组件由 Task 7 交付。本任务阶段通向该路由的**两个入口都必须封住**:①「详情」按钮渲染为 `disabled`(带说明 title);② `handleToggle` 在 `primaryProviderId` 为空时**不跳向导路由**,改为 `showModal` 提示「详情页与向导在后续任务交付」(`openWizard` 函数本任务不定义)。两处均由 Task 7 Step 4 恢复为路由跳转,两侧 diff 见各自步骤——避免单独 commit 后用户点开关/按钮撞上 vue-router 未匹配警告。

- [ ] **Step 1: clientMeta.js**

```js
// 客户端静态元数据与共享选项(列表页/详情页/向导共用)。
// 图标沿用 Provider 类型二分的既有 iconify 类;installURL 是官方安装入口。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";

export const CLIENT_META = {
  [CLIENT_CLAUDE_CODE]: {
    name: "Claude Code",
    icon: "icon-[logos--claude-icon]",
    installURL: "https://claude.com/claude-code",
    relayPath: "/claude",
  },
  [CLIENT_CODEX]: {
    name: "Codex",
    icon: "icon-[bxl--openai]",
    installURL: "https://developers.openai.com/codex/cli/",
    relayPath: "/codex/v1",
  },
};

export const REASONING_EFFORT_OPTIONS = [
  { label: "低", value: "low" },
  { label: "中", value: "medium" },
  { label: "高", value: "high" },
  { label: "极高", value: "xhigh" },
  { label: "最高", value: "max" },
];
```

- [ ] **Step 2: 路由与导航**

`frontend/src/router/index.js`:import 区加 `import ClientConfig from "@/views/ClientConfig.vue";`,routes 数组 `{ path: "/model-editor", component: ModelEditor },` 之后加:

```js
    { path: "/client-config", component: ClientConfig },
```

(`beforeEach` 激活守卫按「非 /activate 全拦」设计,无需改动。)

`frontend/src/layouts/MainLayout.vue` navItems(28-31 行)改为:

```js
const navItems = [
  { n: "01", label: "总览", path: "/", match: ["/"] },
  { n: "02", label: "模型接入", path: "/model-config", match: ["/model-config", "/model-editor"] },
  { n: "03", label: "客户端接入", path: "/client-config", match: ["/client-config", "/client-editor"] },
];
```

状态条(262 行)`<span v-if="appState.serviceRunning" ...>代理 {{ appState.proxyListenAddr }}</span>` **之前**插入:

```vue
      <span v-if="appState.serviceRunning && appState.relayRunning" class="shrink-0 whitespace-nowrap">中继 {{ appState.relayListenAddr }}</span>
```

- [ ] **Step 3: ClientConfig.vue 完整实现**

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { showModal } from "@/composables/useModal";
import { getClientUIStatus } from "@/services/clientApi";
import {
  appState,
  reloadUserConfig,
  saveClientBinding,
  syncServiceState,
  toUserError,
} from "@/state/appState";
import { CLIENT_IDS, CLIENT_TIERS, resolveTierTarget, tierAlias } from "@/state/clientBindings";
import { Browser } from "@wailsio/runtime";
import { onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

const uiStatus = ref({});
const nowUnix = ref(Math.floor(Date.now() / 1000));
const togglingClientID = ref("");
let pollTimer = null;
let clockTimer = null;

async function refreshUIStatus() {
  try {
    const rows = await getClientUIStatus();
    const next = {};
    for (const row of Array.isArray(rows) ? rows : []) {
      if (row?.clientId) next[row.clientId] = row;
    }
    uiStatus.value = next;
  } catch (_error) {
    // 探测失败不阻塞页面,保持上一次状态。
  }
}

function bindingOf(clientID) {
  return appState.clients?.[clientID] ?? null;
}

function primaryProviderOf(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.primaryProviderId) return null;
  return appState.providers.find((provider) => provider.id === binding.primaryProviderId) ?? null;
}

// tierChips:每档展示「稳定别名 → 真实指向」,覆写档带徽标(spec §3.3 别名对照)。
function tierChips(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.primaryProviderId) return [];
  return (CLIENT_TIERS[clientID] || []).map((tier) => {
    const target = resolveTierTarget(appState.providers, binding, tier);
    return {
      tier,
      alias: tierAlias(tier),
      resolved: target ? target.model.modelID : "未解析",
      overridden: Boolean(target?.overridden),
    };
  });
}

function installedOf(clientID) {
  return Boolean(uiStatus.value[clientID]?.installed);
}

function activityText(clientID) {
  const last = Number(uiStatus.value[clientID]?.lastRelayRequestUnix || 0);
  if (!last) return "暂无请求";
  const seconds = Math.max(0, nowUnix.value - last);
  if (seconds < 60) return `最近请求 ${seconds} 秒前`;
  if (seconds < 3600) return `最近请求 ${Math.floor(seconds / 60)} 分钟前`;
  return `最近请求 ${Math.floor(seconds / 3600)} 小时前`;
}

// 脊线三色:绿 = 接管中且中继在跑;红 = 接管中但中继未运行;灰 = 未接管。
// 外部漂移转红由 Task 8 叠加接管引擎状态。
function spineClass(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return "bg-edge-strong";
  return appState.relayRunning ? "bg-ok" : "bg-danger";
}

function statusText(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return installedOf(clientID) ? "检测到本机安装,可接管" : "未检测到本机安装";
  return appState.relayRunning ? "接管中" : "接管中 · 服务未运行";
}

function statusClass(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return "text-ink-faint";
  return appState.relayRunning ? "text-ok" : "text-danger-soft";
}

function formatIndex(index) {
  return String(index + 1).padStart(2, "0");
}

function openEditor(clientID) {
  router.push({ path: "/client-editor", query: { id: clientID } });
}

async function handleToggle(clientID) {
  const binding = bindingOf(clientID);
  if (!binding || togglingClientID.value) return;
  if (!binding.enabled) {
    // 从未配置过主 Provider → 需要首次接管向导。/client-editor 路由到 Task 7 才注册,
    // 本任务阶段先弹提示,Task 7 Step 4 恢复为 openWizard 跳转(与「详情」按钮同批)。
    if (!binding.primaryProviderId) {
      await showModal({ title: "向导即将可用", content: "详情页与首次接管向导在后续任务交付。", showCancel: false });
      return;
    }
    await persistEnabled(clientID, binding, true, "开启接管失败");
    return;
  }
  const confirmed = await showModal({
    title: "停用接管",
    content: `停用后 ${CLIENT_META[clientID].name} 将不再经过本地中继。`,
    confirmText: "停用",
    cancelText: "取消",
  });
  if (!confirmed) return;
  await persistEnabled(clientID, binding, false, "停用接管失败");
}

async function persistEnabled(clientID, binding, enabled, failTitle) {
  togglingClientID.value = clientID;
  try {
    const result = await saveClientBinding(clientID, { ...binding, enabled });
    if (!result.ok) {
      await showModal({ title: failTitle, content: result.error, showCancel: false });
    }
  } finally {
    togglingClientID.value = "";
  }
}

async function handleOpenInstallURL(clientID) {
  try {
    await Browser.OpenURL(CLIENT_META[clientID].installURL);
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

onMounted(async () => {
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  await refreshUIStatus();
  pollTimer = window.setInterval(refreshUIStatus, 10000);
  clockTimer = window.setInterval(() => {
    nowUnix.value = Math.floor(Date.now() / 1000);
  }, 1000);
});

onUnmounted(() => {
  if (pollTimer) window.clearInterval(pollTimer);
  if (clockTimer) window.clearInterval(clockTimer);
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[920px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENTS</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">客户端接入</h1>
          <p class="mt-1 text-[12.5px] text-ink-mute">把 Claude Code / Codex 接到本地中继,共享统一 Provider 池,切换免重启热生效。</p>
        </div>
      </div>

      <!-- 固定两张客户端卡片(不是动态 CRUD 列表) -->
      <div class="flex flex-col gap-3">
        <div
          v-for="(clientID, listIndex) in CLIENT_IDS"
          :key="clientID"
          class="relative border border-edge-strong bg-surface pb-4 pl-[28px] pr-6 pt-[15px] shadow-print transition-colors"
        >
          <div class="absolute bottom-0 left-0 top-0 w-[3px]" :class="spineClass(clientID)"></div>

          <div class="flex flex-wrap items-center gap-[13px]">
            <span class="font-num text-[9px] font-bold tracking-[0.1em] text-ink-faint">{{ formatIndex(listIndex) }}</span>
            <div class="grid size-[34px] shrink-0 place-items-center border border-edge bg-surface-base">
              <span :class="CLIENT_META[clientID].icon" class="text-[16px]"></span>
            </div>
            <div class="min-w-0 flex-1">
              <div class="truncate text-[14px] font-bold">{{ CLIENT_META[clientID].name }}</div>
              <div class="mt-px truncate font-num text-[10.5px] text-ink-faint">
                {{ primaryProviderOf(clientID) ? primaryProviderOf(clientID).displayName : "未绑定主 Provider" }}
              </div>
            </div>
            <div class="ml-auto flex shrink-0 items-center gap-4">
              <span class="whitespace-nowrap font-num text-[10px] text-ink-faint">{{ activityText(clientID) }}</span>
              <span class="whitespace-nowrap font-num text-[10.5px] font-bold tracking-[0.06em]" :class="statusClass(clientID)">{{ statusText(clientID) }}</span>
              <!-- 接管开关(手写 switch,风格对齐 Home.vue 直连模式开关) -->
              <button
                type="button"
                role="switch"
                :aria-checked="Boolean(bindingOf(clientID)?.enabled)"
                :aria-label="`接管 ${CLIENT_META[clientID].name}`"
                :disabled="Boolean(togglingClientID) || (!installedOf(clientID) && !bindingOf(clientID)?.enabled)"
                class="relative h-[24px] w-[42px] shrink-0 border-[1.5px] transition-colors disabled:opacity-55"
                :class="bindingOf(clientID)?.enabled ? 'border-brand bg-brand-tint' : 'border-edge-strong bg-surface-hover'"
                @click="handleToggle(clientID)"
              >
                <span
                  class="absolute top-[2px] h-[16px] w-[16px] border-[1.5px] border-edge-ink bg-surface transition-all"
                  :class="bindingOf(clientID)?.enabled ? 'left-[20px] !border-brand !bg-brand' : 'left-[2px]'"
                />
              </button>
              <Button variant="default" disabled title="详情页在下一任务交付" @click="openEditor(clientID)">详情</Button>
            </div>
          </div>

          <!-- 档位 chip:别名 → 真实指向 -->
          <div v-if="tierChips(clientID).length" class="mt-2.5 flex flex-wrap gap-1.5 pl-[47px]">
            <span
              v-for="chip in tierChips(clientID)"
              :key="chip.tier"
              class="max-w-[280px] truncate border px-2 py-[3px] font-num text-[10px]"
              :class="chip.overridden ? 'border-warn-edge bg-warn-tint text-warn' : 'border-edge-soft bg-surface-base text-ink-mute'"
              :title="`${chip.alias} → ${chip.resolved}`"
            >
              {{ chip.alias }} → {{ chip.resolved }}
            </span>
          </div>

          <!-- 空态:未接管时展示安装检测结果(spec §3.2) -->
          <div v-if="!bindingOf(clientID)?.enabled" class="mt-2.5 pl-[47px]">
            <div v-if="installedOf(clientID)" class="text-[11.5px] text-ink-mute">
              已检测到本机安装,开启右上开关即可进入首次接管向导。
            </div>
            <div v-else class="flex flex-wrap items-center gap-3 text-[11.5px] text-ink-faint">
              <span>本机未检测到该客户端。</span>
              <button type="button" class="border border-edge px-2 py-[3px] text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleOpenInstallURL(clientID)">
                官方安装指引 ↗
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="mt-4 border border-edge bg-surface px-4 py-3 text-xs leading-5 text-ink-mute">
        接管前会自动快照客户端原始配置;停用接管或退出应用时恢复,客户端即回到官方直连。
      </div>
    </div>
  </div>
</template>
```

- [ ] **Step 4: 构建验证**

Run: `cd frontend && npm run build`
Expected: 构建通过,无未解析 import。

- [ ] **Step 5: 手动 smoke(证据必须留存到任务报告)**

`wails3 dev` 启动后逐条确认:
1. 侧栏出现「03 客户端接入」,点击进入列表页,两张固定卡片(Claude Code / Codex);
2. 本机存在 `~/.claude` → Claude Code 卡片显示"检测到本机安装,可接管"(只读探测,不写文件);
3. 启动服务后状态条出现「中继 127.0.0.1:18081」;
4. 手工在 `~/.cursorhub/config.yaml` 给 claude-code 配 `enabled: true` + 有效 `primaryProviderId` 并重载 → 卡片脊线转绿、状态"接管中"、档位 chip 展示 `cursorhub-haiku → <真实模型>` 等四条;
5. `curl -s -X POST http://127.0.0.1:18081/claude/v1/messages -d '{}'` 后 10 秒内卡片活跃度变为"最近请求 N 秒前"。

> **验证豁免记录(已于 2026-08-09 真机补跑,豁免解除)**:首轮在无头 agent 沙箱中不可执行,曾降级为静态验证。2026-08-09 在真实 macOS 桌面用本分支代码构建并启动应用(三监听 18080/18081/18090 全部就位、授权已激活)完成补跑,证据为逐屏截图:
>
> - [x] 1. 侧栏出现「客户端接入」,进入列表页,两张固定卡片(Claude Code / Codex)
> - [x] 2. Claude Code 与 Codex 均显示「检测到本机安装,可接管」(只读探测,全程未写客户端文件)
> - [x] 3. 状态条显示「中继 127.0.0.1:18081」
> - [x] 4a. 档位 chip 的别名→真实模型对照渲染正确:Codex 行显示 `cursorhub-main → gpt-5.6-sol`
> - [ ] 4b. **未验证**:`enabled: true` 下的脊线转绿与「接管中」态。刻意跳过——该步会改写验证者本机真实的 `~/.claude/settings.json` 与 `~/.codex/*`;快照/恢复链路已由 `internal/client` 的 StopProxy/ShutdownForQuit 测试覆盖,但**接管态的界面渲染仍缺真机证据**,留待下次有可牺牲环境时补
> - [x] 5. `curl -X POST http://127.0.0.1:18081/codex/v1/responses` 后卡片活跃度变为「Last request 10 sec ago」,且 Claude Code 行仍为「No requests yet」,证明活跃度按客户端隔离且界面实时轮询
>
> 补跑期间三个真实配置文件(`~/.claude/settings.json`、`~/.codex/auth.json`、`~/.codex/config.toml`)的 sha1 与补跑前完全一致,确认只读探测未产生任何写入。

- [ ] **Step 6: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/components/clients/clientMeta.js frontend/src/views/ClientConfig.vue frontend/src/router/index.js frontend/src/layouts/MainLayout.vue frontend/src/i18n
git commit -m "feat(frontend): 客户端接入列表页与导航"
```

---

### Task 7: 客户端详情页 — 主 Provider 卡片选择 + 档位映射表

**Files:**
- Create: `frontend/src/components/clients/TierMappingTable.vue`
- Create: `frontend/src/views/ClientEditor.vue`
- Modify: `frontend/src/router/index.js`(注册 `/client-editor`)
- Modify: `frontend/src/views/ClientConfig.vue`(移除「详情」按钮的 disabled 与 title)

**Interfaces:**
- Consumes: Task 1 的解析/归一化函数;Task 2 的 `appState.clients/relayListenAddr` 与 `saveClientBinding`;Task 6 的 `CLIENT_META/REASONING_EFFORT_OPTIONS`;既有 `Switch.vue`(props `enabled/busy/compact/label/description`,emit `change`)、`Select.vue`、`Button.vue`、`useMessage`、`copy-text-to-clipboard`。
- Produces(Task 8 依赖):
  - 路由 `/client-editor?id=<clientID>`(非法 id 重定向列表页;query 另支持 `wizard=1`,Task 8 消费)
  - `TierMappingTable.vue` props `{ clientId, binding, providers }`,emit `change` 载荷 `{ tier, target: { providerId, modelId } | null }`(null = 恢复跟随)
  - `ClientEditor.vue` 内 `syncFromState()` / `persist(successText)` 模式(Task 8 在同文件挂向导与接管控制组件)

- [ ] **Step 1: TierMappingTable.vue 完整实现**

```vue
<script setup>
import Select from "@/components/ui/Select.vue";
import { CLIENT_PROVIDER_TYPE, CLIENT_TIERS, resolveTierTarget, tierAlias } from "@/state/clientBindings";
import { computed, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  binding: { type: Object, required: true },
  providers: { type: Array, required: true },
});
const emit = defineEmits(["change"]);

const expandedTier = ref("");
// 覆写草稿:先选 Provider 再选模型,两项齐全才允许提交。
const draftProviderId = ref("");
const draftModelId = ref("");

const compatibleProviders = computed(() =>
  props.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);

const providerOptions = computed(() =>
  compatibleProviders.value.map((provider) => ({ label: provider.displayName, value: provider.id })),
);

const modelOptions = computed(() => {
  const provider = compatibleProviders.value.find((item) => item.id === draftProviderId.value);
  return (provider?.models ?? [])
    .filter((model) => model.enabled)
    .map((model) => ({ label: model.modelID, value: model.modelID }));
});

// rows:每档同时给出稳定别名与当前真实指向(spec §3.3 别名对照展示)。
const rows = computed(() =>
  (CLIENT_TIERS[props.clientId] || []).map((tier) => {
    const target = resolveTierTarget(props.providers, props.binding, tier);
    return {
      tier,
      alias: tierAlias(tier),
      overridden: Boolean(props.binding.tierOverrides?.[tier]),
      providerName: target?.provider?.displayName || "",
      providerHost: formatHost(target?.provider?.baseURL || ""),
      modelId: target?.model?.modelID || "",
    };
  }),
);

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

function openOverride(row) {
  if (expandedTier.value === row.tier) {
    expandedTier.value = "";
    return;
  }
  const current = props.binding.tierOverrides?.[row.tier];
  draftProviderId.value = current?.providerId || props.binding.primaryProviderId || "";
  draftModelId.value = current?.modelId || "";
  expandedTier.value = row.tier;
}

function handleDraftProviderChange(providerId) {
  draftProviderId.value = providerId;
  draftModelId.value = "";
}

function confirmOverride(tier) {
  if (!draftProviderId.value || !draftModelId.value) return;
  emit("change", { tier, target: { providerId: draftProviderId.value, modelId: draftModelId.value } });
  expandedTier.value = "";
}

function resetOverride(tier) {
  emit("change", { tier, target: null });
  expandedTier.value = "";
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <div v-for="row in rows" :key="row.tier" class="border border-edge bg-surface-base">
      <div class="flex flex-wrap items-center gap-3 px-3 py-2.5">
        <span class="w-[132px] shrink-0 font-num text-[11px] font-bold text-ink">{{ row.alias }}</span>
        <span class="shrink-0 font-num text-[10px] text-ink-faint">→</span>
        <span
          v-if="row.modelId"
          class="min-w-0 flex-1 truncate font-num text-[11px] text-ink-mute"
          :title="`${row.providerName} / ${row.modelId}`"
        >{{ row.providerHost }} / {{ row.modelId }}</span>
        <span v-else class="min-w-0 flex-1 text-[11.5px] text-danger-soft">未能解析,请检查主 Provider 的启用模型</span>
        <span v-if="row.overridden" class="shrink-0 border border-warn-edge bg-warn-tint px-1.5 py-[2px] font-num text-[9px] font-bold tracking-[0.08em] text-warn">已覆写</span>
        <span v-else class="shrink-0 px-1.5 py-[2px] text-[10.5px] text-ink-faint">跟随主 Provider</span>
        <button
          type="button"
          class="shrink-0 border border-edge px-2 py-1 text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink"
          @click="openOverride(row)"
        >{{ expandedTier === row.tier ? "收起" : "覆写" }}</button>
      </div>
      <div v-if="expandedTier === row.tier" class="flex flex-wrap items-end gap-3 border-t border-edge-soft bg-brand-tint px-3 py-3">
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[11px] text-ink-mute">覆写 Provider</span>
          <Select :model-value="draftProviderId" :options="providerOptions" placeholder="选择 Provider" @update:model-value="handleDraftProviderChange" />
        </label>
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[11px] text-ink-mute">覆写模型</span>
          <Select v-model="draftModelId" :options="modelOptions" placeholder="选择模型" />
        </label>
        <div class="flex shrink-0 gap-2">
          <button
            type="button"
            class="border border-edge-strong px-3 py-2 text-[11.5px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
            :disabled="!draftProviderId || !draftModelId"
            @click="confirmOverride(row.tier)"
          >应用覆写</button>
          <button
            v-if="row.overridden"
            type="button"
            class="border border-edge px-3 py-2 text-[11.5px] text-ink-mute transition-colors hover:text-ink"
            @click="resetOverride(row.tier)"
          >恢复跟随</button>
        </div>
      </div>
    </div>
  </div>
</template>
```

- [ ] **Step 2: ClientEditor.vue 完整实现**

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META, REASONING_EFFORT_OPTIONS } from "@/components/clients/clientMeta";
import TierMappingTable from "@/components/clients/TierMappingTable.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, reloadUserConfig, saveClientBinding, syncServiceState } from "@/state/appState";
import {
  CLIENT_CLAUDE_CODE,
  CLIENT_CODEX,
  CLIENT_IDS,
  CLIENT_PROVIDER_TYPE,
  normalizeClientBinding,
} from "@/state/clientBindings";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();
const message = useMessage();

const clientId = computed(() => {
  const id = String(route.query.id || "");
  return CLIENT_IDS.includes(id) ? id : "";
});
const meta = computed(() => CLIENT_META[clientId.value] || { name: "", icon: "", relayPath: "" });
const providerTypeLabel = computed(() => (CLIENT_PROVIDER_TYPE[clientId.value] === "anthropic" ? "Anthropic" : "OpenAI 兼容"));

const binding = reactive(normalizeClientBinding(CLIENT_CLAUDE_CODE, null));
const saving = ref(false);

// syncFromState:后端权威值 → 本地编辑对象。保存失败/外部变更都回到这条路径。
function syncFromState() {
  Object.assign(binding, normalizeClientBinding(clientId.value, appState.clients?.[clientId.value]));
}

const compatibleProviders = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[clientId.value]),
);

const relayBaseURL = computed(() => {
  const addr = appState.relayListenAddr || "127.0.0.1:18081";
  return `http://${addr}${meta.value.relayPath}`;
});

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

// persist:所有编辑动作即改即存(「点卡即切热生效」的实现);失败回滚到后端权威值。
async function persist(successText = "") {
  if (saving.value) return false;
  saving.value = true;
  try {
    const result = await saveClientBinding(clientId.value, {
      ...binding,
      tierOverrides: { ...binding.tierOverrides },
      integrations: { ...binding.integrations },
    });
    if (!result.ok) {
      await showModal({ title: "保存失败", content: result.error, showCancel: false });
      syncFromState();
      return false;
    }
    syncFromState();
    if (successText) message.success(successText);
    return true;
  } finally {
    saving.value = false;
  }
}

async function handleToggleEnabled(next) {
  if (next && !binding.primaryProviderId) {
    await showModal({ title: "尚未选择主 Provider", content: "请先在右侧选择一个主 Provider,再开启接管。", showCancel: false });
    return;
  }
  binding.enabled = next;
  await persist(next ? "已开启接管" : "已停用接管");
}

async function handleSelectPrimary(providerId) {
  if (binding.primaryProviderId === providerId) return;
  binding.primaryProviderId = providerId;
  await persist("主 Provider 已切换,立即生效");
}

async function handleOverrideChange({ tier, target }) {
  if (target) {
    binding.tierOverrides = { ...binding.tierOverrides, [tier]: target };
  } else {
    const next = { ...binding.tierOverrides };
    delete next[tier];
    binding.tierOverrides = next;
  }
  await persist(target ? "档位覆写已生效" : "已恢复跟随主 Provider");
}

async function handleIntegrationChange(key, next) {
  binding.integrations = { ...binding.integrations, [key]: next };
  await persist();
}

async function handleReasoningEffortChange(effort) {
  binding.reasoningEffort = effort;
  await persist();
}

function handleCopyRelayURL() {
  copyTextToClipboard(relayBaseURL.value);
  message.success("已复制中继地址");
}

function goBack() {
  router.push("/client-config");
}

function goCreateProvider() {
  router.push({ path: "/model-editor", query: { index: "-1", type: CLIENT_PROVIDER_TYPE[clientId.value] } });
}

// 外部变更(托盘切换 / user-config:changed 广播)时,非保存中即跟随权威值。
watch(
  () => appState.clients?.[clientId.value],
  () => {
    if (!saving.value) syncFromState();
  },
  { deep: true },
);

onMounted(async () => {
  if (!clientId.value) {
    router.replace("/client-config");
    return;
  }
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  syncFromState();
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[1180px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENT · 详情</div>
          <h1 class="mt-1.5 flex items-center gap-2.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">
            <span :class="meta.icon" class="text-[18px]"></span>{{ meta.name }}
          </h1>
        </div>
        <Button variant="default" @click="goBack">← 返回列表</Button>
      </div>

      <div class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[340px_minmax(0,1fr)]">
        <!-- 左:接管控制(sticky) -->
        <section class="flex flex-col gap-[18px] border border-edge-strong bg-surface p-5 shadow-print lg:sticky lg:top-0">
          <div class="flex flex-col gap-3">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">① 接管</div>
            <Switch
              :enabled="binding.enabled"
              :busy="saving"
              label="接管该客户端"
              description="流量经本地中继,切换 Provider 免重启热生效。"
              @change="handleToggleEnabled"
            />
          </div>

          <div class="flex flex-col gap-2 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">② 中继地址</div>
            <button
              type="button"
              class="flex items-center justify-between gap-2 border border-dashed border-edge px-2.5 py-2 text-left font-num text-[11px] text-ink-mute transition-colors hover:border-brand hover:text-brand"
              title="点击复制"
              @click="handleCopyRelayURL"
            >
              <span class="truncate">{{ relayBaseURL }}</span><span class="shrink-0">⧉</span>
            </button>
            <span class="text-[11px] leading-5 text-ink-faint">接管后写入客户端配置的地址(只读)。客户端状态栏显示的模型名是 cursorhub- 前缀稳定别名,真实指向见右侧档位映射。</span>
          </div>

          <!-- ③ 联动:开关经 SaveUserConfig 钩子由 Plan 3 的声明式同步引擎消费,
               保存即生效(desktopApp/vscodeExtension 需接管启用且服务运行)。 -->
          <div v-if="clientId === CLIENT_CLAUDE_CODE" class="flex flex-col gap-1 border-t border-edge-soft pt-4">
            <div class="mb-1 font-num text-[10px] font-bold tracking-[0.16em] text-brand">③ 联动</div>
            <Switch compact :enabled="binding.integrations.desktopApp" :busy="saving" label="Claude 桌面 App" description="接管启用且服务运行时,将桌面 App 切到本地网关;需重启 Claude 桌面 App 生效。" @change="(next) => handleIntegrationChange('desktopApp', next)" />
            <Switch compact :enabled="binding.integrations.vscodeExtension" :busy="saving" label="VS Code 扩展" description="接管启用且服务运行时写入扩展标记;关闭仅移除本应用写入的标记。" @change="(next) => handleIntegrationChange('vscodeExtension', next)" />
            <Switch compact :enabled="binding.integrations.skipOnboarding" :busy="saving" label="跳过首次引导" description="写入引导完成标记,跳过 Claude Code 首次引导;关闭不回收标记。" @change="(next) => handleIntegrationChange('skipOnboarding', next)" />
          </div>

          <div v-if="clientId === CLIENT_CODEX" class="flex flex-col gap-1.5 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">③ 推理强度</div>
            <Select :model-value="binding.reasoningEffort" :options="REASONING_EFFORT_OPTIONS" aria-label="推理强度" @update:model-value="handleReasoningEffortChange" />
          </div>
        </section>

        <!-- 右:主 Provider + 档位映射 -->
        <div class="flex min-w-0 flex-col gap-4">
          <section class="border border-edge-strong bg-surface p-5 shadow-print">
            <h2 class="text-[15px] font-bold text-white">主 Provider</h2>
            <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">只列出协议兼容({{ providerTypeLabel }})的 Provider;点卡即切,热生效无需重启客户端。</p>
            <div v-if="compatibleProviders.length === 0" class="mt-4 flex flex-col items-start gap-3 border border-dashed border-edge-strong bg-surface-base p-4">
              <span class="text-[12.5px] text-ink-mute">统一池里还没有{{ providerTypeLabel }}型 Provider。</span>
              <Button variant="primary" @click="goCreateProvider">去新增 Provider</Button>
            </div>
            <div v-else class="mt-4 grid grid-cols-1 gap-2.5 md:grid-cols-2">
              <button
                v-for="provider in compatibleProviders"
                :key="provider.id"
                type="button"
                class="flex items-center gap-3 border px-3.5 py-3 text-left transition-colors disabled:opacity-60"
                :class="provider.id === binding.primaryProviderId ? 'border-brand bg-brand-tint shadow-print' : 'border-edge-strong bg-surface-base hover:border-edge-ink'"
                :disabled="saving"
                @click="handleSelectPrimary(provider.id)"
              >
                <span class="grid size-[30px] shrink-0 place-items-center border border-edge bg-surface"><span :class="meta.icon" class="text-[14px]"></span></span>
                <span class="min-w-0 flex-1">
                  <span class="block truncate text-[13px] font-bold">{{ provider.displayName }}</span>
                  <span class="block truncate font-num text-[10px] text-ink-faint">{{ formatHost(provider.baseURL) }}</span>
                </span>
                <span v-if="provider.id === binding.primaryProviderId" class="icon-[mdi--check-circle] shrink-0 text-[15px] text-brand"></span>
              </button>
            </div>
          </section>

          <section class="border border-edge-strong bg-surface p-5 shadow-print">
            <h2 class="text-[15px] font-bold text-white">档位映射</h2>
            <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">每档默认跟随主 Provider 按模型名自动匹配;覆写档带徽标,切换主 Provider 时保持不变。</p>
            <div class="mt-4">
              <TierMappingTable :client-id="clientId" :binding="binding" :providers="appState.providers" @change="handleOverrideChange" />
            </div>
          </section>
        </div>
      </div>
    </div>
  </div>
</template>
```

- [ ] **Step 3: 注册路由**

`frontend/src/router/index.js`:import 区加 `import ClientEditor from "@/views/ClientEditor.vue";`,routes 里 `/client-config` 之后加:

```js
    { path: "/client-editor", component: ClientEditor },
```

- [ ] **Step 4: 打开列表页两个入口(与 Task 6 边界约定对应)**

`frontend/src/views/ClientConfig.vue` 两处修改:

1. 把「详情」按钮行

```vue
              <Button variant="default" disabled title="详情页在下一任务交付" @click="openEditor(clientID)">详情</Button>
```

改为:

```vue
              <Button variant="default" @click="openEditor(clientID)">详情</Button>
```

2. `openEditor` 定义之后补上 `openWizard`,并把 `handleToggle` 中的临时提示恢复为向导跳转——即把

```js
    // 从未配置过主 Provider → 需要首次接管向导。/client-editor 路由到 Task 7 才注册,
    // 本任务阶段先弹提示,Task 7 Step 4 恢复为 openWizard 跳转(与「详情」按钮同批)。
    if (!binding.primaryProviderId) {
      await showModal({ title: "向导即将可用", content: "详情页与首次接管向导在后续任务交付。", showCancel: false });
      return;
    }
```

改为:

```js
    // 从未配置过主 Provider → 走首次接管向导,而不是裸开开关。
    if (!binding.primaryProviderId) {
      openWizard(clientID);
      return;
    }
```

并新增函数:

```js
function openWizard(clientID) {
  router.push({ path: "/client-editor", query: { id: clientID, wizard: "1" } });
}
```

- [ ] **Step 5: 构建验证 + 手动 smoke(证据留存)**

Run: `cd frontend && npm run build`
`wails3 dev` 确认:
1. 列表页「详情」→ 详情页,标题/图标正确;`/client-editor?id=grok` 直接访问 → 重定向回列表;
2. 右栏只出现协议兼容 Provider(claude-code 页看不到 openai 型);点另一张卡 → toast「主 Provider 已切换,立即生效」,`config.yaml` 的 `primaryProviderId` 即时变化,托盘勾选同步迁移(Task 4 订阅);
3. 档位映射:四档(codex 一档)各显示 `cursorhub-<tier> → host / 真实模型 ID`;给 haiku 档覆写另一模型 → 「已覆写」徽标出现;切换主 Provider → 覆写档指向不变、跟随档自动变;「恢复跟随」→ 徽标消失;
4. 未选主 Provider 时开接管开关 → 提示「尚未选择主 Provider」;
5. claude-code 详情页:服务运行且接管启用时开启桌面 App 开关 → 桌面配置 `deploymentMode` 变 3p、profile 写入四档 `cursorhub-*` 别名;关闭 → 恢复官方;VS Code 开关开启 → `config.json` 出现 `primaryApiKey` 标记,关闭 → 标记移除;跳过引导开启 → `~/.claude.json` 出现 `hasCompletedOnboarding=true`(无桌面 App 环境时验证零写盘);
6. codex 详情页:推理强度下拉保存后 `config.yaml` 的 `reasoningEffort` 变化。

- [ ] **Step 6: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/components/clients/TierMappingTable.vue frontend/src/views/ClientEditor.vue frontend/src/views/ClientConfig.vue frontend/src/router/index.js frontend/src/i18n
git commit -m "feat(frontend): 客户端详情页与档位映射编辑"
```

---

### Task 8: 首次接管三步向导 + 外部漂移处理(接入 Plan 2 引擎)

**前置:Plan 2 已合入本分支。** 本任务是全计划唯一消费「跨计划契约」的任务。

**Files:**
- Modify: `frontend/src/services/clientApi.js`(接管引擎方法包装,**唯一适配点**)
- Create: `frontend/src/components/clients/TakeoverControls.vue`(恢复官方配置 / 检测并修复 / 漂移横幅)
- Create: `frontend/src/components/clients/TakeoverWizard.vue`(三步向导)
- Modify: `frontend/src/views/ClientEditor.vue`(挂载向导与控制组件;开关联动 apply/restore)
- Modify: `frontend/src/views/ClientConfig.vue`(漂移脊线转红 + 状态文案;开关联动 apply/restore)

**Interfaces:**
- Consumes: 跨计划契约 5 个桥接方法(`ListClientStates/ApplyClientTakeover/RestoreClientTakeover/DetectClientDrift/ImportClientProviderDraft`,签名与消费约定见「跨计划契约」节);Task 5 的 `findPresetByBaseURL`;既有 `discoverProviderModels/saveProviderAt/normalizeModelAdapter/runModelAdapterTest/formatDuration`(appState.js 导出,签名见该文件 615/1437/351/1378/206 行)与 `dayjs`(appState.js 已用,直接 import);Task 1/2/6/7 全部产物。
- Produces:
  - clientApi:`applyClientTakeover(clientID)` / `restoreClientTakeover(clientID)` / `detectClientDrift(clientID)`(均返回 `ClientTakeoverState`)/ `getClientTakeoverStates()`(包装 `ListClientStates`,**数组转 map[clientId]**)/ `importClientProviderDraft(clientID)`(密钥不落 console)
  - `TakeoverWizard.vue` props `{ visible, clientId }`,emits `update:visible` / `done`
  - `TakeoverControls.vue` props `{ clientId }`(自轮询引擎状态,自含全部动作;「检测并修复」= DetectClientDrift + Restore/Apply 组合)

- [ ] **Step 1: 核对 Plan 2 契约(阻塞点)**

打开 `internal/bridge/proxy.go` 与 `frontend/bindings/cursor/internal/bridge/proxyservice.js`,逐个确认「跨计划契约」节 5 个方法(`ListClientStates/ApplyClientTakeover/RestoreClientTakeover/DetectClientDrift/ImportClientProviderDraft`)与 2 个 DTO(`ClientTakeoverState`:`clientId/installed/managed/drift/snapshotCaptured/snapshotCapturedAt/snapshotBroken/codexLoginMaterial`;`ClientProviderDraft`:`clientId/found/providerType/baseURL/apiKey`)的实际名称/字段与该节一致。命名或字段不同 → 只改本任务 Step 2 的 import 与调用名、以及 Step 3-6 中对上述字段的读取;方法缺失 → **暂停本任务并上报**,禁止在前端或 Go 侧自行实现接管逻辑。若 bindings 未含这些方法,先跑 `wails3 generate bindings -f '' -clean=true` 并将生成物纳入本任务提交。

- [ ] **Step 2: clientApi.js 包装(唯一适配点:桥接数组/DTO 形状在此消化)**

import 块按字母序加入 `ApplyClientTakeover, DetectClientDrift, ImportClientProviderDraft, ListClientStates, RestoreClientTakeover`;`getClientUIStatus` 之后追加:

```js
export function applyClientTakeover(clientID) {
  return withApiLogging("ApplyClientTakeover", { clientID }, () => ApplyClientTakeover(clientID));
}

export function restoreClientTakeover(clientID) {
  return withApiLogging("RestoreClientTakeover", { clientID }, () => RestoreClientTakeover(clientID));
}

export function detectClientDrift(clientID) {
  return withApiLogging("DetectClientDrift", { clientID }, () => DetectClientDrift(clientID));
}

// getClientTakeoverStates:桥接返回 ClientTakeoverState 数组,这里转 map[clientId],
// UI 层按客户端取态而不感知数组形状(适配点内消化,契约变动只改本文件)。
export function getClientTakeoverStates() {
  return withApiLogging("ListClientStates", undefined, () => ListClientStates()).then((states) => {
    const byId = {};
    for (const state of Array.isArray(states) ? states : []) {
      if (state?.clientId) byId[state.clientId] = state;
    }
    return byId;
  });
}

export function importClientProviderDraft(clientID) {
  // 不走 withApiLogging:草稿含客户端现有密钥明文,console 只记录是否存在。
  return Promise.resolve()
    .then(() => ImportClientProviderDraft(clientID))
    .then((draft) => {
      logSuccess("ImportClientProviderDraft", { clientID }, { ...draft, apiKey: draft?.apiKey ? "***" : "" });
      return draft;
    })
    .catch((error) => {
      logError("ImportClientProviderDraft", { clientID }, error);
      throw error;
    });
}
```

- [ ] **Step 3: TakeoverControls.vue 完整实现**

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import {
  applyClientTakeover,
  detectClientDrift,
  restoreClientTakeover,
} from "@/services/clientApi";
import { appState, reloadUserConfig, toUserError } from "@/state/appState";
import dayjs from "dayjs";
import { computed, onMounted, onUnmounted, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
});

const message = useMessage();
// status 是 Plan 2 的 ClientTakeoverState(字段 managed/drift/snapshotCaptured/
// snapshotCapturedAt/snapshotBroken/codexLoginMaterial),详情页单客户端轮询用 DetectClientDrift。
const status = ref(null);
const busy = ref(false);
let pollTimer = null;

const binding = computed(() => appState.clients?.[props.clientId] ?? null);
const drifted = computed(() => Boolean(binding.value?.enabled && status.value?.drift));
// 快照 manifest 损坏时 Apply/Restore 都会被引擎保护性拒绝,自动修复不可用,只能给手工出路。
const snapshotBroken = computed(() => Boolean(status.value?.snapshotBroken));
// snapshotCapturedAt 是 Unix 毫秒(引擎 UnixMilli),必须格式化后展示,禁止插值裸数字。
const snapshotAtText = computed(() => {
  const millis = Number(status.value?.snapshotCapturedAt || 0);
  if (!status.value?.snapshotCaptured || millis <= 0) return "";
  return dayjs(millis).format("YYYY-MM-DD HH:mm");
});

async function refreshStatus() {
  try {
    status.value = await detectClientDrift(props.clientId);
  } catch (_error) {
    // 引擎状态拉取失败保持上次值,不打断编辑。
  }
}

async function run(action, successText, failTitle) {
  if (busy.value) return;
  busy.value = true;
  try {
    await action();
    await refreshStatus();
    if (successText) message.success(successText);
  } catch (error) {
    await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
  } finally {
    busy.value = false;
  }
}

// 漂移二选一之「重新应用」:按当前绑定重写客户端配置,覆盖外部改动。
function handleReapply() {
  void run(() => applyClientTakeover(props.clientId), "已重新应用接管配置", "重新应用失败");
}

// 「恢复官方配置」与漂移二选一之「停用接管」同语义:RestoreClientTakeover 引擎内
// 「先关持久化开关,再恢复 live」(Plan 2 契约),前端不再预先保存 enabled=false;
// 完成后 reloadUserConfig 把引擎写回的 enabled=false 同步进 appState.clients。
async function handleDisable() {
  const confirmed = await showModal({
    title: "停用接管并恢复官方配置",
    content: "将恢复接管前的原始配置快照,客户端回到官方直连。",
    confirmText: "停用并恢复",
    cancelText: "取消",
  });
  if (!confirmed) return;
  const doneText = snapshotAtText.value
    ? `已恢复至接管前配置(快照于 ${snapshotAtText.value})`
    : "已恢复至接管前配置";
  void run(async () => {
    await restoreClientTakeover(props.clientId);
    await reloadUserConfig().catch(() => {});
  }, doneText, "停用接管失败");
}

// 「检测并修复」(spec §4.5-3):Plan 2 无 RepairClientTakeover,按其注释分工组合——
// 检测半边 DetectClientDrift;修复半边:快照损坏 → 不自动修复,弹手工出路;
// 启用中且漂移 → Apply 重放;未启用但 live 仍被占位 key 接管(残留)→ Restore 恢复快照;
// 其余 → 无需修复。
async function handleRepair() {
  await run(async () => {
    const state = await detectClientDrift(props.clientId);
    status.value = state;
    if (state?.snapshotBroken) { await showModal({ title: "快照记录已损坏", content: "无法自动修复:请从备份目录 ~/.cursorhub/clients/backups/ 手工取回配置,删除损坏的 manifest.json 后重新接管。", showCancel: false }); return; }
    if (binding.value?.enabled && state?.drift) {
      await applyClientTakeover(props.clientId);
      message.success("检测到漂移,已重新应用接管配置");
      return;
    }
    if (!binding.value?.enabled && state?.managed) {
      await restoreClientTakeover(props.clientId);
      await reloadUserConfig().catch(() => {});
      message.success("检测到接管残留,已恢复原始快照");
      return;
    }
    message.success("未检测到需要修复的问题");
  }, "", "修复失败");
}

onMounted(async () => {
  await refreshStatus();
  pollTimer = window.setInterval(refreshStatus, 10000);
});

onUnmounted(() => {
  if (pollTimer) window.clearInterval(pollTimer);
});
</script>

<template>
  <div class="flex flex-col gap-3">
    <div v-if="snapshotBroken" class="border border-danger-edge bg-danger-tint px-3 py-2.5"><div class="text-[12px] font-bold text-danger-soft">快照记录已损坏</div><div class="mt-0.5 text-[11px] leading-5 text-danger-soft">自动恢复不可用。请从 ~/.cursorhub/clients/backups/ 手工取回配置文件,删除 ~/.cursorhub/clients/original/manifest.json 后重新接管。</div></div>
    <div v-if="drifted" class="border border-danger-edge bg-danger-tint px-3 py-2.5">
      <div class="text-[12px] font-bold text-danger-soft">配置被外部修改</div>
      <div class="mt-0.5 text-[11px] leading-5 text-danger-soft">客户端配置与接管预期不一致(可能被外部配置管理工具或手工编辑改动)。</div>
      <div class="mt-2 flex gap-2">
        <Button variant="primary" :disabled="busy" @click="handleReapply">重新应用</Button>
        <Button variant="default" :disabled="busy" @click="handleDisable">停用接管</Button>
      </div>
    </div>
    <div class="flex flex-col gap-2">
      <Button variant="default" :disabled="busy" @click="handleDisable">恢复官方配置</Button>
      <Button variant="default" :disabled="busy" @click="handleRepair">检测并修复</Button>
      <span v-if="snapshotAtText" class="font-num text-[10px] text-ink-faint">原始快照:{{ snapshotAtText }}</span>
    </div>
  </div>
</template>
```

- [ ] **Step 4: TakeoverWizard.vue 完整实现**

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import Select from "@/components/ui/Select.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { findPresetByBaseURL } from "@/data/providerPresets";
import { applyClientTakeover, detectClientDrift, importClientProviderDraft } from "@/services/clientApi";
import {
  appState,
  discoverProviderModels,
  formatDuration,
  normalizeModelAdapter,
  runModelAdapterTest,
  saveClientBinding,
  saveProviderAt,
  toUserError,
} from "@/state/appState";
import {
  CLIENT_DEFAULT_TIER,
  CLIENT_PROVIDER_TYPE,
  CLIENT_TIERS,
  normalizeClientBinding,
  resolveTierTarget,
  tierAlias,
} from "@/state/clientBindings";
import { computed, reactive, ref, watch } from "vue";

const props = defineProps({
  visible: { type: Boolean, default: false },
  clientId: { type: String, required: true },
});
const emit = defineEmits(["update:visible", "done"]);

const step = ref(1);
// liveDraft 是 Plan 2 的 ClientProviderDraft(clientId/found/providerType/baseURL/apiKey);
// engineState 是 ClientTakeoverState,向导只消费其 codexLoginMaterial(OAuth 警示)。
const liveDraft = ref(null);
const engineState = ref(null);
const liveError = ref("");
const importDraft = reactive({ displayName: "", baseURL: "", apiKey: "" });
const importing = ref(false);
const importError = ref("");
const primaryProviderId = ref("");
const applying = ref(false);
const applied = ref(false);
const applyError = ref("");
const testResult = ref(null);
const testError = ref("");

const meta = computed(() => CLIENT_META[props.clientId] || { name: "" });
const compatible = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);
const providerOptions = computed(() =>
  compatible.value.map((provider) => ({ label: provider.displayName, value: provider.id })),
);

// previewBinding:在既有绑定基础上叠加向导选择,档位覆写保持不变。
const previewBinding = computed(() =>
  normalizeClientBinding(props.clientId, {
    ...appState.clients?.[props.clientId],
    enabled: true,
    primaryProviderId: primaryProviderId.value,
  }),
);
const mappingRows = computed(() =>
  (CLIENT_TIERS[props.clientId] || []).map((tier) => {
    const target = resolveTierTarget(appState.providers, previewBinding.value, tier);
    return {
      tier,
      alias: tierAlias(tier),
      modelId: target?.model?.modelID || "未解析",
      providerName: target?.provider?.displayName || "",
    };
  }),
);

function normalizeURLText(value) {
  return String(value || "").trim().replace(/\/+$/, "").toLowerCase();
}

// matchedProvider:live 草稿的 BaseURL 与统一池中某兼容 Provider 相同即命中(spec §3.3-1)。
const matchedProvider = computed(() => {
  const liveURL = normalizeURLText(liveDraft.value?.baseURL);
  if (!liveURL) return null;
  return compatible.value.find((provider) => normalizeURLText(provider.baseURL) === liveURL) ?? null;
});

// live 配置已指向本地地址(此前接管残留)→ 不提供收录。
const liveIsLocal = computed(() => {
  const liveURL = normalizeURLText(liveDraft.value?.baseURL);
  return liveURL.includes("127.0.0.1") || liveURL.includes("localhost");
});

// found=false(客户端无现成第三方配置)时 baseURL 为空,自然落到「直接进入下一步」分支。
const showImportCard = computed(() =>
  Boolean(liveDraft.value?.found && liveDraft.value?.baseURL) && !matchedProvider.value && !liveIsLocal.value,
);
const canImport = computed(() => Boolean(importDraft.baseURL.trim() && importDraft.apiKey.trim()));
// OAuth 警示读引擎状态 DTO 的 codexLoginMaterial(跨计划契约第 4 条),草稿 DTO 无此字段。
const showOAuthWarning = computed(() => Boolean(engineState.value?.codexLoginMaterial));

async function loadLiveConfig() {
  liveError.value = "";
  liveDraft.value = null;
  engineState.value = null;
  try {
    const result = await importClientProviderDraft(props.clientId);
    liveDraft.value = result && typeof result === "object" ? result : null;
  } catch (error) {
    liveError.value = toUserError(error);
  }
  try {
    engineState.value = await detectClientDrift(props.clientId);
  } catch (_error) {
    // 状态探测失败只影响 OAuth 提示,不阻塞向导。
  }
  const preset = findPresetByBaseURL(liveDraft.value?.baseURL || "");
  importDraft.displayName = preset?.name || "";
  importDraft.baseURL = String(liveDraft.value?.baseURL || "").trim();
  importDraft.apiKey = String(liveDraft.value?.apiKey || "").trim();
  if (matchedProvider.value) {
    primaryProviderId.value = matchedProvider.value.id;
  } else if (compatible.value.length > 0) {
    primaryProviderId.value = compatible.value[0].id;
  } else {
    primaryProviderId.value = "";
  }
}

// handleImport:拉取模型列表 → 全部启用入池 → 预选为主 Provider(用户可到 02 页再裁剪)。
async function handleImport() {
  if (!canImport.value || importing.value) return;
  importing.value = true;
  importError.value = "";
  try {
    const draft = {
      displayName: importDraft.displayName.trim() || "收录的 Provider",
      type: CLIENT_PROVIDER_TYPE[props.clientId],
      baseURL: importDraft.baseURL.trim(),
      apiKey: importDraft.apiKey.trim(),
    };
    const discovery = await discoverProviderModels(draft);
    const models = (Array.isArray(discovery?.models) ? discovery.models : [])
      .map((option) => ({ modelID: option.id, displayName: option.displayName || option.id, enabled: true }));
    if (models.length === 0) {
      importError.value = "未发现可用模型;请到「模型接入」手工添加模型后再回到本向导。";
      return;
    }
    const result = await saveProviderAt(-1, { ...draft, models });
    if (!result.ok) {
      importError.value = result.error;
      return;
    }
    if (result.provider?.id) primaryProviderId.value = result.provider.id;
    step.value = 2;
  } catch (error) {
    importError.value = toUserError(error);
  } finally {
    importing.value = false;
  }
}

// handleApply:保存启用绑定 → 引擎写盘(快照/备份/原子写在引擎内)→ 真实流式验证。
async function handleApply() {
  if (applying.value || !primaryProviderId.value) return;
  applying.value = true;
  applyError.value = "";
  testError.value = "";
  testResult.value = null;
  try {
    const saved = await saveClientBinding(props.clientId, { ...previewBinding.value });
    if (!saved.ok) {
      applyError.value = saved.error;
      return;
    }
    await applyClientTakeover(props.clientId);
    applied.value = true;
    const target = resolveTierTarget(appState.providers, previewBinding.value, CLIENT_DEFAULT_TIER[props.clientId]);
    if (!target) {
      testError.value = "默认档位未能解析到模型,请检查主 Provider 的启用模型。";
      return;
    }
    const adapter = normalizeModelAdapter({
      ...target.model,
      id: "",
      type: target.provider.type,
      baseURL: target.provider.baseURL,
      apiKey: target.provider.apiKey,
      customHeadersEnabled: target.provider.customHeadersEnabled,
      customHeadersJSON: target.provider.customHeadersJSON,
    });
    const result = await runModelAdapterTest(adapter);
    testResult.value = result;
    if (result?.status !== "success") {
      testError.value = result?.error || "验证请求未成功";
    }
  } catch (error) {
    applyError.value = toUserError(error);
  } finally {
    applying.value = false;
  }
}

function close(done = false) {
  emit("update:visible", false);
  if (done) emit("done");
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return;
    step.value = 1;
    applied.value = false;
    applyError.value = "";
    testError.value = "";
    testResult.value = null;
    importError.value = "";
    void loadLiveConfig();
  },
);
</script>

<template>
  <Teleport to="body">
    <div v-if="visible" class="fixed inset-0 z-[10000] flex items-center justify-center bg-[color:var(--v-shadow)] p-6">
      <div class="flex max-h-full w-[560px] flex-col overflow-y-auto border border-edge-strong bg-surface p-5 shadow-sheet">
        <div class="flex items-start justify-between gap-3">
          <div>
            <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">TAKEOVER · {{ meta.name }}</div>
            <h2 class="mt-1 text-[16px] font-bold text-white">首次接管向导</h2>
          </div>
          <span class="font-num text-[10px] font-bold text-ink-faint">STEP {{ step }} / 3</span>
        </div>

        <!-- 第 1 步:收录现有配置 -->
        <div v-if="step === 1" class="mt-4 flex flex-col gap-3">
          <div v-if="showOAuthWarning" class="border border-warn-edge bg-warn-tint px-3 py-2 text-[11.5px] leading-5 text-warn">
            检测到官方 OAuth 登录材料:登录态将随原始快照保存,停用接管时可完整找回。
          </div>
          <div v-if="liveError" class="border border-edge bg-surface-base px-3 py-2 text-[11.5px] leading-5 text-ink-mute">
            未能读取客户端现有配置({{ liveError }}),可直接进入下一步。
          </div>
          <div v-else-if="liveIsLocal" class="border border-edge bg-surface-base px-3 py-2 text-[11.5px] leading-5 text-ink-mute">
            客户端当前已指向本地地址(可能是此前接管残留),无需收录,直接进入下一步。
          </div>
          <div v-else-if="matchedProvider" class="border border-ok-edge bg-ok-tint px-3 py-2 text-[11.5px] leading-5 text-ok">
            现有配置与统一池中「{{ matchedProvider.displayName }}」一致,已预选为主 Provider。
          </div>
          <div v-else-if="showImportCard" class="border border-edge-strong bg-surface-base p-3">
            <div class="text-[12.5px] font-bold text-white">检测到现有第三方配置,一键收录为新 Provider</div>
            <div class="mt-2 flex flex-col gap-2">
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-mute">显示名称</span><input v-model="importDraft.displayName" class="h-9 border border-edge-strong bg-surface px-3 text-xs outline-none transition-colors focus:border-brand" placeholder="例如:某中转站" /></label>
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-mute">Base URL</span><input v-model="importDraft.baseURL" class="h-9 border border-edge-strong bg-surface px-3 font-num text-xs outline-none transition-colors focus:border-brand" /></label>
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-mute">API Key</span><Input v-model="importDraft.apiKey" type="password" allow-visibility-toggle autocomplete="off" /></label>
            </div>
            <div v-if="importError" class="mt-2 border border-danger-edge bg-danger-tint px-3 py-2 text-[11px] leading-5 text-danger-soft">{{ importError }}</div>
            <Button class="mt-3" variant="primary" :disabled="!canImport || importing" @click="handleImport">
              {{ importing ? "正在拉取模型..." : "拉取模型并收录" }}
            </Button>
          </div>
          <div v-else class="border border-edge bg-surface-base px-3 py-2 text-[11.5px] leading-5 text-ink-mute">
            客户端没有现成的第三方配置,直接进入下一步选择主 Provider。
          </div>
          <div class="mt-1 flex justify-end gap-2">
            <Button variant="default" @click="close()">取消</Button>
            <Button variant="primary" @click="step = 2">下一步</Button>
          </div>
        </div>

        <!-- 第 2 步:主 Provider 与档位映射 -->
        <div v-if="step === 2" class="mt-4 flex flex-col gap-3">
          <label class="flex flex-col gap-1.5">
            <span class="text-[12.5px] font-semibold text-ink-mute">主 Provider</span>
            <Select v-model="primaryProviderId" :options="providerOptions" placeholder="选择主 Provider" />
          </label>
          <div v-if="compatible.length === 0" class="border border-danger-edge bg-danger-tint px-3 py-2 text-[11.5px] leading-5 text-danger-soft">
            统一池里还没有协议兼容的 Provider,请先回上一步收录,或到「模型接入」新增。
          </div>
          <div v-else class="border border-edge bg-surface-base p-3">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-ink-faint">档位映射预览</div>
            <div v-for="row in mappingRows" :key="row.tier" class="mt-2 flex items-center gap-2 font-num text-[11px]">
              <span class="w-[132px] shrink-0 font-bold text-ink">{{ row.alias }}</span>
              <span class="text-ink-faint">→</span>
              <span class="min-w-0 flex-1 truncate text-ink-mute" :title="row.providerName">{{ row.modelId }}</span>
            </div>
          </div>
          <div class="mt-1 flex justify-between gap-2">
            <Button variant="default" @click="step = 1">上一步</Button>
            <Button variant="primary" :disabled="!primaryProviderId" @click="step = 3">下一步</Button>
          </div>
        </div>

        <!-- 第 3 步:应用并验证 -->
        <div v-if="step === 3" class="mt-4 flex flex-col gap-3">
          <div class="border border-edge bg-surface-base px-3 py-2 text-[11.5px] leading-5 text-ink-mute">
            将写入接管配置(接管前配置已快照,可随时恢复),并自动发送一条真实流式请求验证链路。
          </div>
          <div v-if="applyError" class="border border-danger-edge bg-danger-tint px-3 py-2 text-[11.5px] leading-5 text-danger-soft">{{ applyError }}</div>
          <div v-if="testResult && testResult.status === 'success'" class="border border-ok-edge bg-ok-tint px-3 py-2.5">
            <div class="text-[12px] font-bold text-ok">链路验证通过</div>
            <div class="mt-1 font-num text-[11px] text-ok">首字 {{ formatDuration(testResult.firstTextTokenMS) }} · {{ Math.round(testResult.tokensPerSecond) }} t/s</div>
            <div class="mt-0.5 text-[11px] text-ok">回包摘要:{{ testResult.summaryText }}</div>
          </div>
          <div v-else-if="testError" class="border border-danger-edge bg-danger-tint px-3 py-2 text-[11.5px] leading-5 text-danger-soft">
            验证失败:{{ testError }}(接管配置已写入,可稍后在详情页排查后重试)
          </div>
          <div class="mt-1 flex justify-between gap-2">
            <Button variant="default" :disabled="applying" @click="step = 2">上一步</Button>
            <div class="flex gap-2">
              <Button v-if="!applied" variant="primary" :disabled="applying" @click="handleApply">{{ applying ? "应用中..." : "应用并验证" }}</Button>
              <Button v-else-if="testError" variant="default" :disabled="applying" @click="handleApply">重试验证</Button>
              <Button v-if="applied" variant="primary" :disabled="applying" @click="close(true)">完成</Button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
```

- [ ] **Step 5: ClientEditor.vue 挂载与开关联动**

script:import 区加:

```js
import TakeoverControls from "@/components/clients/TakeoverControls.vue";
import TakeoverWizard from "@/components/clients/TakeoverWizard.vue";
import { applyClientTakeover, restoreClientTakeover } from "@/services/clientApi";
```

state 区(`const saving = ref(false);` 之后)加:

```js
const wizardVisible = ref(false);
```

`handleToggleEnabled` 整体替换为(开/停两条路径语义不同,均按跨计划契约:开启 = 先保存启用绑定再 Apply,失败**不回滚**开关;停用 = 只调 Restore,引擎自己关开关):

```js
async function handleToggleEnabled(next) {
  if (next && !binding.primaryProviderId) {
    // 从未配置过 → 走三步向导而不是裸开开关。
    wizardVisible.value = true;
    return;
  }
  if (!next) {
    // 停用走引擎单入口:RestoreClientTakeover 引擎内「先关持久化开关,再恢复 live」
    // (Plan 2 契约第 6 条),前端不预先保存 enabled=false,避免双写;
    // 完成后重载权威配置,把引擎写回的开关状态同步进 appState.clients。
    if (saving.value) return;
    saving.value = true;
    try {
      await restoreClientTakeover(clientId.value);
      message.success("已停用接管并恢复原始配置");
    } catch (error) {
      await showModal({ title: "恢复失败", content: toUserError(error), showCancel: false });
    } finally {
      await reloadUserConfig().catch(() => {});
      syncFromState();
      saving.value = false;
    }
    return;
  }
  binding.enabled = true;
  if (!(await persist())) return;
  try {
    await applyClientTakeover(clientId.value);
    message.success("已开启接管并写入客户端配置");
  } catch (error) {
    // Plan 2 契约第 5 条:apply 失败开关保持开、状态以 drift 呈现,
    // 前端不回滚开关;漂移横幅(TakeoverControls)提供「重新应用 / 停用接管」。
    await showModal({ title: "接管写入失败", content: toUserError(error), showCancel: false });
  }
}
```

(import 区补 `toUserError`:改 appState import 行为 `import { appState, reloadUserConfig, saveClientBinding, syncServiceState, toUserError } from "@/state/appState";`。)

`onMounted` 末尾追加:

```js
  if (String(route.query.wizard || "") === "1" && !binding.enabled) {
    wizardVisible.value = true;
  }
```

模板:左栏 `① 接管` 分组内 `<Switch ... />` 之后追加:

```vue
            <Button v-if="!binding.enabled" variant="primary" :disabled="saving" @click="wizardVisible = true">首次接管向导</Button>
```

左栏最后一个分组之后(section 闭合前)追加:

```vue
          <div class="flex flex-col gap-2 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">④ 恢复与修复</div>
            <TakeoverControls :client-id="clientId" />
          </div>
```

页面根节点末尾(外层 `</div>` 闭合前)追加:

```vue
      <TakeoverWizard v-model:visible="wizardVisible" :client-id="clientId" @done="syncFromState" />
```

- [ ] **Step 6: ClientConfig.vue 漂移与开关联动**

script:import 区把 `getClientUIStatus` 行改为同时引入引擎状态与写盘方法:

```js
import { applyClientTakeover, getClientTakeoverStates, getClientUIStatus, restoreClientTakeover } from "@/services/clientApi";
```

state 区加 `const takeoverStatus = ref({});`;`refreshUIStatus` 末尾追加(`getClientTakeoverStates` 已在 clientApi 层把 `ListClientStates` 的数组转成 map[clientId]):

```js
  try {
    takeoverStatus.value = await getClientTakeoverStates();
  } catch (_error) {
    // 引擎状态失败保持上次值。
  }
```

新增辅助并改造三个状态函数(字段名是 Plan 2 State 的 `drift`,非 `drifted`):

```js
function driftedOf(clientID) {
  return Boolean(bindingOf(clientID)?.enabled && takeoverStatus.value[clientID]?.drift);
}
```

`spineClass` 改为:

```js
function spineClass(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return "bg-edge-strong";
  if (driftedOf(clientID) || !appState.relayRunning) return "bg-danger";
  return "bg-ok";
}
```

`statusText` 改为:

```js
function statusText(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return installedOf(clientID) ? "检测到本机安装,可接管" : "未检测到本机安装";
  if (driftedOf(clientID)) return "配置被外部修改";
  return appState.relayRunning ? "接管中" : "接管中 · 服务未运行";
}
```

`statusClass` 的启用分支改为 `return driftedOf(clientID) || !appState.relayRunning ? "text-danger-soft" : "text-ok";`。

`persistEnabled` 整体替换为(与详情页同构,按跨计划契约:开启 = 先保存启用绑定再 Apply,失败不回滚、状态以 drift 呈现;停用 = 只调 Restore,引擎自己关开关,前端事后重载配置):

```js
async function persistEnabled(clientID, binding, enabled, failTitle) {
  togglingClientID.value = clientID;
  try {
    if (!enabled) {
      // RestoreClientTakeover 引擎内「先关持久化开关,再恢复 live」(Plan 2 契约第 6 条),
      // 前端不预先保存 enabled=false;完成后重载权威配置同步开关状态。
      try {
        await restoreClientTakeover(clientID);
      } catch (error) {
        await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
      }
      await reloadUserConfig().catch(() => {});
      await refreshUIStatus();
      return;
    }
    const result = await saveClientBinding(clientID, { ...binding, enabled: true });
    if (!result.ok) {
      await showModal({ title: failTitle, content: result.error, showCancel: false });
      return;
    }
    try {
      await applyClientTakeover(clientID);
    } catch (error) {
      // Plan 2 契约第 5 条:apply 失败开关保持开、状态以 drift 呈现,不回滚;
      // 卡片随即显示「配置被外部修改」,详情页漂移横幅提供「重新应用 / 停用接管」。
      await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
    }
    await refreshUIStatus();
  } finally {
    togglingClientID.value = "";
  }
}
```

- [ ] **Step 7: 构建验证 + 手动 smoke(证据留存)**

Run: `cd frontend && npm run build`
`wails3 dev` 确认(需真实渠道 Key):
1. 未绑定客户端开开关 → 弹出向导;第 1 步正确读出 `~/.claude/settings.json` 现有 BaseURL 并按情形展示(命中/收录卡/无配置);
2. 收录卡「拉取模型并收录」→ 02 页出现新 Provider,向导自动进第 2 步且已预选;
3. 第 3 步「应用并验证」→ `~/.claude/settings.json` env 段被写入 `ANTHROPIC_BASE_URL=http://127.0.0.1:18081/claude` 与 `cursorhub-*` 别名;验证框显示首字延迟与 t/s;完成后列表页脊线绿;
4. 手工把 live 文件的 BASE_URL 改成别的值 → 10 秒内列表页脊线转红 + 「配置被外部修改」,详情页出现漂移横幅;「重新应用」→ 恢复绿;再次手改后选「停用接管」→ 快照恢复 + 开关关闭(引擎侧关闭,界面经 reloadUserConfig 同步);
5. 详情页「原始快照:」显示 `YYYY-MM-DD HH:mm` 格式日期(非裸毫秒数);
6. 「检测并修复」:开关已关但 live 仍被占位 key 接管(残留场景)→ 恢复快照并提示「检测到接管残留」;开关开且漂移 → 重放接管;无异常 → 提示「未检测到需要修复的问题」;
7. 手工写坏 `~/.cursorhub/clients/original/manifest.json` → 详情页出现「快照记录已损坏」损坏提示,「检测并修复」给出手工出路(备份目录 + 删除 manifest 重新接管)而非报错。

- [ ] **Step 8: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/services/clientApi.js frontend/src/components/clients/ frontend/src/views/ClientEditor.vue frontend/src/views/ClientConfig.vue frontend/src/i18n frontend/bindings/
git commit -m "feat(frontend): 首次接管向导与外部漂移处理"
```

---

### Task 9: 本机账号置顶卡片 + ModelEditor 本机账号变体 + credentialSource 前端镜像

**前置:Plan 2(`GetLocalAccountStatus`)与 Plan 4(本机账号渠道,credentialSource 字段)已合入本分支。** 执行第 1 步前按「跨计划契约」节核对 `internal/bridge/proxy.go` 与生成 bindings;方法或字段缺失 → 暂停上报,禁止自行实现本机账号探测或私有端点逻辑。

**Files:**
- Modify: `frontend/src/services/clientApi.js`(`getLocalAccountStatus` 包装)
- Modify: `frontend/src/state/appState.js`(credentialSource 全链路镜像:`buildModelAdapterIdentityKey` 163 行 / `buildModelAdapterTestRequestHash` 183 行 / `createEmptyModelAdapter` 270 行 / `normalizeModelAdapter` 351 行起 / `createEmptyProvider` 440 行附近 / `normalizeProvider` 487 行起 / `flattenProvidersToModelAdapters` 546 行 / `validateProviders` 581 行 / `discoverProviderModels` 615 行 / `validateModelAdapters` 645 行)
- Modify: `frontend/src/views/ModelConfig.vue`(页头 320-331 行 / 工具行 332-344 行 / 空态块 345-357 行 / Provider v-for 358 行起)
- Modify: `frontend/src/views/ModelEditor.vue`(② 鉴权与地址分组:API Key 输入 283-286 行、Base URL 输入 287-291 行;模型发现与勾选区 319-435 行保留)
- Create: `frontend/src/components/providers/LocalAccountCard.vue`

**Interfaces:**
- Consumes: 跨计划契约 `GetLocalAccountStatus`(消费约定 7:已启用态由前端自行判定、四态映射、重新检测 = 重调端点)与 Plan 4 的 `ProviderConfig.credentialSource` / `ProviderModelDiscoveryRequest.credentialSource`(消费约定 8);既有 `discoverProviderModels` / `saveProviderAt` / `showModal` / `toUserError`;`dayjs`;`Browser.OpenURL`。
- Produces:
  - clientApi:`export function getLocalAccountStatus()`
  - appState:`normalizeProvider` 等含 `credentialSource` 字段(取值白名单 `""` | `"local-codex"`,其余归空;双侧镜像铁律,对照 Go 侧 Plan 4 的九处抄录清单)
  - `LocalAccountCard.vue`(四态卡片 + Claude 提示条,emit `state` 供空态判定)

- [ ] **Step 1: clientApi.js 包装**

import 块按字母序加入 `GetLocalAccountStatus`;`getClientUIStatus` 之后追加:

```js
export function getLocalAccountStatus() {
  // AccountState 不含任何 token 原文(契约保证),可走常规日志。
  return withApiLogging("GetLocalAccountStatus", undefined, () => GetLocalAccountStatus());
}
```

- [ ] **Step 2: appState.js credentialSource 镜像(双侧铁律,对照 Go 侧 Plan 4 改动)**

1. `normalizeProvider`(487 行起)`apiKey:` 行后插入(`createEmptyProvider` 同步加默认空串字段):

```js
    // credentialSource 白名单:"" = 普通渠道;"local-codex" = 本机 Codex 账号(Plan 4)。
    credentialSource: asString(raw.credentialSource) === "local-codex" ? "local-codex" : "",
```

2. `createEmptyModelAdapter`(270 行)与 `normalizeModelAdapter`(351 行起)增加同名字段(取值白名单 `""` | `"local-codex"`,其余归空);`flattenProvidersToModelAdapters`(546 行)投影时抄录 `credentialSource: provider.credentialSource,`——Providers 是权威状态、ModelAdapters 是派生投影,投影不许丢字段(镜像 Go 侧九处抄录)。
3. 两处 apiKey 非空校验改为仅普通渠道生效。`validateProviders`(581 行):

```js
    if (provider.credentialSource !== "local-codex" && !provider.apiKey) {
      return `${prefix} 的访问密钥不能为空`;
    }
```

`validateModelAdapters`(645 行)同构:`if (adapter.credentialSource !== "local-codex" && !adapter.apiKey)`。

4. `buildModelAdapterIdentityKey`(163 行)与 `buildModelAdapterTestRequestHash`(183 行)对 local-codex 用 credentialSource 替代 apiKey 参与拼接——两处的 `asString(adapter.apiKey),` 行均改为:

```js
    adapter.credentialSource === "local-codex" ? "local-codex" : asString(adapter.apiKey),
```

(本机账号渠道 apiKey 恒空,不替代会与其它空 key 渠道判重/判脏误伤。)

5. `discoverProviderModels`(615 行)请求 payload 中 `apiKey:` 行后加 `credentialSource: normalized.credentialSource,`(Plan 4 的 `ProviderModelDiscoveryRequest.credentialSource`;`=="local-codex"` 时后端忽略 APIKey 非空校验、走私有端点分支)。

- [ ] **Step 3: 回归确认无破坏**

Run: `cd frontend && node --test tests/`
Expected: 既有测试全部 PASS(本步骤纯增量字段,不动 clientBindings/providerPresets)。

- [ ] **Step 4: LocalAccountCard.vue 完整实现**

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import { showModal } from "@/composables/useModal";
import { getLocalAccountStatus } from "@/services/clientApi";
import { appState, discoverProviderModels, saveProviderAt, toUserError } from "@/state/appState";
import { Browser } from "@wailsio/runtime";
import dayjs from "dayjs";
import { computed, onMounted, ref, watch } from "vue";
import { useRouter } from "vue-router";

const emit = defineEmits(["state"]);
const router = useRouter();

// account 是契约的 LocalAccountStatus(codex + claude 两半),不含任何 token 原文。
const account = ref(null);
const checking = ref(false);
const enabling = ref(false);

// 「已启用」态由前端自行判定(契约消费约定 7):providers 中存在 local-codex Provider。
const localProviderIndex = computed(() =>
  appState.providers.findIndex((provider) => provider.credentialSource === "local-codex"),
);
const codex = computed(() => account.value?.codex ?? null);
const claude = computed(() => account.value?.claude ?? null);
// 卡片四态:已启用 > 失效(expired/invalidated 同呈现)> 可用 > 未登录。
const cardState = computed(() => {
  if (localProviderIndex.value >= 0) return "enabled";
  const status = codex.value?.status || "not-logged-in";
  if (status === "expired" || status === "invalidated") return "invalid";
  return status === "ok" ? "ok" : "not-logged-in";
});
const expiresText = computed(() => {
  const unix = Number(codex.value?.expiresAtUnix || 0);
  return unix > 0 ? dayjs(unix * 1000).format("YYYY-MM-DD") : "";
});
const spineClass = computed(() => {
  if (cardState.value === "enabled") return "bg-ok";
  if (cardState.value === "invalid") return "bg-danger";
  return "bg-edge-strong";
});

// 父组件(ModelConfig)用该状态决定空态块显隐,避免「卡片 + 空态」同屏。
watch(cardState, (value) => emit("state", value), { immediate: true });

// 「重新检测」= 再调一次 GetLocalAccountStatus(方法内部即重新 Load,契约消费约定 7)。
async function refresh() {
  checking.value = true;
  try {
    account.value = await getLocalAccountStatus();
  } catch (_error) {
    // 探测失败按未登录零值展示,不打断页面。
  } finally {
    checking.value = false;
  }
}

// 启用为渠道:构造 local-codex 草稿 → 私有端点模型发现 → 全部启用入池。
async function handleEnable() {
  if (enabling.value) return;
  enabling.value = true;
  try {
    const draft = {
      displayName: "本机 Codex 账号",
      type: "openai",
      credentialSource: "local-codex",
      baseURL: "https://chatgpt.com/backend-api/codex",
      apiKey: "",
    };
    const discovery = await discoverProviderModels(draft);
    const models = (Array.isArray(discovery?.models) ? discovery.models : [])
      .map((option) => ({ modelID: option.id, displayName: option.displayName || option.id, enabled: true }));
    if (models.length === 0) {
      await showModal({ title: "启用失败", content: "私有端点未返回可用模型,请稍后重试。", showCancel: false });
      return;
    }
    const result = await saveProviderAt(-1, { ...draft, models });
    if (!result.ok) {
      await showModal({ title: "启用失败", content: result.error, showCancel: false });
    }
  } catch (error) {
    await showModal({ title: "启用失败", content: toUserError(error), showCancel: false });
  } finally {
    enabling.value = false;
  }
}

function openEditor() {
  if (localProviderIndex.value < 0) return;
  router.push({ path: "/model-editor", query: { index: String(localProviderIndex.value) } });
}

async function handleOpenConsole() {
  try {
    await Browser.OpenURL("https://console.anthropic.com/settings/keys");
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

onMounted(refresh);
</script>

<template>
  <div class="relative mb-4 border border-edge-strong bg-surface pb-4 pl-[28px] pr-6 pt-[15px] shadow-print">
    <div class="absolute bottom-0 left-0 top-0 w-[3px]" :class="spineClass"></div>
    <div class="flex flex-wrap items-center gap-[13px]">
      <div class="grid size-[34px] shrink-0 place-items-center border border-edge bg-surface-base">
        <span class="icon-[bxl--openai] text-[16px]"></span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[14px] font-bold">本机 Codex 账号</div>
        <div v-if="cardState === 'not-logged-in'" class="mt-px text-[11px] text-ink-faint">未检测到本机 Codex 登录;在终端执行 codex login 后点「重新检测」。</div>
        <div v-else-if="cardState === 'invalid'" class="mt-px text-[11px] text-danger-soft">登录态已失效;在终端重新执行 codex login 后点「重新检测」。</div>
        <div v-else class="mt-px truncate font-num text-[10.5px] text-ink-faint">
          {{ codex?.planType || "unknown" }}<template v-if="expiresText"> · 令牌至 {{ expiresText }}</template>
        </div>
      </div>
      <div class="ml-auto flex shrink-0 items-center gap-2">
        <Button v-if="cardState === 'ok'" variant="primary" :disabled="enabling" @click="handleEnable">{{ enabling ? "正在拉取模型..." : "启用为渠道" }}</Button>
        <Button v-else-if="cardState === 'enabled'" variant="default" @click="openEditor">进入编辑器</Button>
        <Button v-if="cardState !== 'enabled'" variant="default" :disabled="checking" @click="refresh">重新检测</Button>
      </div>
    </div>
    <div v-if="claude?.detected" class="mt-2.5 border-t border-edge-soft pt-2.5 text-[11.5px] leading-5 text-ink-mute">
      检测到本机 Claude Code 登录({{ claude.organizationType || "订阅" }}):Claude 订阅额度不支持第三方中继,请使用 Console API Key。
      <button type="button" class="ml-1 border border-edge px-1.5 py-[1px] text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleOpenConsole">前往控制台 ↗</button>
    </div>
  </div>
</template>
```

- [ ] **Step 5: ModelConfig.vue 集成(spec §6.1 的两个坑,必须按此实现)**

1. **卡片插在页头(320-331 行)与工具行(332-344 行)之间,绝不混进 358 行起的 Provider v-for**:该 v-for 硬编码 `maskSecret(provider.apiKey)`(377 行,空串渲染为 `-`)与 openai/anthropic 二分图标(370 行),混入会渲染成「密钥为 `-` 的 OpenAI 行」。script 加 `import LocalAccountCard from "@/components/providers/LocalAccountCard.vue";` 与 `const localAccountState = ref("not-logged-in");`(补 `ref` import),模板页头闭合 `</div>` 之后、`<!-- 工具行 -->` 之前插入:

```vue
      <!-- 本机账号置顶卡片:独立于 Provider v-for(spec §6.1),状态回传供空态判定 -->
      <LocalAccountCard @state="(state) => (localAccountState = state)" />
```

2. **空态块(347 行)v-if 增加条件**——本机账号卡片处于 ok/已启用态时隐藏空态(否则「卡片 + 空态」同屏);`filteredProviders` 过滤逻辑本身不改:

```vue
        v-if="filteredProviders.length === 0 && localAccountState !== 'ok' && localAccountState !== 'enabled'"
```

3. v-for 行对 local-codex Provider 隐藏密钥列(377 行)改为:

```vue
              <span class="whitespace-nowrap font-num text-[10.5px] text-ink-faint">{{ provider.credentialSource === "local-codex" ? "本机账号" : maskSecret(provider.apiKey) }}</span>
```

- [ ] **Step 6: ModelEditor.vue 本机账号变体**

script:import 区加 `import { getLocalAccountStatus } from "@/services/clientApi";` 与 `import dayjs from "dayjs";`;state 区加:

```js
// 本机账号变体:draft.credentialSource 由 normalizeProvider 镜像带入(Step 2)。
const isLocalAccount = computed(() => draft.credentialSource === "local-codex");
const localAccount = ref(null);
const localAccountExpiresText = computed(() => {
  const unix = Number(localAccount.value?.codex?.expiresAtUnix || 0);
  return unix > 0 ? dayjs(unix * 1000).format("YYYY-MM-DD") : "";
});

watch(isLocalAccount, async (isLocal) => {
  if (!isLocal || localAccount.value) return;
  try {
    localAccount.value = await getLocalAccountStatus();
  } catch (_error) {
    // 只读信息区拉取失败保持空,不阻塞编辑。
  }
}, { immediate: true });
```

模板 ② 鉴权与地址分组:API Key label(283-286 行)与 Base URL label(287-291 行)均加 `v-if="!isLocalAccount"`,两者之前插入只读账号信息区:

```vue
            <div v-if="isLocalAccount" class="flex flex-col gap-2 border border-edge bg-surface-base p-3">
              <div class="text-[12.5px] font-bold text-white">本机 Codex 账号(只读)</div>
              <div class="font-num text-[11px] text-ink-mute">
                订阅 {{ localAccount?.codex?.planType || "unknown" }}
                <template v-if="localAccountExpiresText"> · 令牌至 {{ localAccountExpiresText }}</template>
                <template v-if="localAccount?.codex?.source"> · 来源 {{ localAccount.codex.source }}</template>
              </div>
              <div class="text-[11px] leading-5 text-ink-faint">凭据由本机 Codex 登录提供,无需填写 API Key 与 Base URL。该渠道不支持采样参数(temperature/max_tokens 由中继自动剥除)。</div>
            </div>
```

模型发现与勾选区(319-435 行)**保留不动**:`discoverProviderModels(draft)` 经 Step 2-5 的 appState 层改动已透传 credentialSource,编辑器调用处零修改。

- [ ] **Step 7: 构建验证 + 手动 smoke(证据留存)**

```bash
cd frontend && node --test tests/ && npm run build
```

`wails3 dev` 确认(四态截图留存):
1. 本机未登录 Codex → 02 页置顶灰卡「未检测到本机 Codex 登录」;`codex login` 后点「重新检测」→ 显示 planType 与到期日 + 「启用为渠道」;
2. 「启用为渠道」全流程:拉取私有端点模型 → 02 页出现「本机 Codex 账号」Provider 行,密钥列显示「本机账号」而非 `-`,卡片转绿脊线 + 「进入编辑器」;
3. 编辑器变体:无 API Key/Base URL 输入,出现只读账号信息区(planType/到期日/来源)与采样参数提示;「刷新模型列表」可用;
4. 失效态(模拟 401 或改坏 auth.json)→ 红脊线「登录态已失效」+ 重新检测;
5. 空态互斥:ok/已启用态下过滤到 0 个 Provider,空态块隐藏,不与卡片同屏;
6. Claude 提示条:本机已登录 Claude Code 时显示 organizationType 与 Console API Key 引导,「前往控制台」经系统浏览器打开。

- [ ] **Step 8: 全量验证 + Commit**

```bash
cd frontend && npm run build && cd ..
git diff --check
git add frontend/src/services/clientApi.js frontend/src/state/appState.js frontend/src/components/providers/LocalAccountCard.vue frontend/src/views/ModelConfig.vue frontend/src/views/ModelEditor.vue frontend/src/i18n
git commit -m "feat(frontend): 本机账号置顶卡片与编辑器变体"
```

---

### Task 10: 总览多客户端聚合 + i18n 三语补齐 + 终验

**Files:**
- Modify: `frontend/src/views/Home.vue`(script 24-34 行附近加 computed;模板 A·CLIENT 块 128-134 行)
- Modify: `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json`(补齐本计划全部新增文案翻译,含 Task 9 本机账号卡片/编辑器变体新增文案)
- Regenerate: `frontend/src/i18n/generated/catalog.json`、`frontend/src/i18n/locales/zh-CN.json`

**Interfaces:**
- Consumes: Task 1 的 `CLIENT_IDS`;Task 2 的 `appState.clients`。
- Produces: 无新接口;本任务是收尾交付单元。

- [ ] **Step 1: Home.vue A·CLIENT 聚合**

script:import 区加 `import { CLIENT_IDS } from "@/state/clientBindings";`;`const enabledModelCount = ...`(29 行)之后加:

```js
// 已接管 CLI 客户端数:Cursor 走 MITM 恒在,CLI 按 ClientBinding.enabled 聚合。
const takenOverCount = computed(() => CLIENT_IDS.filter((clientID) => appState.clients?.[clientID]?.enabled).length);
const clientBoxTitle = computed(() => `${1 + takenOverCount.value} 个客户端`);
const clientBoxSub = computed(() => (takenOverCount.value > 0 ? `Cursor + ${takenOverCount.value} CLI 接管中` : "Cursor · 客户端"));
```

模板:A·CLIENT 块(128-134 行)中

```vue
            <div class="min-w-[92px] border border-edge-strong bg-surface-base px-5 py-[11px]">
              <div class="whitespace-nowrap text-[13px] font-bold">Cursor</div>
              <div class="mt-[3px] whitespace-nowrap font-num text-[9.5px] tracking-[0.1em] text-ink-faint">客户端</div>
            </div>
```

替换为:

```vue
            <div class="min-w-[92px] border border-edge-strong bg-surface-base px-5 py-[11px]">
              <div class="whitespace-nowrap text-[13px] font-bold">{{ clientBoxTitle }}</div>
              <div class="mt-[3px] whitespace-nowrap font-num text-[9.5px] tracking-[0.1em] text-ink-faint">{{ clientBoxSub }}</div>
            </div>
```

- [ ] **Step 2: 重扫 catalog 并锁定新增文案清单**

```bash
cd frontend && npm run build
git diff --stat src/i18n/
grep -n '": ""' src/i18n/locales/en-US.json | wc -l
```

记录空翻译条数(基线为 0,当前全部空条目即本计划新增)。用 `git diff src/i18n/locales/zh-CN.json` 得到「新增 id → 中文源文」完整清单;语境不明的条目用 `catalog.json` 的 `entries[<id>].refs` 定位到源码行。

- [ ] **Step 3: 补齐 en-US / ja-JP / ru-RU 翻译**

对 Step 2 清单里的每个 id,在三个 locale 文件中把 `""` 替换为对应译文。翻译约束:
- 术语固定:Provider / 中继 = relay(リレー/ретранслятор)/ 接管 = takeover(接管する→テイクオーバー可用「引き継ぎ」/перехват)/ 档位 = tier / 稳定别名 = stable alias;`cursorhub-*`、`Claude Code`、`Codex`、URL、模型 ID 等专有串原样保留;
- 模板文案(`kind: "template"`)必须保留 `${...}` 插值占位的相对语序合法性(插值内容不译);
- 不改动任何既有条目,不删除孤儿条目。

- [ ] **Step 4: 复扫验证无空翻译**

```bash
cd frontend && npm run build
grep -c '": ""' src/i18n/locales/en-US.json src/i18n/locales/ja-JP.json src/i18n/locales/ru-RU.json
```

Expected: 三个文件计数均为 `0`(回到基线);`git status` 下 `catalog.json` 无进一步变更(翻译不影响 catalog)。

- [ ] **Step 5: 全量终验(整个 Plan 5 的 Change Delivery Gate)**

```bash
go build ./... && go test ./... && gofmt -l internal/
cd frontend && node --test tests/ && npm run build && cd ..
git diff --check
```

`wails3 dev` 终态 smoke:切换界面语言到 en-US → 客户端接入列表/详情/向导与本机账号卡片/编辑器变体文案均为英文;总览 A·CLIENT 显示「N 个客户端」聚合;状态条中继地址存在;托盘子菜单可切换。全部证据写入任务报告。

- [ ] **Step 6: Commit**

```bash
git add frontend/src/views/Home.vue frontend/src/i18n
git commit -m "feat(frontend): 总览多客户端聚合与三语翻译补齐"
```

---

## Self-Review 记录

- **Spec 覆盖对照**:§3.1 导航(Task 6;本分支无 About 页,落 3 项,冲突已记录)/ §3.2 列表页与空态安装检测(Task 3+6)/ §3.3 详情页左右分栏、主 Provider 点卡即切、档位映射与别名对照、首次接管三步向导、外部漂移二选一(Task 7+8)/ §3.4 总览聚合与状态条(Task 6+10)/ §3.5 托盘子菜单(Task 4)/ §3.6 预设目录(Task 5)/ §5 前端镜像 `normalizeClientBinding()`/`validateClients()`(Task 1+2)/ §6 i18n(各任务随提交 + Task 10 收尾)/ 本机账号 spec §6.1 置顶卡片与编辑器变体、§6.2 Claude 提示条(Task 9)。中继活跃度信号(§3.2)由 Task 3 的 relay 时间戳提供——这是本计划仅有的两处 Go 改动之一(另一处托盘),均非接管/转换逻辑,符合任务边界。§7 三个 Claude 联动开关:Task 7 交付开关 UI 与持久化,写盘联动由 Plan 3 Task 6-8 交付,UI 文案与其行为契约逐字对齐(见「已知外部依赖与风险」⑤)。
- **路由命名**:采用任务书指定的 `/client-config` + `/client-editor?id=<clientID>`(r5 报告中的 `/client-access` 仅是调研示例,不采用)。
- **占位符扫描**:全文无 TBD/TODO;Task 5 的预设数组 58 条完整内联在计划中,并附与 r6-provider-presets.json 的逐字段核对脚本;Task 6 的「详情按钮 disabled + 开关空绑定分支弹提示 → Task 7 Step 4 恢复为路由跳转」是显式任务边界交接,两侧步骤都有确切 diff。
- **类型一致性**:`ClientBindingConfig` 的 JSON 字段(`enabled/primaryProviderId/tierOverrides{providerId,modelId}/reasoningEffort/integrations{vscodeExtension,desktopApp,skipOnboarding}`)与 Task 1 镜像逐字段核对过 Go 源(types.go 94-113 行);codex 空 `reasoningEffort` 双侧同归 `medium`;`matchTierModel`/`resolveTierTarget` 与 clients_resolve.go 的关键词匹配、首启用回退、覆写优先语义一致(前端版刻意不校验 enabled,用于编辑态预览,已在注释中说明差异)。`ClientUIStatus`/`getClientUIStatus` 在 Task 3(Go/bridge/clientApi)与 Task 6(消费)间签名一致。Task 8 消费的 `ClientTakeoverState`(`clientId/installed/managed/drift/snapshotCaptured/snapshotCapturedAt/snapshotBroken/codexLoginMaterial`)与 `ClientProviderDraft`(`clientId/found/providerType/baseURL/apiKey`)逐字段取自 plan2-takeover.md Task 5 的 State/ProviderDraft 定义(该文件 1447/1451 行);`snapshotCapturedAt` 为 Unix 毫秒(引擎 `UnixMilli()`),前端一律经 dayjs 格式化后展示,Step 3/Step 7-5 均有对应约束。Task 9 消费的 `LocalAccountStatus`(codex{status/planType/accountId/expiresAtUnix/source} + claude{detected/organizationType})逐字段取自「跨计划契约」节;`expiresAtUnix` 为 Unix 秒,前端一律 `dayjs(unix * 1000)` 格式化后展示;`credentialSource` 白名单归一(`""` | `"local-codex"`)与 Go 侧 Plan 4 的字段抄录链一一对应。
- **循环依赖检查**:T1→T2→(T6,T7)→T8→T10 与 T9→T10 单向;T3/T4/T5 相互独立且只依赖 Plan 1 已合入代码;T9 前置 Plan 2(`GetLocalAccountStatus`)与 Plan 4(credentialSource)合入,不依赖 T6-T8 的客户端接入界面;每任务收尾均可编译、测试通过(T6 阶段通向未注册路由的两个入口——「详情」按钮 disabled、开关空绑定分支改弹 showModal 提示——均已封住,T7 Step 4 一并恢复,保证列表页在 T7 前自洽)。
- **已知外部依赖与风险**:① Task 8 依赖 Plan 2 桥接方法,契约(接管 5 方法 + 2 DTO + 消费约定 1-6;Task 9 另消费 `GetLocalAccountStatus` 与约定 7-8)按 plan2-takeover.md Task 5/6 的实际签名逐字收录于本文「跨计划契约」节,执行时仍以合入代码为准,唯一适配点是 clientApi.js(含 ListClientStates 数组转 map);Plan 2 未合入或方法缺失则 Task 8/9 阻塞上报。「检测并修复」按 Plan 2 注释的分工用 DetectClientDrift + Apply/Restore 组合实现,不依赖不存在的 RepairClientTakeover;snapshotBroken 时不自动修复,只展示手工出路。② 本分支导航无「功能介绍」项,任务书要求的 4 项导航在本分支只能落 3 项(04 由主 checkout 的 About 工作合并时顺延)。③ 预设目录实为 58 条(EasyAIConfig 源数据核实结果,spec §3.6 的"62 条"系源数据计数偏差,r6 报告已说明)。④ 向导第 3 步验证测试复用 `runModelAdapterTest`(直连渠道),证明的是渠道链路而非中继链路——中继链路由列表页活跃度信号补证,符合 spec「复用现有 Provider 测试能力」的字面要求。⑤ 三个联动开关的写盘联动由 Plan 3 Task 6-8 交付(SaveUserConfig/生命周期四时点声明式同步),本计划 UI 文案与其行为契约逐字对齐;桌面 App 需重启生效的提示已写入 description。
