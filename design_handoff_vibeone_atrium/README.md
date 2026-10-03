# Handoff: VibeOne「Atrium」全面重设计

面向 Claude Code 的实施包。目标仓库：**vibeone**（Wails 桌面应用，前端 Vue 3 + Tailwind，位于 `frontend/`）。

## 快速开始

1. 先读本 README（设计规范的唯一权威来源）。
2. 打开 `VibeOne 新设计.dc.html`（浏览器直接打开即可）对照像素稿；页面锚点见下文「屏幕清单」。
3. 按 `CLAUDE_CODE_PROMPT.md` 的分阶段计划改造 `frontend/`。

## 关于这些设计文件

本包内的 `.dc.html` 文件是 **HTML 画的设计参考稿**（原型，展示目标外观与行为），**不是可直接搬运的生产代码**。任务是：在目标代码库现有环境（Vue 3 单文件组件 + Tailwind + Wails runtime）中**重新实现**这些设计，沿用仓库既有的组件组织方式（`components/ui/*`、`views/*`、`layouts/*`）。

- `VibeOne 新设计.dc.html` — 全部 11 屏像素稿（本次实施目标）
- `VibeOne Design System.dc.html` — 设计系统「Atrium」规范页（token、组件态、动效规则）
- `VibeOne 现状复刻.dc.html` — 旧版 UI 基线（仅对照用，不实施）。页内字标已随 2026-09 零残留清理统一改成现名，因此不再是逐像素的旧界面基线，只作版式对照。

## 保真度

**高保真（hifi）**。颜色、字号、间距、圆角、阴影、文案均为最终值，应按像素稿 1:1 重建。文案请**逐字**使用稿内中文文案。

## 信息架构（有变更，需改路由）

旧：总览 Home / 模型接入 ModelConfig / Provider 编辑器 ModelEditor（整页跳转）/ 功能介绍 About / 激活 Activation
新：侧栏四项 + 激活页（登录前）：

| 新页面 | 路由建议 | 来源 |
|---|---|---|
| 中继 Relay | `/relay`（默认页） | 原 Home 的服务状态部分，重做为「信号路径 A→B→C」 |
| 模型 Models | `/models` | 原 ModelConfig；**ModelEditor 整页改为右侧抽屉**，列表始终可见 |
| 用量 Usage | `/usage` | 从原 Home 的统计卡拆出，独立成页并加深 |
| 指南 Guide | `/guide` | 原 About 重做，复用仓库现有线稿插画 |
| 激活 Activation | `/activation` | 原 Activation 重做，双栏布局 |

## 屏幕清单（锚点 = 新设计.dc.html 内 id）

浅色：`#1a` 中继 · `#1d` 模型+抽屉（含测试失败态）· `#2a` 用量（KPI/带轴图表/悬停气泡/可展开行）· `#2b` 指南 · `#1g` 激活 · `#1h` 空态/首次向导/确认弹窗/Toast
夜幕：`#1f` 中继 · `#3a` 用量 · `#3b` 模型+抽屉 · `#3c` 指南 · `#3d` 激活
探索稿（勿实施）：`#1b` 顶栏结构、`#1c` ⌘K 结构、`#1e` 用量旧版。

窗口设计尺寸 1440×900，内容区最小可用宽 ~1000（侧栏 232 固定）。

## 设计 Token（实现为 CSS 自定义属性，见 PROMPT 阶段 1）

所有颜色用 oklch。命名建议 `--atr-*`，`[data-theme="night"]` 覆盖。

### 颜色 · 日光 Daylight

| Token | 值 | 用途 |
|---|---|---|
| canvas | `oklch(0.975 0.006 145)` | 主内容区底 |
| sidebar | `oklch(0.955 0.009 145)` | 侧栏底 |
| card | `oklch(0.995 0.003 145)` | 卡片/抽屉面 |
| well | `oklch(0.965 0.007 145)` | 卡内凹陷区（展开区、插画底） |
| field | `oklch(0.955 0.009 145)` | 输入框/搜索框底（无边框，凹陷式） |
| chip | `oklch(0.955 0.009 145)` | 标签、小按钮底 |
| hairline | `oklch(0.935 0.008 145)` | 表格行分隔 |
| hairline-strong | `oklch(0.905 0.008 145)` | 描边按钮边框 |
| ink | `oklch(0.255 0.016 155)` | 主文字 |
| ink-2 | `oklch(0.495 0.014 155)` | 次要文字 |
| ink-3 | `oklch(0.645 0.012 155)` | 弱文字/占位 |
| accent | `oklch(0.585 0.098 150)` | 鼠尾草绿：主按钮、进度、选中边框、状态点 |
| accent-ink | `oklch(0.505 0.098 150)`（深一档 `0.465`） | 绿色文字 |
| accent-tint | `oklch(0.955 0.028 150)` | 绿色胶囊底 |
| accent-selected | `oklch(0.985 0.014 150)` | 选中行/选中段底 |
| on-accent | `oklch(0.99 0.008 150)` | 绿底上的文字 |
| danger | `oklch(0.585 0.098 27)`；文字 `0.505 0.098 27`；底 `0.955 0.02 27` / `0.968 0.014 27`；边 `0.90 0.035 27` | 错误 |
| info | `oklch(0.585 0.098 250)` | 图表「输出」、头像 |
| warn | `oklch(0.655 0.098 80)` | ⚡ 图标 |
| chart-input | `oklch(0.755 0.06 150)` | 图表「输入」段 |
| inverse | 底 `oklch(0.245 0.016 155)`，字 `oklch(0.955 0.008 145)` | 悬停气泡（浅色主题用深底） |

