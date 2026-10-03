# VibeOne 定位、文案与视觉审计（定稿）

日期：2026-09-30。角色：PM lead 定稿。用户的出发点是：激活页大标题「用你自己的 Key，接管 Cursor 的模型」只讲了产品的一项功能。本稿回答三个问题：首屏该怎么讲，哪些文字、设计、图片要改，改的顺序是什么。

## 0. 方法与证据边界

- **输入**：
  - 一份建议稿，由 5 份审计综合而成，覆盖定位、文案、视觉、旅程、竞品。
  - 三份红队评审：新用户视角、信任与安全视角、设计系统与前端工程视角。
  - `docs/research/2026-09-16-pm-prioritization.md`，下称「PM 研究」。
- **基线**：以**工作区当前代码**为准。工作区有大量未提交改动，HEAD 不是真相。用户截图是打包版 v0.0.45，比工作区旧。例如截图里右栏是「激活后三步上手」，工作区已改成四步（`frontend/src/views/Activation.vue:36-42`）。
- **PM lead 亲自复核过的证据**，以下 28 处，行号都按工作区：
  - **激活页与指南**：`Activation.vue:36-42`、`:134-139`、`:142-151`、`:206-213`、`:246-261`；`Guide.vue:10-36`、`:48-62`。
  - **授权**：`frontend/src/router/index.js:50-57`；`internal/license/fingerprint.go:17-31`；`internal/license/keys.go:13-19`；`internal/license/manager.go:170-183`、`:559-580`。
  - **联网与 Key**：`internal/backend/agent/bridge/interaction/bridge.go:589-600`（先百度、再 DuckDuckGo）；`frontend/src/state/appState.js:1398-1424`、`:1007-1010`（apiKey 写进 localStorage）。
  - **OTel**：`internal/usage/types.go:177`；`internal/usage/overlay/claude.go:155-175`；`internal/usage/overlay/codex.go:72-81`。
  - **Cursor 侧改动**：
    - 设置与环境变量：`internal/cursor/settings.go:22-28`、`:83`、`:106`、`:143-160`、`:203-209`。
    - 启动时的写入 / 清理分支：`internal/client/lifecycle_start.go:137-171`。
    - 登录缓存与功能开关：`internal/cursor/state_db.go:19-41`、`:165-175`。
    - 回源鉴权：`internal/backend/server/upstream/client.go:91-97`；`internal/runtime/defaults.go:5`。
  - **中继、端口与证书**：`internal/backend/relay/claude.go:22-43`；`internal/backend/server/config/types.go:18-24`、`:221-238`；`internal/certs/local_ca.go:147-163`。
  - **界面组件**：`frontend/src/components/cursor/CursorCertificateCard.vue:25-33`；`frontend/src/state/uiClients.js:25-30`、`:59-63`；`frontend/src/components/ui/Button.vue:38`。
  - **i18n**：`frontend/plugins/static-i18n-plugin.js:53-55`、`:110-111`；`frontend/src/i18n/locales/ja-JP.json:43`、`:236`。
  - **品牌与渠道**：`frontend/src/components/clients/clientMeta.js:16`、`:28`；`frontend/src/views/Models.vue:94`。
  - **其他**：`frontend/src/data/providerPresets.js`（用 node 统计：58 条，其中 anthropic 6 条 = global 1 + relay 5；cn 区 15 条全是 openai）；`internal/app/runner.go:227-230`；`internal/clients/snapshot.go:82-84`；`internal/clients/codex.go:41-53`。
  - 插画原图 8 张逐张看过。
- **本机只读观察**（应用当时没在运行）：
  1. `~/.claude/settings.json` 里仍有 14 个 OTEL 相关键，请求头名还是改名前的 `X-CursorHub-Usage-Token`（值已隐去）。
  2. `~/.vibeone/data/ads/{1,2,3}` 仍然存在。
- **其余行号**沿用审计员和红队的结果，没有逐条复核。建议稿里的审计编号（如 [C01]、[P-03]、[V07]）在仓库里找不到对应文件，**本稿不再引用编号**，统一改写成 `文件:行号`。
- **没做的事**：没有真机 GUI 走查（computer-use 点击门禁失效），没有用户访谈，没有自有转化数据。对比度数值沿用审计员和设计红队的实算。没有真机验证的判断都标了「推测」。

---

## 1. 结论

1. **首屏改成讲三个工具**。H1 改为「用你自己的 Key，接入 Cursor、Claude Code 和 Codex」。副标题只写今天成立的事：渠道按协议分给各工具；Key 只存在这台电脑上；模型请求直接发往你选的渠道。不写「配一次、三处共用」，也不写「一本账」。
2. **先把真话说得出来**。有 7 类承诺性文案与代码不符或误导；另有 6 项代码行为不修，文案就没法如实写（OTel 默认写入 CLI 配置、Cursor 设置删键不还原、快照永不刷新、授权失效后无法移除证书等）。所以 P0 拆成三列：**P0-代码 / P0-文案 / P0-死路**（§3）。
3. **激活页有两条死路，比改 H1 更急**。
   - 到期后唯一的按钮打开的是尚未上线的续期页。
   - blocked 状态（正是用户截图里那个）只有一个几乎看不见的红框和一句写死的话。
   - 未激活时连指南都进不去。
4. **右栏的「Cursor 四步」要删，但必须和它的去处同一个 PR 上线**。去处包括侧栏「指南」入口、指南按工具分路、Cursor 页的清单。不能先删后建。
5. **插画分两步**：
   - 先把 hero 从右栏底部移到顶部，并改 alt（现在默认窗口里首屏看不到它）。
   - 再按用户「线条风格」的要求出 5 张新图。新主图 N1 在现有 hero 上**演进**：保留「不同容器 = 不同渠道」这个好隐喻，加上本机边界虚线和三个工具窗口。

---

## 2. 定位

### 2.1 现状问题

| # | 问题 | 证据 |
|---|---|---|
| 1 | 未激活的用户只能看到激活页，所以它是唯一的销售页。可 H1、副标题、右栏步骤全在讲 Cursor。 | `router/index.js:50-57`；`Activation.vue:134-139`、`:36-42`、`:247` |
| 2 | 产品实际是一个渠道池，接三个工具，外加本机用量。首屏只讲了其中一块。 | 侧栏客户端组 `MainLayout.vue:87-106`；`README.md:3`；托盘里有 Claude Code / Codex 子菜单 `internal/app/runner_tray.go:67-70` |
| 3 | 首屏句式和免费竞品雷同，都是「用自己的 Key 驱动 / 使用 Cursor」，给不出付费理由。 | 竞品首屏（建议稿引用，未复核） |
| 4 | **「接管 Cursor 的模型」说过头了**：Tab 补全、提交信息生成等 procedure 仍然回源 Cursor 官方；本机模式下回源请求的 Authorization 会被换成本机占位 token（`cursor@ai.com`）。中继期间 Tab 补全很可能失败（推测，待真机验证）。 | `internal/backend/host.go:547-557`；`upstream/client.go:91-97`；`runtime/defaults.go:5` |
| 5 | 至少 3 处文案与代码**相反**，另有至少 6 处**遗漏或误导**（详见 §3.2）。 | `Guide.vue:15`、`:21`、`:53`；`StepApply.vue:27` 等 |
| 6 | 「接管」一词在 H1 的三种外语译法里都带敌意：en「take over」、ru「перехватите」、ja「引き継ぐ」（最后一个语气较中性）。ja 状态词又用了「接収」（没收）。 | `en-US.json:43`、`ru-RU.json:43`、`ja-JP.json:43`、`:236`、`:269`、`:411`、`:659` |

（删掉了建议稿里「用量代码行数比 Cursor 转发代码多」这条论据：行数衡量的是工程成本，不代表用户价值。见 §11。）

### 2.2 推荐定位

**一句话定位**：VibeOne 是装在你电脑上的模型中继。你自己的 Key 和渠道在一处管理，按协议接入 Cursor、Claude Code 和 Codex；请求从这台电脑直接发往你选的渠道。

**激活页 H1 与副标题（最终推荐）**

| | 中文 | English |
|---|---|---|
| H1 | 用你自己的 Key，接入 Cursor、Claude Code 和 Codex | Bring your own keys to Cursor, Claude Code and Codex |
| 副标题 | 渠道和模型在一处管理，按协议分给各个工具。Key 只存在这台电脑上，模型请求从这里直接发往你选的渠道。 | Manage providers and models in one place and assign them to each tool by protocol. Your keys stay on this computer, and model requests go straight from here to the providers you choose. |

**备选 H1**
- A「一处管理模型渠道，接入 Cursor、Claude Code 和 Codex」（EN: One place for your model providers — in Cursor, Claude Code and Codex）。主语是「渠道管理」，更偏中立工具的口吻，但少了用户最熟悉的名词「Key」。
- B「Cursor、Claude Code、Codex，都用你自己的 Key」（EN: Cursor, Claude Code and Codex, all on your own keys）。更口语，适合 README 或发布帖的标题。

**为什么选推荐版**
1. **保留「用你自己的 Key」**：这是新用户最熟悉的具体名词，也和现有标题一脉相承。老用户换版本时不会以为换了产品。
2. **用「接入」，不用「接管」**：Cursor 的 Tab 等链路不在接入范围内（§2.1 #4）；「接管」只留在 Claude Code / Codex 页，在那里它是准确的状态词。
3. **副标题里写明「按协议分给各个工具」**：Claude Code 只能绑 Anthropic 协议渠道，Codex 只能绑 OpenAI 兼容渠道（`clientBindings.js:15-18`），「配一次三处共用」今天不成立。
4. **只说「模型请求」直接发往渠道**：Cursor Agent 的联网搜索由 VibeOne 在本机代为请求百度或 DuckDuckGo（`bridge.go:589-600`），不算「发往你的渠道」。
5. **副标题不提用量**：用量页只覆盖 Claude Code / Codex（`usageState.js:12`）。Cursor 的费用是另一套估算，而且全部按 Opus 单价算（`CursorStatCards.vue:24`）。用量放进能力卡 3，单独限定范围。
6. **H1 做成一个 i18n 单元**：去掉 `<br />`，否则会被切成两个翻译键（`7ccea467933d066b` / `120e6e68d4230987`），ja 和 ru 没法调语序。换行交给 `max-width` 控制；`text-wrap: balance` 只作渐进增强，因为 macOS 12 的 WebKit 不支持（`build/darwin/Info.plist:23-24`）。

**文案分量（定性）**：Cursor 是独家、也是付费的锚点，在能力卡里排第一，但不独占标题。Claude Code / Codex 走的是官方支持的自定义端点，是面向「多工具用户」的附加价值。用量是回访理由。安全和隐私不上首屏，放进指南，承诺都要能链到「联网清单」。建议稿里「40 / 25 / 25 / 10」这组百分比没有数据来源，已删除。

### 2.3 定位成立的前提（不满足，承诺就会落空）

| 前提 | 现状 | 不满足时的写法 |
|---|---|---|
| Claude Code 找得到 Anthropic 协议渠道 | 58 条预设里 anthropic 只有 6 条（global 1 条、relay 5 条）；cn 区 15 条全是 openai | 这不是死路：AiHubMix、New API 等中转站在国内可用。缺的是 DeepSeek、GLM、Kimi 等厂商官方的 Anthropic 端点，属于 PM 研究 #4.2 的数据补丁。指南必须写明「按协议分配」 |
| 接管的还原语义可信 | 恢复是整份回滚，快照永不刷新（`snapshot.go:82-84`） | 两个工具都如实披露；Codex 另标 Beta（§4.4） |
| 用量能说成「一处看」 | Cursor 用量在 Cursor 页，口径不同 | 对外不说「统一看板 / 一本账」 |
| 「不收集你的数据」可信 | OTel 默认开启并写进 CLI 配置（§3.1 C1） | 改好之前，信任条不写「无遥测」 |

---

## 3. P0：分三列，不修不发

### 3.1 P0-代码：不修，文案就写不出真话

