# Silk 可复制功能清单（第三轮）：只做不影响现有功能的增量

日期：2026-10-07。前两轮：`2026-09-16-silk-review.md`（工程）、`2026-09-16-pm-prioritization.md`（产品）。本轮新增约束：**复制进来的功能必须让 VibeOne 更完备，同时不改坏现有功能。**

**结论**：

- Codex 的方向仍然对。但它对 Silk「401/403/429/503 直接终止」等描述已被 Silk v1.2.1 部分推翻，也看不到 Silk v1.2 的新增内容。
- VibeOne 上两轮列出的问题：39 条里 33 条仍开放、4 条部分修复、1 条已修复（指南隐私文案）、1 条无法离线核实。
- 能安全复制的有 28 项（15 项先做、13 项其次）。另有 10 项暂缓，没有直接否决的。
- 本轮另发现**两个已在 main 上、尚未发布的回归**，应在下次出包前修掉（§3）。

## 0. 方法与边界

- Silk 重新克隆到 `/tmp/silk-research`，HEAD `99810ee`（v1.2.1）；上轮基线 `9cc53bb`。新增两个功能提交：`6d1a47c`（v1.2.0）、`9ba6d0f`（v1.2.1）。
- VibeOne HEAD `4670350`。09-16 之后合入大提交 `44d5539`，之前报告的行号已重新核对。
- Codex 分享页内容未变（仍是 09-14 的两轮）。
- 流程：9 个只读代理。①Silk v1.2 增量；②VibeOne HEAD 逐条复核；③画出「不能弄坏的现有功能」回归面（27 条流程、14 条兼容契约）；④5 个功能域逐项设计「如何增量复制」；⑤回归红队专找「会弄坏什么」（33 条攻击：2 条 blocking、26 条 needs_guard）。主线程抽查了 requestHash 回归与 config 写盘回归，均属实。
- 全部是静态阅读，没有运行测试或应用。标「需真机」的结论在贴出真机输出前不算证据。
- **许可**：Silk 是 AGPL-3.0，本文所有「复制」都指复制功能契约与设计手法，在 Go/Vue 里重写，不拷代码。

## 1. Codex 分析复核（第三轮）

| Codex 论断 | 现状 |
|---|---|
| F01 接管保留用户配置是第一优先级 | 仍成立，且范围比 Codex 说的大：恢复路径同样整份回写，见 §4 第 3 批 |
| F02 请求诊断详情 | 仍成立；Silk 新增的「错误诚实化」给了更清楚的契约，见 §2 |
| Silk 遇 401/403/429/503 直接返回、不换 Key 也不换渠道 | **已过时**：v1.2.1 改成 401/403/429/503 跳过换 Key、直接换渠道。但仍有缺陷（429/401 常是 Key 级而非渠道级、529 不在列表、400 仍先换 Key 再换渠道、无跨请求熔断） |
| Silk 流中途失败仍记 200 成功 | 部分修正：客户端现在能收到 SSE error 事件；但请求日志仍记 200，而且错误后无条件补 `[DONE]` |
| Silk 的 user_friendly 错误层只能借思路 | Silk 自己已删除，理由是它和「上游错误原样透传」冲突。VibeOne 也不该建这一层 |
| 不引入 Prism WASM | 更加成立：v1.2 起应用内从 GitHub 下载 wasm，只有同源 SHA-256、没有签名，安全模型弱于 VibeOne 已有的 ed25519 价格目录 |
| F09 多渠道回退 | 维持 later；Silk v1.2.1 的实现可作为「失败作用域」设计的反面输入，见 §2 |

## 2. Silk v1.2 新增：借什么、不借什么

