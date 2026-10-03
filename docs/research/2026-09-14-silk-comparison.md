# Silk 与 VibeOne：功能及实现借鉴研究

研究日期：2026-09-14。结论：优先借鉴「接管时保留用户配置、请求诊断、模型候选路由」；通用协议网关是中期方向。Silk 的模块设计有参考价值，但回退、非流协议、Trace、插件等存在实际接线缺口，不能整套移植或据 README 宣称成熟。

## 1. 研究基准与证据边界

- Silk：GitHub 当前源码固定到 [101561a5adf66e2a5978931a542dc2c931f1325a][s-root]，对应 [v1.1.3 发布][s-release]；技术栈 Rust/Axum/Tauri 2/Vue 3，协议转换依赖 Prism WASM。
- VibeOne：本地 HEAD `41af3867586bff267f70cf0e8330568be5689898`，**以当前含未提交改动的工作区为比较对象**。旧产品评审只用于定位，结论重新核对源码。
- 方法：三个独立只读研究任务分别覆盖 VibeOne 能力、Silk 网关、Silk 桌面产品；主线程核对重点与交叉结论。阅读生产调用链、数据结构、UI 消费方、测试源码、发布配置和 GitHub 元数据。
- 本轮未运行两项目测试、安装包或真实上游请求；「已实现」仅表示代码路径存在。「静态风险」表示从代码推导，未经运行复现。GitHub 发布构建成功不能替代协议端到端验证。
- 本次仅新增这份研究文档，没有修改应用代码、用户配置或数据库。估工是单名熟悉项目工程师的初步人日范围，包含定向回归，不是交付承诺。

## 2. 先排除重复建设

| 能力 | VibeOne 当前状态 | 对借鉴方向的影响 |
|---|---|---|
| Provider 预设、模型发现、批量添加 | 已有静态预设、远端模型列表及多选配置 | 不需要再新造 Provider 模板或模型发现；参见 [ProviderDrawer][v-provider-ui] |
| 模型生成测速 | 已有单模型、单 Provider、全模型测速及首文本时间/输出速率 | 比 Silk 的 GET 模型列表测试更深入；参见 [benchmark][v-benchmark] |
| Claude Code / Codex 接管及恢复 | 已有快照、备份、原子写、漂移检测、原配置导入 | 应补接管期间保留非受管字段，不是重新开发接管；参见 [客户端服务][v-clients] |
| 本地用量与费用、prompt cache | 已有历史采集、中继捕获、缓存读写、价格目录及补价 | 保持已有统计和缓存实现，借鉴诊断展示；参见 [UsageLocal][v-usage-ui]、[prompt cache][v-cache] |
| 模型别名与渠道标识容错 | 已有 Claude 档位、Codex main、逐档目标覆盖及旧渠道 ID 解析 | 新增点是「一个逻辑目标的多个候选和健康调度」，不是首次引入别名；参见 [绑定类型][v-bindings] |

VibeOne 的 Cursor 专用协议、MITM/CA、Bidi/SSE 会话处理，以及 Claude/Codex 历史用量采集，是本项目已有的专门能力。此次没有发现 Silk 对等的 Cursor 私有协议适配。没有理由为借鉴它而更换 Go/Wails 或改造整个桌面框架。

## 3. 最值得做的五项

### 3.1 接管只修改受管字段，保留用户 MCP / profiles —— 第一优先级

**用户收益**：打开 VibeOne 接管后，原来的 MCP、项目设置、自定义 profile 仍可用；退出接管时保留接管期间用户新增的无关设置。

**Silk 的实现**：`HarnessWriter` 明确字段归属，写入新预设字段、移除旧预设残留、保留其他字段。Codex writer 先解析现有 TOML，再更新模型/Provider 对应字段。切换预设前还会读取 live 文件，将用户手工变更回填预设。见 [writer 合同][s-harness]、[Codex 合并写][s-codex]、[切换前回填][s-backfill]。

