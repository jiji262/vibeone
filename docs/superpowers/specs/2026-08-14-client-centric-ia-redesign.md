# 客户端中心化信息架构重设计(三方向评审,决策与合并方案)

日期:2026-08-14
状态:已决策,待实现计划
关联:[多客户端接入设计](2026-08-08-multi-client-relay-design.md)、[客户端接入界面重设计](2026-08-09-client-access-ux-redesign.md)

## 0. 决策结论

采用**方向 D1(客户端即一级导航)为主体**,并入 D2/D3 的 10 条具体改进(见第 2 节)。

一句话:用户指令的字面结构就是 D1 的结构——「中继和模型作为共用页面」「客户端有自己的设置和配置页面」直译过来就是侧栏两组平铺(共用:中继、模型;客户端:Cursor、Claude Code、Codex);D2 把「页面」弱化为单一枢纽内的面板,D3 额外发明了一个指令没有要的总览层,并为此付出三案最高工时与最多事实错误。

**用量安置(三方向一致收敛,单独裁定成立)**:全局「用量」从一级导航移除,下沉为 Cursor 页的「用量」tab(`/clients/cursor/usage`)。口径事实链经核查全部为真——usage.json 只由 forwarder(Cursor/MITM 路径)写入,relay 包(接管客户端路径)只记 `LastRequestUnix`,「用量」页每一个数字都是 Cursor 流量。放全局菜单等于每天向用户暗示「这是我全部 AI 用量」的错误口径;**由信息架构本身表达口径,优于免责声明兜底**。

## 1. 评分对比

计分口径:加权总分 = 指令契合 ×2 + 其余六维,满分 40。三方向均先经对抗性核查(逐条对照代码,事实错误计入扣分)。

| 维度 | D1 平铺导航 | D2 主从分栏 | D3 总览工作台 |
|---|---|---|---|
| 用户指令契合度(×2) | **5** | 4 | 4 |
| 心智模型清晰度 | **5** | 4 | 4 |
| 与现有设计语言一致性 | 4 | **5** | 4 |
| 800×600 表现 | **4** | 3 | 4 |
| 扩展性(加第 4/5 个客户端) | 3 | **5** | 3 |
| 实现工作量(低者高分) | 3 | **5** | 2 |
| 可排查性 | **5** | 3 | 4 |
| **加权总分** | **34** | 33 | 29 |

分差不大,决策靠结构性理由而非分数:

1. **Cursor 与接管客户端的能力集几乎不相交**(无接管开关/向导/漂移 vs 无账号/直连/用量)。用路由边界表达这种差异,比塞进同一个 ClientRail 更诚实——D2 自己承认「统一只统一了导航壳」;既然壳下是两套独立组件,一级路由是更便宜也更清晰的壳。
2. **用量宿主的几何优势是决定性工程事实**:D1 的 Cursor 页 tab 内容宽 = 视口 − 232px,与现 `/usage` 页完全一致,507 行 Usage.vue 的全部 Tailwind 断点零重标。D2 结构下容器再窄 248px,断点重标要覆盖子组件(含 ModelBreakdown),且 905–1023px 视口带无解。**D2 的最大工程风险在 D1 结构里根本不存在。**
3. D1 保留 `/relay` 路由名,天然避开 `App.vue:56` 更新弹窗闸门与 `Activation.vue` 两处 `/relay` 字面量的地雷(D3 被此雷炸出最严重错误:改名总览会静默废掉「更新只允许手动触发」的 UI 出口)。
4. **可排查性闭环最完整**:侧栏 per-client 状态点让漂移从「进页才知道」变为「任何页面可见」,修复动作就地在客户端页,与 2026-08-09 spec 的可排查性结论同向。
5. 扩展性天花板(侧栏约容纳 5 个客户端)是已知、量化、可接受的取舍——近期客户端集合就是 3–5 个,不值得为假设中的第 6 个客户端牺牲当下的导航直达性;触顶回退路径已写明(第 5 节)。

## 2. 从 D2/D3 并入的 10 条改进

