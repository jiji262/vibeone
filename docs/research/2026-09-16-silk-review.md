# Silk 借鉴研究复核：Codex 报告核验与最终功能清单

日期：2026-09-16。复核对象：`docs/research/2026-09-14-silk-comparison.md`（下称「对比报告」）与 `docs/research/2026-09-14-functional-backlog.md`（下称「F 清单」）。

**结论**：Codex 对两边代码的事实判断大体准确，Silk 成熟度的警示也成立；但它**漏掉了 VibeOne 里正在伤害用户的几个问题**，其中最严重的是「每次停止服务或退出应用，都会把客户端配置整份回滚到首次接管时的快照」。按价值重新排序后，最先该做的不是多渠道回退或钥匙串，而是下面第 2 节的 6 项修复，合计约 8–14 人日。

## 1. 方法与证据边界

- **Silk**：`/tmp/silk-research`，HEAD `9cc53bb`（比 Codex 核对的 v1.1.3 `101561a` 多一个提交，只改 OMP 预设表单，后端完全一致）。
- **VibeOne**：本地工作区（含未提交改名改动），HEAD `41af386`。
- **流程**：14 个只读子代理分 4 段——①逐条核验 Codex 论断（VibeOne 侧 23 条、Silk 侧 27 条）；②独立盘点 Silk 前后端与文档（106 个功能点，含查漏）；③按 6 个功能域逐项对照 VibeOne 源码评估（82 个候选）；④工程视角、产品视角两路反驳。主线程又亲自抽查了 8 条会改变排序的关键结论，全部属实。
- **边界**：全部是静态阅读，没有运行两项目的测试、安装包或真实上游请求。标「需真机确认」的条目，在贴出真机输出前不能当成已证实。Codex CLI 行为引用 `openai/codex@50d7795` 源码，未确认与用户实际安装版本一致。估工是单人熟悉项目的人日范围，含定向回归。

## 2. 最终排序：先做这 6 项（P0）

排序原则：先修正在伤害用户的问题，再做新增能力。前 3 项与 Silk 借鉴直接相关，Codex 都只看到了一部分。

| # | 功能 | 为什么排在这里 | 估工 |
|---|---|---|---|
| 1 | 接管恢复改为字段级，Codex 写入改为定向合并 | 所有接管用户、每次退出都在丢配置 | 阶段 A 1–2 人日；阶段 B 5–8 人日 |
| 2 | config.yaml 出错时不再清空全部 Provider | 手改一次 YAML 就可能丢掉全部渠道，界面零提示 | 2–3 人日 |
| 3 | relay 直通流截断如实报错 | 上游断流被伪装成正常结束，客户端和用量都记成成功 | 0.5 人日 |
| 4 | 本地入口的浏览器跨站防护 + 强制回环 | 网页可经 WebSocket 拿到带用户 Key 的完整上游通道 | 1–2 人日 |
| 5 | relay 请求摘要日志 + 失败分类 | relay 失败在 app.log 零线索；也是决定要不要做回退的数据来源 | 2–3 人日 |
| 6 | 预设和模型发现提示 OpenAI 端点形态 | 新模型默认 `/v1/responses`，只支持 chat 的厂商首测必失败 | 1–2 人日 |

### 2.1 接管恢复改为字段级（Codex F01 的扩大版）

**Codex 说对的**：`internal/clients/codex.go:37-53` 用空 Builder 拼整份 config.toml，`:77-78` 原子覆盖，接管期间用户的 MCP、profiles、projects 消失。

**Codex 漏掉的，更严重**：
1. 快照只在首次接管时拍一次：`internal/clients/snapshot.go:83-85` 已有条目直接返回，全仓没有删除 manifest 条目的代码。
2. 恢复是整份写回：`snapshot.go:224-241`。
3. 恢复在每次停止服务、每次退出应用时执行：`internal/client/lifecycle_stop.go:39-44`、`:114-119` → `internal/client/clients.go:148-172`。每次启动又重新接管：`lifecycle_start.go:121`。
4. 后果：首次接管之后，用户或 Claude Code 自己对 `~/.claude/settings.json` 的任何改动（hooks、permissions、plugins、statusLine），每次退出都回滚到几个月前的快照。Codex 同理。Codex 报告说「Claude 路径已合并 env，不需要改」，只看了写入，没看恢复。
5. 附带问题：`codex.go:70-76` 把 auth.json 整份写成占位 key；`fsutil.go:15-25` 每次接管和恢复都新增含 OAuth token 的 `.bak`，永不清理；`codex.go:43` provider id 写死 `custom`，会吞掉用户同名表。