**VibeOne 的明确差距**：[codexConfigForRelay][v-codex] 使用空 `strings.Builder` 生成整份配置；`applyCodex` 在第 77–78 行直接原子覆盖 live 文件。因此旧文件中的 `[mcp_servers]`、`[profiles]`、项目和审批设置不会进入新文件。备份可用于恢复，但不能让这些设置在接管期间继续生效。Claude 路径已经会合并 env，不需要按 Codex 的方式重写它。

**建议实现**：在 `internal/clients` 保留现有快照/路径安全/失败回滚机制，为 Codex 增加读取与解析、明确受管键集合、字段级合并与恢复。保存前核对文件版本；如受管键被外部修改，展示具体差异。不要把「整个 Provider 子表」默认当成自己的资产。

**验收**：含 MCP/profile/未知字段的配置，接管→切模型→还原后仍保留；接管期间新增的非受管字段不丢；损坏 TOML 不被覆盖；双文件写失败给出真实回滚结果。

**估工**：基础合并 2–4 人日；包含字段级恢复、冲突提示和全部接管入口回归 4–7 人日。Silk 的固定临时文件名、内存快照、忽略恢复错误等实现不应照搬；它的 Codex writer 也会丢 TOML 注释，且未使用合同中的 `remove_keys` 参数。

### 3.2 请求诊断详情与脱敏问题包 —— 最直接的体验增量

**用户收益**：用户能回答「这次请求实际走哪个渠道和模型、卡在连接还是生成、为何失败」，支持排障无需先让用户翻整个日志目录。

**Silk 的实现**：日志 DTO 和详情页已接通，包含请求 ID、逻辑/实际模型、入站/出站协议、渠道与 Key 名称、重试次数、响应耗时/总耗时、错误码和 Token；有复制 JSON、导出 CSV。SSE 路径用完成信号异步补总耗时。见 [日志 DTO][s-log-dto]、[详情页][s-log-ui]、[流完成后日志][s-stream-log]。

**VibeOne 的基础**：已有 app/crash 日志、用量明细、测速错误和 cache diagnostics。缺口是面向用户的路由决策/失败解释及一键脱敏问题包，不是再造一个用量数据库。见 [Settings 日志入口][v-settings]、[UsageLocal][v-usage-ui]。

**建议实现**：以现有 request/attempt 身份关联诊断，记录入站客户端、目标候选、实际 Provider/模型、首个有效内容时间、结束状态与原因。用量聚合仍使用现有真源。第一版只存元数据；「捕获下一次请求」需用户显式开启、限时限大小、默认脱敏，导出前可预览。

**验收**：错误鉴权、限流、连接超时、流中途断开都能区分；HTTP 200 之后的流失败不能显示成功；取消与失败分开；导出的 headers/body 不含密钥或账号 token。

**估工**：元数据详情 3–5 人日；含按次捕获与脱敏问题包 5–8 人日。Silk 的 [TraceManager::read_logs][s-trace] 当前直接返回空字符串，不能把它当成现成的逐阶段协议追踪器。

### 3.3 多 Key + 同模型多 Provider 候选 + 有界故障回退 —— 核心功能增量

**用户收益**：同一模型在渠道 A 限流时切到用户指定的渠道 B；同一供应商的多个合法 Key 可分配请求。客户端继续使用稳定模型名称。

**Silk 的实现**：模型映射展开成 Provider×远程模型候选；独立 scheduler 负责重试/升级/终止，Key 选择共享轮询状态，并排除本请求已失败的 Key。见 [候选展开][s-route]、[Key 选择][s-key-select]、[负载均衡][s-balance]。

**VibeOne 的差距**：Provider 只有一个 `APIKey`；每个档位解析到单一目标；[retry.go][v-retry] 明确不做通用服务端重试，由客户端重连。现有渠道 ID fallback 是身份解析容错，不能当作故障切换。Anthropic 个别参数兼容重试也不是通用调度器。

**建议实现**：先把已有档位目标扩为显式有序候选，再引入 Key 池。权威配置仍为 `Config.Providers` 及显式路由设置，`ModelAdapters` 继续只作派生投影；健康/冷却/轮询位置是独立运行时状态。默认只在用户选定的等价模型间切换，跨模型降级必须显式配置并可见。