1. **(D2)旧路由回退目标改为 claude-code**:`/client-config` 显式重定向到 `/clients/claude-code`;`/client-editor` 无 id/非法 id 时 `resolveLegacyClientEditorRedirect` 也回退 claude-code。D1 原案回退 cursor 会让历史上从未指向 Cursor 的「接管管理页」深链发生语义漂移。
2. **(D2)直连开关翻转为正向语义「经本地中继」**:开 = 走本地模型池,关 = 旁路直连官方,与接管客户端摘要条「接管」开关极性一致。关闭时沿用 `handleDirectModeChange` 确认弹窗,文案保留「仅影响 Cursor(MITM 路径),不影响 Claude Code / Codex」。
3. **(D2)中继页 footer 原开关位改为双端口摘要行**:MITM `127.0.0.1:18080`(Cursor)/ Relay `127.0.0.1:18081`(Claude / Codex 接管)各带复制按钮 + 「管理客户端 →」链接——补上 relay ingress 地址的全局可见性,也填开关迁走后的视觉空位。
4. **(D2)接管客户端页「最近一次中继请求」行下追加「接管客户端流量暂无 token 统计」说明**,防止「Claude / Codex 不花钱」误读;新增统计文案沿用 `headerStatsText` 单模板字面量模式,规避 ru-RU 数字变格问题。
5. **(D3)中继页「只读铁律」明文入 spec**:A 格 chip 整卡即链接,任何写操作(开关、修复按钮、口径切换)永不进中继页;缓存口径切换按钮随 4 张统计卡一起留在 Cursor 页。
6. **(D3 + D1 核查)漂移轮询并入 MainLayout 既有 10s 心跳**,不新增独立通道;独立「模型配置」窗口(window.go 起的第二个 SPA 实例)跳过 `getClientTakeoverStates` 调用,消除双窗口 Detect 文件探测放大。
7. **(D3 核查→已消解)`todayCalls` 现状 bug 随统计移除自然消失**:中继页不再显示「N 次/日」,Relay.vue 的 `todayCalls` 计算连同删除,无需修复(Phase 2 用量升格后若要展示「今日」,再按核查建议校验 daily 末位 date 是否为今天)。
8. **(D1/D2 核查)UsagePanel 抽取时把 507 行 Usage.vue 按 KPI 区/图表区/按天表拆成子组件**,不把超出 300 行硬上限的现状原样固化进新文件。
9. **(D2)可发现性回退阀预案**:若用量下沉后被抱怨,在中继页链路图下方加一条带口径标注的紧凑合计行(数据与组件都在,半天工作量)。**不预先实现**,写进 spec 备用。
10. **(D1 核查)800×600 下 Cursor 页摘要条 Badge 在「已旁路」态可点击滚动定位到直连模式卡**,弥补直连开关在窄窗滚出首屏的可发现性损失。

## 3. 合并方案完整描述

### 3.1 新侧栏

```
┌──────────────┬────────────────────────────────────────────┐
│ ◙ CursorHub  │                                            │
│   LOCAL RELAY│              <router-view>                 │
│              │                                            │
│ 共用 ────────  │  状态点图例:                                │
│ ● 中继     ON │  ●accent(+脉冲)=活跃  ◐warn=旁路/漂移         │
│ ○ 模型      7 │  ✖danger=异常  ○idle=停止/未接管             │
│              │                                            │
│ 客户端 ──────  │                                            │
│ ● Cursor     │ ← accent脉冲=转发中/◐=已旁路/○=服务停止        │
│ ● Claude Code│ ← ●=接管中/◐=漂移/✖=快照损坏/○=未接管          │
│ ○ Codex      │                                            │
│              │                                            │
│   (flex-1)   │                                            │
│ ⚙ 设置     ● │ ← 授权异常红点(现状)                          │
└──────────────┴────────────────────────────────────────────┘
```

- 分组标签「共用 / 客户端」:font-num 11.5px tracking 式样,右侧 hairline 延伸线;en: SHARED/CLIENTS、ru 均不超中文宽度 1.5 倍。
- 「中继」状态点新增 warn 态 = 服务运行但 Cursor 已旁路。
- 接管客户端状态点复用 `clientUiSelectors.clientStatusTone` 的 **idle/ok/warn/danger 四态**(注意值域是 `ok` 不是 `accent`),tone→颜色映射从 `ClientRail.vue` 的 `TONE_DOT_CLASS` 搬入 MainLayout,**并扩展现有「accent/其余」两态渲染模板为四态分支**——「原样复用」不成立,这是必改项。
- 侧栏底部「Cursor 账号」按钮整体移除(去向见 3.3),设置项上移。
- 高度预算(MinHeight 600):品牌区约 110 + 2 组标签约 48 + 5 项 ×45 + 设置 42 + 留白 ≈ 500px < 600 ✓;每加 1 个客户端 +45px,第 5 个客户端触顶。
- `isNavActive` 从精确匹配改**前缀匹配**,否则 `/clients/cursor/usage` 下「Cursor」项不高亮(必改项)。

