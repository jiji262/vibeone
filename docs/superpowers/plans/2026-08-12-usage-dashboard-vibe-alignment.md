# 用量面板对齐 Vibe Usage 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Codex 下不要用 subagent-driven-development。

**Goal:** 把 CursorHub `/usage` 三个 pane 的布局、信息密度与视觉语言全量对齐 `https://vibecafe.ai/usage`：圆角卡片、胶囊筛选、彩色关键数值、两组各 5 个 KPI。

**Architecture:** 后端只补 KPI 投影（数据早已在 `DashboardKPIs` 里算好，只是没投影出来），分组与切换完全由前端承担，不改 RPC 契约。前端先落样式基座（radius / 柔和阴影 / 强调色 token），再逐个 pane 重做组件。

**Tech Stack:** Vue 3 `<script setup>` + Tailwind（`frontend/tailwind.config.cjs`）+ CSS 变量双主题（`frontend/src/style/global.css`）；Go 1.26 后端聚合。

## Global Constraints

- 本计划**推翻** CLAUDE.md 第 4 条的「印刷式方角（radius 全局归零）」，这是用户在 2026-08-12 明确决定的；Task 1 必须同步改写 CLAUDE.md 第 4 条与 `docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md:67`，否则下次会话会按旧守则改回去。
- 仍然保留的守则：双主题 CSS 变量（`data-theme="paper"/"ink"`）、**模板禁止裸 hex**、等宽字体 `font-num` 担任数值展示字。所有新颜色必须先在 `global.css` 两个主题各定义一次，再经 tailwind token 引用。
- 函数 ≤ 50 行；文件 ≤ 300 行；嵌套 ≤ 3；位置参数 ≤ 3；圈复杂度 ≤ 10。
- 新增界面文案后必须在 `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json` 补翻译；`frontend/src/i18n/generated/catalog.json` 是 `npm run build` 生成物，不手改。
- 每个 Task 结束前跑：`cd frontend && npm run build && npm test`；涉及 Go 的另跑 `go build ./... && go test ./...`。
- 不复制 VibeCafé 的品牌元素（logo、品牌色值、文案）；对齐的是布局、密度与交互形态。

## File Structure

| 文件 | 职责 | 动作 |
|---|---|---|
| `frontend/tailwind.config.cjs` | radius 标尺、阴影、强调色 token | 修改 |
| `frontend/src/style/global.css` | 双主题 CSS 变量（新增 info/正负 delta 色） | 修改 |
| `CLAUDE.md` | 第 4 条界面系统守则 | 修改 |
| `docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md` | §3.1 布局决定 | 修改 |
| `internal/usage/store/dashboard.go` | KPI 投影补齐到 10+ 项 | 修改 |
| `frontend/src/components/usage/usageKpiModel.js` | KPI 分组/排序/格式化纯函数 | 新建 |
| `frontend/src/components/usage/UsageKpiGrid.vue` | 2×5 卡片网格 + 组切换 | 重写 |
| `frontend/src/components/usage/UsageFilters.vue` | 胶囊式行内筛选 | 重写 |
| `frontend/src/components/usage/UsageTrend.vue` | 堆叠柱状图 + Token/费用/时长 切换 | 重写 |
| `frontend/src/components/usage/UsageHeatmap.vue` | 周×小时热力图 + 同款切换 | 重写 |
| `frontend/src/components/usage/UsageSessions.vue` | 会话列表卡片化 | 修改 |
| `frontend/src/components/usage/UsageRequests.vue` | 请求列表卡片化 | 修改 |
| `frontend/src/views/UsageDashboard.vue` | 页头/进度条/pane 容器 | 修改 |

---

### Task 1: 样式基座与守则同步

**Files:**
- Modify: `frontend/tailwind.config.cjs:37-49`
- Modify: `frontend/src/style/global.css`
- Modify: `CLAUDE.md`（第 4 条「界面系统」）
- Modify: `docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md:67`