**做法**：
- **阶段 A（先止血，1–2 人日）**
  1. Claude 侧：恢复时读当前 live，删掉 8 个受管 env 键（`liveread.go:14-23`），再从现有快照里把这 8 个键的原值填回，其余字节不动。
  2. 快照按会话刷新：恢复成功后删 manifest 条目和快照。**必须在 `ComposeExternal` 整体成功返回后、事务外执行**——在回调内删，overlay 收尾失败会回滚 config 却不回滚快照，下次会把用户 config.toml 清空后存成快照（`internal/usage/overlay/external.go:89-94`）。
  3. 备份按 tag 只保留最近 N 份。
- **阶段 B（5–8 人日）**
  1. Codex 定向合并写入：**复用 `internal/usage/overlay` 已有的字节保留 TOML 工具**（`tomlvalid.go`、`codexrestore.go` 三方合并、`journalcas.go`），Codex 报告没发现它。provider 表改名 `vibeone`。
  2. 崩溃残留清洗（`snapshot.go:127-137` 目前整份清空 Codex config）同步改为只剥受管键，否则一次崩溃就丢光用户配置。
  3. 评估不再改写 auth.json：`codex.go:51` 写了 `requires_openai_auth = false`，占位 key 实际只起接管标记作用，需真机确认。

**从 Silk 借什么**：只借「字段归属」概念和「保留 provider ID」的小防护。Silk 自己的实现没闭环：回填会把网关注入的 base_url 和 token 写回预设（`harness/codex.rs:118-120`），Claude 启动导入后 `remove_keys` 会误删用户 env（`harness/claude_code.rs:58-62`），不能照搬。

**上线风险，要写进验收**：保留用户配置后，「Codex + MCP/web_search + Chat-only 渠道」会从「能用但没 MCP」变成「整轮失败」——`internal/backend/relay/openai_convert_request.go:254-266` 遇到非 function 工具直接报错。需真机抓包确认别名下 Codex 实际发哪些工具类型，再决定改为剔除加提示。

**验收**：接管后在 settings.json 新增 hooks，停止服务再启动，hooks 仍在；接管期间 `codex mcp add` 的配置在退出后保留；外部改了受管键时不覆盖并返回冲突；连续 50 次启停后每个 tag 的备份数不超过上限。

### 2.2 config.yaml 出错时不再清空全部 Provider（Silk 独有，Codex 未提）

> **2026-09-16 补注（PM 复核红队发现）**：下面描述的 `recoverCorruptLocked` 行为**只存在于当前未提交的工作区**（`internal/backend/server/config/store.go` +77 行）。`git show HEAD:internal/backend/server/config/store.go` 第 84-90 行在解析失败时只返回错误、不写盘，热重载随之跳过。所以这不是已发布行为，而是待提交改动引入的回归；正确处理是在落地工作区时撤回热重载路径的写盘（约 0.5 人日），而不是立项 2–3 人日。「schema 前后版本兼容的降级语义」仍值得单独立项。详见 `2026-09-16-pm-prioritization.md` §3 #2。

**现状**（以工作区为准，已抽查属实）：
- `internal/backend/server/config/store.go:118-125`：YAML 解析失败和 `NormalizeConfig` 语义校验失败都进入 `recoverCorruptLocked`，原文件改名 `.corrupt-<ts>`，写回默认配置。
- 热重载 `manager.go:199-233`：第一次失败只跳过；但文件已被改写成默认值，下个周期指纹变化，加载默认配置并 `setCurrent`，**运行中的全部 Provider 被清空**。
- `CorruptConfigError` 在 client、bridge、frontend 零引用，用户只看到配置消失。
- 语义校验包括「未知 client ID」「apiKey 非空」等（`types_client_binding.go:70-73`、`types_provider.go:106-107`），所以版本回退后遇到新版写入的字段，也会整份重置。