### 3.2 中继页(全局,瘦身为连通面板)

定位(2026-08-14 用户裁定):只回答「服务开着没有、哪些客户端接着、接到哪」,**不显示任何用量统计**。

保留:页头(标题 + 系统代理 chip + 启动/停止服务按钮)、链路图 A→B→C 骨架、serviceLastError 错误条。

变化:
- **A 格 = 客户端连通列表**:Cursor 与各接管客户端的 chip 带状态点(连通语义与侧栏一致:accent=转发中/接管中、warn=旁路/漂移、idle=停止/未接管),可点击跳对应 `/clients/:id`;中继页成为「看连通、点进去」的调度台。
- **B 格(本地代理)只留运行态**:运行中/未启动 + 监听地址复制;移除「有效轮次」「累计转发」两个统计数字。
- **C 格(上游)保留配置事实**:N 个 Provider / M 模型是配置信息不是用量统计,保留。
- **移除**:4 张统计卡整块、链路图「N 次/日」计数、footer 直连模式 Switch 行。本页零用量数字,也就无需任何口径标注。
- **新增**:直连旁路提示条(仅 upstream 态出现,warn 色,只读,点击跳 `/clients/cursor`);footer 双端口摘要行(改进 3)。
- **只读铁律**:本页不承载任何写操作。

### 3.3 Cursor 客户端页 `/clients/cursor`(新建 CursorClient.vue)

```
┌ 摘要条(sticky)────────────────────────────────────────────┐
│ ▣ Cursor            [ 概览 | 用量 ]          ● 转发中       │
│ MITM 代理接入 · 服务运行即恒接管,无需开关                      │
├───────────────────────────────────────────────────────────┤
│ ┌ 接入信息 ──────────────────┐ ┌ Cursor 账号 ─────────────┐ │
│ │ 代理地址 127.0.0.1:18080 ⧉ │ │ (U) user@mail.com  已连接 │ │
│ │ 已识别系统代理 ✓            │ │ 登录态只用于插件市场/      │ │
│ │ 模型投影 12 模型 · 3 Provider│ │ Skills/MCP 控制面请求     │ │
│ │            去模型页管理 →   │ │            [ 退出登录 ]   │ │
│ └───────────────────────────┘ └──────────────────────────┘ │
│ ┌ 经本地中继 ──────────────────────────────────[ ●——开 ]─┐ │
│ │ 关闭后 Cursor 绕过本地模型池直连官方上游,本地模型全部失效; │ │
│ │ 仅影响 Cursor,不影响 Claude Code / Codex                │ │
│ └────────────────────────────────────────────────────────┘ │
│ ── 累计 · 仅 Cursor 流量 ───────────────────────────────────│
│ ┌缓存命中率┐ ┌对话轮次 ┐ ┌Token 消耗┐ ┌按 Opus 估算┐         │
│ └─────────┘ └────────┘ └─────────┘ └───────────┘         │
└───────────────────────────────────────────────────────────┘
```

- 摘要条:Badge 状态复用 Relay.vue 的 `relayStatus` 计算;**明示机制差异**(「MITM 接入,恒接管,无开关」),不伪造假开关;「已旁路」态 Badge 可点击滚动定位到中继开关卡(改进 10)。
- tab 行:SegmentedControl「概览 | 用量」,映射子路由。
- 新组件(均在 `components/cursor/`):`CursorAccessCard`(MITM 地址复制 + 系统代理 + 模型投影行)、`CursorAccountCard`(账号三态逻辑从 MainLayout 抽成 `composables/useCursorAccount.js` 后消费,title 里的长解释升级为卡面常驻文案)、`DirectModeCard`(正向语义「经本地中继」,改进 2)、`CursorStatCards`(4 张统计卡从 Relay.vue 平移,数据流 syncHomeMetrics 不动,卡组标题「累计 · 仅 Cursor 流量」)。
- **[用量 tab]** `/clients/cursor/usage`:Usage.vue 全部内容抽成 `components/usage/UsagePanel.vue` 挂载(抽取时按 KPI/图表/按天表拆子组件,改进 8);页头副标题常驻「仅统计 Cursor(MITM)流量,接管客户端(Claude / Codex)不计入」。
- **口径注意(D2 核查发现)**:中继页迁来的统计卡是 Opus 单价 + 累计口径,用量页 KPI 是按模型定价 + 默认近 7 天,两组数字不相等,不得宣称等价,以卡组标题明示口径。