| Silk v1.2 新增 | 成熟度 | 借鉴结论 |
|---|---|---|
| 错误诚实化：上游原样透传、自身错误带【silk】标记、「连不上」与「上游回错」分开计码 | 已接通 | **借契约**。VibeOne 的上游透传已比 Silk 好（保留全部响应头）；缺的是自造错误没有来源标识。→ §4 第 1 批 |
| 流式失败下发 SSE error 事件后收尾 | 部分接通 | **借思路，补协议正确性**：按客户端协议成形；帧中途、或有 gzip 时一律中断连接。→ 第 1 批 C06 |
| 401/403/429/503 改为渠道级换渠道 | 已接通 | **只借设计输入**：定一张「失败作用域」闭集表（请求级不切、凭据级本请求作废、容量级才切）。现在不改代码。→ later C09 |
| 换渠道时重置转换状态 | 修了一半 | **借教训**：每次尝试都从不可变原始请求重新生成报文；模型别名单独存只读字段。纯设计约束 |
| 渠道模板（原「预置配置」改名，带 Key 申请链接与占位符） | 已接通 | **借数据形态**。→ 第 4 批 C19 |
| URL 双 `/v1` 修复 | 已接通 | VibeOne 的补全端点规范化已更完整；只剩透传路径的 `/v1/v1` 缺口。→ C18 子项 |
| 协议内核在线下载、ABI 探测、成对备份回滚 | 已接通 | **不复制内核**。可借「版本与来源可见、回滚保留内置兜底」用在价格目录上，但优先级低。→ later C24 |
| 累加模式判定收敛为后端单一事实来源 + 枚举对齐测试 | 已接通 | **借测试手法**：给 Go 与前端的客户端常量加跨层对齐测试。→ 第 0 批 |
| 删除用户友好错误层 | — | **借结论**：不建文本猜测式的错误解释层；分类只按状态码与 Go 错误类型 |

Silk 不该借的新缺陷：内核更新说明经 `v-html` 渲染且不净化（XSS 面）；进关于页即静默请求 GitHub；首次从内嵌版升级不产生备份，回滚出口恰好缺席；回滚用 `fs::copy` 直接覆盖，不是原子替换。

## 3. 本轮新发现：main 上两个未发布的回归

### 3.1 测速结果前后端 requestHash 不一致（`44d5539` 引入）

- 前端 `frontend/src/state/appState.js:199-221` 的哈希是 19 段，比 Go 端 `internal/client/model_adapter_benchmark.go:656-679` 多了 `promptCacheMode`、`anthropicImagePlacement` 两段（`git log -S` 指向 `44d5539`）。
- 已核实。目前多数情况被「按 adapter.id 匹配」掩盖（`modelTestViews.js:33`），按哈希兜底查找的路径则全部失效。它也是后续测速结果持久化（C20）的前置。
- 修法（方案 A，0.5 人日）：前端删掉这两段，回到与 Go 同序的 17 段（测速请求本来就不用这两个字段）；加 Go/JS 共用夹具的黄金值测试，再做一次变异检验。

### 3.2 config.yaml 出错时整份重置并清空运行中的 Provider（已提交、未打 tag）

- `internal/backend/server/config/store.go:118-125`：解析失败或语义校验失败都会进入 `recoverCorruptLocked`，先改名留档，再写回默认配置。热重载下一个周期就会加载这份默认配置，运行中的全部 Provider 被清空，界面没有任何提示。
- 09-16 时它还只是工作区改动，现在已随 `44d5539` 提交。**下次出包前必须修**，否则就是发出去的回归。
- 修法（C23，1–1.5 人日）：热重载失败只跳过、不写盘，保留上次有效配置；启动期复制留档但不覆盖原文；进入降级态后，后台写入（如 `SaveLastAgentModelHash`）一律跳过；经 bridge 把错误与备份路径提示到界面。思路来自 Silk `config_watcher.rs:102-105`（解析失败只告警，内存设置不变）。

## 4. 可复制清单（按批次，每批内串行）

列含义：**默认行为**——修 bug 只改出错路径 / 只加入口 / 新能力默认关闭 / 默认行为会变；**现有用户会注意到**——升级后能感知的全部变化；**防回归**——必须保持绿的测试与新增钉子测试。