### 颜色 · 夜幕 Night

| Token | 值 |
|---|---|
| canvas `0.205 0.012 155` · sidebar `0.175 0.01 155` · card `0.25 0.014 155` · well `0.215 0.012 155` · field `0.195 0.012 155` · chip `0.285 0.012 155` · hairline `0.30–0.325 0.012 155` |
| ink `0.955 0.008 145` · ink-2 `0.70 0.012 145` · ink-3 `0.58 0.012 145` · 强调白 `0.965` |
| accent `0.735 0.105 150`（**夜幕提亮**）· on-accent `0.16 0.02 150` · accent-ink `0.80 0.09 150` · accent-tint `0.30 0.035 150` · accent-selected `0.275 0.028 150` |
| danger `0.62 0.11 27`；文字 `0.75 0.10 27`；底 `0.245 0.02 27`；边 `0.36 0.05 27` |
| info `0.705 0.09 250` · warn `0.75 0.10 80` · chart-input `0.55 0.07 150` · sparkline 基底 `0.345 0.025 150` |
| inverse（气泡）：底 `0.965 0.006 145`，字 `0.255 0.016 155` |

规则：夜幕不是反相 —— 底色保持同一绿色相（hue 145–155），强调绿从 L.585 提亮到 L.735 才能在深底站住；绿底上的文字从白改为近黑 `0.16`。

### 字体

- UI：**Public Sans**（400/500/600），中文回退 PingFang SC / system-ui。仓库已有本地 PingFang 字体文件，Public Sans 需 vendor 进 `frontend/src/style/fonts/`（桌面应用离线运行，不要用 Google Fonts CDN）。
- 数字/代码/小标题：**Roboto Mono**（400/500/600）。所有数值、model id、URL、端口、快捷键、SECTION 小标题（11.5px + letter-spacing .12–.16em + 大写）一律 mono。

### 字号阶梯（px）

11.5 mono 小标题 · 12–12.5 说明 · 13–13.5 次要 · 14–14.5 正文/按钮 · 15–16.5 强调/列表主名 · 17–19 卡片标题 · 23 抽屉标题 · 26 页标题（600, ls -.02em）· 30 指南 hero · 38 激活标语。最小 11.5，正文不小于 13.5。

### 圆角

5 徽标 · 6–8 小控件/输入/按钮 · 9–10 导航项/列表行 · 11–12 图标块/凹陷区 · 14 小卡 · 16 卡片 · 999 胶囊。

### 间距

8px 栅格。页内边距 40；卡内边距 20–28；卡间 gap 14–20；侧栏宽 232，内边距 14–16；导航项高 42；输入高 38（大号 52）；按钮高 30/34/38/48。

### 阴影

- 卡片：`0 1px 2px oklch(0.25 0.02 155/.06)`
- 浮起（展开中的卡）：`0 2px 4px -1px …/.06, 0 12px 28px -18px …/.25`
- 抽屉：`-24px 0 60px -24px oklch(0.25 0.02 155/.35)`；遮罩 `oklch(0.25 0.02 155/.22)`
- 夜幕同构，用 `oklch(0.05–0.08 0.01 155/.55–.8)`
- 聚焦环：`0 0 0 3px accent/.14`（错误 `danger/.12–.18`）+ 1.5px 边框

### 动效

- 状态点呼吸：`pulse 2s ease-in-out infinite`（opacity 1→.3）
- 流动虚线（信号路径）：背景位移 `1.4s linear infinite`，11px 步进
- 交互过渡 160–220ms ease-out；抽屉滑入 260ms `cubic-bezier(.32,.72,0,1)`；Toast 从底部 +8px 淡入
- 数字变化用 mono 等宽避免跳动；进度条宽度过渡 300ms