### 3.4 接管客户端页 `/clients/claude-code`、`/clients/codex`(新建 TakeoverClient.vue 薄壳)

> **术语修正(2026-08-14 用户裁定)**:不再称「CLI 客户端」——接管改写的是用户级配置(`~/.claude` / `~/.codex`),对同一配置源的**所有客户端形态**同时生效:Claude Code CLI、Claude 桌面 App、VS Code 扩展(联动开关在次要设置区,`internal/clients/claude_desktop*.go`、`claude_ext.go` 已实现),以及 Codex CLI 与读取同一配置的桌面端。全文二分术语统一为:**Cursor = MITM 代理接入;Claude、Codex = 配置接管接入(接管客户端)**。

- 服务未运行全局横幅(`appState.relayRunning`,从 ClientConfig.vue 平移)。
- `ClientDetailPanel.vue` 整体复用(`:client-id` 由路由 param 提供):摘要条(接管 Switch + 当前生效渠道)、TakeoverControls(漂移/快照损坏横幅 + 检测修复)、主 Provider 点卡即切 + 测试连通、TierMappingTable、次要设置。
- 摘要条下「最近请求 N 秒前」提为可见行(注意:`formatActivityText` 无「最近一次中继请求」前缀,新前缀文案需四语补翻),追加「接管客户端流量暂无 token 统计」说明(改进 4)。
- TakeoverWizard 三个入口全部保留:接管 Switch 未绑定时开启即弹、空态 CTA、`?wizard=1` 深链。
- 删除:ClientRail.vue 及 COMPACT_NAV_QUERY 降级逻辑(侧栏取代其职责)。
- Codex 页零新增组件,差异全部由 clientId 分支承载(推理强度替代联动开关、单档映射)。

### 3.4.1 首次接管引导:三级台阶,不是弹层(2026-08-14 重设计)

**问题**:原 `TakeoverWizard.vue` 是 560px 弹层三步流,用完即弃;弹层里的内容与接管后的常态管理页高度重复,等于同一套配置维护两份 UI。

**方案**:同一套台阶,两种密度——未完成的台阶展开成编辑面,已完成的折叠成一行结论摘要。首次接管是全部展开逐级点亮,接管之后同一批台阶折叠成三行,点开就是同一个编辑控件。

```
┌ ✓ ① 选择渠道      OpenAI 官方 · 4 个可用模型                    ⌄ ┐
├ ● ② 模型对应关系  (展开:翻译器条 + 逐档句子行 + 编辑)              ⌃ ┤
└ ○ ③ 接管并验证                              先确认对应关系        ┘
```

- **进度不存任何向导专用状态**,`composables/useTakeoverStage.js` 全部由权威数据现算(兼容渠道数、primaryProviderId、每档能否解析、binding.enabled),所以中途离开再回来自动落回同一级,不需要断点续传。
- **①完成** = 主渠道存在且协议匹配;**②完成** = 每档可解析 **且** 用户点过「这些对应关系没问题,下一步」;**③完成** = `binding.enabled`。
  - ② 的「看过一遍」门禁是必需的:`matchTierModel` 关键词没命中也会回退到首个模型,不加这道门 ② 一出生就是完成态,而它恰恰是最该被读一遍的一屏。已接管的客户端恒视为看过,老用户回访不会被重新拦。
- **接管开关只负责停用**:开启接管由 ③ 的主 CTA 承担,消灭「Switch 一开就弹窗」这个拧巴点。停用加二次确认。
- **③ 把「成功了吗」拆成三条验收项**:配置已写入 / 中继服务在运行 / 渠道能回包,各自带状态与就地修复动作(启动服务、测一次)。底部如实标注:「渠道能回包」是直接向渠道发真实请求测的,不经过本机中继。
- **接管会动哪些文件如实列出**(`clientMeta.configFiles`):Claude 一个 `~/.claude/settings.json`,Codex 两个 `config.toml` + `auth.json`。桌面 App / VS Code 扩展是「顺带打开」里的独立开关,接管本身不碰,文案不得混为一谈。
- **写盘窗口期抑制漂移误报**:`persist(enabled=true)` 与 `applyClientTakeover` 之间,config 说已接管、live 文件还没改,10 秒轮询会误报「配置被外部修改」。`TakeoverControls` 加 `suspended` prop,该窗口内跳过轮询且不渲染漂移横幅。

### 3.4.2 模型对应关系:让界面自己讲清映射的作用(2026-08-14 重设计)