| # | 问题 | 证据 | 改法 | 工时参考 |
|---|---|---|---|---|
| C1 | **OTel 默认开启，未经同意就改写 CLI 配置**。<br>- `~/.claude/settings.json` 会被写入 14 个键，包括 `CLAUDE_CODE_ENABLE_TELEMETRY=1`、`OTEL_LOG_TOOL_DETAILS=1`。<br>- `~/.codex/config.toml` 会被写入 `[otel]` 段，还带 `log_user_prompt = true`，与 Claude 侧为 facts-only 刻意去掉 prompt 日志的做法不一致。<br>- 用户没点过「开始接管」也会被写入。本机观察：应用未运行时这些键仍在，请求头还是改名前的旧名。 | `usage/types.go:177`；`overlay/claude.go:155-175`；`overlay/codex.go:72-81`；本机 `~/.claude/settings.json` | 默认关闭；第一次打开用量页时说明「只导出到本机 127.0.0.1:18082」并征得同意；设置页挂出开关（`state/usageSettings.js` 已有能力，界面没挂）；Codex 去掉 `log_user_prompt`；清理改名前的残留键 | 1–2 人日（推测） |
| C2 | **Cursor 设置删键不还原，还波及不用 Cursor 的人**。<br>- 服务每次启动，只要证书没装就走清理分支，删掉用户自己的 `http.proxy`、`cursor.general.disableHttp2` 等 5 个键（国内配 Clash 的用户很常见）。<br>- 写入时直接覆盖原值、不备份；settings.json 解析失败会被直接删除；整个文件重写后注释丢失。<br>- macOS 上 `launchctl unsetenv NODE_EXTRA_CA_CERTS` 会抹掉用户原来的值。<br>- `lifecycle_start.go:144` 的注释说「不会误伤用户配置」，本身不对。 | `lifecycle_start.go:151-171`；`settings.go:22-28`、`:83`、`:106`、`:143-160`、`:203-209` | 写入前记下原值，还原时写回；用户从没启用过 Cursor 接入（从未装过证书）时不碰 Cursor；解析失败时只跳过并提示，不删文件 | 1–2 人日（推测） |
| C3 | **CLI 接管快照永不刷新**：停止或退出时整份恢复成「第一次接管前」的版本，连停用接管之后用户做的修改也会被覆盖；每次恢复还新增一份 `.bak`（含 OAuth token），永不清理。 | `snapshot.go:82-84`；`internal/client/lifecycle_stop.go:31-44`、`:114-119`；`internal/clients/fsutil.go:15-25` | 按 PM 研究 #2 阶段 A：恢复成功后清掉快照记录；备份只保留最近 N 份；Claude 侧改字段级恢复 | 2–3 人日（PM 研究） |
| C4 | **授权失效后，应用内没有退出路径**：<br>- 路由把所有页面挡到 `/activate`。<br>- 托盘菜单没有「移除证书」。<br>- 停止服务、退出应用都不会移除根证书。 | `router/index.js:50-57`；`runner_tray.go:60-76`；`lifecycle_stop.go:13-87` 全程没有信任库操作 | 在激活页和托盘加「移除证书并还原全部改动」入口，不受授权闸门限制；README 写明手动清理步骤（钥匙串或 certmgr、`~/.vibeone` 各文件） | 1–2 人日（推测） |
| C5 | **设备指纹包含主机名**：主机名一变就进入 blocked，重新激活还会多占一个名额。用户截图里的 blocked 很可能就是这个原因（推测）。 | `fingerprint.go:27-28`；`seal.go:14-19`；`manager.go:170-171` | 按 PM 研究 #3：去掉主机名，加持久化随机盐兜底，哈希后再上送 | 0.5–1 人日 |
| C6 | **apiKey 在 WebView localStorage 里有第二份明文**：删掉 `~/.vibeone` 也删不到它。 | `appState.js:1398-1424`、`:1007-1010` | 写入前剔除 apiKey，启动时覆盖一次，清掉存量 | 0.5–1 人日 |

另有两项已列在 PM 研究 #1、#3，本稿只重申它们是文案的前置条件：**macOS 公证**（不公证，就只能保留教用户绕过 Gatekeeper 的文案）；**本机端口加固**（18081 不校验占位 key，本机任何进程都能拿它花用户的 Key；`normalizeListenAddr` 也不强制回环地址，见 `config/types.go:221-238`、`relay/claude.go:22-43`）。

### 3.2 P0-文案：与代码不符或误导，现在就能改

| # | 位置 | 现 | 问题 | 改（在 C 系列修复之前的如实版） |
|---|---|---|---|---|
| W1 | `Guide.vue:15` | …VibeOne 没有服务端，也就无从上传。 | 相反：有授权服务器，激活和心跳会上送设备信息（`manager.go:262-269`、`:343-347`） | 见 §4.2 G1 |
| W2 | `Guide.vue:53` | Key 不出本机，请求不过任何第三方服务器。 | 相反：Key 必须随请求发给渠道，渠道本身可能是 OpenRouter 或中转站；联网搜索还会访问百度和 DuckDuckGo | 见 §4.2 G2 |
| W3 | `Guide.vue:21` | 只改用户级配置……随时一键还原。 | 相反：装的是系统级根证书；Cursor 设置被删键而不是还原 | 见 §4.2 G3 |
| W4 | `StepApply.vue:27`、`TakeoverClient.vue:86` | 停用接管或退出应用时自动还原 | 误导：是整份覆盖回首次接管前的版本 | 见 §4.4 T1、T2 |
| W5 | `ClientDetailPanel.vue:176`、`TakeoverControls.vue:73` | 还原成接管前的样子，它会回到官方直连 | 误导：用户接管前本来指向第三方网关时，还原后也不是「官方直连」；同样是整份覆盖 | 「将把 {工具} 的配置文件恢复成第一次接管前的版本，你配置的渠道不再对它生效。」 |
| W6 | `CursorCertificateCard.vue:25-33`，4 份字面量 | 两者都在停止服务或移除证书时自动还原 | 误导：settings.json 是删键、不还原原值；少写了 Cursor 账号会显示为 `cursor@ai.com` | 见 §4.4 |
| W7 | `CursorAccountCard.vue:12` | …也不会改变 Cursor 客户端当前登录的账号。 | 字面上说的是「这次登录」，本身不错；但它没提中继期间账号会被替换，属于遗漏误导 | 见 §4.4 |

### 3.3 P0-死路：用户走进去就出不来

| # | 位置 | 问题 | 改 |
|---|---|---|---|
| D1 | 到期状态 `Activation.vue:142-146`，设置页 `Settings.vue:119` | 唯一的按钮「前往续期 →」打开的是代码注释里写着「尚未上线」的页面（`keys.go:18-19`）；到期分支排在 `canRetryOnline` 之前，所以到期后没有手动校验入口 | 主按钮改成「我已续期，立即校验」（调 `refreshLicense`）；次按钮「如何续期」弹窗说明渠道（需要拍板，见 §10 决策 2）；续期页上线前，隐藏外链 |
| D2 | blocked 状态 `Activation.vue:149-151` | 截图原文「本地授权凭据校验失败，请重新输入激活码。」这句写死在前端，后端返回的具体原因被丢掉（`manager.go:170-183` 有 4 个分支、3 种文案）；淡红底对画布的对比度约 1.01:1，看起来像软件坏了 | 保留 danger 语义，改用仓库已有的写法 `border border-danger-edge bg-danger-surface`（`Relay.vue:197`）；文案见 §4.1 A4 |
| D3 | 未激活时的激活页 | 没有购买、试用或支持入口（全仓 grep 不到「购买」）；后端报错却说「请联系客服」（`manager.go:565`）；指南也被闸门挡住，信任条里的「联网清单 →」点了没有去处 | 路由放行 `/guide`（纯静态说明页，不涉及授权能力）；加「遇到问题」的支持渠道；购买入口待拍板（§10 决策 2）；PM 研究 #4.4「未激活也能配置渠道并测速」一并决策（§10 决策 1） |

### 3.4 P0-首屏（用户这次的核心诉求）

- **H1 与副标题**（§2.2）：纯文案，成本低，这周就能改。
- **指南 H2**（§4.2 G4）：同上。
- **激活页右栏**从「Cursor 四步」换成「三项能力」：定为 **P1**，并且必须和「去处」同一个 PR（侧栏「指南」入口、指南按工具分路）。激活后会直接跳到 `/relay`（`Activation.vue:71`），此时没有任何上手引导；指南目前只能从设置页进（`Settings.vue:195-205`）。

---

## 4. 分页改动清单

### 4.1 激活页 `frontend/src/views/Activation.vue`

| 级 | # | 位置 | 现 | 改 | 依据 |
|---|---|---|---|---|---|
| P0 | A1 | :134-136 | 用你自己的 Key，<br />接管 Cursor 的模型 | 用你自己的 Key，接入 Cursor、Claude Code 和 Codex。做成单个 i18n 单元；「Claude Code」中间用不换行空格 U+00A0，不要用 nowrap 的 span 包（会把句子拆成多个翻译单元） | §2.2 |
| P0 | A1 | :137-139 | 密钥只保存在这台机器上，不改 Cursor 的安装目录。 | 渠道和模型在一处管理，按协议分给各个工具。Key 只存在这台电脑上，模型请求从这里直接发往你选的渠道。 | 「不改安装目录」只对 Cursor 成立，挪到指南 G3 |
| P0 | A4 | :149-151 | 淡红框 + 写死的一句 | 标题：这台电脑上的授权信息无法校验。<br>正文：重新输入原激活码即可恢复，你的渠道和接管设置都还在。重新激活可能会占用一个设备名额，旧的记录可以在弹出的列表里解绑。<br>下面加一行小字，显示后端返回的原因（ink-2）。<br>不写「常见原因是电脑名称变了」，因为这只是推测，C5 修好后也就不成立了。 | `manager.go:170-183`；§3.3 D2 |
| P0 | A5 | :142-146 | 授权已到期 + 前往续期 → | 标题：授权已到期。<br>正文：续期后点「我已续期，立即校验」即可恢复，不用重新输入激活码；你的渠道和接管设置都还在。<br>按钮：主按钮「我已续期，立即校验」，次按钮「如何续期」。输入框折叠成文字链「使用新的激活码」。 | §3.3 D1 |
| P0 | A15 | 页面底部 | 无 | 文字链「移除证书并还原改动」，打开 C4 做出来的还原流程，不受授权闸门限制 | §3.1 C4 |
| P1 | A2 | :247、:36-42、:249-258 | 激活后四步上手 + 四张带编号的卡 | 标签改成「激活后可以做的三件事」；**三行合成一张卡**，卡内用 1px 发丝线分隔，去掉数字徽标；每行前放一个 20px 线性图标（ink-2），不用品牌 logo。文案见下表 | 第 2 步「启动中继」在激活时已自动完成（:70）；第 3、4 步只对 Cursor 有效 |
| P1 | A3 | 回访状态 | 回访用户看到的仍是营销 H1 和新手步骤 | 按状态切换首屏（§8.2）：H1 换成状态句，右栏换成「你的配置都还在」 | 只有本机已有凭据的回访用户才会看到这些状态 |
| P1 | A6 | :154-162 与 :206-213 | 需要联网校验时，两个主按钮同时出现 | 只留「立即校验」一个主按钮；输入框折叠成「改用其他激活码」 | 一屏只放一个主动作 |
| P1 | A7 | 输入框下方 | 没有格式提示 | 激活码在购买凭据里，形如 VBON-XXXX-XXXX-XXXX-XXXX；可以直接粘贴，大小写和短横线都不影响。 | `internal/license/protocol.go:68` 会归一化 |
| P1 | A8 | :206-213 按钮 | `disabled:opacity-50`，禁用态文字对按钮底约 2.04:1 | 保留原生按钮的 48px / 16px 尺寸，不要换成 `Button.vue` lg，那会缩到 38px。禁用态改成实底 `disabled:bg-track disabled:text-ink-2`（设计红队实算约 4.96:1），在 `Button.vue:38` 全局同步。按钮下方加一行辅助文字：输入完整的激活码后可以点击。`shadow-card` 本身是 1px 发丝线，这里没有和 border 叠加，**不算违规**，可以保留。 | `Button.vue:19-23`、`:38`；`global.css:145` |
| P1 | A9 | 按钮下方 | 没有任何求助入口 | 「遇到问题：{支持渠道}」；「还没有激活码？{购买入口}」等决策 2 拍板后再显示 | §3.3 D3 |
| P1 | A10 | 左栏底栏上方的空白 | 无 | 信任条（ink-2，12.5px）：无广告 · 无返利链接 · 不收集你的使用数据 · 更新由你手动安装 · 联网清单 →<br>**前置条件**：C1 落地、`/guide` 放行、联网清单上线。不写「无遥测」：授权心跳会上送设备信息，写了会被抓包戳穿。不写「更新只在你点击时」：服务端可以返回 `upgrade_required`（`manager.go:574-578`） | 产品原则见 CLAUDE.md |
| P1 | A11 | :74 | 后端的中文错误原样显示 | 后端返回错误码，前端按码映射成本地化文案。`APIError` 已经带 code（`manager.go:559-580`），但会改动绑定接口的结构，需要前后端一起改。「此设备已被封禁，请联系客服」改成「此设备已停用，请联系 {支持渠道}」 | 非中文系统默认 en-US（`i18n/config.js:4`） |
| P1 | A16 | :259-261 hero | 放在右栏底部 `mt-auto`；默认 1360×840 窗口下右栏高约 874px（按类名估算），首屏看不全 | 移到右栏顶部，显示高度约 150px；alt 改成「三个编程工具经本机中继连到多个渠道的示意图」 | 820×600 窗口实测插画顶部落在 y=766（审计员实测） |
| P2 | A12 | :247、:216 | 11.5px 小标题和底栏用 ink-3 | 改用 ink-2（ink-3 对 sidebar 约 2.79:1，ink-2 约 5.60:1）；全仓 ink-3 的系统性误用见 §4.3 | `design_theme_v2/build_palette.py:169-171` 规定 ink-3 只用于占位符和轴标 |
| P2 | A13 | :124 | 固定两栏；820 宽时 H1 最后一行只剩「型」一个字 | 窗口窄于 1024 时改成单栏，右栏折到下方；H1 在窄窗用 30px | 新 H1 更长，溢出会更严重 |
| P2 | A14 | 输入框 | `min-w-[360px]`，820 宽时 placeholder 被截断 | 改成 `w-full max-w-[440px]` | — |