### 第 0 批：零风险先行（约 2–3 人日）

| ID | 功能 | 默认行为 | 现有用户会注意到 | 防回归 | 估工 |
|---|---|---|---|---|---|
| C20-0 | 测速哈希对齐（§3.1） | 修 bug | 无（结果显示恢复正常） | `TestLocalCodexRequestHashMatchesFrontendSentinel` 等 4 条保持绿；新增跨语言黄金值测试 | 0.5 |
| C23 | config.yaml 出错不清空（§3.2） | 修 bug | 只在手改坏配置时出现一条横幅 | `TestLoadQuarantinesCorruptConfig` 保持三条断言；新增「热重载失败不写 LastAgentModelHash」钉子测试；`.corrupt-*` 按内容去重 | 1–1.5 |
| C10 | Responses→Chat 遇非 function 工具改为剔除 + 警告 | 修 bug | 只影响「Codex + chat-only 渠道 + web_search 等内置工具」：原来每轮 400，现在能用，app.log 记一行 | 改写 `TestConvertResponsesRequestRejectsNonFunctionTool`；全剔除时同时删 `tool_choice` | 0.5 |
| takeover-new-1 | Go 与前端客户端常量对齐测试（借 Silk 枚举对齐测试） | 纯测试 | 无 | 不比较默认 effort，只比较集合 | 0.25–0.5 |

### 第 1 批：relay 诊断底座（借 Silk 错误诚实化与日志 DTO，约 5–7 人日）

红队要求：「来源标记」与「失败分类」只能有一套。闭集只在新包 `internal/reqdiag` 定义，relay-new-1 与 C15a 合并实现，C06 的失败原因也引用它。

| ID | 功能 | 默认行为 | 现有用户会注意到 | 关键防回归 | 估工 |
|---|---|---|---|---|---|
| C15 + relay-new-1 | VibeOne 自造错误加 `X-VibeOne-Error-Origin` 头与「VibeOne：」前缀并按闭集分类；上游错误一律原样透传 | 修 bug | 只在 VibeOne 自己产生的错误上多一个前缀；HTTP 状态码与 `error.type=api_error` 都不变（不学 Silk 改 type，以免改变 SDK 与 Codex 的重试判定） | 本机 Codex 429/400 是上游错误，必须用单独的写入器、不加标记；静态测试要扫标识符引用，不只扫调用表达式 | 1–1.5 |
| C14 | relay 与 forwarder 每请求摘要日志 + 闭集失败分类（独立 `requests.log` + 进程内环形缓冲；app.log 只记节流后的失败） | 只加入口 | 多一个日志文件 | 脱敏器必须**跳过空串秘密**（local-codex 的 apiKey 恒为空，空串 `ReplaceAll` 会把整行打成乱码）；`requests.log` 权限 0600，不复用写死 0644 的 logger writer | 3–4 |
| C06 | 直通流中途失败如实报错 | 修 bug | 只在上游断流或空闲超时时可见：Claude Code 显示 API Error，而不是被静默截断 | **Codex 路径默认中断连接，不补 `response.failed`**——今天的干净 EOF 可能触发 Codex 自动重试，补帧前先真机确认；帧中途或有 Content-Encoding 时一律 `panic(http.ErrAbortHandler)`；新增「正常结束逐字节不变」钉子测试 | 0.5–1 + 真机 0.25 |
| observability-new-1 | 测速失败摘要多认几种错误体形状，传输失败标成「连不上上游」 | 修 bug | 失败文案更准 | 保持现有 DeadlineExceeded/canceled 的判定顺序 | 0.5 |
| observability-new-2 | 错误与诊断契约写进 `docs/spec/` | 文档 | 无 | 一条测试钉住契约表 | 0.5 |

C06 与 C14 都改 `streamCopy` 的返回值：同一个 PR，或严格串行。

### 第 2 批：本地入口防护（约 1.5–2 人日）