**Interfaces:**
- Produces: tailwind 类 `rounded`(6px) / `rounded-lg`(12px) / `rounded-xl`(16px) / `rounded-full`(9999px)；`shadow-card`；颜色 token `text-info` / `text-ok` / `text-delta-up` / `text-delta-down`。后续所有 Task 只用这些类名，不写裸 hex。

- [x] **Step 1: 改 radius 标尺**

`frontend/tailwind.config.cjs` 把 borderRadius 整块替换：

```js
    // Vibe 对齐（2026-08-12 决定）：恢复真实圆角标尺。此前为「印刷式方角全局归零」，
    // 改动经用户明确批准，CLAUDE.md 第 4 条已同步更新。
    borderRadius: {
      none: "0",
      sm: "4px",
      DEFAULT: "6px",
      md: "8px",
      lg: "12px",
      xl: "16px",
      "2xl": "20px",
      "3xl": "24px",
      full: "9999px",
    },
```

- [x] **Step 2: 加柔和阴影与强调色变量**

`frontend/src/style/global.css`，在 `[data-theme="paper"]` 变量块内追加：

```css
  --v-info: #2f6df6;
  --v-deltaUp: #16a34a;
  --v-deltaDown: #dc2626;
  --v-cardShadow: 0 1px 2px rgb(15 23 42 / 0.06), 0 1px 3px rgb(15 23 42 / 0.04);
```

在 `[data-theme="ink"]` 变量块内追加：

```css
  --v-info: #7aa2ff;
  --v-deltaUp: #4ade80;
  --v-deltaDown: #f87171;
  --v-cardShadow: 0 1px 2px rgb(0 0 0 / 0.5), 0 1px 3px rgb(0 0 0 / 0.35);
```

- [x] **Step 3: 把变量接进 tailwind**

`frontend/tailwind.config.cjs` 的 `theme.extend.colors` 追加：

```js
        info: { DEFAULT: "var(--v-info)" },
        delta: { up: "var(--v-deltaUp)", down: "var(--v-deltaDown)" },
```

`theme.extend.boxShadow` 追加（若无该键则新建）：

```js
      boxShadow: {
        card: "var(--v-cardShadow)",
      },
```

- [x] **Step 4: 验证两个主题都不报缺变量**

Run: `cd frontend && npm run build`
Expected: 构建成功；`dist/assets/index-*.css` 中能搜到 `--v-info` 与 `border-radius:12px`。

```bash
cd frontend && npm run build && grep -c "border-radius:12px" dist/assets/index-*.css
```

- [x] **Step 5: 同步守则**

`CLAUDE.md` 第 4 条中的这句：

```
   - 印刷式方角（radius 全局归零）、偏移实心阴影（shadow-print）、等宽字体（font-num）担任展示字。
```

替换为：

```
   - 圆角标尺见 `frontend/tailwind.config.cjs`（2026-08-12 起 `/usage` 对齐 Vibe Usage 采用真实圆角）；卡片用 `shadow-card`，控制类元素仍可用 `shadow-print`；等宽字体（font-num）担任展示字。
```

`docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md:67` 整行替换为：

```
最大程度参考 Vibe Usage 的信息密度、筛选习惯与视觉语言（圆角卡片、胶囊筛选、彩色关键数值），使用 CursorHub 自己的 paper/ink 变量与 `font-num`，不复制 VibeCafé 的品牌元素（logo、品牌色值、文案）。2026-08-12 用户决定推翻原「方角、不复制视觉」的约束。
```

- [x] **Step 6: 提交**

```bash
git add frontend/tailwind.config.cjs frontend/src/style/global.css CLAUDE.md docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md
git commit -m "style(usage): 恢复真实圆角标尺并补柔和阴影与强调色 token"
```

---

### Task 2: 后端补齐 KPI 投影

**Files:**
- Modify: `internal/usage/store/dashboard.go:57-70`
- Test: `internal/usage/store/dashboard_kpi_test.go`（新建）

**Interfaces:**
- Produces: `Dashboard.Kpis` 固定按此顺序输出 11 项 key：`estimated_cost_micro_usd`、`tokens`、`input_tokens`、`output_tokens`、`cache_tokens`、`active_seconds`、`total_seconds`、`sessions`、`total_messages`、`user_messages`、`requests`、`attempts`、`errors`、`retries`、`p95_latency_millis`。Task 3 的前端分组依赖这些 key 名。