**Silk 的可借手法**：外部修改解析失败时忽略并保留内存配置（`src-tauri/src/application/config_watcher.rs:102-107`）。

**做法**：热重载失败不改写磁盘、保留内存配置；只有 YAML 语法错误才在启动时留档重置，语义错误降级为「剔除非法绑定并提示」；经 bridge 暴露备份路径与错误，前端提示；`saveLocked` 改随机临时文件名。

**验收**：运行中把 config.yaml 改成非法 YAML 或非法端口，跨两个热重载周期后 Providers 不变、文件仍是用户原文；修正后热重载生效；启动遇到损坏文件时界面可见备份路径。

### 2.3 relay 直通流截断如实报错（两路反驳中发现）

`internal/backend/relay/forward.go:138-156` 的 `streamCopy` 在读错误或空闲看门狗超时时直接 return。handler 正常返回，net/http 照常写出 chunked 终止块，Claude Code / Codex 看到的是干净 EOF，不是连接中断。转换路径已补发 `response.failed`（`codex_convert_forward.go:123-125`），直通路径没有。

这正是 Codex F02 验收里「HTTP 200 后断流不能显示成功」的实际缺陷，Silk 也有同样问题（`dispatch_upstream.rs:475-500` 记成 200）。修法是读错误时 `panic(http.ErrAbortHandler)` 或等价中断，并记录终态。它是 2.5 与后续回退功能的前置。

### 2.4 本地入口浏览器跨站防护 + 强制回环（Codex F03 里更便宜、更重要的那一半）

**现状**：
- relay 没有任何 Origin、Host、Content-Type 校验；`text/plain` 的跨站简单请求无需预检就能触发上游调用。
- `relay/websocket.go:29-78` 只看 Upgrade 头，`copyWebSocketHeaders`（`:167-183`）把浏览器的 Origin、Cookie 原样转给上游。浏览器 WebSocket 握手不受 CORS 约束，恶意页面能拿到可读写的完整通道。本机 Codex 渠道还会注入用户真实的 ChatGPT OAuth（`:60-64`），可能导致账号 token 被服务端作废。
- 监听地址只是默认 127.0.0.1，`types.go:221-238` 不强制回环。

**做法**：relay 前置 handler 校验 Host 必须是回环地址加实际端口；带 Origin 或 `Sec-Fetch-Site` 的请求拒绝；POST 必须是 `application/json`。relay 的 WebSocket 路由对受管客户端基本是死代码（Codex 默认 `supports_websockets=false`），建议直接下线或拒绝带 Origin 的升级。`normalizeListenAddr` 限定回环。18090 带着 Cursor 的 Origin，不能套同一规则，另行设计并真机回归。

**为什么排在本地访问 token（F03 另一半）之前**：同用户进程本来就能读 config.yaml 明文 Key 和写进客户端配置的 token，token 对它们没有增量防护；真正现实的攻击面是浏览器，这一项 1–2 人日就能挡住。

### 2.5 relay 请求摘要日志 + 失败分类（Codex F02 的第一刀）

**现状**：relay 包非测试代码只有两行日志（`host.go:130`、`:139`），上游失败只回写给客户端。用户能回传的诊断材料只有 app.log。Codex 说「已有用量请求明细」是错的——界面只有按日×工具×模型的聚合行，还会过滤零 token 行，失败请求完全看不到。

**Silk 的可借手法**：关键日志标记清单（可 grep 的诊断契约）；错误码与 HTTP 状态同源定义。Silk 的 `error/user_friendly.rs` 本身没有生产调用方，只借思路。

**做法**：
1. relay forward 结束时输出一行摘要：request_id、client、别名→Provider/目标模型、状态码、终态、首字节耗时、总耗时；成功请求节流。
2. 失败分类用闭集，按状态码和 Go 错误类型判定，不做文本匹配：auth_invalid、permission_or_policy、rate_limited、upstream_error、connect_failed、idle_timeout、stream_interrupted、client_cancelled、route_missing、unknown。
3. 进程内保存每个客户端最近 N 次失败，在 Relay 页展示，不动 usage.db schema。
4. 标记清单写进 `docs/spec/`。

完整的逐请求诊断表与列表 UI（observability-1）放 P1：Cursor 请求不在 usage.db，「两套用量合一」没定之前，新表只覆盖 relay 客户端。