**必须先确定的契约**：确认认证失效才标记凭据不可用；403 按错误内容区分模型权限、地域/策略限制与凭据问题，健康状态作用域与失败范围一致。429 按 Retry-After 冷却，5xx 与传输故障分别分类；总 deadline/尝试上限约束整个请求。只对可确认未执行、上游明确拒绝执行，或具有有效幂等保证的请求自动重试；发送后执行结果不明时，默认停止自动重放并向客户端报告不确定状态。任何输出或工具事件已发给客户端后，不自动重放整次请求。手动测速不应复位真实流量的熔断状态。

**最重要的反例**：Silk 收到 401/403/429/503 时，在 [pipeline.rs:210][s-failover] 直接终止；同 Key 指数退避也只覆盖网络 send 错误。静态可推导场景：A 有两把 Key、B 可用，A 第一把返回 429，本次仍直接返回 429。它没有跨请求 Key 冷却/半开恢复；`least_conn` 也未接入真实连接生命周期。应借鉴分层，不复制错误分类。

**验收**：模拟上游覆盖 429→候选成功、401 不反复尝试坏 Key、Retry-After、全失败、取消、deadline、首输出后断流不重放、按 attempt 正确计量。

**估工**：同协议有序 Provider 回退 5–8 人日；加多 Key、冷却恢复、UI 和两条中继路径整合 10–15 人日。跨协议故障回退需依赖下一项的转换一致性，不能简单叠一个 retry 循环。

### 3.4 通用三协议入口与明确的兼容矩阵 —— 中期扩展

**用户收益**：任意支持标准端点的客户端可连接本地网关；例如让使用 Messages 的客户端选择兼容的 OpenAI 上游，不再只绑定固定协议的 Provider。

**Silk 的设计**：统一 `/v1/chat/completions`、`/v1/messages`、`/v1/responses`，协议转换从网络层分离，经 Prism 完成请求/响应/SSE 转换。这个边界值得借鉴，但当前实现不能当作完整无损互转。

**VibeOne 当前边界**：见 [relay 路由][v-relay]、[Codex 分支][v-codex-relay] 和 [绑定类型][v-bindings]。

| 入站 → 上游 | 当前代码状态 |
|---|---|
| Messages → Messages | 已有 Claude relay 直通 |
| Chat → Chat；Responses → Responses | 已有 Codex relay 直通 |
| Responses → Chat | 请求转换及回程 Responses SSE 已有，含工具参数 delta；并非全部高级语义 |
| Chat → Responses | 明确拒绝，未支持 |
| Messages ↔ OpenAI 两种协议 | 当前客户端绑定/relay 没有通用互转；Cursor 自身 adapter 能力不能等同此矩阵 |

**建议实现**：在现有 `internal/backend/relay` 增加标准入口，共用模型解析、鉴权、观测和 adapter；保持 Cursor 专有链与 `PolicyMiddleware`/双 action。优先补一个真实需求方向，如 Claude Code→OpenAI；定义内部消息/流事件的必要公共部分及协议扩展字段，同协议尽量透传。未知或无法保留的工具/状态语义应明确报兼容性限制。

**不建议引入 Silk 的具体转换实现**：其生产 SSE [累积后重复转换整个前缀][s-sse]，超过阈值才输出；非流请求先强制上游流式，再通过[只提取 Chat 文本的聚合器][s-aggregate]返回 Chat JSON，不保证 Messages/Responses、工具与推理语义。Prism 宿主有全局 Mutex，大字符串反复 `memory.grow`，当前未见回收复用路径；这会叠加长流和并发成本，尚未压测。[WASM 桥接证据][s-wasm]

**验收**：每个开放转换方向覆盖流/非流、文字/图片、并行工具、思考事件、usage、结束原因、取消及空响应；对 `previous_response_id`、服务端状态、内建工具等单独声明能力。WebSocket 协议转换另列范围，不因已有直通就认为支持。

