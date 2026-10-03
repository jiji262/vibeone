# 定位改版前端落地 Implementation Plan

> **For agentic workers:** 本计划由主代理用 Workflow 编排执行(并行构建 → 集成 → 验证 → 独立审查)。每个构建任务只允许改自己「Files」里列出的文件。Steps 用 checkbox(`- [ ]`)跟踪。

**Goal:** 把 PM 审计定稿的首屏定位、文案、信息架构与新线稿插画落到 Vue 前端:激活页讲三个编程工具,指南按工具分路,中继页接住上手清单,客户端页去掉与代码不符的承诺。

**Architecture:** 新增零依赖的 `state/onboarding.js`(三条接入路径的步骤、改动清单与完成判定,可 `node --test`)和一个展示组件 `components/onboarding/ToolPathSteps.vue`,指南页与中继页共用;其余是逐页的模板与文案修改。所有文案只写**今天代码成立的事**,依赖后端修复(C1–C6)的句子一律不上线。

**Tech Stack:** Vue 3 `<script setup>` + Tailwind(token 映射到 CSS 变量)+ static-i18n-plugin(中文源串哈希为 id)+ node:test。

**Spec:** `docs/research/2026-09-30-pm-positioning-copy-visual-audit.md`(下称「报告」,条目编号如 A1、G3、W6、T1 均指报告里的行);视觉参考 `docs/research/mockups/{activation,guide,relay-onboarding}.html`(本地服务 `http://127.0.0.1:8765/`)。

## Global Constraints

- 以工作区当前代码为准;工作区在 `main` 上有约 500 处未提交改动,**不开 worktree、不提交、不动 git 暂存区**,不 `git stash`/`checkout`/`reset`。
- 任何产物不出现「z-switch」。
- CLAUDE.md「界面系统」全部适用:radius 0(禁止 `rounded-[Npx]` 任意值)、零阴影(已有 border 不叠 `shadow-card`)、禁渐变、彩底近黑字(`text-accent-on` 等)、一色一义、模板禁裸 hex、字体只用 Source Sans 3 + IBM Plex Mono(`font-num`)。
- 不出现 Claude / OpenAI / Cursor 等第三方品牌 logo;工具只写名字,图标用中性线性图标(`icon-[mdi--…]`)。
- 新增文案一律不用 `text-ink-3`(只留给占位符与轴标),用 `text-ink-2`。
- 术语按报告 §6:渠道(每页首次出现写「渠道（Provider）」)、本机中继、本机根证书、接入(总称)/ 接管(只在 Claude Code、Codex 语境)、编程工具(界面不说「客户端」)、本机(不说「本地」)、数据目录、激活码。
- H1/H2 等整句必须是**单个 i18n 单元**:不用 `<br />` 拆句,不用 span 包「Claude Code」;需要不换行时用 U+00A0。
- 模板里夹插值的句子要写成**单个模板字面量**(见 `Relay.vue` 的 `connectedText` 注释),避免被拆成碎片。
- **构建期不许跑 `npm run build`(带 --scan 会改写 locale 与 catalog)**;自检用 `cd frontend && npx vite build --outDir /tmp/vb-<任务名> --emptyOutDir` 与 `node --test tests/<相关>.test.mjs`。翻译与 catalog 重建在集成阶段统一做。
- **不上线的句子(依赖后端修复)**:信任条(A10,依赖 C1)、「移除证书并还原改动」入口(A15/C4)、「服务在激活后自动启动。只用 Claude Code / Codex 的话，不需要安装证书。」(C2)、能力卡 3 的「不接管也能看」(C1)、RESTART_NOTICE 的占位账号说明(依赖占位邮箱改域名)、支持/购买入口(§10 决策 2)。
- 插画(已放入 `frontend/src/assets/illustrations/`,灰度 + alpha 透明 PNG,一律加 `class="atr-art"`,按下列**显示宽度**使用,线宽才是约 1.5px):
  | 文件 | 内容 | 显示宽度 |
  |---|---|---|
  | `relay-tools.png`(1200×343) | 三个工具 → 本机中继(挂表盘)→ 三种容器(渠道) | 400–560px |
  | `key-stays-local.png`(400×300) | 本机抽屉里的钥匙;授权服务器不连钥匙 | 200px |
  | `config-backup.png`(320×240) | 配置文件 + 备份副本 | 160px |
  | `quit-reopen.png`(240×240) | 编辑器窗口 + 回旋箭头 + 电源键帽 | 120px |
  | `pick-model.png`(240×320) | 直角下拉列表中一行被勾选 | 120px |
  | `models.png`(旧) | 形状插板 | ≥200px |
  | `step2.png`(旧) | 按下发信号的按钮 | 160px |
  `hero.png`、`nopatch.png`、`own-key.png`、`how.png`、`step1.png`、`step3.png` 保留文件不删。N2(证书)依赖 C4,不上线。

---

## File Structure