### 2.6 OpenAI 端点形态提示（Silk 独有，Codex 未提）

`frontend/src/state/appState.js:301`、`:465` 新模型默认 `/v1/responses`；58 条预设（`frontend/src/data/providerPresets.js`）没有端点字段，其中 DeepSeek、智谱、Kimi、MiniMax 等十余家国内厂商都是 openai 类型。只支持 chat/completions 的厂商首测必然 404，用户要逐个模型改端点。

Silk 透传了 `supported_endpoint_types` 但没用上，识别思路可借。做法：给已按官方文档核实只支持 chat 的厂商加端点默认值；模型发现返回该字段时预选；已保存模型不改。

## 3. P1：值得做，但要先设计或等前置

| 功能 | 对应 Codex | 前置 / 要先解决的问题 | 估工 |
|---|---|---|---|
| Codex 别名兜底元数据 | 无（Silk 的 `model_context_window` 字段引出） | 先真机确认；见 3.1 | 确认 0.5；实现 2–4 |
| relay 档位有序备用候选 | F09 | 见 3.2 | 8–12 |
| 本地访问 token | F03 后半 | 与 2.1 改同一批识别代码，必须串行；见 3.3 | 5–8 |
| 设置页「用量」分区 | F04 前半 | 同批删除 `SetUsageAgentEnabled` 入口 | 2–4 |
| 前端渲染错误边界，错误写 app.log | 无（Silk 独有） | 无 | 1–1.5 |
| 模型测速结果持久化 + 过期标记 | F06 前半 | 无；工具往返探测等有真实反馈再做 | 1 |
| 能力解析值与来源展示；刷新 modelcaps 精确表 | 对比报告 3.5 | 无 | 1.5–3 |
| 手动上游代理（系统开 PAC 时现在静默直连） | 无（Silk 独有） | 不得把代理计入 Provider ID 哈希 | 1.5–3 |
| 模型发现标「新发现 / 不在本次列表」+ 批量启停 | 无（Silk 独有） | 与 2.6 同批改 ProviderDrawer | 1–2 |
| 按真实模型 ID 透传；Codex 多档位 | 无 | 同名模型歧义规则；Codex `-m` 行为需真机 | 4–7 |
| 更新清单独立签名 + 失败原因分类 | F08 | 与 Developer ID 公证同期；私钥必须离线，不能放 GitHub secrets | 3–5（错误分类可先做 0.5–1） |
| 开机自启并静默到托盘 | 无（Silk 独有） | 未公证先解决；隐藏启动被授权闸门拦下时要主动显示窗口 | 3–5 |
| 逐请求诊断表与列表、诊断抽屉 | F02 后半 | 「两套用量合一」的结论 | 6–10 |
| 限时「捕获下一次请求」+ 脱敏问题包 | F02 后半 | 收敛现有隐藏的 `log: true` 抓包（`forwarder/debug_recorder.go`） | 5–8 |
| 用量导出另存为文件 / 定向删除 | F04 后半 | 导出现在写进内部 blob；删除需要逐请求列表 | 3–5 / 2–3 |
| 受管字段冲突三选一界面、变更摘要 | F01 第 2、4、5 点 | 2.1 产出字段级冲突数据 | 3–5 |

### 3.1 Codex 别名兜底元数据

`openai/codex@50d7795` 的 `codex-rs/models-manager/src/model_info.rs:112-149`（已抽查）：未知模型 slug 使用兜底元数据——推理档位列表为空、`apply_patch_tool_type=None`、工具输出截断 10KB、窗口 272K；`core/src/session/turn_context.rs:1156` 每轮发警告「Model metadata ... not found ... can degrade performance」。VibeOne 写入的 `model = "vibeone-main"`（`internal/clients/codex.go:44`）大概率命中这条路径。

如果真机确认，**所有 Codex 接管用户都在降级体验下运行**，价值应升到 P0。候选解法：写入 VibeOne 生成的 `model_catalog_json`，或写 `model_context_window` 等键。两者都与「换渠道免重启」有张力，要先设计。

### 3.2 relay 有序备用候选（F09）为什么降级