**A2 三项能力的文案**

| 行 | 标题 | 正文 |
|---|---|---|
| 1 | 接入 Cursor | 在 Cursor 页安装一张系统信任的本机根证书（需要管理员授权），再完全退出并重开 Cursor（macOS 按 ⌘Q，Windows 关掉全部窗口），模型下拉里就是你自己的模型。按 `isWindows` 分两句写。 |
| 2 | 接入 Claude Code 与 Codex | 选一个协议匹配的渠道，VibeOne 改写它们的配置，指向本机中继。之后在菜单栏托盘里就能换渠道。（依据 `internal/app/tray_clients.go:39-41`） |
| 3 | 看清本机用量 | 扫描 Claude Code、Codex 在这台电脑上的历史记录，按模型和项目估算 token 与费用，不接管也能看。Cursor 的用量在 Cursor 页单独统计。（「不接管也能看」要等 C1 改成默认关闭后才成立） |
| 卡下小字 | — | 服务在激活后自动启动。只用 Claude Code / Codex 的话，不需要安装证书。（C2 修好前，这句会让人以为对 Cursor 毫无影响；C2 落地后才能上线） |

排序：Cursor 保持第一，因为它是独家、也是付费的锚点。新用户红队建议把「用量」提到第一，本稿没有采纳，理由见 §11。

### 4.2 指南页 `frontend/src/views/Guide.vue`

| 级 | # | 位置 | 现 | 改 |
|---|---|---|---|---|
| P0 | G1 | :13-15 | Key 只存在本机 / …VibeOne 没有服务端，也就无从上传。 | 标题：Key 只存在这台电脑上。<br>正文：API Key 保存在本机 ~/.vibeone/config.yaml（仅本人可读），只随模型请求发给你配置的渠道。VibeOne 的授权服务器负责激活、定期校验和停用授权，不接收 Key，也不接收对话内容。完整去向见下方「联网清单」。<br>C6 修好之前，追加一句：界面还会在本机的 WebView 存储里缓存一份配置。 |
| P0 | G2 | :52-54 | Cursor 的模型请求经本机代理转发到你配置的 Provider。Key 不出本机，请求不过任何第三方服务器。 | 挪进 hero 正文（见 G4），改写为：模型请求从这台电脑直接发往你选的渠道，不经过 VibeOne 的服务器。 |
| P0 | G3 | :19-21 | 不动 Cursor 安装 / 不 patch 二进制、不注入插件，只改用户级配置……随时一键还原。 | 标题：不 patch Cursor，改了什么都列在这里。<br>正文：不改 Cursor 的程序文件，也不装插件。接入 Cursor 会改动四处：<br>① 一张系统信任的本机根证书。macOS 写入管理员信任设置；Windows 写入本机根证书存储，影响这台电脑的所有用户。<br>② Cursor 设置里的 5 个代理项。<br>③ Cursor 的登录缓存。中继期间，设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Cursor 的付费权益。<br>④ macOS 上的用户级环境变量 NODE_EXTRA_CA_CERTS，这次登录会话里的 Node 应用都会读到它。<br>停止服务会撤下代理项并恢复登录缓存；证书需要在 Cursor 页单独移除。<br>C2 修好之前，把「撤下代理项」改写为：会删除这 5 项，包括你原来自己设置的值。 |
| P0 | G4 | :48-51 | kicker「LOCAL RELAY」，H2「把你自己的模型，<br />接进 Cursor」 | H2：你的渠道，接入 Cursor、Claude Code 和 Codex（单个 i18n 单元）。<br>正文：在「模型」页添加渠道（Provider）。Cursor 通过本机代理和一张本机证书接入；Claude Code 与 Codex 通过改写各自的配置文件接入，按协议选用渠道。模型请求从这台电脑直接发往你选的渠道，不经过 VibeOne 的服务器。<br>kicker 保留。 |
| P1 | G5 | :31-36、:79 | 「上手四步」全是 Cursor | 改成按工具分路的页签，用 `SegmentedControl.vue`（§8.3）。这是新功能，不是文案修正，放 P1，和激活页 A2 同一个 PR |
| P1 | G6 | :26-27 | 接任意模型渠道 / …混着用也行。 | 标题：按协议接你自己的渠道。<br>正文：支持 OpenAI 兼容与 Anthropic 两种协议，官方 API、OpenRouter、中转站、自建网关都能接。Cursor 两种都能用；Claude Code 只用 Anthropic 协议渠道，Codex 只用 OpenAI 兼容渠道（暂不做协议互转）。 |
| P1 | G7 | :55-61 CTA | 永远显示「接入第一个 Provider →」 | 没有渠道时显示「添加第一个渠道 →」，跳到 `/models?edit=-1`；已有渠道时显示「看各工具怎么接 ↓」，锚到分路区。这样能打断和模型页空态「看指南」之间互相跳转的环 |
| P1 | G8 | 新增区块 | 无 | 联网清单，全文见 §5 |
| P0 | G9 | 页脚新增，**配合仓库恢复 LICENSE** | 无 | VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。部分代码源自 cursor-byok（MIT，© leookun）。渠道预设数据源自 EasyAIConfig provider-catalog（`providerPresets.js:1`，许可待核实）。 |
| P2 | G10 | :13、:19、:25、:64 alt | 「自带 Key」「不改安装」这类标签 | 改成描述句 |
| P2 | G11 | :69-70 | 插画 `h-24` 放在 118px 的凹槽里，渲染出来的线宽约 0.5px | 按 §7.1 重新出图；过渡期先放大到 `h-[104px]` |
| P2 | G12 | 新增三格 | 无 | 用量 → / 模型测速 → / 托盘换渠道：整格可点，只放线性图标，不配插画 |

**LICENSE 的处理**：git 里 `LICENSE` 处于已暂存删除状态（`git status` 显示 `D  LICENSE`），仓库里也没有 NOTICE。MIT 要求在分发物里保留完整的许可文本，在页脚写一句声明不够。所以这一项是 **P0**：恢复 LICENSE，或另建第三方声明文件并打进安装包。

### 4.3 侧栏、中继页、模型页与全局组件

**侧栏** `frontend/src/layouts/MainLayout.vue`

| 级 | 位置 | 现 | 改 | 依据 |
|---|---|---|---|---|
| P1 | 设置项上方（约 :217） | 没有指南入口 | 加「指南」，图标 `mdi--book-open-outline`，高 42px，和「设置」同规格 | 激活页删掉步骤后，指南是它们的去处 |
| P1 | :60 | 分组标题「共用」 | 去掉第一组的标题，只保留发丝线分隔 | 英文 Shared 不好理解 |
| P1 | :88 | 客户端 | 编程工具 | 界面上不用工程词（§6） |
| — | `BrandMark.vue` | 随主题反色 | **不改**。改成常量深底的话，在夜幕侧栏 #0E100E 上对比度只有约 1.17:1，方形轮廓会消失 | 设计红队 D7 |

**中继页** `frontend/src/views/Relay.vue`

| 级 | 位置 | 现 | 改 |
|---|---|---|---|
| P1 | 顶部徽标 `uiClients.js:59-63` | 只用 CLI 的用户没装证书时，徽标显示黄色「运行中 · Cursor 未接入」，而这正是他们激活后的第一眼 | 证书没装、也从没装过时：徽标显示「转发中 · {n} 个工具已接入」，Cursor 那一项单独显示为 idle 灰 |
| P1 | 侧栏 Cursor 点 `uiClients.js:25-30` | untrusted 状态显示成 warn 黄 | 「从没装过证书」显示 idle 灰 +「未接入 · 去安装」；warn 只留给「装过但失效或有残留」。不新增持久化状态，只拆分 `caState` 的取值（untrusted 与 needs_attention 已经分开了）。如果后端的 untrusted 分不出「从没装过」和「装过被删」，就需要后端补一个字段（推测） |
| P1 | :63 | {0} / {1} 个客户端已接入 | {0} / {1} 个工具已接入 |
| P1 | :76-77 | 代理 127.0.0.1:18080 Cursor；中继 127.0.0.1:18081 Claude / Codex | Cursor 端口 127.0.0.1:18080；Claude Code · Codex 端口 127.0.0.1:18081 |
| P1 | :164、:180 | 本地服务 / 上游渠道 | 本机中继 / 你的渠道 |
| P1 | :191 | `{{ n }} 模型`（文本节点分开，en 会显示成「12 Model」） | 整句模板「{0} 个启用模型」 |
| P1 | :209 | …—— 去 Cursor 页安装 → | 还没安装本机证书，你的模型暂时不会出现在 Cursor 里 —— 去安装 → |
| P1 | :220 | Cursor 已关闭本地中继，正直连官方上游 | 你已为 Cursor 关闭中继。「直连官方」这个说法要先真机验证：关闭中继不会还原 Cursor 账号，Cursor 仍带着本机占位 token 发请求，官方可能会拒绝（`upstream/client.go:91`，推测） |
| P1 | :239 | 管理客户端 →（实际只跳到 Cursor 页） | 管理 Cursor 接入 → |
| P1 | 新增 | 无 | 「开始使用」清单（§8.4）。只做导航，不写配置。收起状态存在前端 localStorage 里，不进 config，所以不违反中继页「只读」的约定（`Relay.vue:125` 注释） |
| P2 | 服务未启动的空态 | 空白 | 放 `step2.png`。**不另加**「启动服务」按钮，页头已经有一个（`Relay.vue:119`） |