| 文件 | 责任 | 任务 |
|---|---|---|
| `frontend/src/state/onboarding.js`(新) | 三条接入路径的步骤、「会改动什么」、完成判定、清单偏好读写;零依赖 | T1 |
| `frontend/src/components/onboarding/ToolPathSteps.vue`(新) | 渲染某个工具的步骤(✓/○、去做按钮、可选配图),full / compact 两种变体 | T1 |
| `frontend/tests/onboarding.test.mjs`(新) | onboarding.js 单测 | T1 |
| `frontend/src/views/Activation.vue`、`components/ui/Button.vue`、`design_theme_v2/build_palette.py`、`frontend/src/style/global.css`(仅 token 块) | 激活页 + 禁用态 + 输入框 field token | T2 |
| `frontend/src/views/Guide.vue`、`components/guide/*`(新) | 指南页 | T3 |
| `frontend/src/views/Relay.vue`、`layouts/MainLayout.vue`、`state/uiClients.js`、`tests/uiClients.test.mjs`、`tests/relayStatus.test.mjs`、`components/onboarding/StartChecklist.vue`(新) | 中继页清单与文案、侧栏 | T4 |
| `components/clients/**`、`components/cursor/**`、`views/CursorClient.vue`、`views/TakeoverClient.vue` | 客户端页 P0/P1 文案、Codex Beta、中性图标 | T5 |
| `views/Models.vue`、`components/providers/**`、`views/Settings.vue`、`views/UsageLocal.vue`、`components/usage/**`、`state/usageLocalModel.js` | 模型/设置/用量页文案与色义 | T6 |
| `/private/tmp/atrium-preview/**` | 脱离 Wails 的预览 harness(不进仓库) | T7 |
| `frontend/src/i18n/locales/*.json`、`generated/catalog.json`、`frontend/tests/onboardingCopy.test.mjs`、`README.md`、`internal/app/tray_clients.go`、`internal/license/manager.go` | 集成:翻译、钉文案测试、README、Go 侧两处文案 | I1–I4 |

---

### Task 1: 接入路径数据与步骤组件

**Files:**
- Create: `frontend/src/state/onboarding.js`
- Create: `frontend/src/components/onboarding/ToolPathSteps.vue`
- Test: `frontend/tests/onboarding.test.mjs`

**Interfaces:**
- Produces(T3、T4 依赖,名字与形状必须一致):
  ```js
  export const ONBOARDING_TOOLS = ["cursor", "claude-code", "codex"]; // 与 UI_CLIENT_CURSOR / CLIENT_IDS 同值
  export const TOOL_PROTOCOL = { cursor: "any", "claude-code": "anthropic", codex: "openai" };
  // snapshot: { providers: [{type, credentialSource, models:[{enabled}]}], serviceRunning: bool,
  //             routingMode: "local"|"upstream", caState: string, clients: {[id]: {enabled: bool}}, cursorConfirmed: bool }
  export function matchingProviderCount(toolID, providers) // number:有启用模型且协议匹配的渠道数(cursor 两种都算)
  export function toolSteps(toolID, { isWindows }) // [{ key, title, body, action?: { label, to } }]
  export function toolChanges(toolID, { isWindows }) // [{ title, body }]  「会改动什么」
  export function stepStatus(toolID, snapshot) // { [stepKey]: "done" | "todo" }
  export function toolConnected(toolID, snapshot) // bool:cursor = 服务运行 && routingMode!=="upstream" && caState in {ok,needs_attention} && cursorConfirmed;CLI = clients[id].enabled && 服务运行
  // 清单偏好(只存前端 localStorage,不进 config.yaml;storage 由调用方注入,保持零依赖)
  export const CHECKLIST_STORAGE_KEY = "vibeone.startChecklist"; // JSON:{ tool, collapsed, cursorConfirmed }
  export function readChecklistPrefs(storage) // → { tool: "cursor"|"claude-code"|"codex"|"", collapsed: bool, cursorConfirmed: bool };坏数据回落默认
  export function writeChecklistPrefs(storage, prefs)
  export function checklistVisible(snapshot) // 没有任何有启用模型的渠道,或没有任何工具 toolConnected → true
  ```
- ToolPathSteps.vue props:`tool: String`、`snapshot: Object`、`variant: "full" | "compact"`(默认 full;full 显示配图与正文,compact 只显示标题 + 一行说明 + 按钮)、`isWindows: Boolean`。无 emit;按钮用 `router.push(step.action.to)`。

步骤内容(文案即规格,照抄;`{…}` 为按平台分支):

- **cursor**
  1. `provider` 添加一个渠道 —— 在「模型」页填 Base URL 和 Key，拉回模型列表。OpenAI 兼容和 Anthropic 协议的渠道，Cursor 都能用。action:「添加渠道」→ `/models?edit=-1`(已有匹配渠道时 label 为「查看渠道」→ `/models`)。done:`matchingProviderCount>0`。
  2. `cert` 安装本机根证书 —— 在 Cursor 页安装一张系统信任的本机根证书，安装时需要管理员授权。{Windows:Windows 上这一步还是 Beta。} 停止服务不会移除它，要移除请到 Cursor 页。action:「去安装」→ `/clients/cursor`。done:`caState` 为 `ok` 或 `needs_attention`。
  3. `restart` 完全退出并重开 Cursor —— Cursor 只在启动时读取代理和证书。{mac:按 ⌘Q 退出，再重新打开；只关窗口不算。}{win:关掉 Cursor 的全部窗口，再重新打开。} 配图 `quit-reopen.png`。done:无法探测,恒 `todo`,直到 `cursorConfirmed`。
  4. `pick` 在模型下拉里选你的模型，发一条消息 —— 在 Cursor 的模型下拉里选你在 VibeOne 启用的模型，发一条消息确认能用。配图 `pick-model.png`。done:`cursorConfirmed`(前端 localStorage 记录的用户手动确认;**不自动打勾**,首条请求信号未上线)。
- **claude-code**
  1. `provider` 添加一个 Anthropic 协议的渠道 —— Claude Code 只用 Anthropic 协议渠道。官方 API、AiHubMix、New API 等中转站或自建网关都可以。action:「添加渠道」→ `/models?edit=-1`。done:`matchingProviderCount("claude-code")>0`。
  2. `apply` 核对档位，开始接管 —— 在 Claude Code 页确认 Haiku / Sonnet / Opus / Fable 四个档位各发往哪个模型，然后点「开始接管」。action:「去设置」→ `/clients/claude-code`。done:`clients["claude-code"].enabled`。
  3. `terminal` 新开一个终端会话 —— 已经开着的 Claude Code 会话还在用旧配置，新开一个终端会话后生效。以后可以在托盘菜单里直接换渠道。done:同 2。