价值成立，Silk 的反例也属实：429/401/403/503 直接终止（`gateway/pipeline.rs:209-227`），多 Key 在最常见的限流场景下不起作用。但直接做会踩这些坑：
1. **没有会话键**：relay 只认 Session-Id 等头（`usage_capture.go:41-50`），Claude Code 请求很可能为空，「切走后留在备用」无法实现。
2. **prompt cache**：缓存域含 channel 与 baseURL（`internal/promptcache/policy.go:118-126`），来回切换或轮询会让长会话整段重新写缓存。回退必须会话粘性。
3. **历史兼容**：thinking signature、Codex `store=false` 下的加密推理会原样发给备用上游，可能 400。
4. **重试放大**：Codex 默认请求重试 4 次、流重试 5 次，relay 再乘候选数。
5. **计量**：attemptID 写死 `:attempt:1`（`usage_capture.go:54`）。
6. **没数据**：不知道上游失败有多频繁。先做 2.5，收集一个版本的失败数据再决定。

Cursor 路径的回退另算 6–10 人日，受 mitm 60s 超时与 Bidi 教训约束。同一 Provider 的多 Key 池（F12）不单独立项：备用候选指向「同 BaseURL、不同 Key 的另一个 Provider」即可覆盖，轮询还与缓存冲突。

### 3.3 本地访问 token（F03 后半）的设计要点

- 占位 key `vibeone-relay` 同时是接管识别标记，6 处等值判断（`liveread.go:63-78`、`detect.go:76`、`snapshot.go:175`、`import.go:29`、`codexauth.go:111` 等），换随机 token 要改成前缀识别并兼容旧常量。
- token 必须持久化，按客户端 HMAC 派生，直接复用 OTel 接收端现成方案（`internal/usage/otel/token.go`、`source_tokens.go`、`auth.go` 常量时间比较）。
- 轮换可用 Claude Code 的 `apiKeyHelper`、Codex 的命令式 auth 动态取值，免去重写客户端文件（外部文档，未在本仓核实）。
- 威胁模型如实写：防的是浏览器、同机其他 OS 用户、读不到家目录的容器，防不了同用户恶意进程。

## 4. 不做（含理由）

**Codex 提出、建议暂不做**：
- **F05 系统钥匙串**：渠道 ID 和 Provider ID 由明文 Key 参与哈希（`internal/modelchannel/identity.go:74-91`、`types_provider.go:116-118`），挪走 Key 会触发 hash 漂移；macOS 只有 ad-hoc 签名，钥匙串 ACL 可能每次更新都弹框；对同用户进程没有增量防护。等 Developer ID 签名与 ID 解耦设计就绪。去掉 localStorage 里的 apiKey（`appState.js:1398-1424`）并入此项，单独做安全收益接近零。
- **F07 配置导入导出**：「默认不含 Key」与 apiKey 必填校验冲突，要先设计草稿态；误删和损坏由 2.2 先兜住。
- **F10 通用标准 API 入口、F11 跨协议转换**：已在 V2 规划（`docs/superpowers/specs/2026-08-08-multi-client-relay-design.md`），依赖 token；F10 估工应为 6–10 人日，F11 单方向 8–15 人日，Go adapter 只有请求构造可复用。
- **F12 多 Key 池**：见 3.2。

**Silk 有、VibeOne 不需要**：
- 负载均衡、网关限流（Silk 的 TPM 固定传 0，`rate_limit.rs:154`）、规则路由（代码已删）、多网关 Key（Silk 用 ADR 删除）、插件体系。
- 客户端多预设库、官方直连锚定卡、启动导入为预设、更多客户端 writer（OpenCode / Gemini CLI / Hermes / OMP）：与「仅中继、免重启热切换」的设计决策冲突，或对核心用户价值低。
- 模型广场、统计分析页、token 估算、按天日志保留、闪屏 / 帮助中心 / 快捷操作、托盘、主题：VibeOne 已有更完整的实现，或 Silk 实现不成熟。

**Silk 的反面教材，建议写进 `docs/spec/forbidden-patterns.md`**：
1. 默认开启、无开关地截断用户上下文（`gateway/plugins/mod.rs:221-386`）。
2. 请求头白名单丢掉 `anthropic-beta`，写死 `anthropic-version`（`gateway/header_config.rs:17-35`、`protocol/adapters.rs:84`）。
3. 流中途失败仍记 200 成功。
4. 界面安全状态读配置字段而不是实际行为（`allow_remote` 只是 UI）。
5. 非流请求强制上游流式，再只聚合出 Chat 文本。
6. 400 换 Key 重试，429 却直接终止。