| ID | 功能 | 默认行为 | 现有用户会注意到 | 关键防回归 |
|---|---|---|---|---|
| C07 步骤 1 | relay 根 Handler 加 guard：拒绝 OPTIONS、带 `Sec-Fetch-Site: cross-site/same-site` 的请求、http(s)/null Origin、免预检 Content-Type、非回环 Host；WebSocket 同规则；转发时剥掉 Cookie | 修 bug | 受管 CLI 无变化；浏览器与本机其他 localhost 网页对 18081 的请求被拒 | **先以「只记录不拦截」跑一个版本**，拿到 Claude Desktop（含 Cowork）与 VSCode 扩展的真机请求头再开拦截——Desktop 若从 Electron 渲染进程发请求，按原规则会被拒。guard 包在根 Handler 上，不包 `host.mux`，避免现有测试（默认 Host=example.com）全红 |
| C11 步骤 1 | 「relay 管辖路径」单一判据，供 guard、日志、转发共用（借 Silk `is_gateway_path`） | 行为不变 | 无 | 按路径白名单拦截（步骤 3）等 C14 至少一个版本的路径统计后再开，保留随时退回「只记录」的常量开关 |

强制回环（C07 步骤 2）必须排在 C23 之后。

### 第 3 批：接管不丢配置（借 Silk 字段归属，约 14–18 人日）

| ID | 功能 | 默认行为 | 现有用户会注意到 | 关键防回归 | 估工 |
|---|---|---|---|---|---|
| C01 | Claude 恢复改字段级（只还原受管键）、快照按会话刷新、备份每类保留 10 份 | **默认行为会变** | 停服或退出后，接管期间加的 hooks/permissions/plugins 不再被回滚；被外部工具改过的受管键默认保留 | 见下方两条 blocking 修正；`TestApplyFullRoundTrip` 等逐字节契约走快路径保持不变；`TestRestoreRoundTrip`、`TestCaptureOriginalIsIdempotent` 钉的是旧语义，要在 PR 里说明后改写 | 3 |
| C02 | Codex config.toml 定向合并写入（复用 `internal/usage/overlay` 的字节保留 TOML 工具）、崩溃残留只剥受管键 | **默认行为会变** | 接管期间 MCP、profiles、审批策略、注释继续生效 | 前置 C10；**新增「接管期间中和」根键清单**（`profile`、`service_tier`、`web_search`、`model_verbosity`、`forced_login_method` 等），否则这些键在接管期间生效后，直通渠道可能每轮 400；补「同一用户 config 发往上游的请求体与 HEAD 模板一致」的差分测试；真机抓包后再发 | 6–9 |
| C03 | 漂移明细、冲突三选一、恢复摘要（取 Silk 交互，不取其静默回填） | 只加入口 | 漂移横幅列出具体字段，多一个「收录为渠道」 | 「恢复接管前的值」必须字段级，否则会推翻 C01；Codex 部分等 C02 | 2 |
| C04 | 全部还原 / 卸载前清理入口 + 托管清单 + 上次异常退出检测 | 只加入口 | 设置页多一个入口 | 抽出 `stopLocked`，不要在持锁时调用 `StopProxy`（不可重入锁会死锁）；Cursor 代理残留**按值判定**（`http.proxy` 指向回环且端口是 18080 才算），不按键存在判定，否则会删掉用户自己的公司代理 | 3 |

**红队 blocking 1（C01）**：「条目陈旧就重拍快照」的判据如果只看占位 key，用户在接管期间执行 `codex login` 后，唯一一份干净快照会被模板覆盖，停服后 Codex 指向已关闭的中继。修正：只有全部受管文件都不含我方任何值（回环 base_url、`vibeone-` 别名、占位 key、`name="VibeOne"`）时才算陈旧；覆盖已有快照前一律先挪进不受清理的归档名下。