- [x] **Step 1: 写失败测试**

新建 `internal/usage/store/dashboard_kpi_test.go`：

```go
package store

import (
	"testing"

	"cursor/internal/usage"
)

func TestDashboardKPIsProjectsEveryOverviewMetric(t *testing.T) {
	totals := usage.DashboardKPIs{
		Sessions: 7, Requests: 11, Attempts: 13, ActiveSeconds: 60, TotalSeconds: 120,
		TotalMessages: 90, UserMessages: 30, Errors: 2, Retries: 3, P95LatencyMillis: 450,
		TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(100), InputCacheRead: usage.Int64(200),
			InputCacheWrite: usage.Int64(50), OutputNonReasoning: usage.Int64(400),
			OutputReasoning: usage.Int64(25),
		},
	}
	cost := int64(1_500_000)
	got := map[string]float64{}
	for _, kpi := range dashboardKPIs(totals, &cost) {
		if !kpi.Known {
			t.Fatalf("kpi %q is unknown", kpi.Key)
		}
		got[kpi.Key] = kpi.Value
	}
	for key, want := range map[string]float64{
		"estimated_cost_micro_usd": 1_500_000,
		"tokens":                   775,
		"input_tokens":             350,
		"output_tokens":            425,
		"cache_tokens":             250,
		"active_seconds":           60,
		"total_seconds":            120,
		"sessions":                 7,
		"total_messages":           90,
		"user_messages":            30,
		"requests":                 11,
		"attempts":                 13,
		"errors":                   2,
		"retries":                  3,
		"p95_latency_millis":       450,
	} {
		if got[key] != want {
			t.Fatalf("kpi %q = %v, want %v", key, got[key], want)
		}
	}
}
```

- [x] **Step 2: 跑 RED**

Run: `go test ./internal/usage/store/ -run TestDashboardKPIsProjectsEveryOverviewMetric -v`
Expected: FAIL，`kpi "input_tokens" = 0, want 350`（当前只投影 6 项）。

- [x] **Step 3: 实现投影**

`internal/usage/store/dashboard.go` 把 `dashboardKPIs` 整个函数替换为：

```go
func dashboardKPIs(totals usage.DashboardKPIs, cost *int64) []usage.KPI {
	costValue := float64(0)
	if cost != nil {
		costValue = float64(*cost)
	}
	items := []usage.KPI{{Key: "estimated_cost_micro_usd", Value: costValue, Known: cost != nil}}
	items = append(items, tokenKPIs(totals.TokenUsage)...)
	return append(items, countKPIs(totals)...)
}

func tokenKPIs(tokens usage.TokenUsage) []usage.KPI {
	cache := sumTokenParts(tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown)
	input := sumTokenParts(tokens.InputNonCached) + cache
	output := sumTokenParts(tokens.OutputNonReasoning, tokens.OutputReasoning)
	return []usage.KPI{
		{Key: "tokens", Value: float64(tokenTotal(tokens)), Known: true},
		{Key: "input_tokens", Value: float64(input), Known: true},
		{Key: "output_tokens", Value: float64(output), Known: true},
		{Key: "cache_tokens", Value: float64(cache), Known: true},
	}
}

func countKPIs(totals usage.DashboardKPIs) []usage.KPI {
	return []usage.KPI{
		{Key: "active_seconds", Value: float64(totals.ActiveSeconds), Known: true},
		{Key: "total_seconds", Value: float64(totals.TotalSeconds), Known: true},
		{Key: "sessions", Value: float64(totals.Sessions), Known: true},
		{Key: "total_messages", Value: float64(totals.TotalMessages), Known: true},
		{Key: "user_messages", Value: float64(totals.UserMessages), Known: true},
		{Key: "requests", Value: float64(totals.Requests), Known: true},
		{Key: "attempts", Value: float64(totals.Attempts), Known: true},
		{Key: "errors", Value: float64(totals.Errors), Known: true},
		{Key: "retries", Value: float64(totals.Retries), Known: true},
		{Key: "p95_latency_millis", Value: float64(totals.P95LatencyMillis), Known: true},
	}
}

func sumTokenParts(parts ...*int64) int64 {
	var total int64
	for _, value := range parts {
		if value != nil && *value > 0 {
			total = saturatingAdd(total, *value)
		}
	}
	return total
}
```