## 5. Codex 报告逐项评价

### 5.1 说对的

- VibeOne 侧：接管已有快照 / 备份 / 原子写 / 漂移检测 / 导入（V2）；Provider 单 Key、档位单目标、不做服务端重试（V4）；updater 只校验同源 SHA-256（V6）；relay 协议矩阵（V8）；已有生成测速（V9）；modelcaps 无来源元数据（V10）；无配置包（V12）；已有预设与模型发现（V13）。
- Silk 侧：S3–S8、S10–S21 全部属实，包括 Trace 返回空串、401/403/429/503 直接终止、SSE 反复转换整个前缀、非流聚合只取 Chat 文本、主密钥存普通文件、导出明文、Provider 测试只 GET `/v1/models`。
- 大方向：借契约不借代码、不引入 Prism WASM、保持手动更新、AGPL 许可提醒，都对。

### 5.2 说错或低估的

| 条目 | Codex 原话 | 实际情况 |
|---|---|---|
| F01 | 「Claude 路径已合并 env，不需要重写」 | 恢复是整份回写永久快照，每次退出触发，见 2.1 |
| F01 实现 | 「在 internal/clients 增加读取与解析」 | `internal/usage/overlay` 已有字节保留的同构实现 |
| F02 | 「已有用量请求明细」 | 只有按日聚合，失败请求不可见（核验 V20 判错） |
| F02 | 「部分原始响应展示」 | 仅模型测速失败时可见错误文本 |
| F03 | 「默认继续仅监听本机」 | 只是默认值，配置不强制回环；且漏了 WebSocket 跨站 |
| F03 估工 3–5 | — | 占位 key 兼作识别标记，5–8 人日 |
| F04 | 「主要补 UI，2–4 人日」 | 导出写内部 blob、删除需逐请求列表、`setAgentEnabled` 会把已退役的 launchd agent 装回来 |
| F05 | 「config.yaml 0600 明文」 | 另有 localStorage 全量副本、含 OAuth 的无限备份；Key 参与 ID 哈希 |
| F09 | 回退契约 | 漏了 prompt cache 粘性、会话键缺失、客户端自带重试、attempt 身份 |
| 3.5 | Silk 目录含「家族、来源链接」 | 字段在 DB 里，但 API 不输出；目录只有 8 条过时模型 |
| 第 6 节 | Silk「自动检查更新」 | 只在进入关于页时检查一次，带 5 分钟缓存 |

### 5.3 漏掉的 Silk 可借鉴项

配置热重载保留上次有效值（2.2）、OpenAI 端点形态识别（2.6）、日志标记契约（2.5）、开机自启、前端错误边界、手动上游代理、Key 申请链接、模型发现差异标记、透传路径单一判据且 fail-closed、保留 provider ID 防护。

## 6. 顺带发现（与 Silk 无关，需要你决策）

1. **macOS 未公证**：DMG 首次打开提示「已损坏」，已在 `docs/superpowers/specs/2026-09-09-product-tech-review.md` 列为 P0，阻塞在 Developer ID 证书。比本报告任何一项都急。
2. **指南页隐私声明与代码不符**：`frontend/src/views/Guide.vue:15` 写「VibeOne 没有服务端，也就无从上传」，但授权激活与周期心跳会上报设备指纹（`internal/license/fingerprint.go` 含机器码与主机名明文拼接），`internal/license/keys.go:13` 有服务端地址。文案至少要如实写明；指纹是否哈希、公告通道是否保留，需要产品决策。
3. **dotfiles 软链用户无法接管**：写路径逐级 `O_NOFOLLOW`（`internal/clients/safepath_unix.go`），`~/.claude` 或 `~/.codex` 是 stow / chezmoi 软链时直接失败，报错难懂。
4. **config.yaml 前后版本兼容缺约定**：新增 client ID、枚举值或引用校验，旧版本读到会判成损坏并重置。给 schema 加东西的功能（备用候选、代理、多档位）立项前要先定降级语义。2.2 修好后风险下降。