**C01 另一处防护**：用户在接管期间用 `/model` 选中 `vibeone-opus` 时，Claude Code 可能把它写进顶层 `model`（推断，需真机）。字段级恢复要把所有以 `vibeone-` 开头的字符串值视为我方值，否则停服后 Claude Code 会拿别名请求真实上游。

### 第 4 批：模型页（借 Silk 渠道模板与模型拉取，前端串行，约 6–8 人日）

| ID | 功能 | 默认行为 | 现有用户会注意到 | 关键防回归 | 估工 |
|---|---|---|---|---|---|
| C19 | 渠道模板：国内厂商 Anthropic 协议预设、「获取 API Key」官方链接（禁止 aff/ref/utm）、Key 占位符、`{host}` 占位符保存拦截 | 只加入口 | 预设下拉多约 5 条「国内 · Anthropic」 | 地址逐家对照官方文档，核实不了的不加；`providerPresets.test.mjs` 的「正好 58 条」同步改数 | 1.5–2 |
| C22 | 模型发现差异标记（新发现 / 本次未返回）、批量启停、复制 Provider | 只加入口 | 抽屉里多标签与两个批量按钮，渠道卡多「复制」 | 「本次未返回」只做提示，不自动停用（Silk 整体替换的做法不抄）；复制时不能沿用 `props.index`，否则会覆盖源 Provider；local-codex 隐藏复制入口 | 1.5–2 |
| C21 | 留空的上下文窗口/最大输出显示实际生效值与来源 | 只加入口 | 「默认」变成「200K · 前缀推断」 | 生效值只对 Cursor 路径成立（relay 不回填），文案要注明 | 1–1.5 |
| C18 | OpenAI 端点「自动」：配置时判定，**不新增枚举值**；测速 404/405 时提供「改用 Chat Completions」 | 默认行为会变（仅新建模型） | 新建模型若渠道不支持 responses，保存时自动选 chat 并提示 | 不得把 `auto` 写进 config.yaml：旧版读到未知枚举会触发 §3.2 的整份重置；改已保存模型的端点会让渠道 ID 漂移，只在用户点击时发生 | 2.5–3 |
| C20 | 测速结果持久化（`~/.vibeone/data/model-tests.json`，不存原始响应、脱敏 apiKey）+ 过期标记 + 批量测速费用确认 | 只加入口 | 重启后仍显示上次结果与测试时间 | 依赖 C20-0；测试一律注入路径，挂 `testhome.Main` | 1.5–2 |

顺序：C19 → C22 → C21 → C18 → C20。它们都改 `ProviderDrawer.vue`，而 `modelEditorLocalAccount.test.mjs` 对它有正则锚点。

### 第 5 批：桌面与其余

| ID | 功能 | 默认行为 | 关键防回归 | 估工 |
|---|---|---|---|---|
| C25 A | 更新检查/下载/安装分离，失败原因分类（借 Silk 检查与安装分离） | 修 bug | 去掉 `/relay` 闸门后，更新弹窗不能叠在激活页上 | 0.75–1 |
| C27 | 前端渲染错误边界 + 前端错误写 app.log | 修 bug | **红队 blocking 2**：key 不能用 `route.fullPath`，否则用量页、指南页切换 query 会整页重挂载；改用 `route.path`。上报失败要 catch 并防重入，不能自激 | 1–1.5 |
| C16 | 设置页「用量」分区、导出另存为、定向删除 | 只加入口 | 同一 PR 改写 `TestUsageBridgeUsesBoundedContextsAndLocalAgentControl`（`SetUsageAgentEnabled(true)` 改为拒绝）；保存框的等待时间不计入 bridge 预算 | 3–4 |
| C17 A | 诊断抽屉与可预览的脱敏诊断包（只含元数据） | 只加入口 | 依赖 C14 与 C16；捕获正文（B 阶段）必须异步、有界、丢弃，不能同步写在 BidiAppend 热路径上 | 2–3 |
| C12 | 上游手动代理（全局 v1，默认关） | 新能力默认关 | 只在启动和保存时读盘，不在每秒重建的代理快照里读；文案写明 Cursor 的 CONNECT 直通流量不经手动代理 | 1.5–2 |
| C28 | 配置导入导出与写入前恢复点 | 只加入口 | 排在 C23 之后；后台写入不触发恢复点 | 1–1.5（A 阶段） |