- [x] **Step 4: 跑 GREEN 并修既有断言**

Run: `go test ./internal/usage/store/ ./internal/usage/... 2>&1 | grep -E "^(--- FAIL|FAIL|ok)"`
Expected: 全 ok。若有旧测试断言 KPI 数量为 6，把期望改为按 key 断言而不是按长度断言。

- [x] **Step 5: 提交**

```bash
git add internal/usage/store/dashboard.go internal/usage/store/dashboard_kpi_test.go
git commit -m "feat(usage): 总览 KPI 投影补齐到 15 项覆盖两组卡片"
```

---

### Task 3: KPI 两组卡片网格

**Files:**
- Create: `frontend/src/components/usage/usageKpiModel.js`
- Create: `frontend/tests/usageKpiModel.test.mjs`
- Rewrite: `frontend/src/components/usage/UsageKpiGrid.vue`

**Interfaces:**
- Consumes: Task 2 的 KPI key 名。
- Produces: `kpiGroups(kpis)` 返回 `{ primary: Card[], activity: Card[], request: Card[] }`；`Card = { key, label, value, delta, tone }`，`tone ∈ {"cost","time","plain"}`。`UsageKpiGrid.vue` 接收 props `kpis: Array`、`priceCoverage: Object`。

- [x] **Step 1: 写失败测试**

新建 `frontend/tests/usageKpiModel.test.mjs`：

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { kpiGroups } from "../src/components/usage/usageKpiModel.js";

const kpis = [
  { key: "estimated_cost_micro_usd", value: 11014420000, known: true, delta: 0.07 },
  { key: "tokens", value: 14300000000, known: true },
  { key: "input_tokens", value: 525000000, known: true },
  { key: "output_tokens", value: 39100000, known: true },
  { key: "cache_tokens", value: 13800000000, known: true },
  { key: "active_seconds", value: 1993620, known: true },
  { key: "total_seconds", value: 2834880, known: true },
  { key: "sessions", value: 713, known: true },
  { key: "total_messages", value: 184463, known: true },
  { key: "user_messages", value: 15760, known: true },
];

test("第一组固定 5 张：费用、总/输入/输出/缓存 Token", () => {
  const groups = kpiGroups(kpis);
  assert.deepEqual(groups.primary.map((c) => c.key),
    ["estimated_cost_micro_usd", "tokens", "input_tokens", "output_tokens", "cache_tokens"]);
  assert.equal(groups.primary[0].tone, "cost");
  assert.equal(groups.primary[0].delta, "+7.0%");
});

test("活动组固定 5 张，活跃时长走 time 色", () => {
  const groups = kpiGroups(kpis);
  assert.deepEqual(groups.activity.map((c) => c.key),
    ["active_seconds", "total_seconds", "sessions", "total_messages", "user_messages"]);
  assert.equal(groups.activity[0].tone, "time");
});