**估工**：标准入口与现有能力复用 3–5 人日；一个完整跨协议方向 8–15 人日；三协议全面矩阵 15–25 人日以上，取决于内建工具、多模态和有状态 Responses 的范围。

### 3.5 模型能力目录与跨渠道比较 —— 补强已有模型页

**用户收益**：用户选模型时能看懂上下文、输入类型、推理支持、渠道可用性，不必记住所有 model ID；手工指定的参数不被目录更新抹掉。

**Silk 的实现**：本地 `model-catalog.json` 提供上下文/输出上限、能力、输入类型、家族、来源链接等；目录按逻辑模型名精确匹配，只补数据库中的空字段；重载失败保留旧缓存。所谓「模型广场」实际是用户自己的模型映射/多渠道池，不是实时公共市场。见 [目录结构][s-catalog]、[补全规则][s-catalog-merge]。

**VibeOne 已有部分**：`internal/modelcaps` 已是能力公共基础设施，Provider 预设、手动参数、模型列表发现、测速也已有。值得补的是来源/更新时间/输入能力展示、跨 Provider 对比，以及把「目录声明」与「本渠道实测」分开呈现。[modelcaps][v-modelcaps]

**建议实现**：扩展既有 `modelcaps`，将可维护的数据与查询逻辑分开；为能力保留来源和未知状态。显式用户值优先。远端 `/models` 声明、官方能力目录和实测结果分别记录；目录/能力未知时不假装通过，也不无条件禁用用户配置。UI 沿用当前模型页与 Daybreak 语义色，不复制 NaiveUI 的视觉体系。

**验收**：用户覆盖值跨目录更新保留；未知别名不会误标已验证；渠道只支持文本时，不因模型同名就显示该渠道已支持图片/工具。

**估工**：能力来源与展示 3–5 人日；含目录维护、更新/失效规则和跨渠道对比 5–8 人日。不推荐照搬 Silk 中已经过时的模型模板值。

## 4. 第二批可借鉴能力

| 借鉴项 | Silk 证据与成熟度 | VibeOne 落地边界 | 初步估工 |
|---|---|---|---|
| 本地网关访问 Key | [authenticate][s-auth] 验证 Bearer / x-api-key，和上游 Key 分离 | 当前 relay 只剥离入站占位凭据再用上游 Key；通用入口应配随机本地 token、Origin 边界及接管配置更新，复用已有 OTel 认证经验 | 3–5 人日 |
| 静态凭据保险箱 | [crypto][s-crypto] 确有 AES-GCM；但主密钥用普通文件保存，未见 OS Keychain/显式权限，预设字段仍可能明文 | 当前 [config.yaml][v-store] 是 0600 明文；将静态 Key 移入系统安全存储、配置保存引用，需要迁移/恢复方案。权限与加密各自保留 | 5–8 人日 |
| 安全配置迁移及用量管理入口 | [Settings][s-settings] 已接 JSON 导入导出与备份；导出解密为明文，范围不含全部预设/目录 | 配置包默认脱敏、预览范围、按 Provider 合并、导入前备份；现有 [usageSettings][v-usage-settings] 后端/状态层导出删除能力优先补 UI，不重写采集库 | 配置迁移 4–7 人日；用量入口 2–4 人日 |
| 更新包独立签名与安装能力提示 | [Tauri 公钥配置][s-updater-config]、[发布签名门禁][s-release-workflow]、[检查/安装分离][s-update-service] 已存在 | 当前 [updater][v-updater] 校验 SHA-256；借鉴签名验证，可复用价格目录 Ed25519 思路。仍只允许手动检查更新；签名不等于 macOS 公证 | 3–6 人日 |
| 客户端 writer 扩展 | [注册表][s-writers] 有 Claude Code、Codex、OpenCode、Hermes、Gemini CLI、OMP | 先完善现有接管，再按实际需求加 OpenCode 等；通用端点可减少逐客户端专用代码。配置写入成功不等于该客户端全部功能兼容 | 每客户端 3–6 人日，不含新协议 |