## 组件规范（对应 `frontend/src/components/ui/*` 的改造）

- **Button**：primary = accent 底 + on-accent 字；secondary = card 底 + hairline-strong 边；ghost = 无底无边 ink-2 字。高 38，radius 8，600 字重。
- **Input**：凹陷式（field 底、无边框）；聚焦换 card 底 + 1.5px accent 边 + 3px 焦环；错误同构用 danger。高 38，radius 8。
- **SegmentedControl**：容器 chip 底 radius 10 padding 3；选中片 card 底 + `0 1px 2px` 影（夜幕：选中片 `0.325` 底），高 30–32。
- **Switch**：38×22，knob 16；开 = accent 底。
- **Badge/胶囊**：高 26–28，radius 999，tint 底 + accent-ink 字 + 7px 状态点。
- **Tooltip/悬停气泡**：inverse 面，radius 12，含 45° 旋转小三角。
- **Modal**：480–520 宽，radius 16，遮罩同抽屉。
- **Toast**：右下角，inverse 面（1h 有样式），带图标与操作链接。
- **Drawer（新组件）**：右侧 520px 固定，card 面；头部（kicker + 标题 + 状态）/滚动体/底部操作条三段式，底部条 `0.982` 底。

## 交互与行为要点

- **编辑 Provider**：列表点「编辑」→ 右侧抽屉；保存即刻生效（无整页跳转）。抽屉内两步分组：① 连接（协议 segmented、名称、Base URL、API Key）② 模型（刷新列表、搜索、勾选行、行内「调参 ⌄」展开：显示名/思考强度/上下文/最大输出/额外参数 JSON 开关）。
- **列表就地展开**：Provider 卡点击展开模型行；测试失败的模型行 danger 面 + 原始 JSON 错误块（mono、pre-wrap）+「重测」。
- **用量页**：时间段 segmented（今天/近7天/全部）+ Provider 筛选 + 导出 CSV + 刷新；KPI 卡（环比胶囊 + 7 日 sparkline）；堆叠柱图（Y 轴 4 档网格、悬停列出气泡明细：缓存读取/输入/输出/合计 + 当日轮次、被悬停柱 2px accent 描边环）；按模型表格点行展开（tint 面板：四格构成 + 每日成本迷你柱 + 「去模型页调参 →」）。
- **中继页**：信号路径 A 客户端 → B 本地代理（accent 描边高亮 + 端口可复制）→ C 上游；两段流动虚线示意流量；「直连模式」开关在卡片底条。
- **激活页**：激活码输入聚焦态默认展示；右栏三步说明 + 插画。
- **空态/首次向导/弹窗/Toast**：见 `#1h`，含「还没有 Provider」空态（插画 + 主按钮）、三步向导进度、删除确认弹窗（danger 主按钮）、成功 Toast。
- **主题切换**：侧栏底部 ☀/☾ 胶囊，全局 `[data-theme]` 切换，仅换 token 不换布局。

## 状态管理（沿用现有 store 结构，新增少量）

- relay：running/uptime/port/成功率/首字延迟/CA 状态/直连模式开关
- providers：列表 + 每模型测试结果（pass/fail/latency/原始错误）；抽屉编辑态（当前 provider、验证状态、勾选集、脏标记）
- usage：时间段、口径开关（缓存创建计入分母）、Provider 筛选；KPI + 每日构成 + 按模型聚合（本机扫描，无网络请求）
- ui：theme、toast 队列、抽屉开合、确认弹窗

## 资产

- 线稿插画**已在仓库内**：`frontend/src/assets/illustrations/{hero,own-key,nopatch,models,how,step1..3}.png`，直接复用。浅色主题 `mix-blend-mode:multiply; opacity:.88–.9`；夜幕 `filter:invert(1); mix-blend-mode:screen; opacity:.7–.75`。
- 本包 `assets/` 内的 png 仅供 HTML 稿预览，勿拷入仓库（仓库已有）。
- 无图标库依赖：稿内符号（⌕ ↻ ✕ ⌄ ⚡ ☀ ☾ ⧉ ↗）建议替换为仓库现有 iconify 集合中的等价图标，尺寸 13–16px。

## 文件清单

- `VibeOne 新设计.dc.html` — 11 屏像素稿（浏览器打开，滚动 + 锚点导航）
- `VibeOne Design System.dc.html` — Atrium 规范页
- `VibeOne 现状复刻.dc.html` — 旧版基线（对照）
- `CLAUDE_CODE_PROMPT.md` — 给 Claude Code 的分阶段实施指令
- `support.js`、`assets/` — HTML 稿的运行时与预览图片，非实施对象