**模型页** `frontend/src/views/Models.vue` 与 `LocalAccountCard.vue`（P1）

| 位置 | 现 | 改 | 依据 |
|---|---|---|---|
| Models.vue:94 | 所有 Anthropic 协议渠道都显示多色的 Claude logo，第三方中转站也一样；OpenAI 协议显示 OpenAI logo | 换成中性的协议标识，比如文字徽标「Anthropic 协议」「OpenAI 兼容」，或同形的线性图标 | 暗示有官方关联，和 G9 的独立声明矛盾；多色 logo 也绕开了 token 体系 |
| Models.vue:359 / :388 / :394 | 新增 Provider / 还没有 Provider / 添加第一个 Provider | 新增渠道 / 还没有渠道 / 添加第一个渠道 | §6 |
| Models.vue:395 | 看指南 | 各工具怎么接 → | 跳到 `/guide` 对应的页签 |
| Models.vue:387 | 「+」方块 | `models.png`，宽 240px | — |
| Models.vue:378-381、:67-68 | 「本机 Codex 账号」卡常驻第一位；本机登录过 Codex 时，空态整块被隐藏 | 移进「新增渠道」抽屉的预设列表，叫「本机 Codex 登录（实验）」；`showEmptyState` 只数非 local-codex 的渠道 | PM 研究把它定为账号作废风险高、不主打 |
| LocalAccountCard.vue:123 | 启用为渠道 | 「添加为渠道（实验）」，启用前弹一次说明：这不是 OpenAI 公开的 API 用法，频繁调用可能让登录失效，失效期间 Codex 命令行也用不了。 | 用户记忆：密集探测曾让登录态被服务端作废 |
| Models.vue:269 | …Cursor 的模型列表随即更新。 | …正在用它的工具（Cursor、Claude Code、Codex）会立刻失去这些模型。 | 删除渠道时不检查客户端绑定 |

**全局视觉组件**

| 级 | 位置 | 现 → 改 | 依据 |
|---|---|---|---|
| P1 | `field` token（`build_palette.py:57`；`global.css:75`、`:160`） | 输入框底色对画布：日光约 1.07:1，夜幕 #141613 对 #131513 约 1.01:1，激活码输入框几乎看不见 → **在调色板里修 `field`**，重跑 `emit_css.py`。不要给全局 `Input.vue` 默认加 `hairline-strong` 边框：那样对画布也只有约 1.36 / 1.53:1，达不到 3:1，还会波及全应用的输入框 | 设计红队 D4 |
| P1 | `UsageLocal.vue:222`；`ScanBanner.vue:39`、`:55` | `text-accent-deep` 压在 accent-tint 上 → 改 `text-accent-ink`（约 2.41:1 → 4.67:1） | 审计员实测 |
| P1 | 一色一义 | `usageLocalModel.js:76-80`：费用改 `text-cost-ink`，活跃时长改 `text-ink`，缓存改 `text-cache-ink`（现在是 ink-3）；`CursorAccountCard.vue:18` 头像的 `bg-info` 改中性色；`Models.vue:356`「测试全部」图标的 `text-warn-ink` 改 ink-2 | CLAUDE.md「一色一义」 |
| P1 | 证书未装时的强调 | 用 **warn** 左竖线，不用 accent。accent 在侧栏表示「当前选中」（`MainLayout.vue:199`）；`Settings.vue:29` 的「已激活」徽标用 accent 也属于同一类问题，一起改 | 设计红队 D6 |
| P2 | `Relay.vue:160`、`AliasTranslatorStrip.vue:76` | 删掉非焦点用途的 `shadow-[0_0_0_…]` 光晕，已有 border 的就不再叠 | 零阴影规则 |
| P2 | `UsageBarChart.vue:104` | 它没有 border，光晕是唯一的悬停指示 → 改成 1px 实线描边，不要直接删 | 设计红队 D5 |
| P2 | `shadow-ring` / `shadow-ring-danger`（15 处，`tailwind.config.cjs:176-177`） | 焦点指示必须保留，可以改成 `outline` 实现，不能删 | 可访问性 |
| P2 | `text-ink-3` 共 139 处 | 系统性误用（正文、底栏、说明文字）→ 单独立项全量审计。本稿新增的文案一律不用 ink-3 | `build_palette.py:169-171` |
| P2 | 错误框有 4 种写法 | 新建 `components/ui/Alert.vue`，tone 分 danger / warn / info，固化 `border-{tone}-edge bg-{tone}-surface` | — |
| P2 | `internal/app/runner.go:228-230` | `BackgroundColour 244,248,244` 还是旧 Atrium 的画布色，夜幕用户启动时会先闪一下浅底 → 按当前主题取 canvas 值（日光 #F7F7F3） | 设计红队 D9 |

### 4.4 客户端页

**Cursor**（`CursorClient.vue` 与 `components/cursor/*`）

| 级 | 位置 | 现 | 改 | 依据 |
|---|---|---|---|---|
| P0 | `CursorCertificateCard.vue:25-33`，4 份字面量都要改 | 「只写 Cursor 自己的 settings.json……两者都在停止服务或移除证书时自动还原」 | 接管范围：<br>- 会改动 Cursor 设置里的 5 个代理项（C2 修好前写「停止服务时删除这 5 项，包括你原来自己设置的值」）。<br>- 会改写 Cursor 的登录缓存：中继期间设置页显示本机占位账号和 Ultra 字样，这不代表你获得了付费权益；停止服务后恢复原来的登录。<br>- macOS 上还会设置用户级 NODE_EXTRA_CA_CERTS。<br>- 停止服务**不会**移除证书，需要在这里点「移除证书」。<br>注意：每改一段都要同步 4 份字面量，是刻意冗余（:19-25 注释），翻译量也要 ×4。 | `state_db.go:19-21`；`settings.go:143-160`；`lifecycle_stop.go:13-87` |
| P1 | 重开提示 RESTART_NOTICE | 只讲了模型 | 追加：重开后 Cursor 显示的账号会变成本机占位账号，这是中继期间的正常现象；停止服务后恢复。**前置条件**：先把占位邮箱从 `cursor@ai.com` 换成保留域名（例如 `local@vibeone.invalid`）。ai.com 是真实域名，推测不归 VibeOne 所有 | `runtime/defaults.go:5` |
| P1 | `CursorAccountCard.vue:12` | 见 W7 | 标题加「（可选）」，默认不引导登录。正文：中继期间 Cursor 显示的是本机占位账号；插件市场、Skills 与 MCP 需要一个真实的 Cursor 账号，只在这里单独登录。这次登录不会改变 Cursor 窗口里显示的账号，也不影响模型转发。注意：同一台电脑会同时发出占位身份和真实账号的请求，Cursor 可以把两者关联起来。 | `internal/backend/host.go:834-851` |
| P1 | 接入方式卡 / FAQ | 没说接管边界 | 接入的是 Chat 与 Agent 的模型列表和对话；Tab 补全、提交信息生成不经过你的渠道。中继期间它们能不能用，**发布前真机验证**，界面上不写「以实测为准」 | `host.go:547-557` |
| P1 | CursorClient.vue:76-81 | 证书卡排在接入方式卡和账号卡后面 | 证书没装时，证书卡置顶，加 **warn** 左竖线 | — |
| P1 | 证书卡（Windows） | 看起来像已完整支持 | 标 Beta，确认弹窗第一行写 certmgr.msc 的手动删除方法 | `docs/cursor-ca-real-machine-verification.md` 的清单一项都没勾 |
| P1 | `local_ca.go:147-163` | 根证书有效期 10 年，没有 Name Constraints（EKU 已经限定只能做 serverAuth，这点要公平写出来） | 加 `PermittedDNSDomains: ["cursor.sh"]`。MITM 本来就只解密 `*.cursor.sh`，所以成本接近零（主流验证器是否执行根证书上的 Name Constraints，属推测） | — |
| P2 | `CursorStatCards.vue:98` | 按 Opus 价格估算 | 按 Opus 单价粗估，不区分实际模型 | `:24` 调用时没传模型 |
| P2 | `RelayModeCard.vue:18` | 关闭后……直连官方上游……不影响 Claude 与 Codex。 | 关闭后 Cursor 不再经过本机中继，你配置的模型会从 Cursor 里消失；不影响 Claude Code 与 Codex。「直连官方」的说法等真机验证后再写 | `upstream/client.go:91` |
| P2 | `UsageDailyTable.vue:77-78` | 日期按 UTC 归档 | 日期按 UTC 分天（用量页按本地时区） | — |

**Claude Code / Codex**（`TakeoverClient.vue`、`components/clients/*`、`components/clients/steps/*`）

| 级 | 位置 | 现 | 改（C3 修好前的如实版） | 依据 |
|---|---|---|---|---|
| P0 | T1 `steps/StepApply.vue:27` | 原文件先备份，停用接管或退出应用时自动还原。 | 接管会改写 {0}，把 {1} 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，这些文件会整份恢复成**第一次接管前**的版本，这之后你对它们做的修改都会被覆盖（覆盖前的版本另存在 ~/.vibeone/data/usage/clients/backups/）。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。 | `snapshot.go:82-84`；`lifecycle_stop.go:114-119`。强制退出不恢复属推测 |
| P0 | T2 `TakeoverClient.vue:86` | 同 W4 | 用和 T1 同义的页脚版本 | — |
| P0 | T3 Codex 页头 | 没有标记 | 标「Beta」，并列出接管期间会失效的内容：config.toml 被换成一份 10 行的最小配置，你的 MCP 服务器、profiles、审批与沙箱策略、项目信任设置暂时不生效；auth.json 被换成占位 key，ChatGPT 登录暂时从 Codex 里消失。 | `codex.go:41-53`、`:66-78` |
| P1 | TakeoverClient.vue:73-75 | 中继服务未运行，已接管的客户端暂时无法通过本机网关生效。（danger 色） | 本机中继没有运行，{工具} 现在不经过你的渠道；配置已经临时恢复，启动服务后会按开关重新接管。改用 warn 色 | 停服时开关不翻转（`lifecycle_stop.go:31-33` 注释）；「本机网关」是第 5 种叫法 |
| P1 | `steps/StepMapping.vue:33` | 琐碎小活走 Haiku…难题走 Opus。 | Claude Code 的请求里只写档位名（Haiku / Sonnet / Opus / Fable）。下表决定每个档位实际发往你的哪个模型；你在 Claude Code 里用 /model 切换档位，这里的对应关系照样生效。 | `clientBindings.js:11` |
| P1 | `steps/StepChannel.vue:26`、:41 | 渠道池里还没有Anthropic 协议的渠道。 / 去新增渠道 | 还没有 Anthropic 协议的渠道。可以用 AiHubMix、New API 等中转站，或自建网关。按钮「新增一个 Anthropic 协议渠道」，跳转时带上 `type=anthropic` 和返回路径 | 现在跳转不带协议（:29），抽屉默认是 openai（`Models.vue:34`、`:628`） |
| P1 | `clientMeta.js:16`、:28；`ClientSummaryBar.vue:44`；`StepChannel.vue:57` | 多色的 Claude logo、OpenAI logo | 换成中性图标，比如编辑器或终端的线性剪影，或者单色的文字徽标 | 独立产品声明 |
| P2 | `TakeoverControls.vue:95`、:125 | 让用户自己去 backups 目录取回文件、删掉 manifest.json | 接管记录损坏，无法自动还原。你的原配置备份还在：点「打开备份目录」可以手动取回。**不要做「重置接管记录」按钮**，除非它先从备份恢复配置文件，或者检测到占位残留就拒绝重置。否则会把「删 manifest → 下次接管时原配置被当成空文件」这条路径变成一键操作 | `snapshot.go:127-134`；`liveread.go:65-74` |
| P2 | `steps/StepApply.vue:83` | 已经开着的 claude / codex 会话… | 已打开的 Claude Code / Codex 会话还在用旧配置，新开一个终端会话后生效。 | 界面上不露小写的内部 ID |
| P2 | 台阶 ① 渠道选择器下方 | 无 | 以后也可以在菜单栏托盘里直接换渠道，下一条请求就生效。 | `tray_clients.go:39-41` |