这些是后续设计候选。本次没有执行凭据迁移、修改 schema、改写用户配置或调整发布流程。

## 5. Silk 的实现成熟度：哪些不能按宣传直接借用

### 5.1 网关功能的五处关键边界

| 宣传或表面能力 | 当前生产代码发现 | 对 VibeOne 的启示 |
|---|---|---|
| 三级故障回退 | HTTP 401/403/429/503 直接终止；无跨请求熔断状态 | 按真实错误类型设计策略，端到端测试必须覆盖实际 handler |
| 三协议任意互转 | SSE 累积转换；非流聚合只重建 Chat 文本；工具/思考/usage 不能统一保证 | 支持矩阵要落实到方向、流形态与功能项 |
| 自动选择暴露的模型 | `models_passthrough` 暴露模型列表，不等于路由能按模型归属找 Provider | 模型发现、模型归属与请求路由必须串起来验收 |
| 断流续传/Trace | 有 Last-Event-ID 和 Trace 结构，但断流后未回到重试循环，Trace 读取为空 | 有字段或 UI 不等于生产闭环；流失败也必须落真实终态 |
| Token 限流/节省插件 | [限流入口][s-rate] 传入 token 数固定为 0；[默认插件][s-plugins] 却会裁剪上下文，PromptCache 协议名又不匹配 | 不把 RPM 当 Token 预算；裁剪必须显式可控，不能破坏工具调用历史 |

额外静态风险：跨 Provider 回退没有清除 `request_transformed`，且可能用改写后的远程模型名重新查映射，存在错误复用转换状态/别名解析失效的路径。未做运行复现，不作为已观测故障。若设计 VibeOne 回退，每个 attempt 都应从不可变原始请求和独立目标生成报文。[重路由证据][s-reroute]

### 5.2 桌面与数据层的四处边界

1. **GET 模型列表不等于模型可用**：Silk 的 [Provider test][s-provider-test] 统一 GET `/v1/models` + Bearer，没有真实生成/流/工具测试。VibeOne 应保留自己的生成测速，只补分阶段诊断。
2. **快照与原子 rename 不等于完整事务**：Silk 临时名固定、快照在内存；部分回滚错误被忽略；live 文件成功后的预设激活更新没有跨文件/DB事务。复制它的字段归属理念，保留和增强 VibeOne 已有安全写入机制。[config writer][s-config-writer]
3. **配置备份不等于完整可恢复包**：Silk JSON 导出不含 presets/catalog；DB 备份不带外置主密钥和网关 JSON；导入先存 JSON 再提交 DB，没有完整回滚。应先定义备份包含什么、恢复如何校验。[导入服务][s-transfer]
4. **不引入默认裁剪和自动检查更新**：前者会改变用户上下文，后者与 VibeOne 明确的手动更新规则冲突；主题、Provider 权威状态、无广告/无遥测边界同样保持。

Silk 有 Rust 单元测试（调度算法、认证提取、部分协议转换等），但检查的发布 workflow 未包含 `cargo test`，前端 package 也没有 test script。本轮没有执行测试，不能把「存在测试代码」写成「全套通过」。

## 6. 实现顺序与验收建议

1. **先补接管保留能力**：Codex 合并/恢复 + 原有接管回归，范围收在 `internal/clients` 和必要 UI；先消除用户设置消失的问题。
2. **把排障做成产品功能**：元数据详情 → 单次捕获/脱敏导出；网关访问 Key 在开放通用端点之前完成。
3. **增加有序候选**：先同协议、同模型、手动排序；错误分类和取消边界稳定后，再加 Key 池、冷却和可选均衡。
4. **逐方向开放协议矩阵**：复用 Go adapter 能力，补真实客户端的工具调用与流结束验证；暂不引入 WASM 宿主或第三方插件市场。
5. **最后扩大配置规模**：能力目录、多客户端、配置包迁移；这些建立在稳定接管和协议契约上。