- **codex**(页签标签「Codex」+ Beta 徽标)
  1. `provider` 添加一个 OpenAI 兼容的渠道 —— Codex 只用 OpenAI 兼容渠道。action/done 同上(协议 openai)。
  2. `apply` 开始接管 —— 在 Codex 页点「开始接管」。action:「去设置」→ `/clients/codex`。done:`clients.codex.enabled`。
  3. `terminal` 新开一个终端会话 —— 已经开着的 Codex 会话还在用旧配置，新开一个终端会话后生效。done:同 2。

「会改动什么」(toolChanges,C 系列修复前的如实版):
- **cursor**:①本机根证书 —— {mac:写入 macOS 的管理员信任设置。}{win:写入 Windows 的本机根证书存储，影响这台电脑的所有用户。} 系统信任，安装时需要管理员授权。②Cursor 设置里的 5 个代理项 —— 写入时会覆盖你原来的值；停止服务时会删除这 5 项，包括你原来自己设置的值。③Cursor 的登录缓存 —— 中继期间 Cursor 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Cursor 的付费权益；停止服务后恢复原来的登录。④(仅 mac)用户级环境变量 NODE_EXTRA_CA_CERTS —— 这次登录会话里的 Node 应用都会读到它。末尾一行:不改 Cursor 的程序文件，也不装插件。停止服务不会移除证书。
- **claude-code**:~/.claude/settings.json —— 接管会改写这个文件，把 Claude Code 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，它会整份恢复成第一次接管前的版本，这之后你对它做的修改都会被覆盖。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。配图 `config-backup.png`。
- **codex**:①~/.codex/config.toml —— 接管期间被换成一份最小配置，你的 MCP 服务器、profiles、审批与沙箱策略、项目信任设置暂时不生效。②~/.codex/auth.json —— 接管期间被换成占位 key，ChatGPT 登录暂时从 Codex 里消失。恢复语义同 Claude Code(整份恢复成第一次接管前的版本)。配图 `config-backup.png`。

- [ ] **Step 1: 写失败测试** `frontend/tests/onboarding.test.mjs`(import 顺序固定:`node:test` → `node:assert/strict` → `./wailsSetup.mjs` → 业务模块):

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import {
  ONBOARDING_TOOLS, matchingProviderCount, toolSteps, toolChanges, stepStatus, toolConnected,
  CHECKLIST_STORAGE_KEY, readChecklistPrefs, writeChecklistPrefs, checklistVisible,
} from "../src/state/onboarding.js";

const anth = { type: "anthropic", credentialSource: "", models: [{ enabled: true }] };
const oai = { type: "openai", credentialSource: "", models: [{ enabled: true }] };
const off = { type: "openai", credentialSource: "", models: [{ enabled: false }] };
const base = { providers: [], serviceRunning: true, routingMode: "local", caState: "untrusted", clients: {}, cursorConfirmed: false };

test("三条路径与 UI 客户端 id 一致", () => {
  assert.deepEqual(ONBOARDING_TOOLS, ["cursor", "claude-code", "codex"]);
});

test("按协议数匹配渠道,没有启用模型的不算", () => {
  assert.equal(matchingProviderCount("cursor", [anth, oai, off]), 2);
  assert.equal(matchingProviderCount("claude-code", [anth, oai]), 1);
  assert.equal(matchingProviderCount("codex", [anth, off]), 0);
});

test("Cursor 步骤含装证书与完全重开,按平台分句", () => {
  const mac = toolSteps("cursor", { isWindows: false });
  const win = toolSteps("cursor", { isWindows: true });
  assert.deepEqual(mac.map((s) => s.key), ["provider", "cert", "restart", "pick"]);
  assert.ok(mac.find((s) => s.key === "cert").title.includes("安装本机根证书"));
  assert.ok(mac.find((s) => s.key === "restart").title.includes("完全退出并重开 Cursor"));
  assert.ok(mac.find((s) => s.key === "restart").body.includes("⌘Q"));
  assert.ok(!win.find((s) => s.key === "restart").body.includes("⌘Q"));
});

test("Cursor 最后一步只认用户手动确认,不因证书已装自动打勾", () => {
  const s = stepStatus("cursor", { ...base, providers: [oai], caState: "ok" });
  assert.equal(s.provider, "done");
  assert.equal(s.cert, "done");
  assert.equal(s.pick, "todo");
  assert.equal(toolConnected("cursor", { ...base, providers: [oai], caState: "ok" }), false);
  assert.equal(toolConnected("cursor", { ...base, providers: [oai], caState: "ok", cursorConfirmed: true }), true);
  assert.equal(toolConnected("cursor", { ...base, caState: "ok", cursorConfirmed: true, routingMode: "upstream" }), false);
});

test("CLI 接入以接管开关 + 服务运行为准", () => {
  const snap = { ...base, providers: [anth], clients: { "claude-code": { enabled: true } } };
  assert.equal(stepStatus("claude-code", snap).apply, "done");
  assert.equal(toolConnected("claude-code", snap), true);
  assert.equal(toolConnected("claude-code", { ...snap, serviceRunning: false }), false);
  assert.equal(toolConnected("codex", snap), false);
});

test("改动清单如实披露整份恢复与 Codex 失效项", () => {
  const cc = toolChanges("claude-code", { isWindows: false }).map((c) => c.body).join("");
  assert.ok(cc.includes("第一次接管前"));
  const cx = toolChanges("codex", { isWindows: false }).map((c) => c.body).join("");
  assert.ok(cx.includes("MCP") && cx.includes("ChatGPT 登录"));
  const cu = toolChanges("cursor", { isWindows: false }).map((c) => c.title + c.body).join("");
  assert.ok(cu.includes("NODE_EXTRA_CA_CERTS"));
  assert.ok(!toolChanges("cursor", { isWindows: true }).map((c) => c.title).join("").includes("NODE_EXTRA_CA_CERTS"));
  assert.ok(!cu.includes("一键还原"));
});