### 4.5 用量页 `frontend/src/views/UsageLocal.vue`

| 级 | 位置 | 现 → 改 | 依据 |
|---|---|---|---|
| P0（随 C1） | 第一次打开用量页 | 同意说明：为了实时统计，VibeOne 可以在 Claude Code / Codex 的配置里写入一组导出设置，数据只发到本机 127.0.0.1:18082，不上传。按钮：「开启实时统计」「只扫描历史」 | 披露要放在第一次写入之前，不能等首次扫描横幅 |
| P1 | :167-170 | 页头改成和其他页一致：`px-6 pt-[26px] pb-5 xl:px-10`，h1 26px；副标：「Claude Code、Codex 的本机历史 · Cursor 用量见 Cursor › 用量 →」（后半句做成链接） | 其他页都是 26px（`Relay.vue:108`） |
| P2 | 工程腔文案 | 按下表替换 | — |
| P2 | :174-186 | 「总览 / 明细」改用 `SegmentedControl.vue` | 同一屏里有三种分段控件 |
| P2 | 首次空态 | `own-key.png`（钥匙连着计量表，意思是「你的 Key 在按量计」），宽 320px | §7 |

| 现 | 改 |
|---|---|
| Schema 1–3 历史估算 {0}，共 {1} 次；仅供参考，不计入 observed 命中率。 | 早期版本记录的命中率约 {0}（{1} 次，仅供参考） |
| Read 可观测 / Write 可观测 | 报告了缓存读取的请求 / 报告了缓存写入的请求 |
| 字段缺失归为 unknown，不进入命中率分母。 | 渠道没有报告缓存数据的请求，不计入命中率。 |
| 快速统计正在出数 / 全部数字已精确化 | 正在快速统计，数字很快出现 / 统计完成，数字已是精确值 |

### 4.6 设置页 `frontend/src/views/Settings.vue`

| 级 | 位置 | 改 |
|---|---|---|
| P0（随 C1） | 新增「用量采集」分区 | 挂出已有的开关：扫描本机历史、接收实时用量（会写入导出设置）、检查价格表更新。只做界面挂载，后端能力已经在 `state/usageSettings.js` 里 |
| P0（随 D1） | :119 | 「前往续期 →」按 A5 同步修改 |
| P1 | 「关于」卡（:178-207） | 加独立产品声明（和 G9 同文）、「第三方声明」入口、「本机数据与联网清单」入口 |
| P1 | 新增「还原」入口 | 「移除证书并还原全部改动」，和 C4 是同一个流程 |
| P2 | :159-160 | 设置目录 → 数据目录，小字：~/.vibeone · 配置、Key、证书与用量数据 |

### 4.7 README `README.md`

| 级 | 位置 | 改 |
|---|---|---|
| P1 | :3 | VibeOne 是装在你电脑上的模型中继（Local Relay）：用你自己的 Key 和渠道，按协议接入 Cursor、Claude Code 和 Codex；请求从这台电脑直接发往你选的渠道。 |
| P1 | :5 | API Key 和用量数据只保存在本机（~/.vibeone）；无广告、无返利链接，不收集你的使用数据。VibeOne 会联网的场景都列在「联网清单」一节。**不写**「只在 N 种情况下联网」 |
| P1 | :10 | 中继页只读，显示运行状态和各工具的接入情况；直连开关在 Cursor 页，只影响 Cursor |
| P1 | :12 | Claude Code 改写 ~/.claude/settings.json；Codex 改写 ~/.codex/config.toml 与 auth.json（Beta）；停止服务时，配置整份恢复成首次接管前的版本 |
| P1 | :13 | 保留「明细」（`UsageLocal.vue:255` 的 RecordsTable 就是按天明细），改写为「按天、按工具 / 模型 / 项目的明细」；注明只覆盖 Claude Code / Codex |
| P1 | 新增「平台」 | macOS：主力平台，「移除证书」流程修复后还没在真机上验证（`docs/cursor-ca-real-machine-verification.md` 0.1 项）；Windows：Beta；Linux：不提供安装包 |
| P1 | 新增「联网清单」 | 和 §5 同一张表 |
| P1 | 新增「完全卸载」 | 移除证书 → 停用接管 → 删除 ~/.vibeone。并列出会残留的敏感文件：`ca.key`、`cursor-auth-backup.json`、`cursor-account.json`、codex auth 的 `.bak`、WebView 本地存储 |
| P1 | 新增「声明」 | 和 G9 同文；恢复 LICENSE |

### 4.8 打包物

| 级 | 位置 | 现 | 改 |
|---|---|---|---|
| P0 前置 | 公证 | 未公证 | 按 PM 研究 #1。公证之前，保留 DMG 里的 xattr 脚本路径：弹出「已损坏」时，「隐私与安全性」里不一定有「仍要打开」（推测，没有真机验证） |
| P1 | `build/dmg-extras/make_background.py:106-110` | 打开时提示「已损坏」？… | 标题：首次打开被 macOS 拦下？正文保留脚本路径，另加一行「也可以在 系统设置 → 隐私与安全性 里点『仍要打开』（如果出现这个按钮）」，并附一行英文 |
| P1 | make_background.py:30-36 | 手抄的旧 Atrium hex，注释却写着「与 global.css 同值」 | 改成读取 `design_theme_v2` 的输出，不再手抄；面板改成直角 + 1px hairline |
| P1 | `build/config.yml:8`、:10；`build/linux/desktop:4`；`build/windows/info.json:9-12` | 描述字段全写「VibeOne」 | 中文：Cursor、Claude Code、Codex 的本机模型中继。英文：Local model relay for Cursor, Claude Code and Codex |
| P2 | `提示损坏？点我.command` | 文件名 | 改成「首次打开帮助.command」，公证后删除 |
| — | `build/appicon.png`、`build/tray.png` | 品牌标记「一道脉冲」 | 保留。它和 Cursor 无关，天然适配多工具的定位 |

### 4.9 Go 侧文案（不走前端翻译流程）

| 位置 | 现 | 改 |
|---|---|---|
| `internal/app/tray_clients.go:36` | 暂无兼容 Provider | 没有协议匹配的渠道 |
| `internal/app/runner_tray.go:62-76` | 启动服务 / 停止服务 / 检查更新… | 增加「移除证书并还原改动」（C4）；托盘文案纳入术语表 |
| `internal/license/manager.go:565` | 此设备已被封禁，请联系客服 | 此设备已停用，请联系 {支持渠道} |
| `internal/license/manager.go:559-595` | 全是中文字面量 | 返回错误码，由前端映射（A11） |

---

## 5. 联网清单（指南 G8、README、设置页共用一张表）

原则：做成「目的地 / 什么时候 / 发送什么 / 能否关闭」四列的表，不写「只在 N 种情况下联网」这种把话说死的句子。

| 目的地 | 什么时候 | 发送什么 | 能否关闭 | 依据 |
|---|---|---|---|---|
| 你配置的渠道 | 每次模型请求 | 请求内容 + 你的 API Key | 不能（这是核心功能） | `internal/backend/relay/forward.go:34` |
| 百度，失败时换 DuckDuckGo | Cursor Agent 调用联网搜索时 | 模型生成的搜索词（可能带代码标识符或项目名） | 目前不能。**需要产品决策**（§10 决策 4） | `bridge.go:589-600`；`baidusearch.go:15` |
| 目标网址 | Cursor Agent 抓取网页时 | 对目标 URL 的普通 GET 请求 | 目前不能 | `bridge.go:571` |
| Cursor 官方（`*.cursor.sh`） | Tab 补全、提交信息生成等不经过渠道的请求 | Cursor 原有的请求，但 Authorization 换成本机占位 token | 关掉 Cursor 接入即可 | `host.go:547-557`；`upstream/client.go:91-97` |
| api2.cursor.sh | 在「Cursor 账号」卡里登录后，插件、Skills、MCP 的请求 | 你的 Cursor 账号凭据 | 不登录就不会发 | `internal/cursoraccount/manager.go:35-36` |
| chatgpt.com | 使用「本机 Codex 登录（实验）」渠道时 | 本机 Codex 的 OAuth 凭据与请求 | 不启用这个渠道就不会发 | `internal/backend/agent/model/local_codex.go:25` |
| 授权服务器 | 激活、每次启动、定期校验 | 激活码或授权凭据、设备标识（目前是机器码 + 主机名 + 系统与架构拼成的明文）、设备名、应用版本；服务器能看到 IP。服务器可以下发公告、要求升级、停用授权 | 不能（这是授权制的前提） | `manager.go:262-269`、`:343-357`、`:574-578`；`fingerprint.go:17-31` |
| GitHub | 你点「检查更新」「检查价格表更新」时 | 普通下载请求 | 不点就不会发 | `internal/buildinfo/buildinfo.go:7`；`internal/usage/pricing/update.go:14` |
| 本机 127.0.0.1:18082 | 开启实时用量统计后，Claude Code / Codex 自己往这里发 | 用量指标与工具细节，不出本机 | 可以（C1 做完后） | `internal/usage/otel/config.go:15` |

补充两点：
- 更新源目前指向私有仓库，匿名下载会 404（PM 研究 #1）。联网清单上线前，要先确认「检查更新」真的能用。
- 授权服务器的公告通道已经存在，但前端还没渲染（`appState.js:2074` 只存储、不显示）。上线渲染之前，要先对外承诺「公告只用于授权与安全通知」，并按 PM 研究 #1 要求公告内容带签名。

---

## 6. 术语表与 i18n 约束

**范围**：zh-CN 与 en-US 是规范两列。ja、ru 在 §10 决策 3 拍板之前，按 CLAUDE.md 继续补翻译，但只修已知的错译，不按本表重翻：
- ja：「接収」改为「VibeOne 経由に切り替え」。
- ru：「Перехват」改为「Подключить через VibeOne」。

建议新建 `docs/spec/conventions.md` 收录这张表，并在 `CLAUDE.md` 里用 `@` 引用。

| 概念 | 中文统一叫法 | 停用 | en | 说明 |
|---|---|---|---|---|
| 一组 Base URL + API Key + 协议 | 渠道 | Provider（在中文界面里）、上游渠道、渠道池、本地渠道池 | Provider | 每页首次出现写「渠道（Provider）」 |
| 用户自己的密钥 | Key / API Key | 密钥（和 Key 混用时） | API key | 首屏用「Key」 |
| 渠道协议 | OpenAI 兼容 / Anthropic 协议 | — | OpenAI-compatible / Anthropic | — |
| 第三方转售渠道 | 中转站 | 单独用「中转」 | API reseller | 英文不用 relay，免得和产品自己的 Relay 撞词 |
| VibeOne 在本机运行的服务 | 本机中继 | 本地中继、本机网关、本地服务 | local relay | 端口分别叫 Cursor 端口（18080）、Claude Code · Codex 端口（18081）；另有 18082（本机用量接收）和 18090（内部服务），在端口清单里列全 |
| 本机签发的 CA | 本机根证书（首次出现）/ 本机证书 | — | local root certificate | 首次出现必须写「系统信任」和「需要管理员授权」 |
| 把工具连到本机中继（总称） | 接入 | 在首屏或 Cursor 语境里说「接管」 | connect | H1、指南、能力卡都用这个词 |
| Claude Code / Codex 改写配置（动作 / 状态） | 开始接管 / 已接管 / 未接管 / 停用接管 | — | Route through VibeOne / Routed / Not routed / Stop routing | 只在这两个工具的页面里用 |
| 不经过本机中继 | 不经过中继 | 旁路、已旁路、直连官方上游、绕过本地 | Bypassed | 「直连官方」要等真机验证后再用（§4.4） |
| Cursor / Claude Code / Codex | 工具（界面）；客户端只在代码里用 | 界面里的「客户端」 | coding tools | 侧栏分组叫「编程工具」 |
| 产品名 | Claude Code、Codex | 指 CLI 时说 Claude、小写的 claude-code / codex | — | 「Claude 桌面 App」单独写全 |
| 每个工具的主用渠道 | 主渠道 | 主 Provider | primary provider | — |
| Haiku / Sonnet / Opus / Fable | 档位 | — | tier | — |
| reasoning_effort | 推理强度 | 思考强度 | Reasoning effort | — |
| 本机 token 与费用 | 用量 / 费用估算 | 界面里的口径、分母、可观测 | Usage / Estimated cost | — |
| 授权码 | 激活码 | 界面里的授权凭据 | License key | — |
| 释放设备名额 | 解绑本机 / 解绑 | 封禁（后端） | Deactivate this device | 「封禁」改为「已停用」 |
| ~/.vibeone | 数据目录 | 设置目录 | Data folder | — |
| 本机 vs 本地 | 一律用「本机」 | 本地 | this computer / local | — |