未来实现的验收应分为：纯函数/模拟上游回归，隔离 HOME 的配置文件回归，最后真实 Cursor/Claude Code/Codex smoke。中大改动仍执行项目 Go/frontend/跨平台构建基线与独立代码审查；涉及共享配置/持久化的项目先单独确定设计及迁移边界。

**如果只选一项，先做 3.1；如果选一个中期功能，做 3.3。** 前者直接保护用户现有环境，后者把「管理很多渠道」变成「多个渠道真正提高可用性」。

## 7. 代码复用与许可边界

Silk 仓库使用 [AGPL-3.0][s-license]。本报告建议借鉴功能契约和模块划分，在 VibeOne 现有 Go 架构中实现；没有复制其代码。若后续计划直接复制代码或打包 Prism，应另行核实具体依赖的许可和分发要求，不能把「开源可读」当作任意移植授权。本报告不作法律兼容性结论。

[s-root]: https://github.com/morning-start/silk/tree/101561a5adf66e2a5978931a542dc2c931f1325a
[s-release]: https://github.com/morning-start/silk/releases/tag/v1.1.3
[s-license]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/LICENSE
[s-harness]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/harness/mod.rs#L36
[s-codex]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/harness/codex.rs#L21
[s-backfill]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/preset_service.rs#L579
[s-log-dto]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/log_service.rs#L14
[s-log-ui]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src/views/LogsView.vue#L360
[s-stream-log]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/pipeline.rs#L84
[s-trace]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/trace_manager.rs#L60
[s-route]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/resolve_route.rs#L41
[s-reroute]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/resolve_route.rs#L274
[s-key-select]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/select_channel.rs#L30
[s-balance]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/schedulers/load_balancer.rs#L122
[s-failover]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/pipeline.rs#L210
[s-sse]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/stream_response.rs#L758
[s-aggregate]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/stream_response.rs#L949
[s-wasm]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/protocol/prism_wasm.rs#L117
[s-catalog]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/model_catalog.rs#L16
[s-catalog-merge]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/model_mapping_service.rs#L34
[s-auth]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/authenticate.rs#L38
[s-crypto]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/crypto/mod.rs#L42
[s-settings]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src/views/SettingsView.vue#L147
[s-updater-config]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/tauri.conf.json#L25
[s-release-workflow]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/.github/workflows/release.yml#L58
[s-update-service]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/update_service.rs#L40
[s-writers]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/harness/mod.rs#L107
[s-provider-test]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/provider_service.rs#L218
[s-rate]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/gateway/middleware/rate_limit.rs#L147
[s-plugins]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/gateway_service.rs#L184
[s-config-writer]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/config_writer.rs#L15
[s-transfer]: https://github.com/morning-start/silk/blob/101561a5adf66e2a5978931a542dc2c931f1325a/src-tauri/src/application/config_transfer_service.rs#L79
[v-provider-ui]: ~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue:10
[v-benchmark]: ~/codes/vibeone/internal/client/model_adapter_benchmark.go:45
[v-clients]: ~/codes/vibeone/internal/client/clients.go:60
[v-usage-ui]: ~/codes/vibeone/frontend/src/views/UsageLocal.vue:26
[v-cache]: ~/codes/vibeone/internal/backend/agent/model/openai_prompt_cache.go:22
[v-bindings]: ~/codes/vibeone/internal/backend/server/config/types_client_binding.go:8
[v-codex]: ~/codes/vibeone/internal/clients/codex.go:37
[v-settings]: ~/codes/vibeone/frontend/src/views/Settings.vue:166
[v-retry]: ~/codes/vibeone/internal/backend/agent/model/retry.go:9
[v-relay]: ~/codes/vibeone/internal/backend/relay/host.go:80
[v-codex-relay]: ~/codes/vibeone/internal/backend/relay/codex.go:76
[v-modelcaps]: ~/codes/vibeone/internal/modelcaps/capabilities.go:47
[v-store]: ~/codes/vibeone/internal/backend/server/config/store.go:17
[v-usage-settings]: ~/codes/vibeone/frontend/src/state/usageSettings.js:138
[v-updater]: ~/codes/vibeone/internal/updater/download.go:73
