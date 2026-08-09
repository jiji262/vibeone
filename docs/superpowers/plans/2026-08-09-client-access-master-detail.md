# 客户端接入界面重设计 — 单页主从分栏(Master-Detail)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把「客户端接入」从「列表页(`/client-config`)+ 独立详情页(`/client-editor`)两次跳转」合并为单页主从分栏:左侧窄导航列(208px)列出两个客户端及合并后的单条状态,右侧详情区直接呈现选中客户端的完整配置(接管开关、漂移修复、主 Provider 快切、档位映射、次要设置),换渠道从「3 次点击 / 2 次跳转」压到「1~2 次点击 / 0 次跳转」。同时完成 Phase 0 的故障排查内联化、状态语言拆分(warn/danger 分色)、文案去重,以及 Phase 1 的页头统计摘要与换渠道后的显式连通性验证。

**Architecture:** 新增 `components/clients/ClientRail.vue`(导航列,窄宽度降级为 `SegmentedControl.vue`)与 `components/clients/ClientDetailPanel.vue`(详情面板,原 `ClientEditor.vue` 内容改纵向堆叠,不引入 container query,不新增横向双栏)。`views/ClientConfig.vue` 重写为容器,组装二者并统一持有轮询状态(`uiStatus`/`takeoverStatus`/`nowUnix`)与窄宽度断点判定。派生状态计算收敛进新的零依赖纯函数层 `state/clientUiSelectors.js`(仿 `state/clientBindings.js` 的「零依赖可单测」铁律),旧路由 `/client-editor` 的查询参数迁移收敛进 `router/clientRedirect.js`(同样零依赖可单测)。`/client-editor` 保留为兼容重定向,`views/ClientEditor.vue` 删除。

**Tech Stack:** Vue 3 Composition API(`<script setup>`)、vue-router 4(hash history)、Tailwind(既有 token,不新增颜色/间距体系)、Node 内置 `node:test`(纯函数单测)。不新增 npm 依赖,不引入 `@tailwindcss/container-queries`。

**Roadmap 位置:** 本计划落地 `docs/superpowers/specs/2026-08-09-client-access-ux-redesign.md` §3 推荐方案中被采纳的方向二骨架(用户已拍板选定主从分栏),吸收该 spec Phase 0 全部条目与 Phase 1 中的页头统计、图标按钮视觉密度、换渠道生效确认三项;不做 Phase 2(矩阵重排、方向三)。后端能力已完备(`docs/superpowers/plans/2026-08-08-multi-client-relay-v1-plan2-takeover.md` 等),本计划仅改前端。

## Global Constraints