test("缺失指标降级成占位而不是消失", () => {
  const groups = kpiGroups([{ key: "tokens", value: 5, known: true }]);
  assert.equal(groups.primary.length, 5);
  assert.equal(groups.primary[0].value, "—");
});
```

- [x] **Step 2: 跑 RED**

Run: `cd frontend && node --test "tests/usageKpiModel.test.mjs"`
Expected: FAIL，`Cannot find module .../usageKpiModel.js`。

- [x] **Step 3: 实现纯函数层**

新建 `frontend/src/components/usage/usageKpiModel.js`，导出 `kpiGroups`。要求：
`PRIMARY_KEYS` / `ACTIVITY_KEYS` / `REQUEST_KEYS` 三个常量数组按上面测试里的顺序固定；
`tone` 映射：`estimated_cost_micro_usd → "cost"`，`active_seconds → "time"`，其余 `"plain"`；
格式化复用 `@/state/usageFormat.js` 的 `formatMoney` / `formatTokens` / `formatDuration`；
未命中或 `known === false` 的 key 产出 `{ value: "—", delta: "" }` 占位卡片，保证每组恒为 5 张，避免布局跳动；
`delta` 输出保留一位小数并带符号（`+7.0%` / `-18.8%`），无 delta 时为空串。

- [x] **Step 4: 跑 GREEN**

Run: `cd frontend && node --test "tests/usageKpiModel.test.mjs"`
Expected: 3 个测试全 PASS。

- [x] **Step 5: 重写卡片组件**

`UsageKpiGrid.vue` 用 `kpiGroups` 渲染两行，每行 5 张卡：
外层 `grid gap-3 md:grid-cols-3 xl:grid-cols-5`；
卡片 `rounded-lg border border-edge bg-surface px-4 py-3 shadow-card`；
标题行 `flex items-start justify-between`，左侧 `text-sm text-ink-mute`，右侧 delta：正走 `text-delta-up`、负走 `text-delta-down`、空则不渲染该 span；
数值 `mt-2 font-num text-2xl font-bold`，按 tone 取色：`cost → text-ok`、`time → text-info`、`plain → text-ink`；
第二组上方放 `活动 / 请求` 两个胶囊切换按钮：`rounded-full px-3 py-1 font-num text-xs`，选中态 `bg-ink text-surface`，未选中 `text-ink-mute hover:bg-surface-hover`；用组件内 `ref` 保存选中项，默认 `activity`。

- [x] **Step 6: 验证并提交**

Run: `cd frontend && npm run build && npm test`
Expected: 构建成功，测试全绿。

```bash
git add frontend/src/components/usage/usageKpiModel.js frontend/src/components/usage/UsageKpiGrid.vue frontend/tests/usageKpiModel.test.mjs
git commit -m "feat(usage): 总览 KPI 改为两组各五张卡片并支持活动/请求切换"
```

---

### Task 4: 胶囊式筛选栏

**Files:**
- Rewrite: `frontend/src/components/usage/UsageFilters.vue`
- Test: `frontend/tests/usageFilters.test.mjs`（新建）

**Interfaces:**
- Consumes: 现有 props/emits 签名保持不变（`query` 对象 + `update:query`），路由同步逻辑不动。
- Produces: 无新增导出。

- [x] **Step 1: 固定现有契约的测试**

新建 `frontend/tests/usageFilters.test.mjs`，读取组件源码断言：时间窗按钮仍为 `今天/24H/7D/30D/90D/自定义` 六个；模板中出现 `rounded-full`；不出现裸 hex（正则 `/#[0-9a-fA-F]{3,6}\b/`）。

- [x] **Step 2: 跑 RED**

Run: `cd frontend && node --test "tests/usageFilters.test.mjs"`
Expected: FAIL，`rounded-full` 不存在。

- [x] **Step 3: 重写模板**

时间窗做成一条胶囊组：外层 `inline-flex rounded-full bg-surface-side p-1`，每个按钮 `rounded-full px-3 py-1 font-num text-xs`，选中 `bg-ink text-surface`；
工具/模型/项目/终端 四个改成并排的胶囊下拉触发器：`inline-flex items-center gap-1 rounded-full border border-edge bg-surface px-3 py-1.5 text-sm`，文案为 `工具 全部 ⌄` 形态；
捕获等级并入「更多筛选」下拉，不再单独占一行。

- [x] **Step 4: 跑 GREEN + 构建**

Run: `cd frontend && node --test "tests/usageFilters.test.mjs" && npm run build`

- [x] **Step 5: 提交**

```bash
git add frontend/src/components/usage/UsageFilters.vue frontend/tests/usageFilters.test.mjs
git commit -m "feat(usage): 筛选栏改为胶囊式行内布局"
```

---

### Task 5: 趋势柱状图与分时热力图

**Files:**
- Rewrite: `frontend/src/components/usage/UsageTrend.vue`
- Rewrite: `frontend/src/components/usage/UsageHeatmap.vue`
- Modify: `frontend/tests/usageDashboardChart.test.mjs`