function memStorage() { const m = new Map(); return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, String(v)) }; }

test("清单偏好读写往返,坏数据回落默认", () => {
  const s = memStorage();
  assert.deepEqual(readChecklistPrefs(s), { tool: "", collapsed: false, cursorConfirmed: false });
  writeChecklistPrefs(s, { tool: "codex", collapsed: true, cursorConfirmed: true });
  assert.deepEqual(readChecklistPrefs(s), { tool: "codex", collapsed: true, cursorConfirmed: true });
  s.setItem(CHECKLIST_STORAGE_KEY, "{oops");
  assert.deepEqual(readChecklistPrefs(s), { tool: "", collapsed: false, cursorConfirmed: false });
  s.setItem(CHECKLIST_STORAGE_KEY, JSON.stringify({ tool: "vim" }));
  assert.equal(readChecklistPrefs(s).tool, "");
});

test("没有渠道或没有任何工具接通时显示清单", () => {
  assert.equal(checklistVisible(base), true);
  assert.equal(checklistVisible({ ...base, providers: [oai] }), true);
  assert.equal(checklistVisible({ ...base, providers: [oai], clients: { codex: { enabled: true } } }), false);
});
```

- [ ] **Step 2: 跑测试确认失败** —— `cd frontend && node --test tests/onboarding.test.mjs`,预期 `Cannot find module '../src/state/onboarding.js'`。
- [ ] **Step 3: 实现 `state/onboarding.js`**(零依赖:不 import vue / appState / wails;只可 import `./clientBindings.js` 与 `./uiClients.js` 的常量),文案照上表。
- [ ] **Step 4: 跑测试确认通过**。
- [ ] **Step 5: 实现 `ToolPathSteps.vue`**:编号只用于真顺序步骤(1/2/3,done 时编号格换成 ✓,边框 accent;todo 为 hairline 方格);full 变体右侧/下方放配图(`quit-reopen` 120px、`pick-model` 120px),compact 变体不放图;按钮用 `Button` secondary sm。整块无阴影,行间 1px `border-hairline`。
- [ ] **Step 6: 自检** —— `npx vite build --outDir /tmp/vb-t1 --emptyOutDir` 通过。

### Task 2: 激活页

**Files:**
- Modify: `frontend/src/views/Activation.vue`
- Modify: `frontend/src/components/ui/Button.vue`(禁用态全局同步,A8)
- Modify: `design_theme_v2/build_palette.py`、`frontend/src/style/global.css`(**只**替换 `field` 相关 token,见 Step 5)

**Interfaces:** Consumes `appState`(`licenseState`、`licenseExpired`、`licenseMaskedKey`、`licenseError`、`providers`、`clients`、`cursorCAState`)、`refreshLicense`、`activateLicense`、`releaseLicenseDevice`、`startService`、`isWindows`(`@/utils/isWindows`)、`showModal`(`@/composables/useModal`)。

- [ ] **Step 1: 首屏(A1、A2、A7、A8、A12–A14、A16)** —— 照报告 §4.1 与 mockup `activation.html`:
  - H1(单 i18n 单元):`用你自己的 Key，接入 Cursor、Claude Code 和 Codex`(「Claude Code」中间 U+00A0);窄窗(<1024,用 `lg:` 断点反推)单栏、H1 30px。
  - 副标题:`渠道（Provider）和模型在一处管理，按协议分给各个工具。Key 只存在这台电脑上，模型请求从这里直接发往你选的渠道。`
  - 输入框 `w-full max-w-[440px]`,下方格式提示:`激活码在购买凭据里，形如 VBON-XXXX-XXXX-XXXX-XXXX；可以直接粘贴，大小写和短横线都不影响。`
  - 主按钮保留原生 48px/16px;禁用态 `disabled:bg-track disabled:text-ink-2`(去掉 `disabled:opacity-50`);按钮下方 `canSubmit` 为假且未 busy 时显示 `输入完整的激活码后可以点击。`(ink-2)。
  - 右栏:`relay-tools.png` 置顶(显示高约 150px,宽度撑满到 ≤560),alt `三个编程工具经本机中继连到多个渠道的示意图`;图下图注一行(font-num 11.5px,ink-2):`Cursor · Claude Code · Codex → 本机中继 → 你的渠道`(单模板字面量);再下标签 `激活后可以做的三件事`(ink-2);**一张卡**三行、行间 1px hairline、每行 20px 线性图标(ink-2):
    1. 接入 Cursor —— {mac:在 Cursor 页安装一张系统信任的本机根证书（需要管理员授权），再按 ⌘Q 完全退出并重开 Cursor，模型下拉里就是你自己的模型。}{win:在 Cursor 页安装一张系统信任的本机根证书（需要管理员授权），再关掉 Cursor 的全部窗口重新打开，模型下拉里就是你自己的模型。}
    2. 接入 Claude Code 与 Codex —— 选一个协议匹配的渠道，VibeOne 改写它们的配置，指向本机中继。之后在托盘菜单里就能换渠道。
    3. 看清本机用量 —— 扫描 Claude Code、Codex 在这台电脑上的历史记录，按模型和项目估算 token 与费用。Cursor 的用量在 Cursor 页单独统计。
  - 底栏 ink-2。不放信任条、不放「移除证书」、不放支持/购买入口(Global Constraints)。
- [ ] **Step 2: 状态框(A4、A5、A6、D1、D2)** —— 框统一 `border border-{tone}-edge bg-{tone}-surface`(到期、blocked 用 danger;需联网用 warn;若 warn 缺 `-edge`/`-surface` token,用 `border-warn/40 bg-warn-tint` 并在代码注释说明):
  - 到期:标题 `授权已到期`;正文 `续期后点「我已续期，立即校验」即可恢复，不用重新输入激活码；你的渠道和接管设置都还在。`;主按钮 `我已续期，立即校验`(调 `handleRetryOnline`);次按钮 `如何续期` → `showModal`,内容 `续期请联系你购买激活码的渠道。续期完成后回到这里，点「我已续期，立即校验」。`;**不再调用** `openLicenseRenewalPage`(续期页未上线,`internal/license/keys.go:18-19`)。输入框折叠为文字链 `使用新的激活码`。
  - 需联网:标题 `联网校验一次即可继续`;正文 `当前激活码 {打码} 仍在本机。`(单模板字面量);唯一主按钮 `立即校验`;激活按钮在此态降为 secondary,输入框折叠为 `改用其他激活码`。
  - blocked:标题 `这台电脑上的授权信息无法校验`;正文 `重新输入原激活码即可恢复，你的渠道和接管设置都还在。重新激活可能会占用一个设备名额，旧的记录可以在下方列表里解绑。`;`appState.licenseError` 非空时,正文下一行小字(ink-2,12.5px)显示它;激活按钮文字 `重新激活`。
  - 设备超限列表保留;标题 `已绑定设备`、说明 `解绑其中一台即可在本机继续激活。`;解绑按钮文案 `解绑`。
- [ ] **Step 3: 回访右栏(A3)** —— 仅在到期 / 需联网 / blocked 三态显示,替换「三件事」卡:标签 `你的配置都还在`;内容 `{n} 个渠道 · {m} 个启用模型`(单模板);Claude Code / Codex 各一行 `{工具名} 接管开关：开 / 关`(读 `appState.clients[id].enabled`,`serviceRunning` 为假且开关为开时附 `（服务已停，配置已临时恢复）`);Cursor 行仅当 `cursorCAState==="ok"` 时显示 `Cursor 本机根证书：已安装`。脚注只有在你**核实了** `internal/client/lifecycle_start.go` 启动时会按开关重新接管后才写:`恢复授权后服务自动启动，按原来的开关重新接管。`,否则不写。
- [ ] **Step 4: Button.vue** —— 禁用态从 opacity 改为 `bg-track text-ink-2`(所有 variant 统一),保持尺寸不变。
- [ ] **Step 5: 输入框 field token** —— 读 `design_theme_v2/build_palette.py` 与 `emit_css.py`,只调整 `field` 基色使日光 / 夜幕下 field 对 canvas 的区分度明显提高(目标:输入框在画布上一眼可见;不要求 3:1,但须优于现状 1.07:1 / 1.01:1,报告 §4.3 全局视觉组件第 1 行);跑 `python3 emit_css.py`,把输出替换进 `global.css` 的 token 块。**跑前跑后 diff token 块,除 field(及脚本从 field 推导出的变量)外任何值变化都要回退**;在交付说明里贴出变化前后的值。
- [ ] **Step 6: 自检** —— `npx vite build --outDir /tmp/vb-t2 --emptyOutDir`;`node --test tests/theme.test.mjs`。

### Task 3: 指南页

**Files:**
- Modify: `frontend/src/views/Guide.vue`
- Create(可选,若 Guide.vue 超 300 行则拆):`frontend/src/components/guide/NetworkList.vue`、`GuideFooter.vue`

**Interfaces:** Consumes T1 的 `ToolPathSteps.vue`、`toolChanges`、`ONBOARDING_TOOLS`;`SegmentedControl.vue`(props `modelValue`/`options: [{label,value,badge?}]`/`ariaLabel`);`appState`;`isWindows`。

- [ ] **Step 1: 页头与 hero(G2、G4、G7)** —— 页头 `指南` + 副标 `怎么接入、会改动什么、联网去哪`;hero 左文右图(`relay-tools.png`,宽 360–560 随窗口);kicker `LOCAL RELAY` 保留;H2 单 i18n 单元 `你的渠道，接入 Cursor、Claude Code 和 Codex`;正文 `在「模型」页添加渠道（Provider）。Cursor 通过本机代理和一张本机根证书接入；Claude Code 与 Codex 通过改写各自的配置文件接入，按协议选用渠道。模型请求从这台电脑直接发往你选的渠道，不经过 VibeOne 的服务器。`;CTA:没有渠道时 `添加第一个渠道` → `/models?edit=-1`;有渠道时 `看各工具怎么接` → 滚动到分路区。
- [ ] **Step 2: 分路区(G5)** —— 标题 `接入你的工具`;`SegmentedControl` 三项(Cursor / Claude Code / Codex,Codex 带 `badge: "Beta"`);`?tab=cursor|claude-code|codex` 可深链(读写 route query);每个页签左侧 `ToolPathSteps`(full),右侧 `会改动什么` 清单(`toolChanges`,Claude Code / Codex 配 `config-backup.png` 160px)。snapshot 从 `appState` 组装,`cursorConfirmed` 用 T1 的 `readChecklistPrefs(window.localStorage)`。
- [ ] **Step 3: 三张信任卡(G1、G3、G6、G10、G11)** —— 插画放在 well 凹槽里:
  - 卡 1 `Key 只存在这台电脑上` + `key-stays-local.png`(200px):`API Key 保存在本机 ~/.vibeone/config.yaml（仅本人可读），只随模型请求发给你配置的渠道。VibeOne 的授权服务器负责激活、定期校验和停用授权，不接收 Key，也不接收对话内容。界面还会在本机的 WebView 存储里缓存一份配置。完整去向见下方「联网清单」。`(保留 `~/.vibeone/config.yaml` 字样,`onboardingCopy.test.mjs` 钉着)
  - 卡 2 `不 patch Cursor，改了什么都列在这里`,**不放图**(N2 依赖 C4):`不改 Cursor 的程序文件，也不装插件。接入 Cursor 会改动本机根证书、Cursor 设置里的 5 个代理项、Cursor 的登录缓存{mac:，以及用户级环境变量 NODE_EXTRA_CA_CERTS}。每一项的细节在上方 Cursor 页签的「会改动什么」里。`
  - 卡 3 `按协议接你自己的渠道` + `models.png`(200px):`支持 OpenAI 兼容与 Anthropic 两种协议，官方 API、OpenRouter、中转站、自建网关都能接。Cursor 两种都能用；Claude Code 只用 Anthropic 协议渠道，Codex 只用 OpenAI 兼容渠道。`
  - 所有 alt 用描述句。
- [ ] **Step 4: 联网清单(G8,锚点 `id="network"`)** —— 四列表格 `目的地 / 什么时候 / 发送什么 / 能否关闭`,9 行照报告 §5,但下列行用**现在的如实版**:
  - 18082 行:什么时候 `用量统计开启时（目前默认开启），Claude Code / Codex 自己往这里发`;发送什么 `用量指标与工具细节，不出本机。为此 VibeOne 会在它们的配置里写入导出设置。`;能否关闭 `目前界面上还没有开关`。
  - 授权服务器行:发送什么 `激活码或授权凭据、设备标识、设备名、应用版本；服务器能看到你的 IP。服务器可以下发公告、要求升级、停用授权。`;能否关闭 `不能（这是授权制的前提）`。
  - 百度 / DuckDuckGo 行:能否关闭 `目前不能`。
  - 表上方一句:`下面列出 VibeOne 会联网的场景。`(不写「只在 N 种情况下」)。
- [ ] **Step 5: 能力三格(G12)** —— `用量`(→ `/usage`)/ `模型测速`(→ `/models`)/ `托盘换渠道`(不可点,说明 `Claude Code、Codex 的主渠道可以在托盘菜单里直接切换，下一条请求就生效。`);整格可点的用 `<button>`,只放线性图标。
- [ ] **Step 6: 页脚(G9)** —— `VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。部分代码源自 cursor-byok（MIT，© leookun）。`;若 `frontend/src/data/providerPresets.js` 首行注释确认来源,再追加 `渠道预设数据参考了 EasyAIConfig provider-catalog。`。完全卸载:① 在 Cursor 页移除本机根证书(授权失效时:{mac:先在终端执行 security remove-trusted-cert -d ~/.vibeone/data/ca.crt 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 VibeOne Local Relay CA}(依据 internal/cursor/darwin_cert.go:266 装在 login 钥匙串 + admin 域信任;:187-215 移除时先 remove-trusted-cert -d){win:运行 certlm.msc，在「受信任的根证书颁发机构 › 证书」里删除 VibeOne Local Relay CA}),② 在 Claude Code、Codex 页停用接管,③ 退出 VibeOne,④ 删除数据目录 {mac:~/.vibeone}{win:%USERPROFILE%\.vibeone}。**先核对** `internal/cursor/` 与 `internal/certs/` 里证书的真实 CN 与存储位置,不一致以代码为准。
- [ ] **Step 7: 自检** —— `npx vite build --outDir /tmp/vb-t3 --emptyOutDir`。

### Task 4: 中继页清单、侧栏与状态色

**Files:**
- Modify: `frontend/src/views/Relay.vue`、`frontend/src/layouts/MainLayout.vue`、`frontend/src/state/uiClients.js`
- Create: `frontend/src/components/onboarding/StartChecklist.vue`
- Test: `frontend/tests/uiClients.test.mjs`、`frontend/tests/relayStatus.test.mjs`(改)

**Interfaces:**
- Consumes T1:`ToolPathSteps.vue`(compact)、`toolConnected`、`matchingProviderCount`、`CHECKLIST_STORAGE_KEY`、`readChecklistPrefs`、`writeChecklistPrefs`、`checklistVisible`。

- [ ] **Step 1: `StartChecklist.vue`**(§8.4,mockup `relay-onboarding.html`)—— 标题 `开始使用` + `已完成 {0} / {1}`(单模板);三行:① `添加一个渠道（Provider）`(done 时副文 `已有 {0} 个渠道，共 {1} 个启用模型`)② `选择要接入的工具` + SegmentedControl(选择只存 localStorage,不写 config)③ `接入 {工具}` + `ToolPathSteps` compact;Cursor 的最后一步提供 `我已在 Cursor 里用上了` 文字按钮,点后写 `cursorConfirmed=true`;右上 `收起` / 收起后单行 `开始使用 · 已完成 {0} / {1} · 展开`。全部接通后不渲染。
- [ ] **Step 2: Relay.vue 文案(报告 §4.3 中继页表)** —— `connectedText` 改 `{0} / {1} 个工具已接入`;监听地址行 `Cursor 端口` / `Claude Code · Codex 端口`;`本地服务` → `本机中继`;`上游渠道` → `你的渠道`;模型数改整句模板 `{0} 个启用模型`;证书横幅改 `还没安装本机根证书，你的模型暂时不会出现在 Cursor 里。` + 链接 `去安装`,色调改中性(`bg-well text-ink-2`,不再 warn —— 只用 CLI 的用户不该看到告警);`Cursor 已关闭本地中继，正直连官方上游` → `你已为 Cursor 关闭中继。`;`管理客户端 →` → `管理 Cursor 接入`;副标 `本机中继的开关与连通情况`;服务未启动时主区显示 `step2.png`(160px)+ `本机中继没有运行。点右上角「启动服务」开始转发。`,不另加按钮。清单放在状态卡**上方**。
- [ ] **Step 3: uiClients.js 状态色** —— `cursorStatusTone`:`untrusted` 从 warn 改 idle(needs_attention 仍 warn);`cursorStatusText`:`untrusted` → `未接入`,`已旁路` → `不经过中继`;`relayBadgeStatus`:upstream → `{tone:"warn", text:"Cursor 不经过中继"}`,停止 → 不变,运行中且 Cursor 未装证书 → `{tone:"accent", text:"运行中"}`(不再 warn),其余 `转发中`。先改测试(`uiClients.test.mjs`、`relayStatus.test.mjs`)表达新期望 → 看它们失败 → 改实现 → 通过。
- [ ] **Step 4: MainLayout.vue 侧栏(§4.3 侧栏表)** —— 第一组去掉标题「共用」只留发丝线;第二组标题 `编程工具`;`设置` 上方加 `指南`(`icon-[mdi--book-open-outline]`,42px,与设置同规格,选中态同设置)。BrandMark 不改。
- [ ] **Step 5: 自检** —— `node --test tests/uiClients.test.mjs tests/relayStatus.test.mjs tests/onboarding.test.mjs`;`npx vite build --outDir /tmp/vb-t4 --emptyOutDir`。

### Task 5: 客户端页文案(P0 W4–W7、T1–T3 与 §4.4 P1)

**Files:** `frontend/src/components/clients/**`、`frontend/src/components/cursor/**`、`frontend/src/views/CursorClient.vue`、`frontend/src/views/TakeoverClient.vue`

- [ ] **Step 1: W4/T1/T2** —— `steps/StepApply.vue:27` 改为 `接管会改写 {0}，把 {1} 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，这些文件会整份恢复成第一次接管前的版本，这之后你对它们做的修改都会被覆盖（覆盖前的版本另存在 ~/.vibeone/data/usage/clients/backups/）。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。`(整句模板;**先核实**备份目录路径与 `internal/clients` 一致);`TakeoverClient.vue:86` 页脚用同义短版:`停止服务、停用接管或退出时，配置会整份恢复成第一次接管前的版本。`。保留 `重开一个终端会话` 字样(测试钉着)。
- [ ] **Step 2: W5** —— `ClientDetailPanel.vue:176`、`TakeoverControls.vue:73`:`将把 {0} 的配置文件恢复成第一次接管前的版本，你配置的渠道不再对它生效。`
- [ ] **Step 3: W6(4 份字面量全部同步)** —— `CursorCertificateCard.vue:25-33` 的接管范围段改为报告 §4.4 Cursor 表第 1 行「改」列的 C2 修好前版本(5 个代理项「停止服务时删除这 5 项，包括你原来自己设置的值」;登录缓存占位账号与 Ultra 字样不代表付费权益、停止服务后恢复;mac 的 NODE_EXTRA_CA_CERTS;停止服务不会移除证书)。Windows 分支的证书卡标 `Beta`,确认弹窗首行写手动删除方法 `运行 certlm.msc，在「受信任的根证书颁发机构 › 证书」里删除 VibeOne Local Relay CA。`(CN 以代码为准)。
- [ ] **Step 4: W7** —— `CursorAccountCard.vue:12` 标题加 `（可选）`,正文用报告 §4.4 第 3 行。头像 `bg-info` 改中性色(一色一义)。
- [ ] **Step 5: T3 与 §4.4 Claude Code / Codex P1** —— Codex 页头加 `Beta` 徽标与失效项说明(同 T1 的 codex `toolChanges` 文案);`TakeoverClient.vue:73-75` 改 warn 色 + `本机中继没有运行，{0} 现在不经过你的渠道；配置已经临时恢复，启动服务后会按开关重新接管。`(先核实停服时配置是否确实恢复,不符则写实际行为);`StepMapping.vue:33`、`StepChannel.vue:26/:41`(按钮 `新增一个 Anthropic 协议渠道`,跳转带 `type=anthropic`——若 Models 抽屉不认该 query,只改文案不带参数)、`StepApply.vue:83`、台阶 ① 下方托盘提示,照报告 §4.4。
- [ ] **Step 6: 中性图标** —— `clientMeta.js` 的 `icon-[logos--claude-icon]`、`icon-[bxl--openai]` 换成单色线性图标(Claude Code:`icon-[mdi--console-line]`;Codex:`icon-[mdi--console]`);`ClientSummaryBar.vue:44`、`StepChannel.vue:57` 同步。
- [ ] **Step 7: Cursor 页其他** —— 证书未装(`untrusted`)时证书卡置顶并加 **warn** 左竖线(`border-l-2 border-l-warn`);`RelayModeCard.vue:18` → `关闭后 Cursor 不再经过本机中继，你配置的模型会从 Cursor 里消失；不影响 Claude Code 与 Codex。`;`CursorStatCards.vue:98` → `按 Opus 单价粗估，不区分实际模型`;`UsageDailyTable.vue:77-78` 不归本任务。
- [ ] **Step 8: 术语扫** —— 本任务文件内的可见文案按 Global Constraints 术语替换(客户端→工具、本地→本机、Provider→渠道;ja/ru 的错译留给集成)。
- [ ] **Step 9: 自检** —— `npx vite build --outDir /tmp/vb-t5 --emptyOutDir`;`node --test tests/clientUiSelectors.test.mjs tests/cursorCaSelectors.test.mjs tests/useClientVerification.test.mjs`。

### Task 6: 模型页、设置页、用量页

**Files:** `frontend/src/views/Models.vue`、`frontend/src/components/providers/**`、`frontend/src/views/Settings.vue`、`frontend/src/views/UsageLocal.vue`、`frontend/src/components/usage/**`、`frontend/src/state/usageLocalModel.js`

- [ ] **Step 1: 模型页(§4.3 模型页表)** —— 品牌 logo(`Models.vue:94`)换成中性文字徽标 `Anthropic 协议` / `OpenAI 兼容`;`新增渠道` / `还没有渠道` / `添加第一个渠道`;`看指南` → `各工具怎么接`(→ `/guide`);空态 `+` 方块换 `models.png`(240px);删除渠道确认文案 `…正在用它的工具（Cursor、Claude Code、Codex）会立刻失去这些模型。`;`LocalAccountCard.vue:123` → `添加为渠道（实验）`,启用前 `showModal` 说明 `这不是 OpenAI 公开的 API 用法，频繁调用可能让登录失效，失效期间 Codex 命令行也用不了。`;「测试全部」图标 `text-warn-ink` → ink-2。**不做**「本机 Codex 账号」卡搬进抽屉的结构调整。
- [ ] **Step 2: 设置页** —— `Settings.vue:119` 的「前往续期 →」改为 `我已续期，立即校验`(调 `refreshLicense`,结果用 message 提示),不再调 `openLicenseRenewalPage`;「已激活」徽标不用 accent(改中性);「关于」卡加独立产品声明(同 T3 页脚第一句);`设置目录` → `数据目录`,小字 `~/.vibeone · 配置、Key、证书与用量数据`。**不加**用量采集开关与「移除证书」入口(依赖 C1/C4)。
- [ ] **Step 3: 用量页(§4.5 P1/P2,不含 C1 同意流程)** —— 页头改 `px-6 pt-[26px] pb-5 xl:px-10` + h1 26px;副标 `Claude Code、Codex 的本机历史` + 链接 `Cursor 用量` → `/clients/cursor/usage`;§4.5 的 4 行工程腔文案替换;`text-accent-deep` 压在 accent-tint 上的改 `text-accent-ink`(`UsageLocal.vue:222`、`ScanBanner.vue:39/:55`);`usageLocalModel.js:76-80` 色义(费用 `text-cost-ink`、活跃时长 `text-ink`、缓存 `text-cache-ink`);首次空态放 `own-key.png`(320px)。改 `usageLocalModel.js` 后跑 `node --test tests/usageLocalModel.test.mjs`,测试钉着的类名随之更新。
- [ ] **Step 4: 自检** —— `npx vite build --outDir /tmp/vb-t6 --emptyOutDir`;`node --test tests/usageLocalModel.test.mjs tests/providerPresets.test.mjs tests/modelEditorLocalAccount.test.mjs`。

### Task 7: 预览 harness(不进仓库)

**Files:** `/private/tmp/atrium-preview/**`(`.claude/launch.json` 已有 `ui-preview` 条目,端口 5199,不改)

- [ ] **Step 1** —— 按记忆 `cursorhub-ui-preview-harness` 的四个坑搭建:root 路径写 `/private/tmp`;`node_modules` symlink 进 root;单独的 postcss / tailwind 配置(content 用绝对路径 glob);mock `@wailsio/runtime`(带 `Create`、`CancellablePromise`)。`@/services/clientApi` alias 到 stub,喂 2 个渠道(一个 anthropic、一个 openai,各有启用模型)、证书 `untrusted`、Claude Code 已接管、Codex 未接管、授权 active;另支持 `?license=first|expired|online|blocked` 让激活页出各状态,`?theme=day|night`。
- [ ] **Step 2** —— 用 `./frontend/node_modules/.bin/vite --config /private/tmp/atrium-preview/vite.preview.config.mjs` 起一次,`/tmp/shot.sh http://localhost:5199/#/guide /tmp/h.png` 截图确认有样式、无报错后关掉进程。交付说明写清各 URL 参数。

---

## 集成阶段(构建任务全部完成后,串行)

- [ ] **I1 扫描** —— `cd frontend && npm run build`(带 scan),得到新增 id(en/ja/ru 为空串)。
- [ ] **I2 翻译**(三个 locale 文件各一个 agent 并行)—— 只填空串;en 用 sentence case、按报告 §6 英文列(Provider、local relay、local root certificate、connect、Route through VibeOne / Routed / Not routed / Stop routing、coding tools、Data folder、License key…);ja 把「接収」改为「VibeOne 経由に切り替え」;ru 把「Перехват」改为「Подключить через VibeOne」;占位符 `{0}` 数量与源串一致。
- [ ] **I3 钉文案测试** —— 改 `frontend/tests/onboardingCopy.test.mjs`:「上手步骤包含装证书与完全重开 Cursor」改为对 `src/state/onboarding.js` 断言;新增:Guide 不出现 `没有服务端`、`请求不过任何第三方`、`一键还原`;StepApply 含 `第一次接管前`;Activation 不调用 `openLicenseRenewalPage`;CursorCertificateCard 不出现 `两者都在停止服务或移除证书时自动还原`。
- [ ] **I4 其余** —— README §4.7 中不依赖 C1 的条目(:3 定位句、:10、:12、:13、平台、完全卸载;不写「不收集你的使用数据」);Go 侧 `internal/app/tray_clients.go:36` `暂无兼容 Provider` → `没有协议匹配的渠道`,`internal/license/manager.go:565` `封禁` → `此设备已停用，请联系你购买激活码的渠道`(先 grep 测试有无钉这些串)。
- [ ] **I5 验证基线**(CLAUDE.md):
  ```bash
  go build ./... && go test ./...
  GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
  GOOS=windows go build ./internal/cursor/ ./internal/certs/
  cd frontend && npm run build && npm test
  git diff --check
  ```
- [ ] **I6 视觉验证** —— harness 上截图:激活页 4 态 × 日光 + 首次 × 夜幕 + 窄窗 960;指南三页签 + 全页;中继页(清单展开/收起/服务停);Cursor / Claude Code / Codex 页;模型页空态;设置页。对照 mockup 与 Global Constraints 逐张检查。
- [ ] **I7 独立审查** —— `superpowers:requesting-code-review`(独立子代理),按反馈修复后重跑 I5。
- [ ] **I8 回写** —— 本次若踩到新坑,追加 `docs/spec/common-mistakes.md`。