**问题**:`cursorhub-sonnet → code.sora.locker / claude-sonnet-4-6` 这行技术三元组,用户看不懂它是什么、为什么需要、改了会怎样。

**方案**:三层,由「先懂 → 再看 → 后改」排列。

1. **翻译器条 `AliasTranslatorStrip.vue`(解释的主承载)**——三格链路图,复用中继页 A→B→C 的视觉语汇:

```
┌ 客户端里的名字 ────┐   ┌ 本机翻译成 ─────────┐   ┌ 实际发往 ────────┐
│ cursorhub-sonnet ⧉ │╌╌▶│ claude-sonnet-4-6   │╌╌▶│ Anthropic 官方   │
│ Sonnet 档 · 默认    │   │ [名称匹配]           │   │ api.anthropic.com│
│ 写进 ~/.claude/     │   │ 只有这一格会变        │   │ 你的渠道，随时可换 │
│ settings.json，装好 │   └─────────────────────┘   └──────────────────┘
│ 后就不用再管         │      ↑ 全条唯一高亮的一格
└────────────────────┘
换渠道只改中间这一格，Claude Code 那边零改动，也不用重启。
```

「映射是一个翻译器」由图示形状本身讲,不靠帮助文案;中间格用 accent 边框 + ring 强调,因为它是全图唯一会变的东西。

2. **摘要行**——一句具名结论,随最差档位改写:`Anthropic 官方没有名字带 fable 的模型，Fable 档退到了 claude-opus-4-7`。四种来历(名称匹配 / 单独指定 / 已回退 / 未解析)决定色阶与徽标,纯函数在 `state/tierMapping.js`,可单测。

3. **逐档句子行 `TierMappingTable.vue`**——每档一句人话 + 因果脚注:

```
在 Claude Code 里选 Opus 时 → Anthropic 官方 / claude-opus-4-7  [名称匹配]  [改这一档]
跟随主渠道，以后换主渠道会按模型名自动跟着换
```

脚注回答用户真正会问的那个因果:以后换主渠道,这一档会不会跟着变。点「改这一档」就地展开两个 Select,不弹窗、不遮住正在解释的句子。

**Codex 特例**:单档 `main` 没有关键词可对,用主渠道模型是它的正常状态,徽标说「主渠道模型」而不是「已回退」。推理强度改完必须重放 `applyClientTakeover`——`SaveUserConfig` 不重写 `config.toml`,只存不写盘会被下一次漂移检测判成「配置被外部修改」。

### 3.5 六个现存元素的去向

| 元素 | 去向 |
|---|---|
| 直连模式开关 | Cursor 页「经本地中继」卡(正向语义);中继页留只读旁路警示条 + 侧栏 warn 点 |
| Cursor 账号按钮 | 侧栏移除 → Cursor 页账号卡(逻辑抽 `useCursorAccount.js`);等待态刷新推迟到进页,可接受(低频一次性动作) |
| 中继页 4 张统计卡 | 整块平移 Cursor 页概览,标注「累计 · 仅 Cursor 流量」 |
| 链路图 A 格 | 留在中继页(唯一全局连通视图,数据与 usage.json 无关),升级为可点击 chip;计数(「N 次/日」等)全部移除 |
| 全局用量页 | 下沉为 `/clients/cursor/usage`;`/usage` 重定向兜书签 |
| 指南页 | 不动,入口两处保留(设置页关于卡、模型页空态) |

### 3.6 路由迁移

新路由:

```
/relay → Relay.vue(瘦身)          /models → Models.vue(不变)
/clients/cursor → CursorClient(概览)
/clients/cursor/usage → CursorClient(用量 tab,推荐同组件按 route 切,省一层 router-view)
/clients/:clientId(claude-code|codex 白名单)→ TakeoverClient
/settings、/guide、/activate → 不变
```

旧路由重定向(只增不删;精确路径注册在 `/clients/:clientId` 之前):

```
/usage → /clients/cursor/usage(新增)
/clients?id=X → /clients/<X>(透传 wizard=1);缺省/非法 → /clients/claude-code(改进 1)
/client-config → /clients/claude-code(改进 1)
/client-editor → resolveLegacyClientEditorRedirect 改为 /clients/<id>?wizard=…,回退 claude-code,单测同步
/model-config → /models、/model-editor → /models?edit=N(Go 侧 window.go:109/182 依赖,不可删)
/about → /guide、/:pathMatch → /relay(不变)
```