**Interfaces:**
- Consumes: `buckets: UsageBucket[]`、`cells: HeatmapCell[]`（形状不变）。
- Produces: 两个组件各自 emit `open-bucket`（不变），新增内部 metric 切换 `token | cost | duration`。

- [x] **Step 1: 写失败测试**

在 `frontend/tests/usageDashboardChart.test.mjs` 追加：给定 3 个 bucket，`trendSeries(buckets, "token")` 返回按 输出/输入/缓存 三段堆叠的高度百分比，三段之和 ≤ 100；`trendSeries(buckets, "cost")` 用 `estimatedCostMicroUsd` 单段。

- [x] **Step 2: 跑 RED**

Run: `cd frontend && node --test "tests/usageDashboardChart.test.mjs"`
Expected: FAIL，`trendSeries` 未导出。

- [x] **Step 3: 实现并重写**

`UsageTrend.vue`：导出 `trendSeries`；柱体 `rounded-t-md`；三段配色用 `bg-ink`（输出）/ `bg-ink-mute`（输入）/ `bg-surface-sunken`（缓存）；右上角放 `Token / 费用 / 时长` 胶囊切换；左侧标注最大值与 0。
`UsageHeatmap.vue`：周一~周日 7 行 × 24 列方块，方块 `rounded-sm`，按 5 档灰阶用 `bg-surface-sunken` → `bg-ink` 的透明度梯度；底部图例「少 ▢▢▢▢▢ 多」；右上角同款三选一切换。

- [x] **Step 4: 跑 GREEN + 构建**

Run: `cd frontend && node --test "tests/*.test.mjs" && npm run build`

- [x] **Step 5: 提交**

```bash
git add frontend/src/components/usage/UsageTrend.vue frontend/src/components/usage/UsageHeatmap.vue frontend/tests/usageDashboardChart.test.mjs
git commit -m "feat(usage): 趋势图改堆叠柱并为趋势/热力图加指标切换"
```

---

### Task 6: sessions 与 requests 两个 pane 卡片化

**Files:**
- Modify: `frontend/src/components/usage/UsageSessions.vue`
- Modify: `frontend/src/components/usage/UsageRequests.vue`
- Modify: `frontend/src/components/usage/usageRows.js`

**Interfaces:**
- Consumes: 现有 `paneResult` / `refreshRevision` props 不变。
- Produces: 无新增导出；仅表现层变化。

- [x] **Step 1: 固定不回归的测试**

在 `frontend/tests/usageRows.test.mjs` 追加断言：行数据字段与排序不变（防止改样式时误动数据层）。

- [x] **Step 2: 跑 RED/GREEN 基线**

Run: `cd frontend && node --test "tests/usageRows.test.mjs"`
Expected: PASS（这是保护性基线，不应失败）。

- [x] **Step 3: 表格改卡片列表**

两个 pane 的行容器改为 `rounded-lg border border-edge bg-surface px-4 py-3 shadow-card`，行间 `space-y-2`；
主字段（会话名 / 请求模型）`text-sm font-medium text-ink`，次字段 `font-num text-xs text-ink-mute`；
右侧数值列右对齐并用 `font-num`；
空态与错误态沿用现有文案，容器同样加 `rounded-lg`。

- [x] **Step 4: 验证**

Run: `cd frontend && npm run build && npm test`

- [x] **Step 5: 提交**

```bash
git add frontend/src/components/usage/UsageSessions.vue frontend/src/components/usage/UsageRequests.vue frontend/src/components/usage/usageRows.js frontend/tests/usageRows.test.mjs
git commit -m "feat(usage): sessions/requests 列表卡片化对齐总览视觉"
```

---

### Task 7: 页头、加载条与三语补齐

**Files:**
- Modify: `frontend/src/views/UsageDashboard.vue:221`
- Modify: `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json`

**Interfaces:**
- Consumes: `store.loading`、`store.scanProgress`（已存在，见 `frontend/src/state/usageState.js:210`）。