英文按钮和标题统一用 sentence case。

**i18n 的实现约束**（影响工作量估算）：
1. **翻译 ID 是中文原文的哈希**（`static-i18n-plugin.js:53-55`、`:110-111`），同一句中文全应用只能有一个译法。「模型」「客户端」这类词被多处共用（`MainLayout.vue:71`、`Relay.vue:191`、`Models.vue:348` 等）。要按场景分开翻译，必须先把中文原文拆成不同的句子，比如「模型」和「{0} 个启用模型」。
2. **托盘和授权报错写在 Go 里**，不走前端翻译流程（§4.9），需要单独列出改动清单。
3. **证书卡**有 4 份刻意写成完整字面量的文案，改一处就要改 4 份（×语种数）。
4. **总量**：本稿新增或改动的中文文案约 100 多条。按 CLAUDE.md，每条都要补 en、ja、ru 三种译文，再跑 `npm run build --scan` 重建 catalog。

---

## 7. 插画计划

### 7.1 统一风格规范

- **基准**：以 `hero.png`、`step1.png`、`step2.png`、`own-key.png` 为准：干净的单色黑线，带一点手绘感，不复描，不填色，不加阴影，不用渐变。`how.png`、`step3.png` 那种多遍复描的草稿笔触不再使用。
- **线宽**：源图宽度取最大显示宽度的 2 倍，源图线宽 3px，显示出来约 1.5px；同一张图只用一种线宽。
- **形状**：画界面元素（窗口、列表行、选中框、卡片）一律直角，和全局 radius 归零一致；画实物（钥匙、罐子、键帽）保留自然形态。
- **不放文字，不放品牌 logo**：工具用通用剪影表示。需要点名工具时，在图下方加一行图注（font-num 11.5px，ink-2），这样可以翻译，也避开商标联想。
- **不上色**：夜幕主题下 `.atr-art` 会做 `invert`（`global.css:326-330`），任何颜色都会被翻成补色。
- **交付**：灰度加 alpha 的透明 PNG，四周留白 8%–12%。交付前在夜幕画布 #131513 上、invert 之后检查可读性。

### 7.2 现有素材处理

| 素材 | 画的是什么 | 现在在哪用 | 处理 |
|---|---|---|---|
| `hero.png`（1200×343） | 笔记本 → 路由器 → 玻璃罐 / 铁罐 / 烧瓶。和具体工具无关，「不同容器 = 各不相同的渠道」这个隐喻是好的 | 激活页右栏底部、指南 hero | **P1 先移位和改 alt**（A16）；N1 画好后替换 |
| `how.png`（1200×450） | 虚线框出本机边界，笔记本 + 路由器 → 三朵云；复描笔触 | 零引用 | 不启用。虚线边界这个手法并入 N1 |
| `own-key.png` | 钥匙连着计量表 | 指南「Key 只存在本机」卡 | 保留，换义为「你的 Key 在按量计」，改放到用量页的首次空态 |
| `nopatch.png` | 封箱纸箱 + 螺丝刀 + 钳子，轴测视角 | 指南「不动 Cursor 安装」卡 | 替换成 N2。现在读起来像「等着拆改」，和「要装一张证书」相冲突 |
| `models.png` | 形状插板加插头 | 指南「接任意模型渠道」卡 | 保留。形状对应插口，正好表达「按协议匹配」；按 7.1 重新出线宽。放在指南卡 3 和模型页空态 |
| `step1.png` | 一只手把卡片插进卡槽 | 零引用 | 暂不启用。它可以读作「输入激活码」，也可能被读成「刷卡付款」（推测），做完 5 秒测试（§10）再决定要不要放在激活码输入框旁边 |
| `step2.png` | 手指按下一个发出信号的按钮 | 零引用 | 启用：中继页「服务未启动」空态 |
| `step3.png` | 列表里一行被勾选，但选中框是圆角、笔触是复描 | 零引用 | 重描成直角后启用：指南 Cursor 页签第 4 步 |
| `frontend/src/assets/Group 11.png`、`logo.png`；`frontend/public/wails.png`、`javascript.svg` | 模板遗留 | 零引用 | 删除，**需要先确认** |

### 7.3 新插画 brief（5 张）

**N1 主图「你的渠道，三个工具」**（P1，从 hero.png 演进）
- **画什么**：
  - 左侧一台笔记本，屏幕上叠三个直角小窗口：一个带标签栏和几行代码线的编辑器窗口，两个带 `>_` 提示符的终端窗口，大小略有不同。
  - 中间一个直角小盒子，盒面印品牌「一道脉冲」的方波，盒子下面用细线挂一只小表盘（借 own-key 的表盘造型）。
  - 右侧**保留** hero 里的玻璃罐、铁罐、烧瓶三种不同容器，代表各不相同的渠道。
- **要表达的意思**：几个工具汇进本机的一个中继，再分发到你自己的、各不相同的渠道；表盘表示用量在本机计量。
- **构图**：一个虚线矩形框住「笔记本 + 中继盒 + 表盘」，表示本机边界（借 how.png 的手法）。三根线从盒子穿出虚线，连到三个容器。
- **尺寸**：3.5:1，源图 1200×343，和现有 hero 相同，可以直接替换。
- **放置**：激活页右栏顶部（显示高约 150px）、指南 hero（宽 360–560px）。
- **图注**：Cursor · Claude Code · Codex → 本机中继 → 你的渠道。
- **alt**：三个编程工具经本机中继连到多个渠道的示意图。

**N2「一张可以撤下的本机证书」**（P1，替换 nopatch.png；**前置条件是 C4**）
- **画什么**：虚线框（本机）里，左边一个编辑器窗口，右边中继盒，两者之间的短连线上挂一张带缎带封印的证书卡片。证书卡右下角微微翘起，旁边一个小箭头，表示可以撕下。
- **为什么要等 C4**：现在授权失效后，应用内移除不了证书，停止服务也不会移除它。在 C4 落地之前，画「随时可撕下」就是不实的暗示。
- **尺寸**：4:3，源图 256×192。
- **放置**：指南卡 2（G3）；CursorCertificateCard 标题左侧，96×72 的缩略图。

**N3「VibeOne 的服务器碰不到你的钥匙」**（P1，新图，用于指南卡 1）
- **画什么**：虚线框（本机）里，一台笔记本，旁边一个半开的小抽屉，里面有一把钥匙。框外画两样东西：
  - 右侧两朵云，代表你的渠道。一根请求箭头带着一把**小钥匙标签**从本机连过去，如实表达「Key 随请求发给渠道」。
  - 上方一个小方块，代表 VibeOne 的授权服务器。它和钥匙之间**没有任何连线**，只和笔记本之间有一根细虚线（授权校验）。
- **要表达的意思**：Key 只交给你选的渠道，VibeOne 自己的服务器拿不到。建议稿原来画的是「钥匙不跨出虚线」，这在技术上不对（`relay/forward.go:34`：中继会注入真实 Key），已改。
- **尺寸**：4:3，源图 256×192。

**N4「改写的配置文件和它的备份」**（P2）
- **画什么**：一张折角的配置文件，一支笔正在改其中一行；身后叠着一张略错位的副本，副本上画一个回旋箭头。
- **要表达的意思**：只画「有备份、能整份恢复」，不暗示字段级保留，和当前的整份回滚一致。C3 改成字段级之后可以重画。
- **尺寸**：4:3，源图 256×192。
- **放置**：指南 Claude Code / Codex 页签；StepApply 承诺句的左侧。

**N5「完全退出，再打开」**（P2，平台中性）
- **画什么**：一个直角的编辑器窗口，外面绕一圈回旋箭头；旁边一个电源键帽（不画 ⌘Q），避免只照顾 macOS。
- **尺寸**：1:1，源图 192×192。
- **放置**：指南 Cursor 页签第 3 步；证书安装后的重开提示。

---

## 8. 新信息架构（ASCII 线框）

### 8.1 激活页：首次打开

```text
┌──────────────────────────────────────┬─────────────────────────────────────┐
│ ■ VibeOne                            │ ┌─────────────────────────────────┐ │
│                                      │ │ N1 主图（3.5:1，约 150px 高）      │ │
│ 用你自己的 Key，                        │ └─────────────────────────────────┘ │
│ 接入 Cursor、Claude Code 和 Codex      │ Cursor · Claude Code · Codex → 本机  │
│                                      │ 中继 → 你的渠道（图注，ink-2）          │
│ 渠道和模型在一处管理，按协议分给各个工具。  │                                     │
│ Key 只存在这台电脑上，模型请求从这里直接    │ 激活后可以做的三件事（mono，ink-2）       │
│ 发往你选的渠道。                        │ ┌─────────────────────────────────┐ │
│                                      │ │ [线性图标] 接入 Cursor              │ │
│ 激活码                                 │ │ 装一张系统信任的本机根证书（需管理员   │ │
│ [ VBON-XXXX-XXXX-XXXX-XXXX        ]  │ │ 授权），完全退出并重开 Cursor……      │ │
│ 激活码在购买凭据里，可直接粘贴，            │ ├──────────── 1px 发丝线 ────────────┤ │
│ 大小写和短横线都不影响                   │ │ [线性图标] 接入 Claude Code 与 Codex │ │
│ [ 激活并启动服务 ]  48px，禁用态实底       │ │ 选协议匹配的渠道；托盘里换渠道……       │ │
│ 输入完整的激活码后可以点击（ink-2）        │ ├─────────────────────────────────┤ │
│ 遇到问题：{支持渠道}                     │ │ [线性图标] 看清本机用量               │ │
│ （还没有激活码？{购买入口}：待决策 2）      │ │ Claude Code、Codex 历史……不接管也能看 │ │
│                                      │ └─────────────────────────────────┘ │
│ 无广告 · 无返利链接 · 不收集你的使用数据 ·   │ 服务在激活后自动启动。只用 Claude Code /  │
│ 更新由你手动安装 · 联网清单 →（C1 后上线）   │ Codex 的话，不需要安装证书。（C2 后上线）  │
│ 移除证书并还原改动（C4）                  │                                     │
│ v0.0.xx · 简体中文 · 主题 ☀/☾（ink-2）    │                                     │
└──────────────────────────────────────┴─────────────────────────────────────┘
窗口窄于 1024：两栏改成上下排列，右栏折到下方；H1 用 30px。
「联网清单 →」打开 /guide#network（路由闸门放行 /guide）。
```

### 8.2 激活页：回访状态（到期 / 需联网校验 / blocked，三选一）