Go 侧零改动(已 grep 核实:托盘 tray_clients.go 只改配置不导航;runner.go 主窗口 URL 为 `/`)。

### 3.7 Phase 2 演进(usage.json 补 client 维度后)

「先下沉、后升格」:①「用量」升回一级导航 `/usage`;②UsagePanel 加第三个 FilterMenu「客户端」;③`/clients/cursor/usage` 重定向到 `/usage?client=cursor`,Cursor 页用量 tab 退化为 KPI 摘要 + 链接;④接管客户端页各得同构 KPI 摘要区。因 Phase 1 已组件化 + 留独立路由,升级是纯加法。

**立项时须估足成本(核查修正)**:这不是「schema 加个字段」——需要 relay 路径整套 SSE usage 解析与写入(Go 侧大头)、桶键扩成 model+provider+client 的 schema v4、历史数据无 client 归属的口径降级说明(与 v3 模型筛选同款先例)。是否真的升回全局,以「跨客户端对比是否有真实需求」为准。

## 4. 采纳前提(核查修正必改项)与工作量

实现前必须落实,否则方案的「复用」声明不成立:

1. `clientStatusTone` 值域是 `idle/ok/warn/danger`(`clientUiSelectors.js:23`),MainLayout 状态点模板需从两态扩四态,`TONE_DOT_CLASS` 映射从 ClientRail 搬入。
2. `isNavActive` 改前缀匹配(`MainLayout.vue:93-95`)。
3. 漂移轮询并入 10s 心跳 + 独立配置窗口跳过(改进 6)。
4. 「最近一次中继请求」是新文案,四语补翻 + catalog 重扫,非零成本复用。

**工作量:7–8 人天**(单人,前端为主,Go 零改动;D1 自估 5–6 被核查上调)。分解:路由迁移 + 侧栏 1.5 天;CursorClient 概览 1.5–2 天;UsagePanel 抽取拆分 + 口径标注 1 天;TakeoverClient + 向导/漂移双客户端回归 1.5 天;Relay 瘦身为连通面板 0.5 天;i18n 四语 + 800×600 真机走查 + 验证基线 1–1.5 天。

## 5. 风险与未验证假设

1. **扩展性天花板**:侧栏客户端组最多 5 项。第 6 个起二选一:组内滚动(纸墨风下丑)或回退聚合项 + 页内 rail(等于撤销 D1)。方向固有短板,已接受。
2. **用量可发现性下降**(1 击变 2 击):`/usage` 重定向救书签、中继页 Tooltip 与链路图入口救线索、改进 9 的合计行作半天工作量回退阀。目前无使用频率数据佐证任一方向。
3. **直连开关搬家过渡成本**:升级用户会在中继页原位找不到;发布说明明示,或首版在原位留一次性「已移至 Cursor 页」提示(未计工时)。
4. **Cursor 页信息密度**:概览 5 区块是全应用最密的页;后续 Cursor 专属功能(证书管理等)只能加 tab,有二次臃肿风险。
5. **800×600 均为静态推算**:Wails 原生窗口无法用浏览器 MCP 截图,合入前必须真机走查(已计工时;真机可截图不可点击,需用户配合点击,协作往返未计)。
6. **i18n 面**:分组标签 + Cursor 页约 15 条新文案 + 口径标注,四语补翻;俄语长句在卡片标题位需预设计换行;catalog.json 只能 `npm run build --scan` 重建。

## 涉及文件

- `frontend/src/router/index.js`、`frontend/src/router/clientRedirect.js`(+ `frontend/tests/clientRedirect.test.mjs`)
- `frontend/src/layouts/MainLayout.vue`(侧栏分组/四态状态点/账号按钮移除)
- `frontend/src/views/Relay.vue`(瘦身为连通面板,todayCalls 计算删除)、`Usage.vue`(→ `components/usage/UsagePanel.vue` 拆分)、`ClientConfig.vue`(→ 删除,逻辑入 TakeoverClient)
- 新增:`frontend/src/views/CursorClient.vue`、`TakeoverClient.vue`;`frontend/src/components/cursor/{CursorAccessCard,CursorAccountCard,DirectModeCard,CursorStatCards}.vue`;`frontend/src/composables/useCursorAccount.js`
- 复用不动:`ClientDetailPanel.vue`、`TakeoverWizard.vue`、`TakeoverControls.vue`、`TierMappingTable.vue`、`clientMeta.js`、`clientBindings.js`
- 删除:`frontend/src/components/clients/ClientRail.vue`
- `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json` + catalog 重扫