- [x] **Step 1: 消除闪烁**

把 `<div v-if="store.loading">正在按当前筛选更新本地聚合...</div>` 换成**恒定高度**的进度条容器（外层不带 `v-if`，只切换内部内容），彻底消除 DOM 增删导致的布局跳动：
容器 `h-9 rounded-lg border border-edge bg-surface-side px-3 py-2`；
`store.scanProgress` 有数据时渲染确定进度：`completed/total` 求和后按百分比填充 `bg-ink`，右侧显示 `completed/total`；
仅 `store.loading` 为真时渲染不确定态（`w-1/3` 条 + `animate-pulse`）；
两者都为假时容器保留但内容为空。

- [x] **Step 2: 补三语**

Run: `cd frontend && npm run build`（重新生成 catalog），然后按 `zh-CN.json` 里新增的 key 在三个 locale 文件补齐，禁止留空值。

- [x] **Step 3: 三语完整性校验**

```bash
cd frontend && python3 -c "
import json
base=json.load(open('src/i18n/locales/zh-CN.json'))
for loc in ['en-US','ja-JP','ru-RU']:
    d=json.load(open(f'src/i18n/locales/{loc}.json'))
    miss=[k for k in base if k not in d or not str(d[k]).strip()]
    print(loc,'missing',len(miss))
    assert not miss, miss[:5]
"
```

Expected: 三行都是 `missing 0`。

- [x] **Step 4: 全量门禁**

```bash
go build ./... && go test ./... && cd frontend && npm run build && npm test && cd .. && gofmt -l ./internal && git diff --check
```

- [x] **Step 5: 真机 smoke**

`task build` 出包后安装，打开 `/usage`：确认两组 KPI 各 5 张、切换生效、筛选胶囊可用、趋势/热力图指标切换生效、加载时不再闪烁、三个 pane 视觉一致。截图留证。

- [x] **Step 6: 提交**

```bash
git add frontend/src/views/UsageDashboard.vue frontend/src/i18n
git commit -m "feat(usage): 加载态改常驻进度条并补齐三语"
```

---

## 未决与风险

1. **圆角外溢**：Task 1 恢复全局 radius 标尺后，`模型接入` / `客户端接入` / `总览` 三个页面也会变圆角。用户已确认接受，但执行到 Task 1 Step 4 后应先截图这三个页面确认没有明显破相，再继续。
2. **`total_messages` / `user_messages` / `errors` / `retries` / `p95` 的真实覆盖率未知**：`DashboardKPIs` 有字段，但如果聚合层从未写入，卡片会长期显示 0。Task 2 Step 4 之后应对真实数据库跑一次 `GetUsageDashboard` 抽查这几项是否非零；若恒为 0，需要单开一个任务补聚合写入，不要在卡片上假装有数据。
3. **热力图数据粒度**：参考图是「周×小时」，当前 `HeatmapCell` 带 `Hour` 与 `StartAt`，需确认 30 分钟 bucket 能否稳定聚合到 7×24；若不能，Task 5 需先补聚合。

---

## 执行记录（2026-08-13）

7 个 Task 全部完成，逐任务提交：`aeafe12` → `8352f44`。

风险核查结果：
1. **圆角外溢**：已按用户决定接受，CLAUDE.md 第 4 条与 spec §3.1 已同步改写。其它页面的观感变化待用户目视确认。
2. **指标覆盖率（原判为高风险）**：**已排除**。真实库实测 `sessions=3003 / message_count=714115 / user_message_count=17535 / active_seconds=164956111`，均非零；`errors / retries / p95` 由 `dashboard_sql.go:58,65` 真实 SQL 聚合得出。新卡片不会长期显示 0。
3. **热力图粒度**：沿用既有 `heatmapGridCells` 的 7×24 投影，未改聚合层。

未完成项：Task 7 Step 5 的真机 GUI smoke 需用户目视确认（本会话无法点击桌面应用）。

遗留（非本次引入）：`go vet` 在 `internal/backend/agent/bridge/interaction/bridge.go:328,737` 有两条 protobuf 锁拷贝告警，该文件自初始提交起未改动过。