### 暂缓（later）

| ID | 功能 | 暂缓理由 |
|---|---|---|
| C05 | Codex 别名兜底元数据投影 | 先 0.5 人日真机确认 `vibeone-main` 是否每轮告警，再决定 |
| C08 | 本地访问 token | 浏览器攻击面由 C07 先挡；占位 key 兼作接管标记，必须等 C02 改完同一批识别代码 |
| C09 | 档位有序备用候选 | 用 Silk v1.2.1 定「失败作用域」闭集；需要 C14 一个版本的失败数据，以及会话粘性设计（缓存域含 channel） |
| C13 | 通用 API 入口与跨协议转换 | 6–10 / 8–15 人日，依赖 C08 |
| C24 / desktop-new-1 | 价格目录版本卡、来源可见与回滚 | 每次发布都带新内置目录，收益低；回滚还要先定补价语义 |
| C26 / C29 | 开机自启、系统通知 | 公证之前隐藏启动失败不可见 |
| C21-b、models-new-1 | 刷新 modelcaps 精确表、`/models` 多形态解析 | 默认值会变，需逐个核对官方数值 |
| relay-new-2 / C15b | 本机 Codex 429/400 保留上游结构 | 两份设计规格冲突，且依赖真机确认 Codex 是否读 429 的字段决定重试 |

## 5. 防回归总规则（每个 PR 都适用）

1. **验证基线**：`go build ./... && go test ./...`，linux/windows 跨编译那两行，`cd frontend && npm run build && npm test`（新环境先 `wails3 generate bindings -clean=true`），`git diff --check`。另跑本域定向测试，并做一次变异检验。
2. **兼容契约不碰或只追加**：
   - config.yaml 不新增枚举值（旧版读到会整份重置）；
   - 接管 manifest 只追加可选字段；
   - Provider ID 与渠道 ID 的哈希输入不变；
   - 占位 key `vibeone-relay` 与 `vibeone-` 别名前缀永久兼容识别；
   - usage 迁移幂等；
   - UsageService 方法数（Go 与前端各钉一处）同步改。
3. **单一真源串行改**：`catalog.json`（每个 PR rebase 后重跑 `npm run build`，不手动合并）；`NetworkList.vue` 与 README「联网清单」（C12、C16、C18 新增出站都要各加一行）；`Settings.vue`（6 项都要加分区，先抽子组件，守住 300 行上限）；`ProviderDrawer.vue`。
4. **共享识别代码串行**：C01 → C02 → C03 → C04 → C08 共用 manifest、`liveIsManaged` 与占位 key 判据；C23 → C28 共用 `store.go` 的 Save/Load；C10 → C18 → C20。
5. **需真机门禁的不先发**：C06 的 Codex 补帧、C07 的拦截模式、C02、C05、relay-new-2。PR 描述里贴不出真机输出，就不能声称「已验证」。
6. **i18n**：新文案补 en-US/ja-JP/ru-RU。

## 6. 不复制

- Prism WASM 协议内核及其在线下载：同源校验无签名；`v-html` 不净化。
- Silk 的转换实现：SSE 反复转换整个前缀，非流只聚合 Chat 文本。
- 文本猜测式的用户友好错误层：Silk 自己已删除。
- 网关化能力：负载均衡、网关限流、规则路由、插件钩子与默认上下文裁剪、多网关 Key、多预设库、更多客户端 writer。理由见前两轮报告。
- Silk 的静默回填：会把网关注入的 base_url 与 token 写回预设。
- 进入关于页即静默联网检查：与「更新只许手动」冲突。