- 只改前端;不新增/修改任何 Go 代码。`go build ./... && go test ./...` 每个任务收尾仍需跑一遍(应无输出变化,用于确认零意外触碰)。
- 纸墨工程图纸风双主题:模板禁止裸 hex,颜色一律走 `frontend/src/style/global.css` 已定义的 Tailwind token(`ok`/`warn`/`danger`/`brand`/`edge`/`ink`/`surface` 系列)。方角(不加 `rounded-*`)、`shadow-print` 偏移阴影、`font-num` 等宽字体用于 Provider 名/模型 ID/地址/时间戳。
- 必须复用 `frontend/src/components/ui/` 既有原语(`Button.vue`/`Select.vue`/`Switch.vue`/`SegmentedControl.vue`);不新增下拉菜单/抽屉等新组件类型。
- i18n:新增中文文案直接写在模板里(项目的 `plugins/static-i18n-plugin.js` 在 `npm run build --scan` 时自动提取、生成 hash key,开发者不手写 `$ls`/`$lt`,已核对现有代码零调用点);构建后必须在 `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json` 补齐新 key 的翻译,不得留空串。凡是与旧文案完全一致的新增文本,直接复用旧字符串以复用既有翻译,不发明新措辞。
- 视口断点:唯一允许的新断点是「内容区宽度(窗口宽度 − 184 侧栏)< 720px」→ `window.matchMedia("(max-width: 904px)")`,用于导航列 ↔ `SegmentedControl` 降级;详情区内部固定纵向堆叠、不使用任何依赖视口宽度的多栏断点(规避 spec 风险 #2:详情区实际可用宽度远小于整窗宽度,`md:`/`lg:` 视口断点在嵌套面板里会失真)。
- 测试基础设施现状:仓库没有 `@vue/test-utils`/jsdom,`.vue` 组件不做挂载测试。可测的纯逻辑必须抽成零依赖(不 `import "@/..."` 别名、不 `import "@wailsio/runtime"`、不 `import` `state/appState.js`)的独立文件,放 `frontend/src/state/` 或 `frontend/src/router/`,用相对路径从 `frontend/tests/*.test.mjs` 单测(`node --test` 自动发现)。无法抽成纯函数的组件级逻辑,按 `frontend/tests/modelEditorLocalAccount.test.mjs` 先例做静态源码断言(读文件内容 + 正则/字符串定位),不新增挂载测试框架。
- **不得在代码、注释、文案、i18n、commit 中出现 z-switch / zswitch / z_switch 字样**;指代该类外部工具一律用「外部配置管理工具」。
- 函数 ≤50 行、文件 ≤300 行、圈复杂度 ≤10;注释简体中文。
- Commit 规范:`<type>(scope): <中文摘要>`,**不加** Co-Authored-By / Generated-with 尾注。
- 验证基线(每任务收尾至少跑前 3 条,涉及 i18n 的任务全跑):
  ```bash
  go build ./... && go test ./...
  cd frontend && node --test
  cd frontend && npm run build
  gofmt -l internal/
  git diff --check
  grep -c '": ""' frontend/src/i18n/locales/*.json
  ```

## Non-Goals(裁定不做,避免范围蔓延)

- 方向三的客户端×渠道矩阵重排(用户已选主从分栏,互斥)。
- Phase 0 原「卡片内联 Provider 快切」的列表卡片形态(已被主从分栏的右栏常驻选择器取代)。
- Phase 0 原「详情页删除主 Provider 选择器网格」(反转:右栏保留它,它是主操作区)。
- 任何 Go 后端改动;后端能力已完备。
- 新增下拉菜单/抽屉类 UI 原语(design 草稿里摘要条「`[⋯]`」更多菜单的设想):现有 `ui/` 没有 Menu/Dropdown 组件,新增只为收纳「检测并修复」一个低频动作不划算,已降级为常规图标按钮就地展示(见 Task 3),原因见该任务说明。
- 引入 `@tailwindcss/container-queries` 或任何新依赖。
- 客户端数量扩展到 5+ 的信息架构重排(spec 风险 #5,留给后续规模变化后再评估)。

---

### Task 1: 纯函数层 — 客户端状态选择器 + 旧路由重定向解析

**Files:**
- Create: `frontend/src/state/clientUiSelectors.js`
- Create: `frontend/src/router/clientRedirect.js`
- Test: `frontend/tests/clientUiSelectors.test.mjs`
- Test: `frontend/tests/clientRedirect.test.mjs`

**Interfaces:**
- Consumes:`frontend/src/state/clientBindings.js` 的 `CLIENT_IDS`(仅 `clientRedirect.js` 用,相对路径导入,不用 `@/` 别名)。
- Produces(后续任务依赖的确切签名):
  - `clientDrifted(binding, takeoverState) → boolean`
  - `clientSnapshotBroken(takeoverState) → boolean`
  - `clientStatusTone(binding, takeoverState) → "idle" | "ok" | "warn" | "danger"`
  - `clientStatusText(binding, installed, takeoverState) → string`
  - `formatActivityText(lastRelayRequestUnix, nowUnix) → string`
  - `computeHeaderStats(clientIds, clientsById) → { managedCount, pendingCount, totalCount }`
  - `resolveLegacyClientEditorRedirect(query) → { path: "/client-config", query: { id?, wizard? } }`

- [ ] **Step 1: 写失败测试 — clientUiSelectors**

`frontend/tests/clientUiSelectors.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import {
  clientDrifted,
  clientSnapshotBroken,
  clientStatusText,
  clientStatusTone,
  computeHeaderStats,
  formatActivityText,
} from "../src/state/clientUiSelectors.js";

test("clientDrifted 仅在启用且引擎报告漂移时为真", () => {
  assert.equal(clientDrifted({ enabled: true }, { drift: true }), true);
  assert.equal(clientDrifted({ enabled: false }, { drift: true }), false);
  assert.equal(clientDrifted({ enabled: true }, { drift: false }), false);
  assert.equal(clientDrifted({ enabled: true }, null), false);
});

test("clientSnapshotBroken 直接读取引擎状态,与 enabled 无关", () => {
  assert.equal(clientSnapshotBroken({ snapshotBroken: true }), true);
  assert.equal(clientSnapshotBroken({ snapshotBroken: false }), false);
  assert.equal(clientSnapshotBroken(null), false);
});

test("clientStatusTone 四态优先级:快照损坏 > 漂移 > 健康 > 未接管", () => {
  assert.equal(clientStatusTone({ enabled: false }, null), "idle");
  assert.equal(clientStatusTone({ enabled: true }, {}), "ok");
  assert.equal(clientStatusTone({ enabled: true }, { drift: true }), "warn");
  assert.equal(clientStatusTone({ enabled: true }, { drift: true, snapshotBroken: true }), "danger");
});

test("clientStatusText 与色阶四态一一对应", () => {
  assert.equal(clientStatusText({ enabled: false }, true, null), "可接管");
  assert.equal(clientStatusText({ enabled: false }, false, null), "未检测到本机安装");
  assert.equal(clientStatusText({ enabled: true }, true, {}), "接管中");
  assert.equal(clientStatusText({ enabled: true }, true, { drift: true }), "配置被外部修改");
  assert.equal(clientStatusText({ enabled: true }, true, { snapshotBroken: true }), "快照记录已损坏");
});

test("formatActivityText 按时间跨度分档", () => {
  assert.equal(formatActivityText(0, 1000), "暂无请求");
  assert.equal(formatActivityText(990, 1000), "最近请求 10 秒前");
  assert.equal(formatActivityText(400, 1000), "最近请求 10 分钟前");
  assert.equal(formatActivityText(1000 - 7200, 1000), "最近请求 2 小时前");
});

test("computeHeaderStats 统计已接管/待处理数量", () => {
  const stats = computeHeaderStats(["claude-code", "codex"], {
    "claude-code": { enabled: true },
    codex: { enabled: false },
  });
  assert.deepEqual(stats, { managedCount: 1, pendingCount: 1, totalCount: 2 });
});
```

- [ ] **Step 2: 写失败测试 — clientRedirect**

`frontend/tests/clientRedirect.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import { resolveLegacyClientEditorRedirect } from "../src/router/clientRedirect.js";

test("合法 id 透传,非法 id 丢弃", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "codex" }), {
    path: "/client-config",
    query: { id: "codex" },
  });
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "grok" }), {
    path: "/client-config",
    query: {},
  });
});

test("wizard=1 透传,其余值丢弃", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "claude-code", wizard: "1" }), {
    path: "/client-config",
    query: { id: "claude-code", wizard: "1" },
  });
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "claude-code", wizard: "true" }), {
    path: "/client-config",
    query: { id: "claude-code" },
  });
});

test("空 query / undefined 均返回空 query 对象,不抛错", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({}), { path: "/client-config", query: {} });
  assert.deepEqual(resolveLegacyClientEditorRedirect(undefined), { path: "/client-config", query: {} });
});
```

- [ ] **Step 3: 跑测试确认失败**

Run: `cd frontend && node --test`
Expected: 新增两个测试文件因目标模块不存在而报 `Cannot find module`/`ERR_MODULE_NOT_FOUND`,既有 3 个测试文件(`clientBindings`/`providerPresets`/`modelEditorLocalAccount`)仍 PASS。

- [ ] **Step 4: 实现 clientUiSelectors.js**

`frontend/src/state/clientUiSelectors.js`:

```js
// 客户端界面状态派生的纯函数层(导航列/详情页/页头统计共用)。
// 刻意零依赖(不 import vue/wails/appState),可被 node --test 直接单测;
// 与 state/clientBindings.js 同规则:UI 展示语义变化只改这里,不散落进各组件。

// clientDrifted:仅当客户端已启用接管且引擎探测到漂移时为真。
export function clientDrifted(binding, takeoverState) {
  return Boolean(binding?.enabled && takeoverState?.drift);
}

// clientSnapshotBroken:快照 manifest 损坏,自动修复不可用;与 enabled 无关
// (禁用后若仍有接管残留,快照记录仍可能是坏的)。
export function clientSnapshotBroken(takeoverState) {
  return Boolean(takeoverState?.snapshotBroken);
}

// clientStatusTone:四态色阶,优先级 快照损坏(danger) > 漂移(warn) > 健康(ok) > 未接管(idle)。
// 「服务未运行」不在此处理:它是全局态,由页头横幅单独呈现,不再逐客户端标红
// (spec Phase0 第 3 条)。
export function clientStatusTone(binding, takeoverState) {
  if (!binding?.enabled) return "idle";
  if (clientSnapshotBroken(takeoverState)) return "danger";
  if (clientDrifted(binding, takeoverState)) return "warn";
  return "ok";
}

// clientStatusText:与 clientStatusTone 四态一一对应的展示文案。
export function clientStatusText(binding, installed, takeoverState) {
  if (!binding?.enabled) return installed ? "可接管" : "未检测到本机安装";
  if (clientSnapshotBroken(takeoverState)) return "快照记录已损坏";
  if (clientDrifted(binding, takeoverState)) return "配置被外部修改";
  return "接管中";
}

// formatActivityText:与原 ClientConfig.vue 的 activityText 同规则,原样迁移。
export function formatActivityText(lastRelayRequestUnix, nowUnix) {
  const last = Number(lastRelayRequestUnix || 0);
  if (!last) return "暂无请求";
  const seconds = Math.max(0, Number(nowUnix || 0) - last);
  if (seconds < 60) return `最近请求 ${seconds} 秒前`;
  if (seconds < 3600) return `最近请求 ${Math.floor(seconds / 60)} 分钟前`;
  return `最近请求 ${Math.floor(seconds / 3600)} 小时前`;
}

// computeHeaderStats:页头「N 个客户端 · M 个已接管 · K 个待处理」统计口径。
// managedCount 严格等于 enabled===true 的绑定数;pendingCount 为其余全部
// (含未检测到安装的客户端),口径与「接管」这个唯一权威字段直接对应,不引入新语义。
export function computeHeaderStats(clientIds, clientsById) {
  const ids = Array.isArray(clientIds) ? clientIds : [];
  const managedCount = ids.filter((id) => Boolean(clientsById?.[id]?.enabled)).length;
  return { managedCount, pendingCount: ids.length - managedCount, totalCount: ids.length };
}
```

- [ ] **Step 5: 实现 clientRedirect.js**

`frontend/src/router/clientRedirect.js`:

```js
// 旧路由 /client-editor 的查询参数迁移为新路由 /client-config 的等价查询参数。
// 与 state/clientBindings.js 共享同一份客户端 ID 白名单,用相对路径导入
// (不用 "@/" 别名)以保证本文件可被 node --test 直接单测。
import { CLIENT_IDS } from "../state/clientBindings.js";

export function resolveLegacyClientEditorRedirect(query) {
  const id = String(query?.id || "");
  const wizard = String(query?.wizard || "");
  const nextQuery = {};
  if (CLIENT_IDS.includes(id)) nextQuery.id = id;
  if (wizard === "1") nextQuery.wizard = "1";
  return { path: "/client-config", query: nextQuery };
}
```

- [ ] **Step 6: 跑测试确认通过**

Run: `cd frontend && node --test`
Expected: 全部 5 个测试文件 PASS,新增用例全绿。

- [ ] **Step 7: 全量验证 + Commit**

```bash
go build ./... && go test ./...
cd frontend && npm run build
git add frontend/src/state/clientUiSelectors.js frontend/src/router/clientRedirect.js frontend/tests/clientUiSelectors.test.mjs frontend/tests/clientRedirect.test.mjs
git commit -m "feat(client): 新增客户端状态选择器与旧路由重定向纯函数层"
```

---

### Task 2: ClientRail.vue — 客户端导航列(含窄宽度降级)

**Files:**
- Create: `frontend/src/components/clients/ClientRail.vue`

**Interfaces:**
- Consumes:Task 1 的 `clientStatusTone`/`clientStatusText`/`formatActivityText`;`state/appState.js` 的 `appState`(直接导入,读 `appState.clients`/`appState.providers`,与 `ClientConfig.vue`/`ClientEditor.vue` 现有惯例一致);`state/clientBindings.js` 的 `CLIENT_IDS`/`CLIENT_PROVIDER_TYPE`;`components/clients/clientMeta.js` 的 `CLIENT_META`;`components/ui/SegmentedControl.vue`。
- Produces(Task 4 依赖的确切 props/emit):
  - Props:`compact: Boolean`(由父级 `ClientConfig.vue` 统一判定并下发,组件自身不监听 `matchMedia`)、`uiStatus: Object`(`{ [clientId]: { installed, lastRelayRequestUnix } }`)、`takeoverStatus: Object`(`{ [clientId]: { drift, snapshotBroken } }`)、`nowUnix: Number`、`selectedClientId: String`
  - Emits:`select(clientId: string)`

本组件不新建 Tooltip 组件:活跃度详情用原生 `title` 属性(hover 显示),不新增 `ui/Tooltip.vue` 挂载复杂度,足够覆盖「常驻文字降级为 hover 详情」的设计目标。

- [ ] **Step 1: 无可测纯逻辑,直接实现**

导航列的取值逻辑全部委托给 Task 1 的纯函数,组件本身只是取值+渲染,不引入新的可测分支;跳过单独的组件单测(遵循 Global Constraints 的组件测试策略),用后续 `npm run build` + Task 8 真机核对兜底。

- [ ] **Step 2: 实现 ClientRail.vue**

`frontend/src/components/clients/ClientRail.vue`:

```vue
<script setup>
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_IDS, CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone, formatActivityText } from "@/state/clientUiSelectors";
import { computed } from "vue";

const props = defineProps({
  compact: { type: Boolean, default: false },
  uiStatus: { type: Object, required: true },
  takeoverStatus: { type: Object, required: true },
  nowUnix: { type: Number, required: true },
  selectedClientId: { type: String, required: true },
});
const emit = defineEmits(["select"]);

const TONE_DOT_CLASS = { ok: "bg-ok", warn: "bg-warn", danger: "bg-danger", idle: "bg-edge-strong" };
const TONE_TEXT_CLASS = { ok: "text-ok", warn: "text-warn", danger: "text-danger-soft", idle: "text-ink-faint" };

function binding(clientID) {
  return appState.clients?.[clientID] ?? null;
}

function primaryProvider(clientID) {
  const target = binding(clientID);
  if (!target?.primaryProviderId) return null;
  return appState.providers.find((provider) => provider.id === target.primaryProviderId) ?? null;
}

function installed(clientID) {
  return Boolean(props.uiStatus?.[clientID]?.installed);
}

// subtitle:绑定后显示 Provider 显示名,未绑定显示「— 未绑定 —」(spec Phase0 §4 语义统一)。
function subtitle(clientID) {
  const provider = primaryProvider(clientID);
  return provider ? provider.displayName : "— 未绑定 —";
}

// protocolBadge:协议类型改图标角标,不再占用副标题(spec Phase0 §4)。
function protocolBadge(clientID) {
  return CLIENT_PROVIDER_TYPE[clientID] === "anthropic" ? "ANT" : "OAI";
}

function tone(clientID) {
  return clientStatusTone(binding(clientID), props.takeoverStatus?.[clientID]);
}

function statusText(clientID) {
  return clientStatusText(binding(clientID), installed(clientID), props.takeoverStatus?.[clientID]);
}

function activityTitle(clientID) {
  return formatActivityText(props.uiStatus?.[clientID]?.lastRelayRequestUnix, props.nowUnix);
}

const segmentOptions = computed(() =>
  CLIENT_IDS.map((clientID) => ({
    label: CLIENT_META[clientID].name,
    value: clientID,
    icon: CLIENT_META[clientID].icon,
  })),
);

function select(clientID) {
  if (clientID === props.selectedClientId) return;
  emit("select", clientID);
}
</script>

<template>
  <SegmentedControl
    v-if="compact"
    :model-value="selectedClientId"
    :options="segmentOptions"
    aria-label="选择客户端"
    @update:model-value="select"
  />
  <div v-else class="flex w-[208px] shrink-0 flex-col gap-2">
    <button
      v-for="clientID in CLIENT_IDS"
      :key="clientID"
      type="button"
      class="flex items-start gap-2.5 border-l-[3px] px-2.5 py-2.5 text-left transition-colors"
      :class="clientID === selectedClientId ? 'border-brand bg-brand-tint' : 'border-transparent hover:bg-surface-hover'"
      :title="activityTitle(clientID)"
      @click="select(clientID)"
    >
      <div class="relative grid size-[30px] shrink-0 place-items-center border border-edge bg-surface-base">
        <span :class="CLIENT_META[clientID].icon" class="text-[14px]"></span>
        <span class="absolute -right-1 -top-1 border border-edge-strong bg-surface px-[3px] font-num text-[7px] font-bold leading-[10px] text-ink-faint">
          {{ protocolBadge(clientID) }}
        </span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[13px] font-bold">{{ CLIENT_META[clientID].name }}</div>
        <div class="mt-px truncate font-num text-[10px] text-ink-faint">{{ subtitle(clientID) }}</div>
        <div class="mt-1 flex items-center gap-[5px]">
          <span class="size-[5px] shrink-0" :class="TONE_DOT_CLASS[tone(clientID)]"></span>
          <span class="truncate font-num text-[10px] font-bold tracking-[0.04em]" :class="TONE_TEXT_CLASS[tone(clientID)]">
            {{ statusText(clientID) }}
          </span>
        </div>
      </div>
    </button>
  </div>
</template>
```

- [ ] **Step 3: 构建验证**

Run: `cd frontend && npm run build`
Expected: 构建通过。此时 `ClientRail.vue` 尚未被任何页面引用,属正常的自底向上搭建中间态(与 backend plan 先建包再接线的顺序一致),不影响任何现有页面行为。

- [ ] **Step 4: Commit**

```bash
git add frontend/src/components/clients/ClientRail.vue
git commit -m "feat(client): 新增客户端导航列组件 ClientRail"
```

---

### Task 3: ClientDetailPanel.vue — 详情面板(纵向堆叠)+ TakeoverControls 收敛

**Files:**
- Create: `frontend/src/components/clients/ClientDetailPanel.vue`
- Create: `frontend/src/components/clients/ClientSecondarySettings.vue`
- Modify: `frontend/src/components/clients/TakeoverControls.vue`(仅替换 `<template>` 块,script 不变)

**Interfaces:**
- Consumes:`state/appState.js` 的 `appState`/`reloadUserConfig`/`saveClientBinding`/`syncServiceState`/`toUserError`;`state/clientBindings.js` 的 `CLIENT_DEFAULT_TIER`/`CLIENT_PROVIDER_TYPE`/`normalizeClientBinding`/`resolveTierTarget`;`components/clients/clientMeta.js`;`components/clients/TakeoverControls.vue`/`TakeoverWizard.vue`/`TierMappingTable.vue`(均零改动或仅本任务改动的 TakeoverControls);`ui/Button.vue`/`Switch.vue`;`@wailsio/runtime` 的 `Browser`;`copy-text-to-clipboard`。
- Produces(Task 4 依赖的确切 props/emit):
  - `ClientDetailPanel.vue` Props:`clientId: String`(必填)、`installed: Boolean`(父级传入,来自轮询的 `uiStatus`)、`autoOpenWizard: Boolean`(父级由 `route.query.wizard === "1"` 推导)
  - `ClientDetailPanel.vue` Emits:`wizard-opened()`(向导已按 `autoOpenWizard` 自动打开一次,父级据此清掉 `wizard` query,避免重复触发)
  - `ClientSecondarySettings.vue` Props:`clientId: String`、`integrations: Object`、`reasoningEffort: String`、`saving: Boolean`、`relayBaseUrl: String`;Emits:`integration-change(key, next)`/`reasoning-change(effort)`/`copy-relay-url()`(仅供 `ClientDetailPanel.vue` 内部使用,不对 Task 4/6 暴露)

**设计取舍说明(写入本任务,供 Self-Review 核对):**
1. 原 `ClientEditor.vue` 的 `340px 侧栏 + minmax(0,1fr) 内容列` 横向双栏在压缩后的详情区(约 656~700px)放不下,本任务改为**固定纵向堆叠**(摘要条 → 漂移横幅/修复 → 主 Provider → 档位映射 → 次要设置),不用任何依赖视口宽度的 `md:`/`lg:` 断点,规避 spec 风险 #2。
2. 主 Provider 选择网格由原来的 `grid-cols-1 md:grid-cols-2` 改为固定 `grid-cols-1`:原 `md:` 断点按**整窗宽度**触发而非详情区实际宽度,在窄化后的详情区里会错误地尝试两列导致挤压;固定单列是不引入 container query 前提下最简单确定的修复,代价是主 Provider 数量多时略增高度,可接受。
3. 设计草稿中「摘要条 `[⋯]` 收纳检测并修复」的更多菜单未采纳(见 Non-Goals);「检测并修复」改为常规图标按钮,直接跟随漂移横幅渲染在摘要条正下方,同样做到「0 跳转排查」,且不新增组件类型。
4. 「恢复官方配置」独立按钮删除(与摘要条开关关闭是同一动作),停用接管入口从 3 处收敛到 2 处:摘要条开关 + 漂移横幅内「停用接管」按钮。
5. 漂移横幅颜色从 `danger` 改 `warn`,与「快照记录已损坏」(仍为 `danger`,GUI 无法自动修复,语义更严重)区分,回应 spec Phase0 §6。
6. 「中继地址 / 联动 / 推理强度」抽成独立的 `ClientSecondarySettings.vue`:这部分是原 `ClientEditor.vue` ②③ 区的原样迁移,内容自成一段(纯展示 + 转发 change 事件,不持有状态),抽出去既符合「次要设置视觉降级、与主操作区分层」的设计意图,也让 `ClientDetailPanel.vue` 控制在 CLAUDE.md 文件 ≤300 行的硬上限内(叠加 Task 6 的连通性验证后仍有余量),不是为拆而拆。

- [ ] **Step 1: 无可测纯逻辑,复用 Task 1 结论**

详情面板的展示派生已在 Task 1 的 `clientUiSelectors.js` 覆盖(状态色阶/文案),本组件里新增的逻辑(`currentEffectiveText`/`syncFromState`/`persist` 等)是原 `ClientEditor.vue` 已跑通的既有逻辑迁移,行为不变,跳过单独单测,靠 `npm run build` + Task 8 真机核对。

- [ ] **Step 2: 替换 TakeoverControls.vue 的 `<template>` 块**

原文件第 117~134 行(整个 `<template>`)替换为:

```vue
<template>
  <div class="flex flex-col gap-3">
    <div v-if="snapshotBroken" class="border border-danger-edge bg-danger-tint px-3 py-2.5">
      <div class="text-[12px] font-bold text-danger-soft">快照记录已损坏</div>
      <div class="mt-0.5 text-[11px] leading-5 text-danger-soft">自动恢复不可用。请从 ~/.cursorhub/clients/backups/ 手工取回配置文件,删除 ~/.cursorhub/clients/original/manifest.json 后重新接管。</div>
    </div>
    <div v-if="drifted" class="border border-warn-edge bg-warn-tint px-3 py-2.5">
      <div class="text-[12px] font-bold text-warn">配置被外部修改</div>
      <div class="mt-0.5 text-[11px] leading-5 text-warn">客户端配置与接管预期不一致(可能被外部配置管理工具或手工编辑改动)。</div>
      <div class="mt-2 flex gap-2">
        <Button variant="primary" :disabled="busy" @click="handleReapply">重新应用</Button>
        <Button variant="default" :disabled="busy" @click="handleDisable">停用接管</Button>
      </div>
    </div>
    <div class="flex items-center gap-3">
      <button
        type="button"
        class="grid size-[27px] shrink-0 place-items-center border border-edge text-ink-faint transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
        title="检测并修复"
        :disabled="busy"
        @click="handleRepair"
      >
        <span class="icon-[mdi--auto-fix] text-[13px]"></span>
      </button>
      <span v-if="snapshotAtText" class="font-num text-[10px] text-ink-faint">原始快照:{{ snapshotAtText }}</span>
    </div>
  </div>
</template>
```

（`<script setup>` 部分保持不变,`handleReapply`/`handleDisable`/`handleRepair`/`refreshStatus` 等函数原样保留。）

- [ ] **Step 3: 实现 ClientDetailPanel.vue**

`frontend/src/components/clients/ClientDetailPanel.vue`:

```vue
<script setup>
import { Browser } from "@wailsio/runtime";
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import ClientSecondarySettings from "@/components/clients/ClientSecondarySettings.vue";
import TakeoverControls from "@/components/clients/TakeoverControls.vue";
import TakeoverWizard from "@/components/clients/TakeoverWizard.vue";
import TierMappingTable from "@/components/clients/TierMappingTable.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { applyClientTakeover, restoreClientTakeover } from "@/services/clientApi";
import { appState, reloadUserConfig, saveClientBinding, syncServiceState, toUserError } from "@/state/appState";
import {
  CLIENT_DEFAULT_TIER,
  CLIENT_PROVIDER_TYPE,
  normalizeClientBinding,
  resolveTierTarget,
} from "@/state/clientBindings";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";

const props = defineProps({
  clientId: { type: String, required: true },
  installed: { type: Boolean, default: false },
  autoOpenWizard: { type: Boolean, default: false },
});
const emit = defineEmits(["wizard-opened"]);

const router = useRouter();
const message = useMessage();

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", icon: "", relayPath: "" });
const providerTypeLabel = computed(() => (CLIENT_PROVIDER_TYPE[props.clientId] === "anthropic" ? "Anthropic" : "OpenAI 兼容"));

const binding = reactive(normalizeClientBinding(props.clientId, null));
const saving = ref(false);
const wizardVisible = ref(false);

// syncFromState:后端权威值 → 本地编辑对象。保存失败/外部变更都回到这条路径。
function syncFromState() {
  Object.assign(binding, normalizeClientBinding(props.clientId, appState.clients?.[props.clientId]));
}

const compatibleProviders = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);

// currentEffectiveText:摘要条「当前生效」一行,展示默认档实际解析到的渠道+模型,
// 不点开任何东西就能确认现在指向谁(spec 方向二 §1.1)。
const currentEffectiveText = computed(() => {
  const target = resolveTierTarget(appState.providers, binding, CLIENT_DEFAULT_TIER[props.clientId]);
  if (!target) return "已接管 · 未能解析当前生效渠道";
  return `当前生效 · ${target.provider.displayName} / ${target.model.modelID}`;
});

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
    const result = await saveClientBinding(props.clientId, {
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
    wizardVisible.value = true;
    return;
  }
  if (!next) {
    if (saving.value) return;
    saving.value = true;
    try {
      await restoreClientTakeover(props.clientId);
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
    await applyClientTakeover(props.clientId);
    message.success("已开启接管并写入客户端配置");
  } catch (error) {
    await showModal({ title: "接管写入失败", content: toUserError(error), showCancel: false });
  }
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

function goCreateProvider() {
  router.push({ path: "/model-editor", query: { index: "-1", type: CLIENT_PROVIDER_TYPE[props.clientId] } });
}

async function handleOpenInstallURL() {
  try {
    await Browser.OpenURL(meta.value.installURL);
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

function handleWizardDone() {
  syncFromState();
}

// 外部变更(托盘切换 / user-config:changed 广播)时,非保存中即跟随权威值。
watch(
  () => appState.clients?.[props.clientId],
  () => {
    if (!saving.value) syncFromState();
  },
  { deep: true },
);

// 详情面板随 selectedClientId 整体 remount(父级 ClientConfig.vue 用 :key 切换),
// onMounted 即代表「切到这个客户端」,不再需要额外监听 props.clientId 变化。
onMounted(async () => {
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  syncFromState();
  if (props.autoOpenWizard && !binding.enabled) {
    wizardVisible.value = true;
    emit("wizard-opened");
  }
});
</script>

<template>
  <div class="flex flex-col gap-4">
    <!-- 摘要条(sticky):不点开任何东西就能确认当前生效渠道 -->
    <section class="sticky top-0 z-10 border border-edge-strong bg-surface p-4 shadow-print">
      <div class="flex items-center gap-3">
        <span :class="meta.icon" class="text-[18px]"></span>
        <h2 class="min-w-0 flex-1 truncate text-[16px] font-bold text-white">{{ meta.name }}</h2>
        <Switch compact :enabled="binding.enabled" :busy="saving" label="接管" enabled-text="已接管" disabled-text="未接管" @change="handleToggleEnabled" />
      </div>
      <div class="mt-2 font-num text-[11.5px] font-bold tracking-[0.02em]" :class="binding.enabled ? 'text-ok' : 'text-ink-faint'">
        {{ binding.enabled ? currentEffectiveText : (installed ? "未接管 · 本机已检测到安装" : "未接管 · 本机未检测到安装") }}
      </div>
    </section>

    <TakeoverControls :client-id="clientId" />

    <!-- 未接管:单一 CTA,不重复展示接管说明(spec Phase0 §4 文案去重) -->
    <section v-if="!binding.enabled" class="border border-dashed border-edge-strong bg-surface-base p-6 text-center">
      <div class="text-[13px] font-bold text-white">{{ installed ? `检测到本机安装 ${meta.name}` : `本机未检测到 ${meta.name}` }}</div>
      <p class="mx-auto mt-1.5 max-w-[380px] text-[12px] leading-5 text-ink-mute">流量经本地中继,切换 Provider 免重启热生效。</p>
      <Button v-if="installed" class="mt-4" variant="primary" :disabled="saving" @click="wizardVisible = true">开始接管 → 打开向导</Button>
      <button v-else type="button" class="mt-4 border border-edge px-3 py-2 text-[11.5px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleOpenInstallURL">
        官方安装指引 ↗
      </button>
    </section>

    <!-- 已接管:主 Provider 快切 + 档位映射 + 次要设置 -->
    <template v-else>
      <section class="border border-edge-strong bg-surface p-5 shadow-print">
        <h3 class="text-[14px] font-bold text-white">主 Provider · 点卡即切</h3>
        <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">只列出协议兼容({{ providerTypeLabel }})的 Provider;点卡即切,热生效无需重启客户端。</p>
        <div v-if="compatibleProviders.length === 0" class="mt-4 flex flex-col items-start gap-3 border border-dashed border-edge-strong bg-surface-base p-4">
          <span class="text-[12.5px] text-ink-mute">统一池里还没有{{ providerTypeLabel }}型 Provider。</span>
          <Button variant="primary" @click="goCreateProvider">去新增 Provider</Button>
        </div>
        <div v-else class="mt-4 grid grid-cols-1 gap-2.5">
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
        <h3 class="text-[14px] font-bold text-white">档位映射</h3>
        <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">每档默认跟随主 Provider 按模型名自动匹配;覆写档带徽标,切换主 Provider 时保持不变。</p>
        <div class="mt-4">
          <TierMappingTable :client-id="clientId" :binding="binding" :providers="appState.providers" @change="handleOverrideChange" />
        </div>
      </section>

      <!-- 次要设置:视觉降级,抽成独立组件(spec 方向二 §3,详见本任务设计取舍说明第 6 条) -->
      <ClientSecondarySettings
        :client-id="clientId"
        :integrations="binding.integrations"
        :reasoning-effort="binding.reasoningEffort"
        :saving="saving"
        :relay-base-url="relayBaseURL"
        @integration-change="handleIntegrationChange"
        @reasoning-change="handleReasoningEffortChange"
        @copy-relay-url="handleCopyRelayURL"
      />
    </template>

    <TakeoverWizard v-model:visible="wizardVisible" :client-id="clientId" @done="handleWizardDone" />
  </div>
</template>
```

- [ ] **Step 4: 实现 ClientSecondarySettings.vue**

`frontend/src/components/clients/ClientSecondarySettings.vue`:

```vue
<script setup>
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import { REASONING_EFFORT_OPTIONS } from "@/components/clients/clientMeta";
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";

defineProps({
  clientId: { type: String, required: true },
  integrations: { type: Object, required: true },
  reasoningEffort: { type: String, default: "" },
  saving: { type: Boolean, default: false },
  relayBaseUrl: { type: String, required: true },
});
const emit = defineEmits(["integration-change", "reasoning-change", "copy-relay-url"]);
</script>

<template>
  <section class="border border-edge bg-surface-base p-4">
    <div class="flex flex-col gap-2">
      <div class="font-num text-[9px] font-bold tracking-[0.16em] text-ink-faint">中继地址</div>
      <button
        type="button"
        class="flex items-center justify-between gap-2 border border-dashed border-edge px-2.5 py-2 text-left font-num text-[10.5px] text-ink-mute transition-colors hover:border-brand hover:text-brand"
        title="点击复制"
        @click="emit('copy-relay-url')"
      >
        <span class="truncate">{{ relayBaseUrl }}</span><span class="shrink-0">⧉</span>
      </button>
    </div>

    <div v-if="clientId === CLIENT_CLAUDE_CODE" class="mt-4 flex flex-col gap-1 border-t border-edge-soft pt-3">
      <div class="mb-1 font-num text-[9px] font-bold tracking-[0.16em] text-ink-faint">联动</div>
      <Switch compact :enabled="integrations.desktopApp" :busy="saving" label="Claude 桌面 App" description="接管启用且服务运行时,将桌面 App 切到本地网关;需重启 Claude 桌面 App 生效。" @change="(next) => emit('integration-change', 'desktopApp', next)" />
      <Switch compact :enabled="integrations.vscodeExtension" :busy="saving" label="VS Code 扩展" description="接管启用且服务运行时写入扩展标记;关闭仅移除本应用写入的标记。" @change="(next) => emit('integration-change', 'vscodeExtension', next)" />
      <Switch compact :enabled="integrations.skipOnboarding" :busy="saving" label="跳过首次引导" description="写入引导完成标记,跳过 Claude Code 首次引导;关闭不回收标记。" @change="(next) => emit('integration-change', 'skipOnboarding', next)" />
    </div>

    <div v-if="clientId === CLIENT_CODEX" class="mt-4 flex flex-col gap-1.5 border-t border-edge-soft pt-3">
      <div class="font-num text-[9px] font-bold tracking-[0.16em] text-ink-faint">推理强度</div>
      <Select :model-value="reasoningEffort" :options="REASONING_EFFORT_OPTIONS" aria-label="推理强度" @update:model-value="(effort) => emit('reasoning-change', effort)" />
    </div>
  </section>
</template>
```

- [ ] **Step 5: 构建验证**

Run: `cd frontend && npm run build`
Expected: 构建通过。`ClientDetailPanel.vue`/`ClientSecondarySettings.vue` 尚未被引用;`TakeoverControls.vue` 的修改会立即影响仍在使用中的 `ClientEditor.vue`(该页此时仍是活跃路由),表现为「恢复官方配置」按钮消失、漂移横幅变 warn 色 —— 这是良性收窄,不影响任何功能可用性。

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/clients/ClientDetailPanel.vue frontend/src/components/clients/ClientSecondarySettings.vue frontend/src/components/clients/TakeoverControls.vue
git commit -m "feat(client): 新增详情面板 ClientDetailPanel 与次要设置子组件,收敛漂移修复入口与色阶"
```

---

### Task 4: 重写 ClientConfig.vue — 组装主从分栏容器

**Files:**
- Modify: `frontend/src/views/ClientConfig.vue`(整体重写)

**Interfaces:**
- Consumes:Task 2 的 `ClientRail`(props `compact`/`ui-status`/`takeover-status`/`now-unix`/`selected-client-id`,emit `select`);Task 3 的 `ClientDetailPanel`(props `client-id`/`installed`/`auto-open-wizard`,emit `wizard-opened`);Task 1 的 `computeHeaderStats`;既有 `services/clientApi.js` 的 `getClientUIStatus`/`getClientTakeoverStates`;`state/appState.js` 的 `appState`/`reloadUserConfig`/`syncServiceState`;`state/clientBindings.js` 的 `CLIENT_IDS`。
- Produces:叶子路由组件,无对外新增接口。`selectedClientId` 由 `route.query.id` 驱动(非法/缺省回退 `CLIENT_IDS[0]`),`wizard` query 透传给 `ClientDetailPanel`。

- [ ] **Step 1: 无可测纯逻辑,直接实现**

本任务是纯组装(轮询、断点判定、query 解析),已复用 Task 1/2/3 的可测/已验证逻辑,跳过单独单测。

- [ ] **Step 2: 重写 ClientConfig.vue**

`frontend/src/views/ClientConfig.vue`(整文件替换):

```vue
<script setup>
import ClientDetailPanel from "@/components/clients/ClientDetailPanel.vue";
import ClientRail from "@/components/clients/ClientRail.vue";
import { getClientTakeoverStates, getClientUIStatus } from "@/services/clientApi";
import { appState, reloadUserConfig, syncServiceState } from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import { computeHeaderStats } from "@/state/clientUiSelectors";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

// 内容区宽度(窗口宽度 − 184 侧栏)< 720px 时导航列降级为横向分段控件(spec 方向二 §1.4)。
const COMPACT_NAV_QUERY = "(max-width: 904px)";

const route = useRoute();
const router = useRouter();

const uiStatus = ref({});
const takeoverStatus = ref({});
const nowUnix = ref(Math.floor(Date.now() / 1000));
const compactNav = ref(false);
let pollTimer = null;
let clockTimer = null;
let compactMediaQuery = null;

// selectedClientId:由 query.id 驱动,非法/缺省回退第一个客户端,保证可分享/可回退。
const selectedClientId = computed(() => {
  const id = String(route.query.id || "");
  return CLIENT_IDS.includes(id) ? id : CLIENT_IDS[0];
});
const autoOpenWizard = computed(() => String(route.query.wizard || "") === "1");
const installedOfSelected = computed(() => Boolean(uiStatus.value[selectedClientId.value]?.installed));
const headerStats = computed(() => computeHeaderStats(CLIENT_IDS, appState.clients));
// headerStatsText:页头统计行拼成单个 JS 模板字面量(与 currentEffectiveText/
// formatActivityText 同一模式),确保 static-i18n-plugin 抽取出单一连贯的三占位符
// hash key,而不是被模板里穿插的独立文本节点拆成 3 个互不相关、无法正确本地化
// (尤其是 ru-RU 数字变格)的翻译单元。
const headerStatsText = computed(
  () => `${headerStats.value.totalCount} 个客户端 · ${headerStats.value.managedCount} 个已接管 · ${headerStats.value.pendingCount} 个待处理`,
);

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
  try {
    takeoverStatus.value = await getClientTakeoverStates();
  } catch (_error) {
    // 引擎状态失败保持上次值。
  }
}

function selectClient(clientID) {
  if (clientID === selectedClientId.value) return;
  router.push({ path: "/client-config", query: { id: clientID } });
}

// handleWizardOpened:向导已按 query.wizard=1 自动打开,清掉该 query 避免刷新时重复触发。
function handleWizardOpened() {
  router.replace({ path: "/client-config", query: { id: selectedClientId.value } });
}

function handleCompactChange(event) {
  compactNav.value = event.matches;
}

onMounted(async () => {
  compactMediaQuery = window.matchMedia(COMPACT_NAV_QUERY);
  compactNav.value = compactMediaQuery.matches;
  compactMediaQuery.addEventListener("change", handleCompactChange);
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
  compactMediaQuery?.removeEventListener("change", handleCompactChange);
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[1180px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENTS</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">客户端接入</h1>
          <p class="mt-1 text-[12.5px] text-ink-mute">把 Claude Code / Codex 接到本地中继,共享统一 Provider 池,切换免重启热生效。</p>
        </div>
        <div class="font-num text-[11px] font-bold tracking-[0.04em] text-ink-mute">
          {{ headerStatsText }}
        </div>
      </div>

      <!-- 全局态:服务未运行(spec Phase0 §3,不再逐卡标红) -->
      <div v-if="!appState.relayRunning" class="mb-4 border border-danger-edge bg-danger-tint px-3.5 py-2.5 text-[12px] font-semibold text-danger-soft">
        中继服务未运行,已接管客户端暂时无法通过本地网关生效。
      </div>

      <div class="flex gap-4" :class="compactNav ? 'flex-col' : 'flex-row items-start'">
        <ClientRail
          :compact="compactNav"
          :ui-status="uiStatus"
          :takeover-status="takeoverStatus"
          :now-unix="nowUnix"
          :selected-client-id="selectedClientId"
          @select="selectClient"
        />
        <ClientDetailPanel
          :key="selectedClientId"
          :client-id="selectedClientId"
          :installed="installedOfSelected"
          :auto-open-wizard="autoOpenWizard"
          class="min-w-0 flex-1"
          @wizard-opened="handleWizardOpened"
        />
      </div>

      <div class="mt-4 border border-edge bg-surface px-4 py-3 text-xs leading-5 text-ink-mute">
        接管前会自动快照客户端原始配置;停用接管或退出应用时恢复,客户端即回到官方直连。
      </div>
    </div>
  </div>
</template>
```

- [ ] **Step 3: 构建验证**

Run: `cd frontend && npm run build`
Expected: 构建通过。此时 `/client-config` 已是完整可用的主从分栏(所有动作:接管开关、漂移修复、主 Provider 快切、档位覆写、联动开关、推理强度、复制中继地址、首次接管向导均可用);`/client-editor` 仍作为独立旧页面存在但不再被应用内任何入口引用(仅可手动输入 URL 到达),不影响功能完整性。

- [ ] **Step 4: Commit**

```bash
git add frontend/src/views/ClientConfig.vue
git commit -m "feat(client): 客户端接入改为单页主从分栏"
```

---

### Task 5: 路由合并与清理 — `/client-editor` 兼容重定向,删除旧页面

**Files:**
- Modify: `frontend/src/router/index.js`
- Modify: `frontend/src/layouts/MainLayout.vue`
- Delete: `frontend/src/views/ClientEditor.vue`

**Interfaces:**
- Consumes:Task 1 的 `resolveLegacyClientEditorRedirect`。
- Produces:无对外新增。至此 `client-editor` 字样在应用内仅剩 router 里的兼容重定向与本任务自身的 commit 说明,不再有组件/托盘/向导跳转指向它(Task 4 之后已确认无内部入口)。

- [ ] **Step 1: 重写 router/index.js**

`frontend/src/router/index.js`(整文件替换):

```js
import { createRouter, createWebHashHistory } from "vue-router";
import Home from "@/views/Home.vue";
import ModelConfig from "@/views/ModelConfig.vue";
import ModelEditor from "@/views/ModelEditor.vue";
import ClientConfig from "@/views/ClientConfig.vue";
import Activation from "@/views/Activation.vue";
import { resolveLegacyClientEditorRedirect } from "@/router/clientRedirect";
import { appState, ensureLicenseChecked } from "@/state/appState";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/activate", component: Activation },
    { path: "/", component: Home },
    { path: "/model-config", component: ModelConfig },
    { path: "/model-editor", component: ModelEditor },
    { path: "/client-config", component: ClientConfig },
    // /client-editor 已并入 /client-config 的主从分栏,保留兼容重定向,
    // 避免托盘菜单/历史书签等既有跳转失效。
    { path: "/client-editor", redirect: (to) => resolveLegacyClientEditorRedirect(to.query) },
  ],
});

// 未激活时强制停留在激活页；已激活时不允许再回到激活页。
router.beforeEach(async (to) => {
  await ensureLicenseChecked();
  const activated = appState.licenseState === "active";
  if (activated) {
    return to.path === "/activate" ? "/" : true;
  }
  return to.path === "/activate" ? true : "/activate";
});

export default router;
```

- [ ] **Step 2: 更新 MainLayout.vue 导航匹配**

`frontend/src/layouts/MainLayout.vue` 第 31 行:

```js
  { n: "03", label: "客户端接入", path: "/client-config", match: ["/client-config", "/client-editor"] },
```

改为:

```js
  { n: "03", label: "客户端接入", path: "/client-config", match: ["/client-config"] },
```

（重定向在路由 `beforeEach`/`redirect` 阶段已完成,渲染时 `route.path` 恒为 `/client-config`,无需再匹配旧路径。）

- [ ] **Step 3: 删除 ClientEditor.vue**

```bash
git rm frontend/src/views/ClientEditor.vue
```

- [ ] **Step 4: 全量验证**

```bash
go build ./... && go test ./...
cd frontend && node --test
cd frontend && npm run build
grep -rn "client-editor\|ClientEditor" frontend/src internal --include="*.vue" --include="*.js" --include="*.go"
```

Expected:`node --test`/`npm run build` 全绿;最后一条 grep 只应命中 `frontend/src/router/index.js` 的重定向行与 `frontend/src/router/clientRedirect.js` 的函数名/注释,不应再出现任何组件内跳转或已删除文件的引用。

- [ ] **Step 5: Commit**

```bash
git add frontend/src/router/index.js frontend/src/layouts/MainLayout.vue
git commit -m "refactor(client): 路由合并,/client-editor 改兼容重定向并删除旧详情页"
```

---

### Task 6: 换渠道后的连通性验证(「测试连通」)

**Files:**
- Create: `frontend/src/composables/useClientVerification.js`
- Modify: `frontend/src/components/clients/ClientDetailPanel.vue`
- Test: `frontend/tests/useClientVerification.test.mjs`

**Interfaces:**
- Consumes:`state/clientBindings.js` 的 `CLIENT_DEFAULT_TIER`/`resolveTierTarget`;`state/appState.js` 的 `appState`/`formatDuration`/`normalizeModelAdapter`/`runModelAdapterTest`/`toUserError`(与 `TakeoverWizard.vue` 的 `handleApply` 复用同一套函数,不重新发明验证逻辑)。
- Produces:`useClientVerification(clientId, binding) → { verifying, verifyResult, verifyError, successSummary, verify, reset }`(Vue ref/computed,`ClientDetailPanel.vue` 消费)。逻辑抽成独立 composable 而非直接写进 `ClientDetailPanel.vue`,是为了把该文件控制在 CLAUDE.md 文件 ≤300 行的硬上限内(Task 3 结束时该文件约 274 行,若把本任务全部逻辑内联会超限)。

**背景与裁定(写入本任务,呼应设计文档 spec Phase1 第 3 条):** 已查证 `lastRelayRequestUnix` 由 `internal/backend/relay/codex.go`/`claude.go` 的 `host.markClientRequest(clientID)` 在 handler 第一行写入,按客户端粒度记录且请求 503 也会触发,**不能**用来断言「新渠道已生效」。因此换渠道后不复用该字段做生效提示,改为显式「测试连通」按钮,复用首次接管向导 Step 3(`TakeoverWizard.vue` 的 `handleApply`)已跑通的「默认档解析 → 构造测试用 adapter → `runModelAdapterTest` 真实流式请求」链路,如实展示成功/失败结果。

- [ ] **Step 1: 写失败测试(静态源码断言)**

`useClientVerification.js` 内部导入 `state/appState.js`(该文件依赖 `@wailsio/runtime`/`@/services/clientApi` 的别名解析,无法被 `node --test` 直接 `import` 执行,已在 Global Constraints 说明),仓库也无 Vue 组件挂载测试基础设施(见 `frontend/tests/modelEditorLocalAccount.test.mjs` 先例),本测试对 `useClientVerification.js` 与 `ClientDetailPanel.vue` 源码做定向静态断言。

`frontend/tests/useClientVerification.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// finding:lastRelayRequestUnix 按客户端粒度记录且 503 也会触发,不能用来断言
// 「新渠道已生效」(docs/superpowers/specs/2026-08-09-client-access-ux-redesign.md
// Phase 1 第 3 条)。这里对源码做定向静态断言,确认「测试连通」复用
// resolveTierTarget + runModelAdapterTest,且绝不出现 lastRelayRequestUnix。
const composablePath = fileURLToPath(new URL("../src/composables/useClientVerification.js", import.meta.url));
const composableSource = readFileSync(composablePath, "utf8");
const panelPath = fileURLToPath(new URL("../src/components/clients/ClientDetailPanel.vue", import.meta.url));
const panelSource = readFileSync(panelPath, "utf8");

test("buildVerificationAdapter 复用 resolveTierTarget 解析默认档", () => {
  const anchor = composableSource.indexOf("function buildVerificationAdapter");
  assert.ok(anchor >= 0, "未找到 buildVerificationAdapter,useClientVerification.js 结构可能已变化");
  const body = composableSource.slice(anchor, composableSource.indexOf("\n  }", anchor));
  assert.match(body, /resolveTierTarget\(/);
});

test("verify 调用真实的 runModelAdapterTest", () => {
  assert.match(composableSource, /runModelAdapterTest\(adapter\)/);
});

test("生效确认不依赖 lastRelayRequestUnix", () => {
  assert.doesNotMatch(composableSource, /lastRelayRequestUnix/);
  assert.doesNotMatch(panelSource, /lastRelayRequestUnix/);
});

test("ClientDetailPanel 挂载了「测试连通」按钮并接入 useClientVerification", () => {
  assert.match(panelSource, /useClientVerification\(/);
  assert.match(panelSource, /测试连通/);
  assert.match(panelSource, /@click="verification\.verify"/);
});

// finding:handleOverrideChange(档位覆写)与 handleToggleEnabled 的关闭分支
// 都会改变默认档实际指向的渠道,若不重置验证结果,已展示的「链路验证通过」
// 横幅会在验证从未针对新目标运行过的情况下继续显示(对 codex 客户端尤其明显,
// 其唯一档位 "main" 恰好等于 CLIENT_DEFAULT_TIER.codex)。这里做定向计数断言:
// 切主 Provider(Step 4 已有)/ 档位覆写 / 关闭接管,三处都应调用 verification.reset()。
test("verification.reset 覆盖切换主 Provider / 档位覆写 / 关闭接管三个入口", () => {
  const matches = panelSource.match(/verification\.reset\(\)/g) || [];
  assert.ok(matches.length >= 3, `期望至少 3 处 verification.reset() 调用,实际 ${matches.length}`);
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && node --test`
Expected: 新增 5 个用例全部失败(`useClientVerification.js` 尚不存在,`ClientDetailPanel.vue` 尚未接入)。

- [ ] **Step 3: 实现 useClientVerification.js**

`frontend/src/composables/useClientVerification.js`:

```js
// 换渠道后的连通性验证:复用 TakeoverWizard.handleApply 同一套「默认档解析 →
// 构造测试用 adapter → runModelAdapterTest 真实流式请求」链路,不用
// lastRelayRequestUnix 断言生效(该字段按客户端粒度记录且请求 503 也会触发)。
import { appState, formatDuration, normalizeModelAdapter, runModelAdapterTest, toUserError } from "@/state/appState";
import { CLIENT_DEFAULT_TIER, resolveTierTarget } from "@/state/clientBindings";
import { computed, ref } from "vue";

export function useClientVerification(clientId, binding) {
  const verifying = ref(false);
  const verifyResult = ref(null);
  const verifyError = ref("");

  function buildVerificationAdapter() {
    const target = resolveTierTarget(appState.providers, binding, CLIENT_DEFAULT_TIER[clientId]);
    if (!target) return null;
    return normalizeModelAdapter({
      ...target.model,
      id: "",
      type: target.provider.type,
      baseURL: target.provider.baseURL,
      apiKey: target.provider.apiKey,
      customHeadersEnabled: target.provider.customHeadersEnabled,
      customHeadersJSON: target.provider.customHeadersJSON,
    });
  }

  async function verify() {
    if (verifying.value) return;
    const adapter = buildVerificationAdapter();
    if (!adapter) {
      verifyResult.value = null;
      verifyError.value = "默认档位未能解析到模型,请检查主 Provider 的启用模型。";
      return;
    }
    verifying.value = true;
    verifyError.value = "";
    verifyResult.value = null;
    try {
      const result = await runModelAdapterTest(adapter);
      verifyResult.value = result;
      if (result?.status !== "success") verifyError.value = result?.error || "验证请求未成功";
    } catch (error) {
      verifyError.value = toUserError(error);
    } finally {
      verifying.value = false;
    }
  }

  function reset() {
    verifyResult.value = null;
    verifyError.value = "";
  }

  const successSummary = computed(() => {
    const result = verifyResult.value;
    if (!result || result.status !== "success") return "";
    return `首字 ${formatDuration(result.firstTextTokenMS)} · ${Math.round(result.tokensPerSecond)} t/s`;
  });

  return { verifying, verifyResult, verifyError, successSummary, verify, reset };
}
```

- [ ] **Step 4: 接入 ClientDetailPanel.vue — script 部分**

在 `<script setup>` 导入区追加一行(放在 `TierMappingTable` 导入之后即可):

```js
import { useClientVerification } from "@/composables/useClientVerification";
```

在 `binding`/`saving`/`wizardVisible` 声明之后插入:

```js
// verification:换渠道后的显式连通性验证(不复用 lastRelayRequestUnix,理由见任务说明)。
const verification = useClientVerification(props.clientId, binding);
```

在 `handleSelectPrimary` 内,持久化前清掉上一次验证结果(切换渠道后旧的连通性结论不再有效):

```js
async function handleSelectPrimary(providerId) {
  if (binding.primaryProviderId === providerId) return;
  binding.primaryProviderId = providerId;
  verification.reset();
  await persist("主 Provider 已切换,立即生效");
}
```

同理,`handleOverrideChange`(档位覆写/恢复跟随)与 `handleToggleEnabled` 的关闭分支同样会改变默认档实际指向的渠道,必须一并清掉旧验证结果。原因:`CLIENT_TIERS.codex` 只有 `"main"` 一档,恰好等于构造验证 adapter 用的 `CLIENT_DEFAULT_TIER.codex`;Claude Code 覆写 `"sonnet"` 档同理。若不重置,几乎任何一次档位覆写操作,或先关闭接管再重新开启,都会让已展示的「链路验证通过」横幅继续挂着,而验证从未针对新目标运行过——这与本任务规避 `lastRelayRequestUnix` 误导性「已生效」信号的初衷直接矛盾。改为无条件在两处调用 `verification.reset()`,整体替换 Task 3 Step 3 中的同名函数(其余逻辑不变):

```js
async function handleToggleEnabled(next) {
  if (next && !binding.primaryProviderId) {
    wizardVisible.value = true;
    return;
  }
  if (!next) {
    if (saving.value) return;
    saving.value = true;
    verification.reset();
    try {
      await restoreClientTakeover(props.clientId);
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
    await applyClientTakeover(props.clientId);
    message.success("已开启接管并写入客户端配置");
  } catch (error) {
    await showModal({ title: "接管写入失败", content: toUserError(error), showCancel: false });
  }
}

async function handleOverrideChange({ tier, target }) {
  verification.reset();
  if (target) {
    binding.tierOverrides = { ...binding.tierOverrides, [tier]: target };
  } else {
    const next = { ...binding.tierOverrides };
    delete next[tier];
    binding.tierOverrides = next;
  }
  await persist(target ? "档位覆写已生效" : "已恢复跟随主 Provider");
}
```

- [ ] **Step 5: 接入 ClientDetailPanel.vue — 模板部分**

「主 Provider · 点卡即切」区块的标题行改为:

```html
<div class="flex items-center justify-between gap-3">
  <h3 class="text-[14px] font-bold text-white">主 Provider · 点卡即切</h3>
  <button
    type="button"
    class="border border-edge px-2.5 py-1 text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
    :disabled="verification.verifying.value || compatibleProviders.length === 0"
    @click="verification.verify"
  >
    {{ verification.verifying.value ? "验证中..." : "测试连通" }}
  </button>
</div>
```

在主 Provider 卡片网格(`</div>` 关闭 `v-else class="mt-4 grid ..."` 之后、`</section>` 之前)追加结果面板:

```html
<div v-if="verification.successSummary.value" class="mt-3 border border-ok-edge bg-ok-tint px-3 py-2.5">
  <div class="text-[12px] font-bold text-ok">链路验证通过</div>
  <div class="mt-1 font-num text-[11px] text-ok">{{ verification.successSummary.value }}</div>
</div>
<div v-else-if="verification.verifyError.value" class="mt-3 border border-danger-edge bg-danger-tint px-3 py-2.5 text-[11.5px] leading-5 text-danger-soft">
  验证失败:{{ verification.verifyError.value }}(接管配置已写入,可稍后在详情页排查后重试)
</div>
```

（`<script setup>` 里 `useClientVerification` 返回的是一组 `ref`/`computed`,模板里通过 `verification.xxx.value` 访问 —— 因为 `verification` 本身是一个包含多个 ref 的普通对象,不像顶层 `const foo = ref(...)` 会被 `<script setup>` 自动解包,这里显式带 `.value` 是必须的,不是笔误。）

- [ ] **Step 6: 跑测试确认通过**

Run: `cd frontend && node --test`
Expected: 全部测试文件 PASS(6 个测试文件)。

- [ ] **Step 7: 构建验证**

Run: `cd frontend && npm run build`
Expected: 构建通过。

- [ ] **Step 8: Commit**

```bash
git add frontend/src/composables/useClientVerification.js frontend/src/components/clients/ClientDetailPanel.vue frontend/tests/useClientVerification.test.mjs
git commit -m "feat(client): 换渠道后新增显式连通性验证,不复用 lastRelayRequestUnix"
```

---

### Task 7: i18n 四语补全

**Files:**
- Modify: `frontend/src/i18n/locales/en-US.json`
- Modify: `frontend/src/i18n/locales/ja-JP.json`
- Modify: `frontend/src/i18n/locales/ru-RU.json`

**Interfaces:** 无代码接口变化;产出四语翻译补全,校验 `grep -c '": ""' frontend/src/i18n/locales/*.json` 全为 0。

Task 2/3/4/6 引入了以下**新增**中文文案(与旧版逐字相同的文案已在实现时直接复用旧字符串,不会产生新 hash key,此处不重复列出)。构建时的实际 hash key 无法在写计划时预先得知(由 `plugins/static-i18n-plugin.js` 对源文本 `sha256` 截断生成),需按「源文案」在 `frontend/src/i18n/generated/catalog.json` 的 `source` 字段比对定位:

| 源文案(zh-CN) | en-US | ja-JP | ru-RU |
|---|---|---|---|
| — 未绑定 — | — Not bound — | — 未紐付け — | — Не привязано — |
| 可接管 | Available for takeover | 接収可能 | Готово к подключению |
| 未检测到本机安装 | No installation detected on this machine | このマシンにインストールが検出されません | Установка на этом компьютере не обнаружена |
| 接管 | Takeover | 接収 | Перехват |
| 已接管 | Managed | 接収済み | Управляется |
| 未接管 | Not managed | 未接収 | Не управляется |
| 当前生效 · {0} / {1} | Active · {0} / {1} | 現在有効 · {0} / {1} | Активно · {0} / {1} |
| 已接管 · 未能解析当前生效渠道 | Managed · Could not resolve the active channel | 接収済み · 現在有効なチャンネルを解決できません | Управляется · Не удалось определить активный канал |
| 未接管 · 本机已检测到安装 | Not managed · Installation detected on this machine | 未接収 · このマシンにインストールを検出済み | Не управляется · Установка обнаружена на этом компьютере |
| 未接管 · 本机未检测到安装 | Not managed · No installation detected | 未接収 · インストールが検出されません | Не управляется · Установка не обнаружена |
| 检测到本机安装 {0} | {0} installation detected | {0} のインストールを検出しました | Обнаружена установка {0} |
| 本机未检测到 {0} | {0} not detected on this machine | このマシンで {0} が検出されません | {0} не обнаружен на этом компьютере |
| 开始接管 → 打开向导 | Start takeover → Open wizard | 接収を開始 → ウィザードを開く | Начать перехват → Открыть мастер |
| 主 Provider · 点卡即切 | Primary Provider · Tap a card to switch | プライマリ Provider · カードをタップして切替 | Основной провайдер · Нажмите карточку для переключения |
| 测试连通 | Test connection | 接続テスト | Проверить соединение |
| 验证中... | Verifying... | 検証中... | Проверка... |
| 中继地址 | Relay Address | リレーアドレス | Адрес ретранслятора |
| 联动 | Integrations | 連携 | Интеграции |
| 推理强度 | Reasoning Effort | 推論強度 | Уровень рассуждений |
| {0} 个客户端 · {1} 个已接管 · {2} 个待处理 | {0} clients · {1} managed · {2} pending | クライアント {0} 件 · 接収済み {1} 件 · 未処理 {2} 件 | Клиентов: {0} · Управляется: {1} · Ожидает: {2} |
| 中继服务未运行,已接管客户端暂时无法通过本地网关生效。 | The relay service is not running; managed clients cannot reach the local gateway right now. | リレーサービスが起動していません。接収済みクライアントは一時的にローカルゲートウェイを利用できません。 | Служба ретрансляции не запущена; управляемые клиенты временно не могут работать через локальный шлюз. |

- [ ] **Step 1: 触发扫描,生成新 hash key**

```bash
cd frontend && npm run build
```

Expected:构建通过;`frontend/src/i18n/generated/catalog.json` 新增上表对应条目;`en-US.json`/`ja-JP.json`/`ru-RU.json` 同步新增相同 key、值为空串 `""`(`zh-CN.json` 自动等于源文案,无需手改)。

- [ ] **Step 2: 定位新增空串 key**

```bash
grep -c '": ""' frontend/src/i18n/locales/*.json
```

Expected:`en-US.json`/`ja-JP.json`/`ru-RU.json` 各显示 ≥ 上表条目数的非零计数(`zh-CN.json` 恒为 0)。逐个打开 `frontend/src/i18n/generated/catalog.json`,用条目的 `source` 字段(即上表「源文案」列)比对定位到具体 hash key。

**占位符数量必须以 `catalog.json` 实际生成的 `source` 字段为准逐字核对,不得照抄上表**:上表是人工誊写的对照表,不是构建产物;若某条 `source` 里的 `{0}`/`{1}`/`{2}` 个数与上表不一致(例如源码是模板字面量还是被拆成多个相邻文本节点,会直接决定占位符怎么归并),以 `source` 为准改写译文,并回头修正上表本身,避免不完整翻译静默过关(空串门禁只检查非空,不检查占位符数量/完整性)。

- [ ] **Step 3: 按上表填入三语文件**

对每个定位到的 key,在 `en-US.json`/`ja-JP.json`/`ru-RU.json` 里把值从 `""` 改为上表对应译文(`{0}`/`{1}`/`{2}` 占位符原样保留,不翻译数字位)。注意俄语普遍比中文长 30%~50%,若某条译文在导航列窄行(208px)或摘要条内实测出现换行/截断,可在不改变语义的前提下换更短的同义表达,并在 commit message 里说明改动原因。

- [ ] **Step 4: 校验空串归零 + 全量验证**

```bash
grep -c '": ""' frontend/src/i18n/locales/*.json
go build ./... && go test ./...
cd frontend && node --test
cd frontend && npm run build
git diff --check
```

Expected:四个 locale 文件的空串计数均为 0;其余命令全绿。

- [ ] **Step 5: Commit**

```bash
git add frontend/src/i18n/locales/en-US.json frontend/src/i18n/locales/ja-JP.json frontend/src/i18n/locales/ru-RU.json
git commit -m "i18n(client): 补全客户端接入主从分栏新增文案的三语翻译"
```

---

### Task 8: 真机核对(收尾)

**Files:** 无计划内代码改动;如核对中发现问题,按下方「若发现问题」处理。

**背景:** spec 风险 #2(内联展开后详情区高度在 800×600 下是否触发滚动)与风险 #4(`warn` 色阶在双主题下的对比度)均要求真机截图核对,Wails 原生窗口无法用浏览器 MCP 工具渲染,本任务需要用户配合在真实应用窗口中操作并反馈。

- [ ] **Step 1: 启动应用,核对默认尺寸(约 1120×760)**

请用户在真实 CursorHub 窗口中打开「客户端接入」页,核对:
- 左侧导航列(208px)与右侧详情区是否如预期呈现,两个客户端间切换(点击导航行)是否 0 跳转、内容即时刷新。
- 摘要条 sticky 效果在滚动详情区时是否正常吸顶。
- 页头统计行数字(`N 个客户端 · M 个已接管 · K 个待处理`)是否与两个客户端的实际接管状态相符。

- [ ] **Step 2: 缩窗到 800×600,核对降级**

请用户手动缩放应用窗口到约 800×600(或全屏后用系统窗口管理缩小),核对:
- 导航列是否正确降级为横向 `SegmentedControl`(阈值:内容区宽度 < 720px,即整窗宽度 < 904px)。
- 详情区内容(主 Provider 网格、次要设置)是否需要滚动才能看全;若滚动条出现但内容无重叠/裁切,视为符合预期(设计已知的显式牺牲,见 spec 风险 #2)。
- 若出现内容重叠/文字被裁切(而非正常滚动),记为问题。

- [ ] **Step 3: 核对 warn 色阶双主题可读性**

请用户手动制造一次漂移(如直接编辑客户端配置文件后返回应用,或参考 `TakeoverControls.vue` 相关测试路径),在页面右上角切换 `PAPER`/`INK` 两个主题,核对:
- 漂移横幅(warn 色阶:边框+浅底+文字)在两个主题下文字与背景的对比度是否清晰可辨(与「快照记录已损坏」的 danger 色阶横幅并排对比,确认两者视觉上可区分,不会被误认成同一严重级别)。

- [ ] **Step 4: 核对四语文案是否换行截断**

请用户在设置里切到 `en-US`/`ja-JP`/`ru-RU` 三种语言,分别核对:
- 导航列副标题(Provider 显示名 / 「— Not bound —」等其译文)与状态文案在 208px 窄列下是否截断(允许 `truncate` 省略号,但不允许换行错位)。
- 页头统计行、全局横幅、漂移横幅按钮文案是否在默认 1120 宽度下正常单行/合理换行,无溢出容器。

- [ ] **Step 5: 记录结果**

若全部核对通过:在本任务 commit message 或交付说明中如实记录「已完成真机核对,未发现问题」,不产生代码 commit。

若发现问题:记录具体现象(尺寸/主题/语言 + 截图)与复现步骤,作为独立的 fix-up 任务另行处理,不在本计划范围内展开(避免为尚未确认的问题预先设计修复方案)。

---

## Self-Review 记录

- **Spec 覆盖**:本计划落地 `docs/superpowers/specs/2026-08-09-client-access-ux-redesign.md` 与 `/tmp/master-detail-design.md` 中方向二被采纳的骨架 —— Phase 0 全部条目(漂移/快照损坏内联修复、服务未运行改全局横幅、文案去重、副标题语义统一、协议角标、`Switch.vue` 统一替换、warn/danger 分色、停用接管入口收敛)均在 Task 2/3/4 落地;Phase 1 的页头统计摘要(Task 4)、图标按钮视觉密度对齐(Task 3 的「检测并修复」/Task 6 的「测试连通」均为 27px 方形图标按钮,对齐 `ModelConfig.vue`)、换渠道生效确认(Task 6,已用真实字段语义核查裁定不用 `lastRelayRequestUnix`)均已覆盖。
- **Non-Goals 核对**:矩阵重排/方向三、Phase0 原「卡片内联快切」列表形态、Phase0 原「删除主 Provider 选择器网格」均未出现在任何任务的 Files/代码块中;未新增 Go 代码;未新增下拉菜单组件;未引入 `@tailwindcss/container-queries` 或任何新 npm 依赖。
- **路由兼容性**:已 grep 出 `client-editor` 的全部 4 处引用(`MainLayout.vue` 导航匹配、`ClientConfig.vue` 的 `openEditor`/`openWizard` 两处、`router/index.js` 路由注册),Go 侧(`internal/app/tray_clients.go` 等)未发现依赖前端路由。`openEditor`/`openWizard` 随 Task 4 重写 `ClientConfig.vue` 自然消失(不再需要"详情"跳转按钮);`MainLayout.vue`/`router/index.js` 在 Task 5 显式处理;Task 5 Step 4 用 grep 做最终收口验证。
- **组件接口一致性**:`ClientRail.vue` 的 props(`compact`/`uiStatus`/`takeoverStatus`/`nowUnix`/`selectedClientId`)与 emit(`select`)在 Task 2 定义、Task 4 消费,命名/类型前后一致;`ClientDetailPanel.vue` 的 props(`clientId`/`installed`/`autoOpenWizard`)与 emit(`wizard-opened`)在 Task 3 定义、Task 4/6 消费,一致。
- **测试策略与仓库约束一致**:所有新增纯函数(`clientUiSelectors.js`/`clientRedirect.js`)零依赖、相对路径可测,遵循 `state/clientBindings.js` 先例;组件级逻辑(Task 6 的「测试连通」)因仓库无挂载测试基础设施,遵循 `modelEditorLocalAccount.test.mjs` 先例做静态源码断言,未新增测试框架依赖。
- **任务可用状态核对**:Task 1(新文件,零影响)→ Task 2(新组件未挂载,零影响)→ Task 3(新组件未挂载;`TakeoverControls.vue` 改动即时生效于仍活跃的 `ClientEditor.vue`,良性收窄非破坏)→ Task 4(新 `ClientConfig.vue` 上线,功能完整,旧 `/client-editor` 变为无内部入口的孤儿路由但仍可访问)→ Task 5(路由收口+删除旧页面)→ Task 6(新增能力,纯增量)→ Task 7(纯文案)→ Task 8(纯核对)。每个任务结束 `npm run build` 均可通过,不存在中间态界面损坏。
- **占位符扫描**:全文档搜索确认无 TBD/TODO/「同上」/「类似 Task N」;Task 7 的 hash key 值本身无法在写计划时预先获知(构建期由 `sha256` 生成),已按「源文案 → 目标译文」的确切映射表(可直接复制粘贴的文本内容,而非代码占位符)给出,与 backend plan Task 7(smoke 测试的动态 curl 响应体同样无法预先硬编码)同一处理原则,不构成占位符违规。
- **文件 ≤300 行核对**:`ClientDetailPanel.vue` 在 Task 3 结束时约 274 行(已把「次要设置」区抽成 `ClientSecondarySettings.vue` 控制体积);Task 6 以 `useClientVerification.js` composable 承载验证逻辑,给 `ClientDetailPanel.vue` 增量约 22 行(导入 1 行 + 组合式函数接入 2 行 + `handleSelectPrimary`/`handleToggleEnabled`/`handleOverrideChange` 内各 1 行 `verification.reset()` + 模板 16 行),终态约 296 行,仍在硬上限内;其余新文件(`ClientRail.vue` ~90 行、`ClientSecondarySettings.vue` ~45 行、`clientUiSelectors.js`/`clientRedirect.js`/`useClientVerification.js` 均 ≤60 行)均远低于上限。
- **验证结果时效性核对(回应 code review)**:`verification.reset()` 覆盖三个会改变默认档实际指向的入口——切换主 Provider(Task 6 Step 4 原有)、档位覆写/恢复跟随、关闭接管——Task 6 Step 1 新增计数断言锁定「至少 3 处调用」,避免仅切主 Provider 时重置、而档位覆写(尤其 codex 唯一档位 "main" 恰好是默认档)残留旧的「链路验证通过」横幅。
- **i18n 占位符一致性核对(回应 code review)**:`currentEffectiveText` 是含 Provider 显示名 + 模型 ID 两个插值的模板字面量,Task 7 表格「当前生效 · {0} / {1}」已同步两个占位符,四语译文相应补齐;`headerStatsText` 改为单个模板字面量 computed(不再是模板里三个独立文本节点穿插插值),确保 static-i18n-plugin 抽出单一三占位符 hash key,与 Task 7 表格「{0} 个客户端 · {1} 个已接管 · {2} 个待处理」一致,规避片段级翻译在 ru-RU 下的数字变格问题;Task 7 Step 2 已补充「以 `catalog.json` 的 `source` 字段逐字核对占位符数量,不得照抄表格」的提醒。
- **z-switch 扫描**:全文档搜索确认无 z-switch/zswitch/z_switch 字样。