```text
┌──────────────────────────────────────┬─────────────────────────────────────┐
│ ■ VibeOne                            │ 你的配置都还在（mono，ink-2）             │
│                                      │ ┌─────────────────────────────────┐ │
│ H1 = 状态句：                          │ │ 3 个渠道 · 12 个启用模型             │ │
│  到期    → 授权已到期                   │ │ Claude Code 接管开关：开             │ │
│  需联网  → 联网校验一次即可继续           │ │  （服务已停，配置已临时还原）          │ │
│  blocked → 这台电脑上的授权信息无法校验    │ │ Cursor 本机证书：已安装               │ │
│ 正文：见 A4 / A5（不写推测的原因）         │ └─────────────────────────────────┘ │
│ 后端原因（一行小字，ink-2）               │ 恢复授权后服务自动启动，按原来的开关       │
│ 框：border-{tone}-edge + {tone}-surface │ 重新接管。                            │
│                                      │ 不想继续用了？移除证书并还原改动 →（C4）   │
│ 到期   ：[我已续期，立即校验] [如何续期]     │                                     │
│ 需联网 ：[立即校验]  改用其他激活码 ↓        │                                     │
│ blocked：激活码 [输入框] [重新激活]         │                                     │
│ 底栏同 8.1                              │                                     │
└──────────────────────────────────────┴─────────────────────────────────────┘
右栏数据：未激活时 bootstrapAppState 也会加载配置（appState.js:2041-2046，已复核）。
接管漂移状态只在 MainLayout.vue:125-148 轮询，激活页只显示配置里的开关，不显示实时漂移。
```

### 8.3 指南页

```text
指南
怎么接入、会改动什么、联网去哪
┌ hero ─────────────────────────────────────────────────────────────────┐
│ LOCAL RELAY                                          [N1 主图]         │
│ 你的渠道，接入 Cursor、Claude Code 和 Codex                               │
│ 在「模型」页添加渠道（Provider）。Cursor 通过本机代理和一张本机证书接入；      │
│ Claude Code 与 Codex 通过改写各自的配置接入，按协议选用渠道……               │
│ [添加第一个渠道 →]（已有渠道时：看各工具怎么接 ↓）                           │
└────────────────────────────────────────────────────────────────────────┘
┌ 接入你的工具            [ Cursor | Claude Code | Codex (Beta) ]  SegmentedControl ┐
│ Cursor：                                                                  │
│  ✓ 1 添加渠道（两种协议都行）                                  [去做 →]       │
│  ○ 2 安装本机根证书（需管理员授权；Windows 为 Beta）              [去安装 →]     │
│  ○ 3 完全退出并重开 Cursor（按平台两句）                          [N5]          │
│  ○ 4 在模型下拉里选你的模型                                       [step3 重描]  │
│  完成信号：收到 Cursor 的第一条请求（PM 研究 #6），不是「证书已装」               │
│  会改动：见 G3 四项 · 停止服务不会移除证书                                     │
│ Claude Code：选 Anthropic 协议渠道 → 核对四个档位 → 开始接管 → 新开终端；          │
│  以后在托盘里换渠道。会改动：~/.claude/settings.json（整份恢复语义，见 T1）   [N4] │
│ Codex（Beta）：选 OpenAI 兼容渠道 → 开始接管 → 新开终端。                          │
│  会改动：config.toml（接管期间被替换，列出失效项）、auth.json                      │
└────────────────────────────────────────────────────────────────────────┘
┌ Key 只存在这台电脑上 ┐┌ 不 patch Cursor，改了什么都列在这里 ┐┌ 按协议接你自己的渠道 ┐
│ [N3]                 ││ [N2（C4 后）/ 过渡期不放图]          ││ [models.png]         │
│ G1                   ││ G3                                 ││ G6                   │
└──────────────────────┘└────────────────────────────────────┘└──────────────────────┘
┌ 联网清单（§5，四列表格，锚点 #network）──────────────────────────────────────┐
└────────────────────────────────────────────────────────────────────────┘
┌ 用量 → ┐┌ 模型测速 → ┐┌ 托盘换渠道 ┐  ← 整格可点，只放线性图标
页脚：独立产品声明（G9）· 第三方声明 · 完全卸载步骤
```

分路区、激活页右栏、中继页清单讲的是同一套步骤，要做成**同一个组件**（例如 `components/onboarding/ToolPathSteps.vue`），不要写三份文案各自走样。

### 8.4 中继页「开始使用」清单（接收从激活页移出的步骤）

```text
┌ 开始使用 ─────────────────────────────────────────────── [收起] ┐
│ ✓ 添加一个渠道                                 已有 2 个渠道       │
│ ○ 选择要接入的工具      [Cursor] [Claude Code] [Codex]            │
│ ○ 完成接入：按所选工具显示剩下的动作 + [去做 →]                       │
│   Cursor：装证书 → 完全重开 → 等待第一条请求                        │
│   Claude Code / Codex：开始接管 → 新开终端                         │
└──────────────────────────────────────────────────────────────────┘
出现条件：没有渠道，或者还没有任何工具真正接通
（Cursor 以收到第一条请求为准，CLI 以接管开关为准）。
「选择工具」和「收起」只存在前端 localStorage，不写进 config.yaml。
```

---

## 9. 不建议做的事

1. **标题里写「所有 / 任意 / 每个 AI 编程工具」**：实际只有三个；比覆盖广度，一定输给做了十几个工具的竞品。
2. **任何「免 Cursor 订阅 / 用 ChatGPT 或 Claude 订阅驱动 Cursor」式宣传**。另外，法务复核的范围要从「话术」扩大到「行为」：
   - 回源 Cursor 时使用本机占位 token，并附上逆向出来的 checksum（`upstream/client.go:91-97`、`:190-213`）。
   - 本地写入 `ultra` / `active` 套餐字段，并覆盖 Statsig 功能开关（`state_db.go:19-41`、`:165-175`）。开关覆盖不在备份范围内，也不会被还原（`state_db_backup.go:25-33`）。
   - 如果套餐字段不是模型选择器必需的，就去掉；如果是必需的，就必须披露（是否必需属推测）。
   - 「本机 Codex 登录」不进任何首屏或截图。
3. **两套用量合并之前，说「统一看板 / 一本账」**。
4. **改产品名，或把品牌副标改成「LOCAL MODEL HUB」**：「本机中继」准确描述了机制；改名会连带 DMG、logo 文档、侧栏一起返工。
5. **插画改成 SVG 工程示意风格，或者上色**：和现有手绘线稿、和用户要的「线条风格」都冲突；夜幕主题的 invert 会把颜色翻成补色。
6. **侧栏「中继」改成「概览」、「模型」改成「渠道」**：「中继」和术语一致；「模型」项的徽标是启用模型数，改成「渠道」反而对不上。
7. **把「接管」从 Claude Code / Codex 页删掉**：在那里它是准确的状态词。
8. **写具体的缓存命中率，或点名对比竞品**：命中率目前只有一台机器、一个中转站的样本；「比 X 更安全」只会招来反驳。
9. **为了让首屏好看，提前上线「无遥测」「只在 N 种情况下联网」「随时一键还原」这类绝对化承诺**：每一句都能被一次抓包或一次打开配置文件戳穿（§5、§3.1）。

---

## 10. 需拍板的决策与待验证假设

**需要产品负责人拍板**

| # | 决策 | 选项 | 影响 |
|---|---|---|---|
| 1 | 未激活时能用什么（PM 研究 #4.4） | a) 只放行 `/guide`（本稿最低要求）；b) 另外开放渠道配置和测速；c) 维持全拦 | 选 b 的话，激活页就不再是唯一的销售页，右栏的分量会下降，要先定 b 再做 A2 |
| 2 | 购买、续期、支持渠道的落点 | 自有域名页面 / 邮件 / 社群 | A5 的「如何续期」、A9、A11 的「{支持渠道}」都在等它；续期页目前未上线（`keys.go:18-19`） |
| 3 | ja / ru 冻结还是维护 | PM 研究 §6.8 建议冻结；CLAUDE.md 要求补齐 | 本稿约 100 多条新文案 ×3 种语言的工作量 |
| 4 | Cursor Agent 联网搜索的默认源 | 维持百度优先 / 按界面语言选 / 可关闭 / 走用户自己的渠道 | en、ja、ru 用户的搜索词目前也会先发往百度 |
| 5 | OTel 默认开还是关 | 本稿建议默认关 + 首次同意 | 决定信任条能不能写「不收集你的使用数据」 |

**待验证的假设**
1. **付费主力是「Cursor + 至少一个 CLI」的用户**：没有自有数据（PM 研究 §0）。验证方式：支持工单按工具分类计数。
2. **blocked 是主机名变化导致的**：代码上成立（`fingerprint.go:27-28`），但截图那一次是不是这个原因没有确认。
3. **中继期间 Tab 补全、提交信息生成能不能用**：推测会失败，需要真机验证后再决定指南怎么写。
4. **关闭中继后 Cursor 是否真能「直连官方」**：推测不能，因为账号没有还原。需要真机验证后再写 `RelayModeCard` 和 `Relay.vue:220`。
5. **激活前是否已经写入 OTel 配置**：本机观察到应用未运行时配置里仍有 OTel 键（旧名），但分不清是哪一版、什么时候写入的。需要在一台干净的机器上跑一次「安装 → 不激活 → 检查 ~/.claude/settings.json」。
6. **强制退出后 CLI 仍然指向本机端口，导致连不上**：推测，依据是恢复只写在正常停止和正常退出的路径里。
7. **DMG 的「仍要打开」路径是否可用**：没有真机验证，公证之前保留脚本路径。
8. **插画隐喻能不能看懂**：对 N1 和 step1 各做一次 5 秒测试（给 3–5 人看图，问「这是做什么的」）。
9. **`~/.vibeone/data/ads/` 残留**：推测是开发机从带广告的旧版迁移过来的。如果真有用户从旧版升级，就需要加一次性清理的迁移（P2）。
10. **行号基线**：落地前先按 PM 研究 #0 把工作区分主题提交，再以新的行号为准。

---

## 11. 红队修订记录

格式：原判断 → 修订 → 依据。「新用户」「信任」「设计」分别指三份红队评审；「PM lead」表示定稿时自己复核或补充的。

| # | 原判断（建议稿） | 修订 | 依据 |
|---|---|---|---|
| 1 | H1「一套模型渠道，接入 Cursor、Claude Code 和 Codex」 | H1「用你自己的 Key，接入 Cursor、Claude Code 和 Codex」；原句降为备选 A | 新用户 #1：「Key」是新用户最熟悉的具体名词；原 H1 违反自己「首次出现写渠道（Provider）」的规则 |
| 2 | 副标题「配一次渠道，三个工具共用」 | 改成「按协议分给各个工具」 | 三份红队一致指出；`clientBindings.js:15-18`；PM lead 用 node 统计：58 条预设中 anthropic 6 条，cn 区 15/15 是 openai |
| 3 | 副标题含「用量也在本机统计」 | 移到能力卡 3，限定为 Claude Code / Codex | 信任 R1；`CursorStatCards.vue:24` |
| 4 | 副标题「模型请求直接发往你选的渠道」 | 保留，但明确只说「模型请求」；联网搜索单独列进联网清单 | 新用户 #2、信任 R7；`bridge.go:589-600`（PM lead 复核） |
| 5 | 用 `wc -l` 行数论证用量应占更大叙事分量 | 删除这条论据 | 新用户 #14、信任 R2、设计「五」：行数是工程成本，不是用户价值；而且口径是挑选过的 |
| 6 | 文案分量 40 / 25 / 25 / 10 | 改成定性描述 | 同上，没有数据来源 |
| 7 | 「5 处信任文案与代码相反」 | 3 处相反（W1–W3）+ 至少 6 处遗漏或误导（W4–W7，新增 `ClientDetailPanel.vue:176`、`TakeoverControls.vue:73`、`TakeoverClient.vue:86`、证书卡 4 份） | 信任 R3、设计 R7；PM lead 用 grep 复核 |
| 8 | 「接管」在 ja 里被译成「接収」（指 H1） | H1 的 ja 是「引き継ぐ」；「接収」出现在状态词里；en「take over」同样带敌意 | 信任 R4；`ja-JP.json:43`、`:236`（PM lead 复核） |
| 9 | 「接管 Cursor 说过头」引 `CursorClient.vue:64` 作证据 | 换成 `host.go:547-557` + `upstream/client.go:91-97` | 信任 R4 |
| 10 | 「协议死路」 | 改成「国内厂商官方端点需要走中转，或等预设补齐」 | 信任 R5；relay 区有 5 条 anthropic 预设 |
| 11 | P0 五项全是文案 | 拆成 P0-代码（C1–C6）、P0-文案（W1–W7）、P0-死路（D1–D3）、P0-首屏 | 信任 R6、新用户「漏项」、设计「四」 |
| 12 | 激活页右栏定为 P0 | 降为 P1，必须和去处（侧栏指南、分路页签）同一个 PR | 设计「四.1」、信任 R6；`Activation.vue:71` 激活后直接跳 `/relay` |
| 13 | A4、A5 定为 P1 | 升为 P0（死路） | 新用户 #4、设计「四.3」；`keys.go:18-19`（PM lead 复核：注释写明续期页「尚未上线」） |
| 14 | A4 改用 warn 色 | 保留 danger，改用 `border-danger-edge bg-danger-surface` | 设计 D1、新用户 #5；`Relay.vue:197` 已有这个写法（PM lead 复核） |
| 15 | A4 文案写「常见原因是电脑名称变了」 | 改成通用句，加上「可能占用一个设备名额」，并显示后端原因 | 新用户 #5、信任 R9；这个原因本来就是推测，C5 修好后也不成立 |
| 16 | A8 说 `shadow-card` 违反零阴影 | 撤回 | 新用户 #7、设计 D2；`global.css:145` 定义它就是 1px 发丝线 |
| 17 | A8 改用 `Button.vue` lg，禁用态 `bg-track text-ink-3` | 保留 48px 原生按钮；禁用态用 `text-ink-2`（约 4.96:1），在 `Button.vue:38` 全局同步 | 设计 D2：lg 会缩到 38px；ink-3 实算约 2.47:1，更差 |
| 18 | A2 卡 1 只写 ⌘Q | 按 macOS / Windows 分平台写 | 新用户 #6、信任 R8、设计 R6；`Activation.vue:41` |
| 19 | A2 卡 2 标题「接管 Claude Code 与 Codex」 | 改成「接入」 | 新用户 #6：和首屏只用「接入」的规则自相矛盾 |
| 20 | A2 卡下小字无条件上线 | 等 C2 修好后再上线 | 信任 R8；`lifecycle_start.go:151-171`（PM lead 复核：证书没装时会删用户自己的代理键） |
| 21 | 能力卡顺序：Cursor 第一 | 维持 Cursor 第一，没有采纳「用量提到第一」 | 信任 R2：Cursor 是唯一不可替代的付费锚点；新用户 #6 的诉求用卡 3 里「不接管也能看」满足 |
| 22 | A10 信任条写「无遥测」「更新只在你点击时」 | 改成「不收集你的使用数据」「更新由你手动安装」，并以 C1 为前置条件 | 信任 R10、设计「四.5」；`manager.go:574-578`、`overlay/claude.go:155` |
| 23 | A10 链到指南的联网清单 | 补充：未激活时 `/guide` 被路由闸门挡住，必须放行 | PM lead 复核 `router/index.js:50-57` |
| 24 | G1 新文案「Key 保存在 config.yaml」 | 以 C6 为前置条件，否则写出 WebView 里的副本；授权服务器的能力如实写 | 新用户 #3、信任 R11；`appState.js:1398-1424`（PM lead 复核） |
| 25 | G3 说「现在没有一键还原按钮」 | 撤回；改为补写系统级证书、NODE_EXTRA_CA_CERTS、删键不还原、Ultra 字段、停止服务不移除证书 | 新用户 #8、信任 R12、设计 R3；`settings.go`、`state_db.go`（PM lead 复核） |
| 26 | G7 联网清单 4 行；README「只在三种情况下联网」 | 改成 9 行、四列的表，并禁止「只在 N 种情况下」这种说法 | 三份红队一致；第 4 行「照原样转发」有错：回源时换成了占位 token |
| 27 | G4 整体定为 P0 | H2 文案是 P0；分路页签是新功能，定为 P1 | 设计 I8 |
| 28 | 证书卡加 accent 左竖线 | 改成 warn | 新用户 #12、信任 R14、设计 D6 |
| 29 | BrandMark 改成不随主题变化的 token | 不做 | 设计 D7：夜幕下对比度约 1.17:1 |
| 30 | Input 默认加 `hairline-strong` 边框 | 改成在调色板里修 `field` token | 设计 D4：加边框后仍然达不到 3:1，而且会波及全局；新用户 #16 指出日光主题同样有问题 |
| 31 | 删光晕一刀切 | 保留焦点指示；柱图悬停改成 1px 描边 | 设计 D5 |
| 32 | 用量页只改两个 KPI 的颜色 | 补上缓存、`CursorAccountCard` 头像、`Models.vue:356` | 设计 D8 |
| 33 | `make_background.py` 手抄新的 hex | 改成读取 `design_theme_v2` 的输出；补上 `runner.go:228-230` 的启动背景色 | 设计 D9（PM lead 复核 runner.go） |
| 34 | 以设计交付文档作为证据 | 换成 CLAUDE.md 的现行规则 | 设计 D10：那是旧 Atrium 稿 |
| 35 | 术语表给 ja、ru 全配译法 | 只规范 zh、en；ja、ru 只修错译，等决策 3 | 新用户 #15；PM 研究 :161 与 CLAUDE.md 冲突，交给用户拍板 |
| 36 | 术语可以按场景分开翻译 | 受哈希机制限制，必须先拆中文原文 | 设计 I1；`static-i18n-plugin.js:53-55`（PM lead 复核） |
| 37 | 「本机中继（两个端口）」 | 实际有 4 个端口，端口清单要列全 | 信任 R14；`config/types.go:18-24`、`otel/config.go:15`（PM lead 复核） |
| 38 | T1「接管期间的修改会被覆盖」 | 改成「第一次接管以来」，补上强制退出不恢复 | 信任 R18、设计 R4、新用户 #9 |
| 39 | 只给 Codex 标 Beta，理由是整份回滚 | 两个工具都披露整份回滚；Codex 标 Beta 的理由改成列出失效项（MCP、profiles、沙箱、ChatGPT 登录） | 新用户 #9、信任 R18；`codex.go:41-53`（PM lead 复核） |
| 40 | P2 加「重置接管记录」按钮 | 不做，除非先从备份恢复，或检测到占位残留就拒绝 | 新用户 #9 |
| 41 | 中继页只改侧栏圆点和横幅 | 补上顶部徽标 | 新用户 #10；`uiClients.js:59-63`（PM lead 复核） |
| 42 | Cursor 点变灰需要「用户是否打算用 Cursor」的新状态 | 改为拆分已有的 `caState`：「从没装过」显示 idle，不新增持久化状态；后端分不出时补一个字段 | 设计 I6 提出成本问题，PM lead 给出低成本解法 |
| 43 | 「开始使用」清单：有工具接入就收起 | Cursor 以收到第一条请求为完成信号；三处步骤复用同一个组件 | 新用户 #11；PM 研究 #6 |
| 44 | 清单要求改中继页 | 状态只存在前端 localStorage，不违反「只读」约定；不另加「启动服务」按钮 | 设计 I7 |
| 45 | §6.2 显示「Claude Code 已接管」 | 改成「接管开关：开（服务已停，配置已临时还原）」 | 信任 R23、设计 R5 |
| 46 | §6.2 右栏数据「未复核」 | 已复核，可以做；接管漂移状态拿不到 | 新用户 #16、设计「五」；`appState.js:2041-2046`（PM lead 复核） |
| 47 | N1 画「编辑器 + 两个一样的终端 + 三朵同形的云」 | 从 hero 演进：保留三种不同容器，加本机虚线和中继盒上的表盘，工具名写在图注里 | 新用户 #13：同形的云丢掉了「渠道各不相同」的意思 |
| 48 | 主插画重画列为三大动作之一 | 第一步是 hero 移位 + 改 alt（P1）；N1 是插画线上的 P1，不是发布门槛 | 新用户 #13；用户明确要求补线条插画，所以没有降到 P2 |
| 49 | N2「证书可以撕下」 | 以 C4 为前置条件，过渡期卡 2 不放图 | 信任 R22；`router/index.js:50-57`、`runner_tray.go:60-76` |
| 50 | N3「钥匙不跨出虚线」 | 改成「VibeOne 服务器与钥匙之间没有连线」，钥匙标签随请求出去 | 信任 R22；`relay/forward.go:34` |
| 51 | N5 画 ⌘ 和 Q 键帽 | 改成平台中性的电源键帽 | 设计 R6 |
| 52 | README:13 删掉「会话与请求明细」 | 保留「明细」并改写 | 新用户 #16；`UsageLocal.vue:255`（PM lead 复核） |
| 53 | README 写「macOS 完整支持」 | 改成「移除证书流程待真机验证」 | 信任 R20；`docs/cursor-ca-real-machine-verification.md` 0.1 项没勾 |
| 54 | DMG 只保留「仍要打开」一条路 | 公证或真机验证之前保留 xattr 脚本 | 新用户 #16、设计「五」 |
| 55 | DMG 文案定为 P1 | 公证提为 P0 前置条件（PM 研究 #1），换配色降为 P2 | 信任 R21 |
| 56 | `RelayModeCard` 写「改为直连官方」 | 真机验证前不写 | 信任 R16；`upstream/client.go:91` |
| 57 | `CursorStatCards` 写「未知模型按 Opus」 | 改成「全部按 Opus 单价粗估」 | 信任 R17；`:24` 调用时根本没传模型 |
| 58 | 界面写「Tab 补全以实测为准」 | 发布前真机验证，界面上不出现这句 | 新用户 #16 |
| 59 | `CursorAccountCard` 改写后直接引导用户登录 | 标「可选」、默认不引导，披露账号关联风险；占位邮箱换成保留域名 | 信任 R15 |
| 60 | OTel 披露放在用量页，定为 P1 | 升为 P0-代码 C1：默认关、首次同意、设置页开关；另发现 Codex 侧有 `log_user_prompt = true` | 新用户「漏项 1」、信任 R19、设计「四.5」；PM lead 复核 `codex.go:80`，并在本机观察到残留 |
| 61 | 漏项：界面直接用 Claude、OpenAI 品牌 logo | 新增：换成中性的协议标识 | 设计「漏项 3」；`clientMeta.js:16`、`:28`，`Models.vue:94`（PM lead 复核） |
| 62 | 在页脚声明 MIT 来源（P1） | 改成 P0：恢复完整的 LICENSE 文本；声明里补上 EasyAIConfig | 设计「四.2」、信任 R26；git 显示 `D  LICENSE`；`providerPresets.js:1` |
| 63 | 法务复核只看话术 | 扩大到产品行为（占位 token、checksum、Ultra 字段、功能开关） | 信任 R24 |
| 64 | 术语表不覆盖 Go 侧 | 新增 §4.9：「封禁」改成「已停用」 | 信任 R25、设计 I4 |
| 65 | 漏项：没有退出和卸载路径 | 新增 C4、A15、README「完全卸载」 | 信任「漏项 3」 |
| 66 | 漏项：Cursor 设置删键、环境变量被抹、功能开关不还原 | 新增 C2，同步改 G3 和证书卡 | 信任「漏项 1」；PM lead 复核 `settings.go`、`state_db.go` |
| 67 | 漏项：18081 端口没有鉴权；根证书没有 Name Constraints | 端口鉴权归入 PM 研究 #3 作为前置条件；Name Constraints 定为 P1（EKU 已经限定为 serverAuth，要公平写出来） | 信任「漏项 2」；`local_ca.go:147-163`（PM lead 复核） |
| 68 | 漏项：未激活是死路 | 新增 D3 和决策 1 | 新用户「漏项 2」、设计「四.6」 |
| 69 | `StepApply` 等文件的路径 | 改成 `components/clients/steps/` | 新用户 #16 |
| 70 | 建议稿引用审计编号 [C01] 等 | 全部换成 `文件:行号` | 设计「五」：仓库里找不到这些编号对应的文件 |
