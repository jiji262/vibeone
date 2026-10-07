# Silk 可复制功能 · 第 1–5 批 Implementation Plan

> **For agentic workers:** 用 superpowers:executing-plans 逐项执行；每项严格 TDD（先写失败测试并看到失败，再实现）。本计划由第三轮复核的分域设计（docs/research/2026-10-07-silk-copy-plan.md 的原始设计数据）与回归红队意见汇编而成，每项开头的「本次执行范围」优先于其下的原始设计。

**Goal:** 完成报告 §4 第 1–5 批中除暂缓项外的全部功能，让 VibeOne 更完备，且不改变任何正常路径的现有行为。

**Architecture:** Phase A 先在 feat/silk-copy 上落地错误来源与失败分类的唯一定义（internal/reqdiag）；Phase B 四条赛道（R relay、T 接管、M 模型页、D 桌面）各在独立 worktree 串行实现、逐项独立审查；Phase C 合并后实现依赖多条赛道的诊断包，再做整批审查。

**Tech Stack:** Go 1.26、Vue 3 + node:test、Wails v3 bindings（生成物）。

**Spec:** docs/superpowers/specs/2026-10-07-silk-copy-design.md；功能设计 docs/research/2026-10-07-silk-copy-plan.md；第 0 批计划 docs/superpowers/plans/2026-10-07-silk-copy-batch0.md 的 Global Constraints 全部适用。

## Global Constraints

- 用户硬要求：功能更完备，且不影响现有功能。正常路径（无错误、未开新开关）的行为与 HEAD 逐字节一致；每项都要有「旧行为不变」的钉子测试。
- 兼容红线：config.yaml 不新增枚举值（新增字段只能可选，空值等价于旧行为）；接管 manifest 保持 version=1、只追加可选字段；Provider/模型/渠道 ID 的哈希输入不变；占位 key 与 vibeone- 前缀永久兼容；Wails DTO 新字段 omitempty；UsageService 方法数在 Go 与前端两处同步；新增出站请求同步 NetworkList.vue 与 README 联网清单。
- 编码上限：函数 ≤50 行、文件 ≤300 行、嵌套 ≤3、位置参数 ≤3、无魔法数字；中文注释简洁。超限时拆文件，不扩大职责。
- i18n：新增中文界面文案补 en-US/ja-JP/ru-RU；catalog.json 与 zh-CN.json 只由 `cd frontend && npm run build` 生成，每个改了前端源码的提交都重新生成并一起提交。
- Settings.vue、MainLayout.vue、NetworkList.vue、README 是多条赛道共享的文件：新增界面放进新组件，共享文件里只加 import 与一行挂载/一行清单，降低合并冲突。
- 测试：涉及主目录的测试包挂 testhome.Main；外部命令走 runCommand；断言 usage 根下删除/读取的测试至少一条走 secure 分支；并发测试用确定性握手。关键行为做变异检验并摘录变红输出。
- 提交：`<type>(scope): 中文摘要`，作者 jiji262（repo-local），不加 Co-Authored-By 与任何 AI 署名；每个提交自洽可测；不 push、不 rebase、不改其他分支。
- 不运行应用；不碰 ~/.vibeone、~/.claude、~/.codex 与任何真实凭据；C02 的抓包只在临时 CODEX_HOME + 本地假上游中进行。

## 暂缓（本计划不做）

C05、C08、C09、C13、C24、desktop-new-1、C26、C29、C21-b、models-new-1、relay-new-2/C15b、C07 步骤 2（强制回环）、C11 步骤 3（路径拦截）、C16 定向删除、C17 B/C 阶段、C18 保存时自动探测、C25 阶段 B（清单签名）、C28 导入。

## 跨项冲突（红队汇总，执行时遵守）

- relay-new-1 与 C15a 是同一功能：响应头一个叫 X-VibeOne-Error-Code、一个叫 X-VibeOne-Error-Class，闭集也是两套（relay/errors.go 与 reqdiag）。必须合并成一项，闭集只在 reqdiag 定义，C06 的 reason 也引用它。
- relay-new-2 与 C15b 都改 interceptLocalCodexAnnotatedError：一个追加提示、一个前插；非 JSON 时一个放进响应头、一个保持现状。要先统一规格，并以真机确认为前置条件。
- C10 与 C02-B0 是同一改动（openai_convert_request.go:253-266），只实现一次，并且排在 C02 与 C18 之前。
- C06 与 C14 都改 streamCopy 的返回值和 forward 的收尾：C06 返回 (written, readErr)，C14 返回 streamOutcome。必须同一个 PR 或严格串行，且 C14 的 outcome 作为唯一返回形态。
- C07 与 C11 共用 guard.go 与 serverHandler；C11 步骤 3 返回的 404 和 C07 的 403 都要用 C15 的自造错误写入器。
- C01 内部冲突：第 4 条把旧快照挪进 backups，第 3 条又在 backups 里按每组 10 份清理，会删掉挪进去的快照。
- C01 → C02 → C03（Codex 部分）→ C04 共用 manifest、ForgetSnapshot 和「已接管」判据。C02 改了 liveIsManaged、detect、import 之后，C04 的残留检测和 C03 的 DriftFields 必须用新判据。
- C03 的「恢复接管前的值」策略必须是字段级，否则会推翻 C01 的数据保留语义。
- C23 与 C28 同改 store.go、manager.go 的 Save/Load，C28 的恢复点判据依赖 C23 的降级语义。
- C20-0 → C18 阶段一（ModelAdapterTestResult 新增 HTTPStatus）→ C20（持久化这些字段）。
- C14 与 C17 共用 reqdiag/redact.go，空串密钥问题两处都要修。C16 的 Go 侧保存框原语被 C17 复用。
- 前端 ProviderDrawer.vue、ProviderModelRow.vue、Models.vue 同时被 C18、C19、C21、C22、C20 修改，modelEditorLocalAccount.test.mjs 对 ProviderDrawer.vue 有正则锚点，必须串行。
- NetworkList.vue 与 README「联网清单」被 C12、C16、C18 修改；README 卸载章节与 GuideFooter 被 C04、C28 修改。属于单一真源，需串行。
- Settings.vue 被 C04、C12、C16、C17、C23、C28 同时加分区，受文件不超过 300 行的上限约束，应先抽子组件再逐项挂载。
- 约 16 项都会新增文案并重建 catalog.json（生成物），并行开发必然冲突。每个 PR rebase 后重新执行 npm run build --scan，不要手动合并。
- C27 用 key=fullPath 会让 C16 的用量页导出入口、C19 的 Models 页 query.type 跳转跟着整页重挂载。

## Phase A（串行先行）

### C15 错误来源诚实化：VibeOne 自造错误带来源头与「VibeOne：」前缀并按闭集分类，上游错误原样透传；转换路径补回限流相关头；本机 Codex 429/400 改为保结构加提示（后者需真机确认后再做）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：R1（先行、串行）。与 relay-new-1 合并为一项：闭集只在新包 internal/reqdiag 定义，响应头只用一个（X-VibeOne-Error-Origin 取值 vibeone，另加 X-VibeOne-Error-Class 写闭集类名）；error.type 与 HTTP 状态码保持不变。15b（本机 Codex 429/400 保留上游结构）不做，见暂缓项。annotated 上游错误（local-codex 429/400/401）用单独写入器、不加 VibeOne 标记。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/error.rs:12-48（UpstreamFailure 存原始字节+Content-Type）、:59-74（ErrorOrigin upstream/silk）、:118（SILK_MARKER）、:150-164（upstream_unreachable 与 upstream_error 分开计码）、:174-187（silk_body：message 前缀 + error{type=error_code,origin}）、:204-227（IntoResponse 只透传状态码与 Content-Type，丢弃 Retry-After 等全部上游头）；/tmp/silk-research/src-tauri/src/gateway/middleware/dispatch_upstream.rs:236-247（连不上上游改报 silk 侧错误，不再伪装 status=0 的上游错误）；/tmp/silk-research/docs/reference/gateway-api.md §9（:201-252）

**HEAD 现状（4670350 时）**：上游透传已比 Silk 好：直通路径对非 2xx 原样复制全部响应头、状态码和正文（~/codes/vibeone/internal/backend/relay/forward.go:132-134）。缺口在三处。
1) 自造错误没有来源标识：~/codes/vibeone/internal/backend/relay/claude.go:13-20 与 codex.go:25-31 一律 type=api_error、中文 message、无来源头。非测试代码共有约 30 个调用点：claude.go:32,36,55,67；codex.go:43,47,66,77,83,92；local_codex.go:59,63,73,80；codex_convert_forward.go:43,50,70,85,97,187,192；websocket.go:38,56,61,67,118,124。forward.go:113 与 codex_convert_forward.go:85 把 DNS/拒连/TLS/空闲超时/客户端取消一律写成 502「请求上游失败」。
2) 转换路径 writeNormalizedOpenAIError（codex_convert_forward.go:201-223）只写 Content-Type，丢掉 Retry-After、x-ratelimit-*、request-id（与 Silk error.rs:204-227 同类缺陷）。
3) 本机 Codex 429/400：~/codes/vibeone/internal/backend/relay/local_codex.go:107-114 读出上游正文后，经 ~/codes/vibeone/internal/backend/agent/model/local_codex.go:101-130 改写成「中文提示: local codex upstream status=429 body=…」+ type=api_error，上游 JSON 结构（type、resets_in_seconds 等）与全部响应头被压平。另一本地仓的 relay 代码按 error.type=usage_limit_reached、resets_in_seconds 识别该上游形状（~/codes/claude-relay-service/src/services/relay/openaiResponsesRelayService.js:563-571）。这间接说明该结构有语义，但 Codex CLI 是否依赖它决定重试或展示，本仓无源码，未核实

**设计**：

15a（先做，与 C14 同批）：
1) 新增 ~/codes/vibeone/internal/backend/relay/self_error.go，提供 writeSelfError(w, shape, class, status, detail)。
- 保持现有 body 形状与 status：Anthropic 为 {"type":"error","error":{"type":"api_error","message":…}}，OpenAI 为 {"error":{"type":"api_error","message":…}}。不像 Silk 那样把 error.type 改成内部码，以免改变客户端解析与重试判定。
- message 写成「VibeOne：<按 class 的人话>（<原 detail>）」。
- 加响应头 X-VibeOne-Error-Origin: vibeone 与 X-VibeOne-Error-Class: <class>，命名沿用 ~/codes/vibeone/internal/usage/otel/config.go:16 X-VibeOne-Usage-Token 的前缀先例。
- 同时把 class/origin 交给 C14 的 outcome。
2) 全部自造错误调用点迁到该 helper。旧的 writeAnthropicError/writeOpenAIError 保留为内部实现，加一条 go/ast 静态测试，保证 relay 包里只有 self_error.go 调用它们。
3) forward.go:108-115 与 codex_convert_forward.go:80-87 按 reqdiag.ClassifyTransport 区分三种情况，状态码一律保持 502：
- connect_failed：说明是 DNS、拒连还是 TLS。
- idle_timeout：watchdog.Err()。
- client_cancelled：请求 ctx 已取消，只记账，写回无意义。
4) 上游错误：直通路径一字不改，也不加 X-VibeOne-* 头。转换路径 writeNormalizedOpenAIError 不加前缀，只把 Retry-After、x-ratelimit-*、anthropic-ratelimit-*、x-request-id/request-id 头复制到规范化后的错误响应上（纯加法）。
5) Cursor 路径（forwarder 发给 Cursor 的错误文本）v1 不改，只在 C14 摘要里记 origin。

15b（门禁：先真机抓包确认 Codex CLI 对 429/400 的解析与重试行为）：interceptLocalCodexAnnotatedError 分两种情况处理。
- 上游是 JSON 且含 error 对象：保留整份 JSON 与全部上游响应头（copyResponseHeaders），只在 error.message 前插入现有中文提示，其余字段（type、resets_in_seconds、plan_type 等）不动。
- 非 JSON：保持现状。

**默认行为**：

transparent_fix

**用户可见变化**：

15a：
- Claude Code/Codex 遇到 VibeOne 自己产生的错误（未接管、渠道不存在、连不上上游、空闲超时、请求体过大、转换失败）时，消息前多「VibeOne：」，并写明是哪一类。
- 这类响应多两个 X-VibeOne-* 头。
- HTTP 状态码、error.type 都不变。
- 上游返回的错误内容不变。转换路径（chat-only 渠道接 Codex）的错误响应多带 Retry-After 等限流头。

15b：本机 Codex 账号渠道的 429/400 响应改为保留上游 JSON 结构与响应头，中文提示仍在 message 里。

**涉及文件**：

新增 ~/codes/vibeone/internal/backend/relay/self_error.go、self_error_test.go、self_error_static_test.go；改 ~/codes/vibeone/internal/backend/relay/{claude.go,codex.go,forward.go,codex_convert_forward.go,local_codex.go,websocket.go}；15b 另改 ~/codes/vibeone/internal/backend/agent/model/local_codex.go（新增只给 relay 用的保结构版本，不改直连路径的 annotateLocalCodexHTTPError）；依赖 C14 的 ~/codes/vibeone/internal/reqdiag

**回归风险**：

1) 误把前缀加到上游错误上：~/codes/vibeone/internal/backend/relay/codex_convert_test.go:171-200 TestCodexConvertUpstreamError 钉住 message 必须等于 "bad key"，是「上游原话不加前缀」的天然守卫。
2) 改了 status 或 error.type 会改变 Claude Code（Anthropic SDK 按状态码重试）与 Codex CLI 的重试判定，本方案明确两者都不动。
3) 客户端取消被记成 connect_failed，会污染 C14 的统计。
4) 15b 改的是正文：若 Codex CLI 把 usage_limit_reached 当终止信号，现状（api_error）可能让它在额度耗尽时多次重试；但若改后某些字段让 Codex 进入另一条展示路径，体验也会变，所以必须真机先确认。
5) 直连路径（Cursor 使用本机 Codex 渠道）的 annotate 与 relay 路径有「C2 对等性」注释约束（local_codex.go:121-130），15b 只改 relay 写回形状，文案保持同源。
6) 测试大量用 strings.Contains 断言中文片段（local_codex_test.go:159、:182、:208、:231、:257），加前缀不会破坏它们；但不得删改原 detail 文本

**防回归测试**：

保持绿：TestCodexConvertUpstreamError、TestCodexReverseDirectionStays503、TestCodexShapeMismatchReturns503、TestClaudeDisabledBindingReturns503、TestCodexLocalAccountWithoutLoginReturns503、TestCodexLocalAccount401MarksInvalidated、TestCodexLocalAccount429AnnotatesQuotaExhausted、TestCodexLocalAccount400AnnotatesSporadicRetry、TestCodexLocalAccount400KeepsFieldLevelWithoutRetryHint、TestCodexLocalAccountRejectsChatCompletionsShape、TestCodexResponsesPassthrough、TestForwardCutsIdleUpstream。

新增：
- TestUpstreamErrorPassthroughIsByteIdentical：上游 4xx/5xx 的状态码、全部头、正文与上游逐字节一致，且不含 X-VibeOne-*。
- TestSelfErrorsKeepStatusAndTypeAddOriginHeaders：表驱动覆盖每类自造错误。
- TestRelayErrorWritersOnlyCalledFromSelfError：go/ast 静态扫描。
- TestForwardDistinguishesConnectFailedIdleAndClientCancel。
- TestConvertedErrorKeepsRetryAfterAndRateLimitHeaders。
- 15b：TestLocalCodex429KeepsUpstreamTypeResetsAndHeaders、TestLocalCodex400NonJSONFallsBackToCurrentShape。

变异检验：把前缀加到上游路径、把 502 改成 504、去掉头复制时，对应测试必须变红。

真机 smoke：
- 15a：断网时 Claude Code 与 Codex 各请求一次，截图确认可读，并确认重试次数与改前一致。
- 15b 上线前：用本机 Codex 账号打到额度上限，抓包比对改前改后 Codex CLI 的展示与重试

**兼容与回退**：

不涉及持久化。回滚时 helper 回退为直接调旧 writer 即可。新增响应头对不认识它的客户端无影响。15b 有独立开关点，即 interceptLocalCodexAnnotatedError 内部分支，可以单独回滚

**估工**：

15a：0.5–1 人日；15b：0.5 人日 + 真机确认 0.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 「上游错误不加标记」契约（本机 Codex 429/400）：本机 Codex 的 429/400 是上游返回的错误，但目前是通过 options.writeError（即 writeOpenAIError）写回的。如果按「全部自造错误迁到 writeSelfError」机械迁移，这两类错误会被加上「VibeOne：」前缀和 X-VibeOne-Error-Origin: vibeone。go/ast 静态测试只扫调用表达式，也会漏掉以函数值形式传入的 writeError: writeOpenAIError。
  - 修正：为 annotated 上游错误单独提供一个写入器，origin 记为 upstream。静态测试改为扫描标识符引用，而不只是调用表达式。新增 TestLocalCodex429AnnotatedHasNoVibeOneOrigin。


### relay-new-1 VibeOne 自身错误标明来源，连不上与上游回错分开计码（Silk v1.2.1 错误诚实化）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：并入 C15（R1），不单独实现。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/error.rs:12-48（UpstreamFailure）、:118（SILK_MARKER）、:152-166（error_code 区分 upstream_unreachable 与 upstream_error）、:178-199（silk_body）、:204-227（IntoResponse）；middleware/dispatch_upstream.rs:236-247（传输失败不伪装成上游错误体）；docs/reference/gateway-api.md §9。Silk 缺口：失败响应只保留 Content-Type，Retry-After 等头全丢；把 error.type 换成自造码，会改变客户端判定。

**HEAD 现状（4670350 时）**：直通对上游非 2xx 已整份透传状态码、全部响应头和正文（~/codes/vibeone/internal/backend/relay/forward.go:132-134），这一半比 Silk 更诚实。缺口在自造错误：
- writeAnthropicError 与 writeOpenAIError（claude.go:12-20、codex.go:24-31）的 type 恒为 api_error，没有来源标识；
- 连不上上游（forward.go:108-114、codex_convert_forward.go:80-86、websocket.go:94-97）与首字节前空闲超时，都只返回一句「请求上游失败: <Go error>」的 502，用户分不清是 VibeOne 连不上，还是上游本身返回了 502。

**设计**：

1) 新文件 relay/errors.go 定义闭集码：route_missing、bad_request、body_too_large、convert_failed、connect_failed、idle_timeout、internal。
2) classifyTransportError 按类型判定，不做文本匹配：
   - errors.As 命中 *net.OpError / *net.DNSError / TLS 错误 → connect_failed；
   - watchdog.Err()!=nil → idle_timeout。
3) 两个错误写入函数改为接收 code，并做三件事：
   - 加响应头 X-VibeOne-Error-Origin: vibeone 与 X-VibeOne-Error-Code；
   - message 加前缀「VibeOne：」；
   - error.type 保持 api_error、HTTP 状态码不变，不改变 SDK 与 Codex 的重试判定（这一点不学 Silk）。
4) 上游回错路径（非 2xx 透传、writeNormalizedOpenAIError）一律不加标记：没有标记就是上游原话。
5) 同一闭集码供 C06 失败日志与 2.5 摘要日志使用。
6) 错误契约逐句对照代码后写进 docs/spec。

**默认行为**：

transparent_fix

**用户可见变化**：

只在 VibeOne 自己产生的错误上可见：Claude Code / Codex 显示的错误文字多了「VibeOne：」前缀，例如「VibeOne：连不上上游 api.x.com（connect_failed）」。上游返回的错误原样不变。

**涉及文件**：

新增 ~/codes/vibeone/internal/backend/relay/errors.go 与 errors_test.go；~/codes/vibeone/internal/backend/relay/claude.go:12-20 及各调用点；codex.go:24-31 及各调用点；forward.go:98-114；codex_convert_forward.go:40-97、:183-196；websocket.go:34-97；local_codex.go:57-65；docs/spec（新增 relay 错误契约）

**回归风险**：

①若有客户端按 message 全文匹配，会受前缀影响（概率极低）。
②若顺手把 type 改成自造码，会改变 Anthropic/OpenAI SDK 与 Codex 的错误分类和重试行为，必须保持 api_error。
③local-codex 的 401（forward.go:119-124、local_codex.go:95-104）是透传上游，不得加标记。
④现有测试多用 Contains 断言，前缀不破坏 Contains；但要逐一核对等值断言。openai_stream_transcode_test.go:147 是转换流内的上游错误，不在改动范围。

**防回归测试**：

保持绿：TestClaudeDisabledBindingReturns503、TestCodexShapeMismatchReturns503、TestCodexReverseDirectionStays503、TestCodexConvertUpstreamError、TestCodexLocalAccount401MarksInvalidated、TestCodexLocalAccountWithoutLoginReturns503、TestCodexLocalAccountRejectsChatCompletionsShape、TestTranscodeUpstreamErrorFrame。

新增：
①上游 502/429 的透传响应不含 X-VibeOne-Error-Origin，且字节一致（旧行为钉子）。
②上游端口拒连 → connect_failed，状态 502，type=api_error。
③首字节前空闲超时 → idle_timeout。
④绑定缺失 → route_missing，状态 503。
⑤classifyTransportError 的表驱动测试。

变异检验：给上游透传分支也加上标记，钉子测试必须变红。

**兼容与回退**：

无持久化变更，revert 即可回退。

**估工**：

0.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 错误分类口径（与 C15a 重复）：relay-new-1 用 X-VibeOne-Error-Code 头和 relay/errors.go 里的一套闭集码；C15a 用 X-VibeOne-Error-Class 头和 reqdiag 的类。两者都上线，就会出现两套来源头、两套码，违反 common-mistakes「同一概念只能有一套」。
  - 修正：合并成一项实现：闭集只在 reqdiag 里定义，响应头二选一；C06 的 reason 也引用同一套闭集。


## Track R：relay 诊断与入口防护

### C14 relay 与 forwarder 每请求摘要 + 闭集失败分类（本机环形缓冲 + 独立 requests.log，app.log 只记节流后的失败）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track R 第 1 项。relay 与 forwarder 每请求摘要日志 + 闭集分类（复用 reqdiag），独立 requests.log（0600，按行数窗口截断，不复用写死 0644 的 logger writer，不改 logger 全局状态）+ 进程内每客户端最近 N 次失败环形缓冲，经新只读 bridge 方法或 ProxyState 可选字段供 Relay 页展示；app.log 只记节流后的失败行。脱敏器必须跳过空串与过短秘密。streamCopy 返回 outcome，作为 C06 的唯一返回形态。forwarder 的 Cursor 路径只加摘要日志行，不改 BidiAppend/RunSSE 的任何控制流与超时。

**Silk 来源**：/tmp/silk-research/src-tauri/src/models/request_log.rs:5-67（RequestLog/NewRequestLog DTO：request_id、status、resp_ms 首字节、total_duration_ms、provider_id、model_id、error_code、retry_count）；/tmp/silk-research/src-tauri/src/gateway/middleware/persist_log.rs:72-124（build_log）、:127-138（try_send 满则丢一条并 warn，不阻塞请求）；/tmp/silk-research/src-tauri/src/gateway/error.rs:150-164（error_code 闭集，upstream_unreachable 与 upstream_error 分开）；/tmp/silk-research/src-tauri/src/gateway/pipeline.rs:66-79（失败落日志）、:86-126（流式日志）；/tmp/silk-research/src-tauri/src/gateway/log_cleanup.rs:13-46（按保留天数每小时清理）。Silk 自身缺陷（不照抄）：persist_log.rs:113 stream_enabled 写死 true、:114 cache_hit 写死 false、:117 token 按字节/4 估算；pipeline.rs:93-104 流式日志在开流前按 200 构建，断流仍记成功；LogsView.vue:114-123 状态筛选只作用于当前页

**HEAD 现状（4670350 时）**：relay 非测试代码只有两行日志：~/codes/vibeone/internal/backend/relay/host.go:130、:139（rg logger. 已复核）；~/codes/vibeone/internal/backend/relay/forward.go:100、:113 的自身错误只写回客户端、不落日志；:138-156 streamCopy 读错误直接 return，终态无人记录。forwarder 已有可复用的摘要数据但只喂给隐藏抓包：~/codes/vibeone/internal/backend/agent/model/artifacts.go:41-78 buildLLMSummaryPayload 已算出 provider/model/ttft_ms/duration_ms/error，:93-101 交给 Observer；~/codes/vibeone/internal/backend/forwarder/artifacts.go:98-114 RecordLLMSummary 只写 debugRecorder（:113，仅在 config.log=true 时生效，见 debug_recorder.go:38-46）并持久化 requestPrefix（含 ResolvedChannelID/Endpoint，:31-50）。分类素材是无类型字符串：~/codes/vibeone/internal/backend/agent/model/http_error.go:17-41 用 fmt.Errorf 拼 status=；stream_idle.go:127-133 空闲超时也是 fmt.Errorf；forwarder/types.go:342-357 providerTerminalError 只包一层 cause。app.log 是 10000 行滑动窗口：~/codes/vibeone/internal/logger/logger.go:23-26，超限时在写入方持锁整文件重写（:159-181、:196-223）。relay 侧已有逐请求 HTTP 状态进 usage.db（~/codes/vibeone/internal/usage/realtime/adapter_facts.go:198-210 写 HTTPStatus，Error 字段从不填），但依赖用量捕获可用，且 Cursor 请求不在 usage.db

**设计**：

1) 新增包 ~/codes/vibeone/internal/reqdiag（单一真源，避免 common-mistakes「同一概念三处各算各的」）：
- 闭集 Class：ok、client_cancelled、route_missing、request_rejected、auth_invalid(401)、permission_or_policy(403)、not_found(404)、request_invalid(400/413/422/其余4xx)、rate_limited(429)、overloaded(503/529)、upstream_error(其余5xx)、connect_failed、idle_timeout、stream_interrupted、internal、unknown。
- Origin：upstream/vibeone/client。
- 判定函数：ClassifyHTTPStatus(int)；ClassifyTransport(err, idleFired, reqCtxErr)。只用 errors.Is/As（context.Canceled、*net.DNSError、*net.OpError、x509/tls 错误）加调用点已知的事实（watchdog.Err()!=nil），不做文本匹配。
- Summary 字段：at、client(claude-code/codex/cursor)、route(去掉 query 的 path)、request_id、tier 别名、provider_id（relay）或 channel_id（cursor）、上游 host、目标模型、status、class、origin、ttfb_ms、total_ms、bytes_out、stream。错误摘要截断 200 字，并经脱敏器处理：精确替换全部 apiKey、codexauth.Token()、OTel usage token，再正则去掉 Bearer 与 sk- 串。不含正文和 URL query。
- Recorder：参照 ~/codes/vibeone/internal/backend/agent/model/activity.go:17-33 的进程级注册表写法。每客户端一个 50 条环形缓冲，Record 是 O(1) 短锁。文件 sink 走带缓冲 channel（容量 256），满了就丢弃并计数（借 Silk try_send），绝不阻塞请求。
- 文件：新文件 ~/.vibeone/logs/requests.log（0600），每行一个 JSON。复用 logger 的 lineWindowFileWriter（新增导出构造函数，窗口 5000 行），与 app.log 分开，不挤掉启动诊断。app.log 只写失败，按 (client,class) 每 10 秒最多 1 行并附抑制计数；成功请求不进 app.log。sink 在 app.Run 之后惰性启动。
2) relay：
- handleClaude/handleCodex 入口最先调 host.beginDiag(w,r,client)，再 defer finish。包装 writer 记录 status/首字节/字节数，并像 ~/codes/vibeone/internal/backend/relay/usage_capture.go:146-160 那样保留 Flusher/Hijacker/Unwrap，读请求体失败这类早期错误也能覆盖。
- 把一个可变 *outcome 放进 context（同 identityFromContext 的做法），由 forward/forwardConverted/websocket 回填传输层分类。
- streamCopy 改为返回 streamOutcome{readErr,writeErr,idle}，现有调用方忽略返回值，行为零变化。是否补错误事件或中断连接由 relay 域的 2.3 决定，本项只记录终态。
3) forwarder：
- buildHTTPStatusError 改为返回 *ProviderHTTPStatusError{Prefix,Status,Body}，Error() 与现在逐字节相同。
- 空闲超时改成具名错误类型，文本不变。
- buildLLMSummaryPayload 追加 failure_class、http_status 两个 map 键（只追加）。
- artifacts.go RecordLLMSummary 在现有逻辑之后调 reqdiag.Record，channel_id/endpoint/model 取自 session.requestPrefix。Cursor 侧没有 Provider.ID（activity.go:1-8），界面按 channel_id 经现有配置投影反查 Provider。
4) 暴露：新增 ProxyService.GetRecentRequestSummaries(client)。ProxyService 无方法数钉子，也不新增 Wails 事件，页面打开时拉取。前端新组件 components/diagnostics/RecentFailures.vue 挂在 TakeoverClient.vue(111 行) 与 CursorClient.vue(92 行)，不塞进已 288 行的 Relay.vue。class→文案映射表由前端测试读 Go 常量比对。
5) 不碰 config.yaml、usage.Settings、usage.db schema，没有任何持久化格式变化

**默认行为**：

additive_ui

**用户可见变化**：

1) 接管页与 Cursor 页多一个「最近失败」区块，显示时间、状态码、分类、渠道。
2) ~/.vibeone/logs 下新增 requests.log。
3) app.log 新增节流后的失败摘要行。
4) Claude Code/Codex/Cursor 收到的响应字节、状态码、响应头都不变

**涉及文件**：

新增 ~/codes/vibeone/internal/reqdiag/{class.go,summary.go,recorder.go,redact.go,filesink.go,*_test.go,main_test.go}；改 ~/codes/vibeone/internal/logger/logger.go（导出滚动文件构造函数）；~/codes/vibeone/internal/backend/relay/{host.go,claude.go,codex.go,forward.go,codex_convert_forward.go,local_codex.go,websocket.go} 及新文件 relay/diag_writer.go；~/codes/vibeone/internal/backend/agent/model/{http_error.go,stream_idle.go,artifacts.go}；~/codes/vibeone/internal/backend/forwarder/artifacts.go；~/codes/vibeone/internal/client/（新增 recent_requests.go，ProxyService 方法）；前端 ~/codes/vibeone/frontend/src/components/diagnostics/RecentFailures.vue、views/TakeoverClient.vue、views/CursorClient.vue、services/clientApi.js、i18n/locales/{en-US,ja-JP,ru-RU}.json（catalog.json 重新生成）

**回归风险**：

1) 包装 ResponseWriter 时丢掉 Flusher 会让 SSE 变成整体缓冲，丢掉 Hijacker 会让 WebSocket 断，status 记录要只认第一次 WriteHeader。
2) app.log 是 10000 行窗口且写入方同步整文件重写（logger.go:159-223）。若每请求都写 app.log，高并发子代理场景（common-mistakes「150 个子代理」）会挤掉启动诊断，并把重写成本放到请求 goroutine 上。所以成功请求只进 requests.log 的独立窗口，app.log 必须节流。
3) forwarder RecordLLMSummary 在适配器 goroutine 里执行，靠近 BidiAppend 15s/mitm 60s 预算链（common-mistakes「BidiAppend 快速 ack」）。新增逻辑只能是内存 O(1) 加非阻塞 channel 发送，不得 fsync，不得等锁。
4) Error() 文本若有变化，会让 ~/codes/vibeone/internal/client/model_adapter_benchmark.go:558 的 status= 抽取、local_codex annotate（agent/model/local_codex.go:101-118 用 err.Error() 判 token_invalidated）、Cursor 端错误展示一起漂移。
5) 泄密：上游错误体或 URL 可能带 key。relay 已有「日志不得含 secret-token」的钉子测试，新日志也要过同一关。
6) 进程级单例在测试间串状态（common-mistakes「logger.Init sync.Once 决定落点」）：文件 sink 必须可注入根目录，测试包要挂 testhome.Main。
7) relay 与 relay 域 2.3（断流如实报错）改的是同一个 streamCopy，必须同 PR 或串行

**防回归测试**：

保持绿（relay）：TestClaudeStreamsSSE、TestClaudeRewritesAliasAndInjectsAuth、TestCodexResponsesPassthrough、TestCodexBaseURLWithVersion、TestForwardCutsIdleUpstream、TestCodexConvertStreaming、TestCodexConvertStreamHeartbeatsResetIdleTimeout、TestWebSocketRelayPreservesHandshakeAndBidirectionalFrames、TestWebSocketHeadersPreserveUpgradeAndStripOtherHopHeaders、TestUsageResponseWriterPreservesOptionalInterfaces、TestUsageResponseWriterForwardsOnlyFirstStatus、TestRelayCapturesFourStages、TestSaturatedQueueSkips64MiBCloneAndPreservesResponse、TestSaturatedProductionRelayPreservesStatusBodyAndExactGap、TestRelayUsageObserverPreservesAuthWithoutLoggingIt。

保持绿（错误文本链）：TestErrorSummaryExposesUpstreamDiagnostics、TestErrorSummaryFallsBackWhenUndiagnosable、TestCodexLocalAccount401MarksInvalidated、TestCodexLocalAccount429AnnotatesQuotaExhausted、TestCodexLocalAccount400AnnotatesSporadicRetry、TestCodexLocalAccount400KeepsFieldLevelWithoutRetryHint。

保持绿（其他）：CLAUDE.md 基线中 forwarder 的 TestBidiAppend|TestKvResult|… 正则组、~/codes/vibeone/internal/backend/forwarder/file_store_bench_test.go 基准不劣化、TestHomeResolvingTestPackagesCallTesthomeMain。

新增：
- TestHTTPStatusErrorTextIsByteIdentical：golden 表覆盖有无 body、body_read_error 三种。
- TestIdleTimeoutErrorTextUnchanged。
- TestReqdiagClassClosedSet：所有状态码区间都映射到闭集。
- TestRelaySummaryConnectFailedVsUpstream502：对比关闭端口与返回 502 的 httptest 上游。
- TestRelaySummaryIdleTimeout。
- TestRelaySummaryClientCancelledIsNotConnectFailed。
- TestRelaySummaryNeverContainsSecrets：apiKey、vibeone-relay 占位值、OAuth token、URL query 都不得出现在 requests.log 与 app.log。
- TestRelayDiagWriterKeepsFlusherHijacker。
- TestRecorderSinkFullDropsWithoutBlocking：wedged sink 手法，参照 bidi_dispatch_test 的 wedged actor。
- TestAppLogFailureLinesThrottledPerClass。
- TestForwarderSummaryCarriesChannelIDAndClass。
- 前端 tests/reqdiagClasses.test.mjs：读 Go 常量与前端映射逐项比对，范式见 ~/codes/vibeone/frontend/tests/onboardingCopy.test.mjs。

变异检验：把分类改成文本匹配、去掉节流、去掉 Flusher 透传时，对应测试必须变红。

真机 smoke：Claude Code、Codex、Cursor 各跑一轮正常请求，再断网、改错 Key 各跑一次，确认分类正确。常态使用 1 小时，确认 app.log 行数增长有界

**兼容与回退**：

没有持久化格式变化。requests.log 是新文件，删掉不影响任何功能。环形缓冲在内存里，重启即清空。回滚时删掉 reqdiag 的调用点即可。新增的 summary payload map 键只被 debug JSONL 读取，旧数据和旧读者都能兼容。ProviderHTTPStatusError 的 Error() 与旧文本逐字节一致，回滚后不需要做任何迁移

**估工**：

3–4 人日（relay 1.5，forwarder 含具名错误 1，环形缓冲/requests.log/界面/i18n 1–1.5）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] requests.log 与 app.log 的可读性（也影响 C17 问题包）：脱敏器对每个密钥做 strings.ReplaceAll(s, secret, "[REDACTED]")。local-codex 渠道的 apiKey 恒为空；未登录时 codexauth.Token() 也是空串；OTel 关闭时 usage token 同样为空。ReplaceAll 遇到空串会在每个字符之间插入 [REDACTED]，整条摘要变成乱码。
  - 修正：脱敏器跳过空串和过短（如长度小于 8）的秘密。新增 TestRedactorSkipsEmptySecrets，夹具里包含一个 apiKey 为空的 local-codex Provider。

- [needs_guard] 日志文件权限与 logger 全局状态：直接复用 lineWindowFileWriter 时，openLocked 把文件权限写死为 0o644，并会改写包级的 logFile 全局变量；超出窗口时 trim 会把整个文件读入再重写。requests.log 无法满足设计要求的 0600，测试清理逻辑也可能误关这个文件。
  - 修正：把权限做成构造参数，新 writer 不写全局变量；sink 改为批量写入；补权限测试与 wedged sink 测试。


### C06 relay 直通流中途失败如实报错（按客户端协议补终止错误事件，否则中断连接）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track R 第 2 项。保守模式：Codex 与 Claude 直通路径在上游中途失败时一律 panic(http.ErrAbortHandler) 中断连接，不补错误事件帧；补帧代码可以写但由包级常量关闭（默认 false），并在注释写明放开条件（真机确认客户端重试语义）。正常结束（io.EOF）逐字节不变；客户端自己取消（request ctx 已取消且 watchdog 未触发）不算失败、原样返回。abort 测试必须用 httptest.NewServer。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/middleware/stream_response.rs:628-654（sse_error_event）；dispatch_upstream.rs:486-501（上游读错误分支）、:505-520（空闲超时分支）。Silk 缺口：:397 自定「只有 openai 入站才发 [DONE]」，:498/:516 却无条件补 [DONE]；错误事件一律 OpenAI {error:{}} 形状；日志仍按流开始时的 200 记（pipeline.rs:93-122）

**HEAD 现状（4670350 时）**：HEAD 4670350 仍未修：~/codes/vibeone/internal/backend/relay/forward.go:137-156 streamCopy 遇读错误或看门狗超时直接 return，此前 :132-134 已 WriteHeader(200)，客户端看到的是干净结束。转换路径已补 response.failed（codex_convert_forward.go:123-166、openai_stream_transcode_output.go:56-69）。直通有三个调用点 claude.go:72、codex.go:95、local_codex.go:84。下游字节会经 usageResponseWriter 送进 SSE framer（usage_capture.go:122-137）。直通 gzip 实体原样透传，有测试 TestRelayDirectPreservesGzipEntityAndFourStages。

**设计**：

只改失败分支，新增 relay/stream_failure.go：
1) streamCopy 改为返回 (written, readErr)，并用 4 字节尾部跟踪器记录已写字节是否停在 SSE 帧边界。判定口径与 usage_stream.go:95-106 的 sseFrameEndFrom 一致：已写 0 字节，或以 \n\n / \r\n\r\n 结尾。
2) forward() 收尾判定：
   - readErr 为 nil 或 io.EOF → 原样返回，成功路径零改动；
   - watchdog.Err()==nil 且 request.Context() 已取消 → 是客户端自己断开，原样返回；
   - 其余情况 → 上游中途失败。
3) 失败处置。同时满足以下四条才补一帧终止错误并 Flush：
   - Content-Type 是 text/event-stream；
   - Content-Encoding 为空或 identity；
   - 尾部对齐帧边界；
   - forwardRequest 带有新增的可选字段 streamFailure。
   任一不满足就 panic(http.ErrAbortHandler)：net/http 断开连接、不写 chunked 终止块，客户端看到连接中断，而不是「正常结束」。
4) 错误帧按客户端协议成形：
   - Claude：event: error + {"type":"error","error":{"type":"api_error","message":"VibeOne：上游流在 N 字节后中断（idle_timeout|stream_interrupted）"}}；
   - Codex responses 形态（含 local-codex）：event: response.failed + {"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"VibeOne：…"}}}；
   - Codex chat 形态：data: {"error":{…}}；
   - 非补全路径不传写入器，一律 abort。
   绝不补 [DONE]、message_stop、response.completed 这类成功终止符。
5) 同一处写一行 logger.Warnf，字段：client、request_id、reason、已写字节、处置方式。不记正文与密钥。这是 2.5 摘要日志的第一条，reason 复用 relay-new-1 的闭集码。
6) 不动：上游非 2xx 透传、成功流、转换路径、WebSocket。

**默认行为**：

transparent_fix

**用户可见变化**：

只在上游中途断流或空闲超时时可见：
- Claude Code：原来回答被静默截断、看起来像正常结束；现在显示带「VibeOne：上游流中断」的 API Error，或连接中断后由客户端自行重试。
- Codex：原来是「stream closed before response.completed」；现在是带原因的 response.failed。重试语义预期不变，需真机确认。
- app.log 多一行警告。
成功请求无任何变化。

**涉及文件**：

~/codes/vibeone/internal/backend/relay/forward.go；新增 ~/codes/vibeone/internal/backend/relay/stream_failure.go 与 stream_failure_test.go；~/codes/vibeone/internal/backend/relay/claude.go（:72 传入 streamFailure）；codex.go（:95）；local_codex.go（:84）

**回归风险**：

①把正常 EOF 当成失败：每个成功流末尾都会多一帧错误。必须只认非 io.EOF 的读错误。
②gzip 直通流里插明文会损坏实体，所以有 Content-Encoding 一律 abort。
③在帧中途插事件，会被客户端拼进半截 data 行导致 JSON 解析错，必须 abort。
④注入帧会经 usageResponseWriter 进入 sseFramer→observeProviderPayload（usage_stream.go:84-93），要断言不会产生用量记录。
⑤现有 TestForwardCutsIdleUpstream（forward_idle_test.go:13-46）用 httptest.NewRecorder 加 goroutine 直调 mux。它的上游帧是对齐的，会走写事件分支、保持绿；但新的 abort 测试必须用 httptest.NewServer，否则 panic 会打死测试进程。
⑥看门狗超时与客户端取消都表现为 ctx 取消，必须先查 watchdog.Err()，否则空闲超时会被误判为客户端断开而静默返回。
⑦Claude Code 对 event:error（type=api_error）是否重试属于外部行为，文案与 type 要真机确认后再定。

**防回归测试**：

保持绿：TestForwardCutsIdleUpstream、TestClaudeStreamsSSE、TestCodexResponsesPassthrough、TestRelayDirectPreservesGzipEntityAndFourStages、TestSSEDirectCapturesOrderedRawFramesWithoutChangingBytes、TestSSEDirectPreservesUnterminatedOversizeBytesAndRecordsCaptureGap、TestRelayCapturesFourStages、TestCodexConvertStreaming、TestTranscodeAbruptEOF、TestCodexLocalAccountInjectsTokenAndSanitizes。

新增：
①TestDirectStreamCleanEOFUnchanged：正常结束的字节逐字节相同，旧行为钉子。
②TestClaudeDirectStreamInterruptedAtFrameBoundaryEmitsErrorEvent：上游写一帧后 hijack 关连接，断言末帧是 Anthropic error 形状，且不含 message_stop。
③TestCodexDirectStreamInterruptedEmitsResponseFailed：覆盖 local-codex。
④TestDirectStreamInterruptedMidFrameAborts：客户端读到 io.ErrUnexpectedEOF。
⑤TestDirectStreamGzipInterruptedAborts。
⑥TestDirectStreamIdleTimeoutReason。
⑦TestInjectedErrorFrameProducesNoUsageRecord。

变异检验：删掉 io.EOF 判定、把对齐判定改成恒真，对应新测试必须变红。
真机 smoke：用本地假上游写半截流后断开，Claude Code 与 Codex 各跑一次，记录提示文字与是否重试，写进 PR。

**兼容与回退**：

无 schema 和持久化变更，revert 单个提交即可回退。保守档：所有调用点不传 streamFailure，即退化为「一律 abort」。

**估工**：

0.5–1 人日（含测试），另加真机 smoke 0.25 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] Codex 断流后的自动重试：今天上游中途断流时，relay 干净 EOF，Codex 看到「stream closed before response.completed」，这类断流会按 stream_max_retries 自动重试（推断）。改成补发 response.failed(server_error) 后，Codex 可能把它当作服务端失败直接结束本轮，原来能自动恢复的断流变成可见失败。
  - 修正：Codex 路径默认走 abort，不补 response.failed；abort 仍是断连，保留可重试语义。只有真机确认 response.failed 仍会触发重试后，才打开补帧。Claude 路径补 event:error 之前同样要真机确认，并把真机结果作为合并门禁。abort 用例必须用 httptest.NewServer。


### C07 本地中继入口跨站防护（Origin/Sec-Fetch/OPTIONS/Host/免预检 Content-Type、WebSocket 同规则、剥 Cookie），之后改为运行期强制回环

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track R 第 3 项（与 C11 步骤 1 同一提交序列）。只做步骤 1，且 guard 默认「只记录不拦截」：每种 (Origin 是否存在/scheme, Sec-Fetch-Site, Content-Type 类别, Host 是否回环, method) 组合进程内只记一行日志；拦截由包级常量开关控制，默认关闭。Cookie 剥离照做（直通与 WebSocket 都剥）。guard 包在根 Handler（serverHandler）上，不包 host.mux。不做步骤 2（强制回环）：会影响手改过非回环监听地址的用户。

**Silk 来源**：Silk 只有反例，没有可借实现：
- gateway/mod.rs:44-61 按 settings.bind_host 绑定；
- models/gateway_settings.rs:16、:57、:90 的 allow_remote 在 gateway 层零引用（grep 只命中 models/persistence/application）；
- 全仓没有 Host/Origin/Sec-Fetch 校验。
可借的只有结构：gateway/mod.rs:96-118 兜底路由先判路径、fail-closed，authenticate.rs:45-52 在中间件里复核同一判据。

**HEAD 现状（4670350 时）**：仍未修：
- ~/codes/vibeone/internal/backend/relay/host.go:62-68、:80-83 把 /claude/、/codex/ 直接挂在 mux 上；Start() 直接用 host.mux 作 Handler（:123-126），没有前置中间件；relay 非测试代码里 Origin/Sec-Fetch 零命中。
- OPTIONS 预检会被当成普通请求，转发上游并注入真实 Key（claude.go:22-82 不分 method），上游 CORS 头被原样复制回来（forward.go:66-75）。
- copyForwardHeaders 与 copyWebSocketHeaders 原样转发 Cookie 和 Origin（forward.go:50-64、websocket.go:167-183）。
- local-codex 的 WebSocket 注入真实 OAuth（websocket.go:65-71）。
- normalizeListenAddr 不限回环（config/types.go:221-238）。
- 18080 已是常量回环（app/runner.go:90-91）。

**设计**：

分两步。

步骤 1（零配置变更，先发）：新文件 relay/guard.go，Start() 改用 host.serverHandler()（即 guard(host.mux)）；InProcessHealthCheck 仍直调 host.mux。guard 包在根 Handler 上，以后新增的路由也自动受保护——这就是 Silk「单一判据、fail-closed」的落地方式。
命中任一规则就返回 403（客户端协议形状，带 VibeOne 来源标记），不转发、不注入凭据：
- a) method 是 OPTIONS；
- b) 带 Sec-Fetch-Site 头（任何值）。CLI 和 SDK 不会带，浏览器与 Electron 渲染进程会带；
- c) Origin 为 null 或 http/https scheme。app://、file://、vscode-webview:// 这类网页伪造不了的 scheme 放行；另留一个初始为空的 allowedOrigins 常量，待 Claude Desktop 真机抓包后按值精确放行；
- d) Content-Type 属于 CORS 免预检三类：text/plain、application/x-www-form-urlencoded、multipart/form-data。缺省或 JSON 放行，不强制要求 JSON，避免误伤；
- e) 实际监听在回环地址时，Host 主机名必须是 127.0.0.0/8、localhost 或 ::1，防 DNS rebinding。端口不比，空 Host 放行；监听在非回环地址时跳过这一条，只记一次警告。
另外，copyForwardHeaders 与 copyWebSocketHeaders 增加删除 Cookie。WebSocket 路由不下线（PM 结论），走同一个 guard。

步骤 2（silk-2.2 修复之后）：
- relay Host.Start 与 backend Host 在监听主机非回环时，运行期改绑 127.0.0.1:<同端口>，并记警告、在状态里给出提示；
- relayClientBaseURL（client/clients.go:26-35）用同一个 helper 产出回环 URL；
- 不改 normalizeListenAddr，避免触发 recoverCorruptLocked 整份重置配置；
- 远程访问以后在 C08 有 token 的前提下，用显式 opt-in 提供。

18090 不套用 Origin 规则。Host 检查理论上兼容：mitm forwardToServer 以 DefaultBackendListenAddr 构造 URL（mitm/service.go:471-477、runner.go:90）。但需要 Cursor 真机回归，单列为后续项。

**默认行为**：

transparent_fix

**用户可见变化**：

受管的 Claude Code、Codex、VSCode 扩展：无变化（Claude Desktop 待真机确认，见最后一行）。

会被拒绝（返回 403，带「VibeOne：已拒绝浏览器跨站请求」）：
- 浏览器页面或本机其他 localhost 网页工具对 18081 发的请求、WebSocket 握手、OPTIONS 预检；
- 用户手动接入、且从浏览器或 Electron 渲染进程发请求的工具。

步骤 2：手改过非回环 relayListenAddr/backendListenAddr 的少数用户（如 WSL2、局域网访问），升级后只能本机访问，app.log 有警告。

若真机确认 Claude Desktop 从渲染进程发请求，必须先加 Origin 白名单再发版，否则 Claude Desktop 会失效。

**涉及文件**：

新增 ~/codes/vibeone/internal/backend/relay/guard.go 与 guard_test.go；~/codes/vibeone/internal/backend/relay/host.go（:105-143，Start 改用 serverHandler）；forward.go:50-64（删除 Cookie）；websocket.go:167-183（删除 Cookie）。
步骤 2：~/codes/vibeone/internal/backend/host.go（backend Start 改绑）；~/codes/vibeone/internal/client/clients.go:26-35；新增一个回环判定 helper 包。

**回归风险**：

①最大风险：Claude Desktop。clients/claude_desktop_profile.go:11-26 与 sync.go:66-78 把它的 inferenceGatewayBaseUrl 指向 18081/claude。如果它由 Electron 渲染进程直接 fetch，请求会带 Origin 与 Sec-Fetch-Site 而被拒，必须真机抓包后再定白名单。
②VSCode 扩展的 Claude Code 走 CLI 子进程，预期不带 Origin，也需要真机确认。
③Codex 的 WebSocket 客户端（tokio-tungstenite）是否带 Origin，未核实。
④大量现有测试用 httptest.NewRequest（默认 Host=example.com）直调 host.mux.ServeHTTP。guard 若挂在 mux 上，这些测试会全部变红，所以只挂在 Start 使用的 serverHandler 上。
⑤Host 检查对 WSL2 和局域网用户是破坏性的，所以只在监听回环时启用。
⑥手动接入的第三方工具若以 text/plain 发请求会被拒（概率极低）。
⑦lifecycle 健康检查走回环，Host 是 127.0.0.1，不受影响。

**防回归测试**：

保持绿：TestHostHealthz、TestHostStartStop、TestWebSocketRelayPreservesHandshakeAndBidirectionalFrames（握手无 Origin，Host 为 127.0.0.1:port，见 websocket_test.go:143-144）、TestWebSocketHeadersPreserveUpgradeAndStripOtherHopHeaders、TestClaudeRewritesAliasAndInjectsAuth、TestCodexResponsesPassthrough、TestRelayMarksClientActivity、local_codex_test.go 全部。

新增（都对 host.serverHandler() 测）：
①OPTIONS 被拒，且上游计数为 0。
②带 Origin: https://evil.example 的 POST 被拒，且上游计数为 0。
③text/plain 的 POST 被拒。
④带 Sec-Fetch-Site 的请求被拒。
⑤Host: evil.example:18081 被拒，Host: localhost:18081 放行。
⑥带 Origin 的 WebSocket 握手被拒，且 local-codex 路径没有调用 codexauth.Token()。
⑦无 Origin 的 CLI 形状请求全部放行（旧行为钉子）。
⑧上游请求中不出现 Cookie。
⑨新注册的测试路由同样受 guard 保护（fail-closed 钉子）。

变异检验：逐条删除规则 a 到 e，对应测试必须变红。
真机：按 PM 验收 #3，用本地 HTML 页对 18081 发 WebSocket 握手和 text/plain POST，修前能打通、修后被拒；Claude Code、Codex、Claude Desktop、VSCode 扩展各跑一轮。

**兼容与回退**：

步骤 1 无持久化变更，revert 即可回退。步骤 2 不改 config.yaml 的内容，只改运行期绑定；回退后恢复按配置原值监听。

**估工**：

步骤 1：1–1.5 人日（含真机 0.5 人日）；步骤 2：0.5 人日（必须在 silk-2.2 之后）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] Claude Desktop 3p 网关联动（含 Cowork 出口代理）以及 VSCode 扩展：Desktop 的 profile 把 inferenceGatewayBaseUrl 指向 18081/claude。如果请求来自 Electron 渲染进程或 Chromium 网络栈，会带上 Origin 或 Sec-Fetch-Site，规则 b、c 直接返回 403。Cowork 经桌面端代理出口时 Host 头是什么未知，规则 e 也可能误拒。设计让步骤 1「先发」，而真机确认被放在「发版前」，顺序反了。
  - 修正：把 Desktop（聊天与 Cowork）和 VSCode 扩展的真机抓包作为步骤 1 的合并门禁。规则 b 只拒绝 Sec-Fetch-Site 为 cross-site 或 same-site 的请求，none 放行。先随 C14 以「只记录不拦截」模式跑一个版本，拿到真实的 Origin、Host、Content-Type 分布后再开启拦截。规则 d 对 multipart 先只观察。


### C11 relay 透传路径收口：单一路径判据 + 根 Handler fail-closed，观察后再按 method+路径白名单拦截凭据注入

**本次执行范围（覆盖下方设计中与之冲突的部分）**：只做步骤 1：relayManagedPath 单一判据（供 guard、摘要日志、转发共用）+ 未知路径的路径统计（只记 method + 路径模板，不记 body 与头）；不拦截任何路径。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/mod.rs:96-118（is_gateway_path 只看 /v1/ 前缀；兜底路由先判路径，不命中就 404）；middleware/authenticate.rs:45-52（中间件 fail-closed 复核）；pipeline.rs:86、persist_log.rs:145（日志用同一判据）；mod.rs:228-246（测试）。注意 Silk 的判据只是前缀，/v1/ 下任意路径仍会带着凭据转发。

**HEAD 现状（4670350 时）**：路由层已经收口到 /healthz、/claude/、/codex/（~/codes/vibeone/internal/backend/relay/host.go:62-68、:80-83），其余路径 404。但两条路由内部，任意子路径、任意 method 都会注入真实凭据并转发：
- claudeUpstreamURL 默认分支 baseURL+rest（claude.go:104-121）；
- codexUpstreamURL 非补全路径原样追加（codex.go:124-138）。
目前没有可复用的「relay 管辖路径」判据。C07 guard、2.5 日志、C08 token 将来若各写一份，会重演 Silk 修过的那个缺口。

**设计**：

1) 结构（随 C07 一起做，零行为变化）：
   - guard 挂在 Start 使用的根 Handler 上；
   - 新增 relay/paths.go 的 classifyRelayPath(client, method, rest)，返回 {kind: completion|count_tokens|models|other, known bool}；
   - C07 guard、C06 失败日志、2.5 摘要日志、将来的 C08 都只调用这一处。
2) 观察期（随 2.5 上线）：摘要日志记录路径类别与 known 标记，统计一个版本内受管客户端实际访问的非补全路径。
3) 收口（观察后单独发版）：known=false 的路径不注入凭据，返回 404 并带 VibeOne 来源标记。初版允许清单：
   - Claude：POST /v1/messages、POST /v1/messages/count_tokens、GET /v1/models；
   - Codex：POST /v1/responses、POST /v1/chat/completions、GET /v1/models、WebSocket /v1/responses；
   - 其余按观察数据增补。
   比 Silk 更严：按 method+路径判定，而不是只看前缀。

**默认行为**：

transparent_fix

**用户可见变化**：

步骤 1–2：无变化。步骤 3：受管客户端访问清单外的路径时，从「转发上游」变成 404；若观察数据显示有真实使用，会先把它加进清单。

**涉及文件**：

新增 ~/codes/vibeone/internal/backend/relay/paths.go 与 paths_test.go；~/codes/vibeone/internal/backend/relay/guard.go（随 C07）；步骤 3 才改 claude.go:104-121、codex.go:124-138；docs/spec 记录允许清单

**回归风险**：

步骤 3 的清单若漏掉客户端真实访问的路径（例如 Codex 新版本的 responses/compact 或模型列表端点），对应功能会静默失效，所以必须先观察。method 限制可能误伤 HEAD/GET 探测；WebSocket 路径与 HTTP 路径要分别列。步骤 1 的风险与 C07 第④条相同（现有测试直调 mux）。

**防回归测试**：

保持绿：TestCodexBaseURLWithVersion、TestClaudeRewritesAliasAndInjectsAuth、TestCodexResponsesPassthrough、TestWebSocketRelayPreservesHandshakeAndBidirectionalFrames、local_codex_test.go 全部。

新增：
①classifyRelayPath 的表驱动测试。
②guard 对新注册的测试路由同样生效（fail-closed 钉子）。
③步骤 3：清单外路径的上游计数为 0，且 applyAuth 未被调用。

变异检验：从清单里删掉一项，对应测试必须变红。

**兼容与回退**：

无持久化变更。步骤 3 可以用包级常量回退为「只记录不拦截」。

**估工**：

步骤 1–2：0.5 人日（并入 C07 与 2.5）；步骤 3：0.5 人日，外加一个版本的观察期

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 受管客户端访问的非补全端点：步骤 3 按 method+路径白名单返回 404。Codex 或 Claude Code 新版本新增的端点（例如 compact、模型列表、探活 HEAD）会静默失效。
  - 修正：步骤 1 与 C07 同时做，行为不变。步骤 3 必须等 C14 至少一个版本的路径统计后再开，并保留包级常量开关，可随时退回「只记录不拦截」。


### observability-new-2 relay 错误与诊断契约写进 docs/spec（来源维度、闭集分类、哪些头和正文原样透传、日志标记与脱敏规则）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track R 最后一项：把错误来源与闭集分类契约写进 docs/spec/conventions.md（新建），并加一条测试钉住契约表与 reqdiag 闭集一致。

**Silk 来源**：/tmp/silk-research/docs/reference/gateway-api.md §9.1-9.3（:201-252：silk 侧错误码表、upstream_unreachable、上游原样透传、「有【silk】即 silk 问题」判定口径）。Silk 文档称「原样透传」，实现却丢掉 Content-Type 以外的上游头（/tmp/silk-research/src-tauri/src/gateway/error.rs:204-227），文档与代码不一致——反面教材

**HEAD 现状（4670350 时）**：~/codes/vibeone/docs/spec/ 下只有 common-mistakes.md，没有错误与日志契约。silk-review §2.5 第 4 点「标记清单写进 docs/spec」未做。CLAUDE.md 只 @ 引用了 common-mistakes.md

**设计**：

1) 等 C14、C15a 代码定稿后，新建 ~/codes/vibeone/docs/spec/conventions.md，写一节「relay 与 forwarder 的错误/诊断契约」，内容包括：
- origin 三值；
- class 闭集表：状态码或错误类型 → class → origin → 是否属于未来备用候选可切换的「容量级」，直接作为 F09 失败作用域表的输入；
- 透传规则：直通原样全部头与正文；转换路径保留 Content-Type 与限流头；自造错误加 X-VibeOne-* 并加前缀，status 与 type 不变；
- requests.log 的 JSON 键与 app.log 失败行的可 grep 标记；
- 脱敏清单。
2) CLAUDE.md 增加 @docs/spec/conventions.md，使新会话确定加载。
3) 每句写之前对照代码行（common-mistakes「对外承诺写在文案里却没人回到代码核对」）。
4) 新增 Go 测试读取该文档的 class 表，与 reqdiag 常量逐项比对，防止文档漂移，范式同 onboardingCopy.test.mjs 读 Go 常量。
5) 不更新 docs/log.md（用户全局规则）

**默认行为**：

additive_ui

**用户可见变化**：

无（纯开发文档，运行时与界面都不变；default_behavior 字段取值仅因枚举无「纯文档」选项）

**涉及文件**：

新增 ~/codes/vibeone/docs/spec/conventions.md；改 ~/codes/vibeone/CLAUDE.md（增加 @ 引用）；新增 ~/codes/vibeone/internal/reqdiag/contract_doc_test.go

**回归风险**：

运行时零风险。唯一风险是文档与代码漂移，例如重蹈 Silk 文档承诺「原样透传」而实现丢头的覆辙，由 contract_doc_test 兜住

**防回归测试**：

新增 TestErrorContractDocListsEveryClass：文档表与常量集合必须相等。变异检验：常量增删一项而文档不改，测试必须变红

**兼容与回退**：

纯文档加一条测试，删除即回滚

**估工**：

0.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [unfounded] 无：只影响展示文本，传输分类排在 DeadlineExceeded 和 context canceled 判定之后；new-2 只新增文档和一条测试。
  - 修正：保持现有判定顺序。依赖 reqdiag 先落地。


## Track T：接管不丢配置

### C01 接管恢复改为字段级（只还原受管键）+ 快照按会话刷新 + 备份保留上限

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track T 第 1 项。必须吸收红队 blocking：「陈旧条目重拍」用强判据（全部受管文件都不含我方任何值才算陈旧），覆盖已有快照前先挪到不受清理的归档名；快照删除在 ComposeExternal 整体成功之后、事务外执行；备份清理按 (index, basename) 分组、用 appdata.SecureUnlink、不清理归档快照；字段级恢复把所有以 vibeone- 开头或回环 /claude 结尾的字符串值视为我方值；RestoreClientTakeover 的 Enabled=false 落盘必须仍在 no-op 判断之前。逐字节契约测试（TestApplyFullRoundTrip 等）保持绿；钉旧语义的测试要在提交说明里写明改写理由。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/harness/mod.rs:36-57（write_live：声明键覆盖、remove_keys 剥离、其余原样保留，即字段归属）；harness/claude_code.rs:20-56（只合并 env 子对象）；harness/codex.rs:56-107（remove_from_live 只在根有 _silk_managed 时剥托管足迹，但 :79-84 无条件删除 model 等键，用户原值不还原）；application/config_writer.rs:15-51（LiveSnapshot 只存内存，写失败才回滚；:43 用 std::fs::write 非原子还原；:75 临时文件名固定为 with_extension("tmp")）。Silk 没有落盘备份，所以也没有保留上限。v1.2 未改这些文件（git diff 9cc53bb..99810ee 对 harness/ 与 config_writer.rs 为空）。

**HEAD 现状（4670350 时）**：仍未修。证据如下。
- 快照只拍一次：snapshot.go:83-85 已有条目就 return。全仓没有删除 manifest 条目的代码，rg 'manifest.Clients' 只命中 :54/:55/:83/:99/:191/:209。
- 恢复整份写回：snapshot.go:224-241。
- 停服和退出都会恢复：lifecycle_stop.go:42、:116 → clients.go:148-173；每次启动又重新接管：lifecycle_start.go:119-126。
- 备份无上限：fsutil.go:15-25 每次写一份 <tag>-<UnixNano>.bak，从不清理。调用点有 claude.go:70、codex.go:66-67、snapshot.go:213-217；Claude 联动另走 jsonfile.go:88-100 的 backupSnapshots。
- 静态推断（未真机）：用户在两次接管之间运行 Codex 时，Codex 会刷新 OAuth token；下次停服时 restoreFile 把 auth.json 写回首次捕获的旧 token（snapshot.go:224-241）。如果 refresh token 已被轮换，用户等于被登出。
- 文案已如实写成「整份恢复成第一次接管前的版本」，并被测试钉住。文案位置：StepApply.vue:39-40、:99；onboarding.js:174、:203；TakeoverClient.vue:107；ClientDetailPanel.vue:179；TakeoverControls.vue:75、:81、:106、:139。测试位置：onboardingCopy.test.mjs:52-56、onboarding.test.mjs:65-67。
- 仓内已有可照抄的模板：internal/cursor/state_db_backup.go:35-66（只备份受管键，已有备份不覆盖）与 :78-97（还原后删除备份）。

**设计**：

阶段 A 共四件事，都在 internal/clients 里加新函数完成。manifest 的 version=1 和快照文件名都不变。

1. Claude 字段级恢复（新文件 internal/clients/claude_restore.go；Restore 的 claude-code 分支改为调用它）
   - 回退条件：live 不是合法 JSON、顶层不是对象、或 env 不是对象时，回退到今天的整份写回。这些情况下行为与 HEAD 完全相同，备份照做。
   - 「我们的值」判定：沿用 overlay 的「只认本二进制写入值」规则。具体是：ANTHROPIC_AUTH_TOKEN 等于占位值；ANTHROPIC_BASE_URL 是回环地址且以 /claude 结尾；5 个 *_MODEL 键以 TierAliasPrefix 开头；ANTHROPIC_API_KEY 不存在。
   - 快路径：把 live 和快照都去掉 8 个受管键，env 变空时也去掉 env，然后做语义比较。两者相等、且受管键都是我们的值时，原样写回快照字节。这样 TestApplyFullRoundTrip、FourStates 依赖的逐字节契约保持不变。
   - 慢路径：从 live 出发。仍是我们的值的受管键，换回快照里的原值；快照里没有这个键就删除。已被第三方或用户改掉的受管键，保留 live 值并记为冲突，交给 C03 展示，与 overlay 的冲突语义一致。其余键全部保留。编码用 encodeJSONFile，与 applyClaude 格式相同。
   - existed=false 的文件：去掉受管键后为空才删除文件，否则写回。这样不会吞掉用户在接管期间新建的内容。

2. 快照按会话刷新
   - 新增 ForgetSnapshot(clientID)：持 manifestMu 删除 manifest 条目，再用 removeFileNoFollow 删除该客户端的快照文件。
   - 只在 internal/client/clients.go 的 RestoreClientTakeover 与 restoreCapturedClients 里调用，时机是 composeClientMutation 成功返回之后、unlock() 之前。
   - 不能放进 ComposeExternal 回调：overlay 收尾失败时会回滚 config 却不回滚快照（external.go:86-94）。
   - 不能放到锁外：并发的 Apply 已在 :83-85 早退，之后条目被删，live 处于接管态却没有快照。
   - ForgetSnapshot 失败只记日志，靠 CaptureOriginal 自愈。早退条件从「条目存在」改为「条目存在，且 live 不可严格解析或仍是接管态」。条目存在、而 live 能严格解析且已不是接管态时，视为陈旧条目并重拍。
   - 新增一条 ProxyService 层的路径：无条目、且 live 不是接管态时，RestoreClientTakeover 直接返回成功。否则「停服后再点停用接管」会报「尚未保存原始快照」，这条路径是刷新机制带来的新回归。
   - 无条目但 live 仍被接管时：Claude 只剥掉我们写入的值；Codex 维持现有错误。
   - 引擎层 Restore 的语义不变，TestRestoreWithoutSnapshotFails 保持绿。

3. 备份保留上限
   - backupFile 与 backupSnapshots 写完后调用 pruneClientBackups，按文件名里的时间戳分组，每组保留最近 clientBackupKeepPerTag=10 份。
   - 列目录用 appdata.SecureReadDir，只取 Name()，不调 DirEntry.Info()；删除用 removeFileNoFollow。
   - 只删除匹配本仓命名模式的普通文件。任何失败只记日志，不阻断接管或恢复。

4. 残留捕获不覆盖旧快照
   - residue=true 且 original/<snapshotName> 已存在时，先把旧文件挪进 backups，再写新快照，只挪不删。
   - 要防的路径：用户按 SnapshotBroken 提示删掉 manifest 后重新接管，清洗后的空 Codex config 会覆盖唯一一份干净快照（snapshot.go:50-52、:117、:133-134）。

Codex 在阶段 A 的情况：恢复仍是整份写回，定向合并留给 C02。但快照按会话刷新后，两次接管之间对 config.toml/auth.json 的修改不再被回滚，OAuth token 也会是最新的。ComposeExternal 剥掉 [otel] 后，如果 base 与本次写入的模板不一致，在 C03 摘要里如实告知「接管期间对 config.toml 的修改未保留，已备份」。

文案：改写上述所有「第一次接管前」的句子；补 en-US/ja-JP/ru-RU 三份翻译；catalog 用 npm run build --scan 重建，不手改。

**默认行为**：

behavior_change

**用户可见变化**：

1. 停服、停用接管或退出后，用户在接管期间对 ~/.claude/settings.json 其它设置的修改（hooks、permissions、statusLine、plugins 等）会保留，不再被回滚。
2. 外部工具或用户在接管期间改过的受管键（例如 cc-switch 写入的 ANTHROPIC_BASE_URL）默认保留，并在摘要和日志里说明。
3. 两次接管之间对 Claude/Codex 配置的修改，不再在下次停服时被改回几个月前的版本。Codex 登录态不再被写回旧 token（推断）。
4. Codex 的 config.toml 在接管期间仍是最小配置，停服时整份恢复成「本次接管前」的版本。
5. 接管页「原始快照」时间改为本次接管开始的时间，停服后这一行消失。
6. backups 目录每类最多保留 10 份。
7. 以上相关文案全部改写。

**涉及文件**：

- 新增：internal/clients/claude_restore.go、internal/clients/backup_prune.go
- 修改：internal/clients/snapshot.go（Restore 分支、ForgetSnapshot、CaptureOriginal 早退条件、captureFile 只挪不删）、internal/clients/fsutil.go、internal/clients/jsonfile.go（backupSnapshots 后调用清理）、internal/client/clients.go（RestoreClientTakeover / restoreCapturedClients 在锁内、事务外调用 Forget，加无条目 no-op）
- 前端文案：frontend/src/components/clients/steps/StepApply.vue、frontend/src/state/onboarding.js、frontend/src/views/TakeoverClient.vue、frontend/src/components/clients/ClientDetailPanel.vue、frontend/src/components/clients/TakeoverControls.vue
- 翻译：frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json（catalog 重建）
- 测试：frontend/tests/onboardingCopy.test.mjs、frontend/tests/onboarding.test.mjs、internal/clients/*_test.go、internal/client/*_test.go

**回归风险**：

1. 逐字节契约：TestApplyFullRoundTrip、TestClaudeUsageAndTakeoverFourStatesRestoreBytes、TestStopProxyRestoresCapturedClientSnapshot 都依赖「未改动时恢复结果逐字节等于原文」。快路径的规整必须把 applyClaude 新建的空 env 视为等价，否则会掉进慢路径、格式改变。
2. 旧语义测试需要改写：TestRestoreRoundTrip（测试把 live 直接写成只剩占位键，新语义会保留「删除 FOO」）与 TestCaptureOriginalIsIdempotent（改 live 后重拍不覆盖）钉的是旧语义。要在 PR 里说明后改写，不能悄悄删掉。
3. 删除时机放错是数据丢失级错误：放进回调内，下次会把空 config 存成快照；放到锁外，会出现接管态却没有快照。
4. codexauth 依赖快照：它从 original/codex-auth.json 读凭据（codexauth.go:61-66、:90-100）。Forget 只能在恢复成功后执行，否则本机 Codex 渠道在服务运行时拿不到凭据。
5. 「我们的值」判定的宽窄：过宽会把自己的残留（指向已停的 18081）当成用户值留下；过窄会退化成今天的整份回滚。
6. 备份清理跑在 usage 根的 secure 分支，正是 common-mistakes 记了三次的同族坑：SecureReadDir 的 .Info() 按展示名重新 lstat；SecureRemove 删不掉 socket 或符号链接；只测非 secure 分支会掩盖问题。
7. 文案测试 onboardingCopy.test.mjs:52-56、onboarding.test.mjs:65-67 不同步就会红；catalog.json 是生成物，不能手改。
8. TakeoverControls.vue 的 doneText 与「原始快照」行依赖 snapshotCaptured，停服后为 false，展示逻辑要跟着改。

**防回归测试**：

保持绿：
- internal/clients：TestApplyFullRoundTrip、TestApplyClaudeMergesEnvAndPreservesOtherKeys、TestApplyClaudeRejectsInvalidJSON、TestCaptureRecordsMissingFiles、TestCaptureSanitizesResidue、TestRestoreDeletesFilesThatDidNotExist、TestRestoreCodexRollsBackAuthOnConfigFailure、TestRestoreWithoutSnapshotFails、TestCaptureOriginalConcurrentDifferentClientsNoLostUpdate、TestManifestCorruptFailureModes、TestBackupFileBestEffort、TestDetectManagedAndDrift、TestDetectDegradesOnCorruptManifest
- internal/client：TestClaudeUsageAndTakeoverFourStatesRestoreBytes、TestCodexUsageAndTakeoverFourStatesRestoreOAuthAndBytes、TestClaudeUsageTakeoverPreservesThirdPartyEdit、TestApplyRestoreAndLifecycleUseOneOverlayComposer、TestStopProxyRestoresCapturedClientSnapshot、TestStopProxyDegradesWhenSnapshotManifestCorrupt、TestStopProxyContinuesShutdownWhenClientRestoreFails、TestShutdownForQuitAggregatesRestoreFailureWithoutBlockingShutdown、TestClientTakeoverLocksSerializesSameClientID
- codexauth：TestSnapshotWrittenByClientsEngineIsFound、TestLoadFallsBackToSnapshotWhenLivePlaceholder
- overlay：TestComposeExternalReapplyFailureRollsBackExternalFiles

显式改写：TestRestoreRoundTrip、TestCaptureOriginalIsIdempotent，以及两条前端文案测试。

新增：
- 字段级恢复：TestRestoreClaudeKeepsHooksAddedDuringTakeover、TestRestoreClaudeKeepsExternalManagedKeyEdit、TestRestoreClaudeByteExactWhenUntouched、TestRestoreClaudeExistedFalseDeletesOnlyWhenEmpty、TestRestoreClaudeFallsBackToWholeFileOnInvalidJSON
- 快照生命周期：TestSnapshotForgottenAfterSuccessfulRestore、TestSnapshotKeptWhenOverlayFinishFails（注入收尾失败的 composer 后条目仍在）、TestSnapshotRecapturedEachSession、TestCodexAuthSnapshotRefreshedEachSession、TestStaleEntryRecapturedWhenLiveUnmanaged、TestStaleEntryKeptWhenLiveUnparseable、TestRestoreClientTakeoverNoEntryUnmanagedIsNoop
- 备份清理：TestBackupRetentionKeepsNewestPerTag（走 secure 分支：t.Setenv HOME + appdata.EnsureAssistantHome）、TestBackupRetentionIgnoresForeignEntries（符号链接、fifo、用户文件都不动，Apply 不失败）
- 残留捕获：TestResidueCaptureMovesExistingSnapshotAside

变异检验（用 go test -overlay）：
- 把 Forget 挪进回调、或挪到 unlock 之后，对应测试必须变红；
- 把清理改成调用 .Info()，secure 分支测试必须变红；
- 把「我们的值」判定改成恒真或恒假，冲突测试必须变红。

真机冒烟（按 PM §2.1 验收）：
- 接管后在 settings.json 新增 hooks，停服再启动，hooks 仍在；
- 两次接管之间运行一次 codex login，停服后 Codex 仍是登录态；
- 连续 50 次启停后，每类备份不超过 10 份。

**兼容与回退**：

- manifest：version=1 不变，只增删条目，不加必填字段。旧版本读到「无条目」会按旧逻辑重新捕获；读到「有条目」会整份恢复。两个方向都能兼容。
- 快照文件名与 existed 语义保持不变，codexauth 读取路径不变。
- 整份写回的旧路径作为回退分支保留在代码里。
- 备份删除不可逆，但只删本仓命名模式的文件。
- 回退方式：撤回提交即可，无数据迁移。

**估工**：

3 人日（2.5–3.5，含文案、翻译与测试）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [blocking] 接管快照（停服、停用接管、退出后的恢复基线）；Claude Code 与 Codex 停服后的可用性：例一（Codex）：接管期间用户执行 codex login，auth.json 被重写，占位 key 消失，但 config.toml 仍是 VibeOne 模板。Detect 报漂移，用户点「检测并修复」（或上次异常退出后重新启动），触发 Apply→CaptureOriginal。新规则下条目存在，live 也能严格解析，liveIsManaged 又返回 false，于是被当成陈旧条目重拍。重拍时 residue=false，不做清洗，original/codex-config.toml 被写成指向 127.0.0.1:18081/codex/v1、requires_openai_auth=false 的模板；第 4 条「挪走旧快照」只在 residue=true 时执行，所以唯一一份干净快照被直接覆盖。停服时恢复把模板写回，Codex 指向已关闭的中继，完全不可用。例二（Claude）：外部工具在接管期间只改了 ANTHROPIC_AUTH_TOKEN 和 BASE_URL，重拍会把 5 个 vibeone-* 模型键存进快照，停服后 Claude Code 拿 vibeone-sonnet 去请求真实上游。
  - 修正：「陈旧条目」改用强判据：全部受管文件都不含我方任何值才算陈旧。Claude 侧要求 token/api_key 不是占位值、BASE_URL 不是回环且不以 /claude 结尾、没有任何 vibeone- 前缀的模型键；Codex 侧要求 auth 不含占位值、config 里没有回环 /codex/v1 base_url、没有 name="VibeOne"、model 不是 vibeone-*。不满足就保留旧条目，不重拍。凡是覆盖已有快照，一律先挪到不受清理的归档名下。重拍时按字段清洗我方值，不能只在占位命中时才清洗。新增 TestStaleRecaptureRejectedWhenCodexConfigStillTemplate、TestStaleRecaptureRejectedWhenClaudeAliasesRemain，并做变异检验（把判据改回只看占位值，两个测试都要变红）。

- [needs_guard] 停服后 Claude Code 的模型选择：接管期间 ANTHROPIC_MODEL=vibeone-sonnet。用户在 Claude Code 里用 /model 选中自定义模型，或手动输入 vibeone-opus，Claude Code 会把它持久化到 settings.json 顶层的 model 字段（推断，需真机确认）。今天停服是整份回滚，这个字段会被抹掉。改成字段级恢复后它不在 8 个受管键里，会被当作用户自己的设置保留下来。停服后 Claude Code 用 vibeone-opus 请求官方或第三方上游，返回模型不存在。
  - 修正：慢路径额外扫描 settings.json 里所有字符串值：以 TierAliasPrefix 开头，或是回环地址且以 /claude 结尾的，都按「我方值」处理，至少覆盖顶层 model 和 env 中的 ANTHROPIC_SMALL_FAST_MODEL、CLAUDE_CODE_SUBAGENT_MODEL。快照里有这个键就还原快照值，没有就删除。新增 TestRestoreClaudeStripsAliasPersistedByModelCommand，并真机跑一次 /model 后停服核对。

- [needs_guard] 备份目录（manifest 损坏时用户唯一的自救路径），以及第 4 条「只挪不删」的承诺：第 4 条把旧快照挪进 backups，第 3 条又按「每组保留 10 份」清理 backups。挪进去的快照只要命中清理用的命名模式，大约 5 次启停后就会被删掉，「只挪不删」不成立。另外，backupSnapshots 的文件名是 <stamp>-<index>-<basename>，Claude Desktop 的两个根配置 basename 都是 claude_desktop_config.json，按 basename 分组会把两份不同文件的备份混成一组。删除走 removeFileNoFollow→SecureRemove，后者用 O_RDWR 钉住 inode，只读或 0000 权限的文件会被误判为删除失败。
  - 修正：被挪走的快照用独立前缀（例如 snapshot-archive-<name>-<ts>），清理正则不匹配它，另设单独上限。backupSnapshots 的分组键改为 (index, basename)。删除改用 appdata.SecureUnlink。补测试 TestArchivedSnapshotNeverPruned 与 TestPruneGroupsDesktopRootsSeparately，两条都走 secure 分支（t.Setenv HOME + appdata.EnsureAssistantHome）。

- [needs_guard] 「停用接管」开关的持久化：停服后条目已被 Forget。用户再点「停用接管」，如果新增的「无条目且 live 未接管即直接成功」被放在 SaveUserConfig 之前，Enabled 永远不会落盘为 false，下次启动会重新接管。
  - 修正：no-op 只能替换 composeClientMutation 那一段，Enabled=false 的落盘必须保持在它之前。新增 TestRestoreClientTakeoverNoEntryStillDisablesBinding。


### C02 Codex config.toml 定向合并写入；崩溃残留只剥受管键；provider 表命名不吞用户表；评估不再覆盖 auth.json

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track T 第 2 项。前置 B0（C10）已在 main 合并。开工前在临时 CODEX_HOME 里用本机 codex 0.154 对着本地假上游（httptest 或 python http.server）抓包：记录别名下 Codex 实际发出的工具类型、是否出现 fallback 元数据告警、哪些根键影响请求体——绝不触碰真实 ~/.codex，绝不请求真实上游，不使用任何真实凭据；结论写进提交说明。必须实现「接管期间中和」根键清单（profile、service_tier、web_search、tools/features 中影响请求的项、model_reasoning_summary、model_supports_reasoning_summaries、model_verbosity、forced_login_method、preferred_auth_method，以抓包结论为准增删）并补请求体差分测试。auth.json 仍写占位值（B4 不做）。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/harness/codex.rs
- :21-50：用 toml crate 整份解析后改写根键 model_provider/model/model_reasoning_effort/model_context_window。
- :37-38：entry().or_insert 直接写进用户同名的 model_providers.<id> 表，等于吞掉用户表。
- :45-47：强制 wire_api=responses，并写 _silk_managed 根标记。
- :48：用 to_string_pretty 重新排版，注释与格式丢失。
- :9、:22-25：拒绝使用保留 provider id（ollama/lmstudio）。
- :56-107：remove_from_live 只在有 _silk_managed 时剥离，但不还原用户原值。
Silk 全仓不读写 auth.json（rg 'auth\.json' 对 src-tauri/src 与 src 零命中，只用 experimental_bearer_token）。v1.2 未改动这部分。

**HEAD 现状（4670350 时）**：仍未修。
- codex.go:41-53 用空 Builder 拼整份 config.toml，:43、:47 把 provider 写死为 custom，:77-78 原子整份覆盖。
- codex.go:70-76 把 auth.json 整份换成占位 key，:51 写了 requires_openai_auth=false。
- relay 不使用客户端凭据：relay/codex.go:94-100 用 Provider key 覆盖 Authorization；websocket.go:64-76 同样注入。所以占位 key 只起「已接管」标记的作用。
- 残留清洗把 Codex config 置空：snapshot.go:133-134。
- 漂移检测 scanTOMLString 不区分表作用域（detect.go:97-120），ImportExisting 取文件里第一个 base_url（import.go:48-58）。合并写入后，这两处会把用户其它表的值误当成我们的。
- 字节级 TOML 工具已经成熟但都未导出：overlay/codex.go:30-71、codexapply.go:8-32、codexroot.go:9-40、tomlvalid.go:17。go.mod 里没有 TOML 库。
- Codex 0.154 二进制含 "CREATE INDEX idx_threads_provider ON threads(model_provider)"，说明会话按 provider 分桶，改 provider id 会让历史会话分到另一个桶。
- 纠正输入 B：「kill -9 后首次捕获即存成空快照」在 HEAD 上不成立。kill -9 不会删 manifest 条目，CaptureOriginal 在 :83-85 早退。真正的触发条件是「条目缺失且 live 仍被接管」，例如按 SnapshotBroken 指引删掉 manifest 后重新接管（snapshot.go:50-52；TakeoverControls.vue:97、:127）。这时 :117 会用空字节覆盖 original/codex-config.toml。

**设计**：

分五步，B0 是前置。

B0 前置（0.5–1 人日）
1. 先修 relay 的非 function 工具问题（openai_convert_request.go:253-266，改为剔除并给出可读警告；即 PM #5.4）。保留用户的 web_search 等配置后，否则 chat-only 渠道会从「能用但没有 MCP」变成整轮失败。
2. 真机确认 Codex 0.154 在 custom provider 下实际发出哪些工具类型。

B1 定向合并写入（新文件 internal/clients/codex_merge.go）
- 导出门面：在 overlay 包新增 overlay/tomlbytes_export.go，只包装现有未导出函数（ValidateCodexTOML、表头定位、根赋值定位），不搬代码、不改 overlay 行为。clients→overlay 不会形成依赖环，overlay 只依赖 appdata 和 filelock。
- 合并对象：ComposeExternal 交给回调的 base，此时 [otel] 已被剥离（external.go:59-97），不碰任何 otel.*。
- 本会话受管集合：原赋值字节记在 manifest 条目的新可选字段 codexOwned（json omitempty）里，包括：
  - 根键 model_provider、model、model_reasoning_effort、disable_response_storage；
  - 根键 profile：接管期间暂时移走，否则用户的默认 profile 可能带着自己的 model_provider 绕过中继；
  - 用户原有的 [model_providers.custom] 及其子表：暂时挪走，停用时放回。
- provider id 保持 custom，不改名，以保住会话分桶的连续性。这比 Silk 直接改写用户同名表更安全。
- 写法支持范围：根赋值的普通写法正常合并。用户用根级点号 model_providers.custom.x、内联 model_providers={…}、数组表，或校验器不接受的 TOML 1.1/BOM 写法时，不做合并，回退到今天的整份模板写入，并在摘要里提示。这一情况与 HEAD 行为相同，零回归。
- 合并产物必须先通过 ValidateCodexTOML，失败同样回退整份模板。

B2 字段级恢复
- 从 live base 删掉仍是我们写入的根键和 [model_providers.custom]，放回 codexOwned 里的原字节。
- 末端兜底仿照 rejectLeftoverCodexToken：结果里若仍残留回环 /codex/v1 base_url 或 vibeone- 别名（且原文没有），就放弃字段级，整份写回快照。
- 整份快照照常拍，作为兜底和降级。

B3 识别与周边
- liveIsManaged、codexLiveMatches、ImportExisting 改为按表定位。
- 「已接管」标记同时认两种：旧标记是 auth.json 占位值；新标记是 [model_providers.custom] 的 name="VibeOne" 加回环 /codex/v1 base_url。
- sanitizeResidueSnapshot 的 codex-config 分支改为只剥受管键，解析失败才退回清空。

B4 不再改写 auth.json（later，单列）
- 需先在真机确认：custom provider 加保留的 ChatGPT 登录态时，Codex 不会把请求或 token 刷新打到其它地方。
- 按记忆约定，实测前要先告知用户：密集探测可能让 Codex 登录态被服务端作废。
- 落地后 codexauth 自然从 live 读凭据。占位值识别永久保留。

**默认行为**：

behavior_change

**用户可见变化**：

- 接管期间，用户的 MCP 服务器、profiles、审批与沙箱策略、项目信任设置继续生效；config.toml 的注释和格式保留。
- 根级 profile 和用户自己的 [model_providers.custom] 在接管期间暂时移走，停用时放回。
- 不支持的写法仍按旧方式整份覆盖，并给出提示。
- B4 落地后，ChatGPT 登录不再在接管期间消失。
- 文案更新：onboarding.js:186-205、StepApply.vue:99、TakeoverClient.vue:107。

**涉及文件**：

- 新增：internal/clients/codex_merge.go、internal/clients/codex_restore_fields.go、internal/usage/overlay/tomlbytes_export.go（只做导出包装）
- 修改：internal/clients/codex.go、internal/clients/snapshot.go（manifestClientState 加 codexOwned、restoreCodex 分支、sanitize）、internal/clients/liveread.go、internal/clients/detect.go、internal/clients/import.go
- 前置修复：internal/backend/relay/openai_convert_request.go
- 前端：frontend/src/state/onboarding.js、frontend/src/components/clients/steps/StepApply.vue、frontend/src/views/TakeoverClient.vue、三份 locale
- 测试：frontend/tests/onboarding.test.mjs:65-67（现断言 cx 含 MCP 和 ChatGPT 登录，需要改）

**回归风险**：

1. chat-only 渠道整轮失败：保留用户工具配置后，chat-only 渠道会因非 function 工具整轮失败（openai_convert_request.go:263-265）。前置未修就不能发布。
2. 多种写法的组合漏洞：common-mistakes 记过「同一数据多种表示 × 冲突」的教训。根赋值、点号键、内联表、子表要分别和「无冲突 / 改受管键 / 删受管行 / 新增表」交叉覆盖；任何一格漏掉，都可能出现「停用成功但留下 18081」。
3. 校验器松紧：校验器只能比 codex 严，不能更松；更松会写出 codex 读不了的配置。
4. 收尾逻辑：common-mistakes 记过 removeCodexSeparator 的教训——改了插入位置后，要回查所有按「前一个字节」判断的收尾逻辑。
5. 识别代码改动面：detect.go、import.go、liveread.go 是全部「已接管」判据的来源，改错会让 C04 残留检测、前端状态（clientUiSelectors）和 codexauth 全部误判。
6. 用户自定 profile：profile 被移走后，用户用 --profile 显式指定的 profile 仍可能绕过中继，需要在文案里说明。
7. overlay 门面：只能新增导出，不能改 overlay 行为，否则波及 OTel 恢复的整套对抗测试。

**防回归测试**：

保持绿：
- internal/clients：TestCodexConfigTemplate、TestApplyCodexWritesBothFiles、TestApplyCodexRollsBackAuthOnConfigFailure、TestCaptureSanitizesResidue（改为断言只剥受管键）、TestDetectCodexDriftOnReasoningEffortChange、TestScanTOMLStringAvoidsPrefixCollision、TestImportExisting、TestImportExistingIgnoresOurPlaceholder、TestOverlayRollbackRestoresCodexSidecarButLeavesComposedConfig
- internal/client：TestCodexUsageAndTakeoverFourStatesRestoreOAuthAndBytes
- codexauth：全部 6 个测试
- go test ./internal/usage/overlay/ 全绿（门面只是导出）

新增：
- 写法 × 场景矩阵（范式参照 overlay 的 codex_dotted_restore_test.go 与 codex_overlay_layouts_adversarial_test.go）：TestCodexMergeKeepsMCPAndProjects、TestCodexMergeSetsAsideUserCustomTable、TestCodexMergeMovesRootProfile、TestCodexMergeFallsBackOnInlineProviders、TestCodexRestoreRejectsLeftoverRelayURL、TestCodexResidueStripsOnlyOwnedKeys、TestDetectCodexTableAware、TestImportUsesActiveProviderTable
- 外部判定（真机人工）：CODEX_HOME=$(mktemp -d) 放入合并产物后跑 codex mcp list，不得出现 failed to load bootstrap configuration；与 ValidatorMatchesCodex 做差分测试。
- 变异检验：把兜底改成恒放行，残留测试必须变红。

**兼容与回退**：

- manifest：codexOwned 是可选字段。旧版本 json.Unmarshal 会忽略它，按照常拍的整份快照恢复，因此降级安全。
- 标记：第一版继续写 auth.json 占位值，保证旧版本仍能识别接管态。B4 才停写，双标记识别永久保留。
- 合并失败一律回退旧模板路径。
- 回退方式：撤回提交；停服时两条恢复路径都能把文件恢复干净。

**估工**：

6–9 人日（B0 0.5–1；B1+B2 4–6；B3 1–1.5）；B4 另计 1–2 人日加真机验证

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] Codex 经 relay 直通（responses 兼容渠道）的请求形态；过去能用的第三方渠道：今天的模板只写 4 个根键，用户自己的 service_tier、web_search、[tools]、[features]、model_reasoning_summary、model_supports_reasoning_summaries、model_verbosity 在接管期间都不生效。合并写入后这些键会继续生效，Codex 会多发内置工具和额外参数。直通路径只改 model 和 extra params，其余字段原样发给渠道，不认识这些工具类型或参数的 responses 兼容网关会每轮 400。B0 只修了 chat 转换路径，没覆盖直通路径。另外，forced_login_method 和 preferred_auth_method 被保留后，Codex 可能拒绝占位 key 形式的 auth（推断，需真机确认）。
  - 修正：定义一份「接管期间中和」的根键清单，与 model_provider 一样把原字节记入 codexOwned 并暂时移走，至少包括 profile、service_tier、web_search、tools 与 features 中影响请求的项、model_reasoning_summary、model_supports_reasoning_summaries、model_verbosity、forced_login_method、preferred_auth_method。补差分测试：同一份带这些键的用户 config，经 relay 发给上游的请求体与 HEAD 模板下一致，只允许多出 MCP 的 function 工具。真机抓包确认后再发版。


### C03 受管字段冲突三选一 + 接管/恢复变更摘要（取 Silk 的交互，不取其静默回填）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track T 第 3 项。冲突策略「恢复接管前的值」必须是字段级；Codex 部分依赖 C02 的按表扫描。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/preset_service.rs
- :419-437：切换前先回填，remove_keys 差异只进 debug 日志，用户看不到。
- :583-640：backfill_current_live 静默把 live 改动写回当前预设。harness/codex.rs:114-122 的 extract_settings 会把网关注入的 base_url/token 也回填进去。
- :984-988：SwitchResult{warnings, requires_restart}。
/tmp/silk-research/src/views/PresetsView.vue:756：warnings 只用 toast 显示。
v1.2 未改动这部分。

**HEAD 现状（4670350 时）**：部分具备。
- Detect 只给布尔 drift，不说明是哪个键不一致（detect.go:54-56、:62-93）。
- 漂移横幅只有二选一：「重新应用 / 停用接管」（TakeoverControls.vue:63-86、:128-135）。
- 「收录现有配置」只在接管前出现（AdoptExistingBar.vue:1-3、import.go:22-36）。
- Restore 没有返回摘要（snapshot.go:200-222）；停服恢复失败只记 error（lifecycle_stop.go:40-46）。

**设计**：

分五部分，全部增量实现。

(a) 漂移明细
- State 新增 DriftFields []string（json:"driftFields,omitempty"）。binding.Enabled 时，Detect 列出不一致的受管键：Claude 为 7 个 env 键名；Codex 为 OPENAI_API_KEY、base_url、wire_api、model、model_reasoning_effort。
- 判据仍只在 Detect 里，遵守 common-mistakes「同一概念不能三处各算各的」。
- Codex 部分要等 C02 改成按表扫描后再上线。

(b) 第三个选项
- 漂移时，如果 ImportExisting 能读出第三方草稿（非回环地址且非占位值），横幅多一个「把外部改动收录为渠道」。
- 复用 AdoptExistingBar 的收录流程；收录后由用户决定是否重新应用。不做 Silk 式的静默回填。

(c) 恢复摘要
- C01 的字段级恢复返回 RestoreSummary{mode, restoredKeys, keptExternalKeys, preservedEdits, backupFiles}，mode 为 field 或 whole-file。
- RestoreClientTakeover 通过 State.LastRestore（omitempty）带回前端展示。
- StopProxy 和 ShutdownForQuit 只写一行 app.log（带原因），不弹窗。

(d) 冲突三选一
- 用户主动「停用接管」且存在 keptExternalKeys 时，确认框给三个选项：「保留外部修改（默认，与停服行为一致）」「恢复接管前的值」「取消」。
- 后端新增 RestoreClientTakeoverWithPolicy(clientID, policy)。旧的 RestoreClientTakeover 等价于默认策略，现有调用方不受影响。

(e) 接管前预览（可选，C02 之后）
- PreviewClientTakeover 列出将写入的键和将暂时移走的表。

**默认行为**：

additive_ui

**用户可见变化**：

- 漂移横幅列出具体被改动的项，并多一个「收录为渠道」选项。
- 停用接管时，如果有外部修改冲突，会多弹一个三选一确认框。
- 停用成功后的提示带上恢复摘要。
- app.log 新增恢复摘要行。

**涉及文件**：

- 后端：internal/clients/detect.go、internal/clients/claude_restore.go（C01 新文件，返回摘要）、internal/clients/snapshot.go、internal/client/clients.go、internal/bridge/proxy.go
- 前端：frontend/src/services/clientApi.js、frontend/src/components/clients/TakeoverControls.vue、frontend/src/components/clients/ClientDetailPanel.vue、frontend/src/state/clientUiSelectors.js
- 翻译：三份 locale
- 测试：frontend/tests/clientUiSelectors.test.mjs

**回归风险**：

1. Wails binding 需要重新生成：ClientTakeoverState 是 clientsengine.State 的别名，新字段必须 omitempty，前端要容忍字段缺失。
2. 轮询开销：Detect 每 10 秒被轮询一次（TakeoverControls.vue:113），新增计算必须保持 O(1) 读文件。
3. Codex 误报：C02 之前 scanTOMLString 不区分表作用域，Codex 的 DriftFields 可能误报，所以 Codex 部分随 C02 一起上线。
4. 默认策略变更：「保留外部修改」改变了今天整份回滚的结果，必须与 C01 停服路径用同一结论（common-mistakes「同一状态两套结论」）。
5. 文案约束：文案按「对外承诺需回到代码核对」写，不提前承诺 C02 的效果。

**防回归测试**：

保持绿：TestDetectManagedAndDrift、TestDetectCodexDriftOnReasoningEffortChange、TestDetectDegradesOnCorruptManifest、tests/clientUiSelectors.test.mjs、tests/useClientVerification.test.mjs、tests/uiClients.test.mjs。

新增：
- 后端：TestDetectReportsDriftFields、TestRestoreDefaultPolicyKeepsExternalEdit、TestRestoreSnapshotPolicyRevertsExternalEdit、TestRestoreClientTakeoverLegacySignatureUnchanged、TestStopProxyLogsRestoreSummaryWithCause
- 前端：选择器测试覆盖三选一的显示条件（import 顺序为 node:test → assert → wailsSetup → 业务模块）

变异检验：把默认策略改成 snapshot，TestRestoreDefaultPolicyKeepsExternalEdit 必须变红。

**兼容与回退**：

- 新字段都是 omitempty，旧前端会忽略。
- 新方法不改旧方法签名。
- 不涉及 config.yaml 和 manifest。
- 回退方式：撤回提交。

**估工**：

2 人日（1.5–2.5）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] C01 刚修好的「接管期间新增的 hooks/permissions 停服后保留」：「恢复接管前的值」如果实现成调用今天的整份 restoreFile，用户在接管期间新增的 hooks 和 permissions 会被一并回滚，数据丢失问题又回来了。
  - 修正：snapshot 策略只把 keptExternalKeys 中的受管键换回快照值，其余字段仍走字段级合并。新增 TestSnapshotPolicyKeepsHooksAddedDuringTakeover。Codex 的 DriftFields 必须等 C02 改成按表定位后再上线。


### C04 全部还原 / 卸载前清理入口 + 托管清单 + 上次异常退出检测

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track T 第 4 项。抽出 stopLocked/teardownLocked，不在持锁时调 StopProxy；Cursor 代理残留按值判定（http.proxy 指向回环且端口为 proxyListenAddr）；全部还原按 manifest 条目执行，不看 binding.Enabled、不经授权闸门。设置页入口放进新组件，Settings.vue 只加 import 与一行挂载。

**Silk 来源**：Silk 无全局还原，也无托管清单和异常退出检测。最接近的是按 agent 的「官方直连」锚定预设：
- /tmp/silk-research/src-tauri/src/application/preset_service.rs:405（is_official）
- :441-457（codex 走 remove_from_live 剥离托管足迹）
- :686（reset_official_default）
Silk 退出时不还原任何 live 配置：lib.rs:303-312 只处理关闭到托盘。

**HEAD 现状（4670350 时）**：部分修复。
- 卸载目前只有文档：README.md:39-49、GuideFooter.vue:17-43。
- 单客户端「检测并修复」只在接管页（TakeoverControls.vue:92-110），只处理「启用且漂移」和「未启用但残留」。「启用 + 服务未运行 + 残留」会被判为没有问题。
- 异常退出检测：rg 零命中。
- 关键缺口：StartProxy 先过授权闸门（lifecycle_start.go:54-57），未激活时路由强制跳到 /activate（router/index.js:49-56）。崩溃后、或授权失效、端口占用导致自启失败时，以下残留在应用内都没有出口：
  - Claude/Codex 仍指向 127.0.0.1:18081；
  - Cursor settings.json 里的代理设置；
  - 本地假登录态（cursor_auth_backup.go:20-36）。
- 另一缺口：restoreCapturedClients 只恢复 binding.Enabled 的客户端（clients.go:148-162）。config.yaml 被 recoverCorruptLocked 重置成默认配置后（store.go:118-125），退出时不会恢复已被接管的文件。

**设计**：

分四部分。

(1) 启动残留检测
- 新增 ProxyService.CaptureLaunchResidue()，在 runner_tray.go:97-100 的 ApplicationStarted 回调里、go startProxyOnLaunch 之前同步调用一次并缓存结果。
- 成本 O(1)：只读几个小文件，不打开任何 sqlite，也不在 app.Run 之前执行。
- 检测项：
  - 每个客户端「manifest 有条目」或「live 仍是接管态」。C01 之后，条目只会在恢复失败或异常退出时残留。
  - Cursor settings.json 仍含 injectedCursorSettingsKeys。为此新增只读的 cursor.HasInjectedProxySettings，复用 decodeCursorSettingsJSONC，绝不写文件。
  - cursor-auth-backup.json 仍然存在。
- 状态默认值是「未知」，不是「无残留」（common-mistakes：探测类状态的默认值）。
- 通过 GetLaunchResidue 暴露。自启成功时残留已被重新接管覆盖，只显示信息条；自启失败时给出「还原全部」按钮。

(2) 托管清单（只读）
- GetManagedFootprint 汇总现有状态函数，不新增状态源：
  - ListClientStates；
  - Claude Desktop 与 VS Code 联动状态；
  - Cursor 代理键与登录缓存备份；
  - 证书状态（用缓存值，不触发 security 探针）；
  - OTel overlay 是否生效；
  - 数据目录与 WebView 缓存路径。

(3) RestoreAllManaged(opts)
- 持 lifecycleMu，与启动、退出串行（common-mistakes：退出钩子要与启动流程串行）。
- 服务在运行时，先走 StopProxy 的同一套步骤。
- 之后按 manifest 条目逐个执行 composeClientMutation(Restore) 加 ForgetSnapshot，不看 binding.Enabled。
- 然后执行 ClearCursorSettings 和 RestoreCursorAccount，再用 SyncClaudeIntegrations(relayRunning=false) 还原 Desktop 与 VS Code。
- 不经过授权闸门，也不依赖 config.yaml 能否正常读取。
- opts.DisableBindings 对应「卸载前清理」：额外把全部接管开关和联动关掉并保存。
- 证书移除会弹系统授权框，所以只作为清单里的单独按钮，绝不自动执行。

(4) 入口
- 设置页「本机文件」分区新增一行「VibeOne 改过的地方」，点开为抽屉。
- 激活页加一个文字链接，不改路由守卫。
- README 与 GuideFooter 的卸载第 2 步改为指向「卸载前清理」，两处同步。

**默认行为**：

additive_ui

**用户可见变化**：

- 异常退出后首次打开 VibeOne，会出现残留提示条。
- 设置页新增「VibeOne 改过的地方」清单，以及「全部还原」「卸载前清理」两个按钮。
- 未激活或授权失效时，激活页也能一键还原。
- README 与指南页脚的卸载步骤改写。

**涉及文件**：

- 后端新增：internal/client/restore_all.go、internal/client/launch_residue.go
- 后端修改：internal/clients/snapshot.go（导出列出条目的只读函数）、internal/cursor/settings.go（新增只读检测函数）、internal/app/runner_tray.go、internal/bridge/proxy.go
- 前端：frontend/src/services/clientApi.js、frontend/src/views/Settings.vue、frontend/src/views/Activation.vue、frontend/src/views/Relay.vue（提示条）、frontend/src/components/guide/GuideFooter.vue
- 文档与翻译：README.md、三份 locale
- 测试：frontend/tests/onboardingCopy.test.mjs

**回归风险**：

1. 与启动并发：必须和 startProxyOnLaunch、StartProxy 互斥，否则会关掉刚绑定的 listener。
2. 退出幂等：ShutdownForQuit 之后再次恢复必须是空操作（C01 的 Forget 让条目已清空）。
3. composer 依赖：usage overlay composer 未注入时（usage_desktop.go:66-72 创建失败），所有客户端恢复都会报「composer 未注入」，需要给出明确提示。
4. 只读要求：只能调用 ClearUserProxySettings，它解析失败时不写文件（settings.go:180-226）。不能调用 WriteUserProxySettings，它遇到非法文件会直接删除（settings.go:141-148）。
5. 证书移除：会弹 UAC 或管理员授权框，只能由用户显式触发。
6. 配置重置：读取配置时可能触发 recoverCorruptLocked 写默认值，所以全部还原的主路径不能依赖 LoadUserConfig。
7. 托盘文案：若新增托盘项，Go 侧要硬编码四种语言（runner_tray.go:142-185）。

**防回归测试**：

保持绿：TestStopProxyRestoresCapturedClientSnapshot、TestStopProxyDegradesWhenSnapshotManifestCorrupt、TestStopProxyContinuesShutdownWhenClientRestoreFails、TestShutdownForQuitAggregatesRestoreFailureWithoutBlockingShutdown、cursor_auth_backup_test.go 全部、TestSyncRestoresWhenRelayStopped、TestSyncNeverTouchesUnmanagedDesktop、TestRestoreKeepsForeignAppliedID、tests/onboardingCopy.test.mjs。

新增：
- TestRestoreAllWorksWithoutLicense
- TestRestoreAllRestoresByManifestNotBinding
- TestRestoreAllSerializesWithStartProxy（参照 lifecycle 测试里的锁握手写法，不用时间窗）
- TestRestoreAllIdempotent
- TestRestoreAllNeverRemovesCertificate
- TestLaunchResidueCapturedBeforeAutostart
- TestLaunchResidueUnknownByDefault
- TestHasInjectedProxySettingsIsReadOnly（非法 JSONC 下文件字节不变）
- 前端：README 与 GuideFooter 卸载步骤一致性测试

测试约束：外部命令（launchctl unsetenv 等）一律走 runCommand 注入点；测试包挂 testhome.Main。

真机冒烟：接管态下 kill -9；在未激活的测试 HOME 下重新打开；出现提示条；执行还原；Claude、Codex、Cursor 三处文件恢复干净，Cursor 登录态还原。

**兼容与回退**：

- 不改 schema，不改 manifest 格式，只新增方法与界面入口。
- 回退方式：撤回提交。

**估工**：

3 人日（2.5–4）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 服务启停与退出（死锁）：RestoreAllManaged 先拿 lifecycleMu，再「走 StopProxy 的同一套步骤」。如果实现时直接调用 s.StopProxy()，StopProxy 内部会再次 Lock lifecycleMu，sync.Mutex 不可重入，整个生命周期永久卡死，退出也会被挂住。
  - 修正：把停机步骤抽成 stopLocked/teardownLocked，StopProxy 与 RestoreAll 都在已持锁的前提下调用它。新增 TestRestoreAllWhileRunningDoesNotDeadlock（带超时），以及通过 lifecycleMu 握手验证与 StartProxy 串行。

- [needs_guard] 用户自己的 Cursor 代理设置：按「settings.json 仍含 injectedCursorSettingsKeys」判定残留，只看键是否存在。凡是自己配了 http.proxy 或 http.proxySupport 的用户（例如公司代理），每次启动都会被报残留；点「还原全部」后 ClearUserProxySettings 会把这些键整个删掉。
  - 修正：HasInjectedProxySettings 按值判定：只有 http.proxy 指向回环地址、且端口是 ProxyListenAddr（默认 18080）时才算残留。RestoreAll 也只删除值等于我方写入值的键。新增 TestLaunchResidueIgnoresUserOwnProxy。


## Track M：模型页

### observability-new-1 模型测速失败摘要：多认几种错误体形状 + 传输失败标成「连不上上游」（借 Silk 删除 user_friendly 层后的「只做加法」原则）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 1 项（R1 合并之后才开工，依赖 reqdiag）。只改测速失败摘要（buildErroredModelAdapterTestResult 与 summary 文案）：多认几种错误体形状、传输失败标「连不上上游」；保持现有 DeadlineExceeded/canceled 判定顺序。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/error.rs:27-47（UpstreamFailure::message 依次认 error.message、顶层 message/detail/msg/error_description，最后取原文前 500 字，且只用于日志不改透传）；Silk 9ba6d0f 删除 error/user_friendly.rs 的理由（CHANGELOG Removed：把 403「模型不在套餐内」统一成「API 密钥错误」误导用户改 Key）

**HEAD 现状（4670350 时）**：~/codes/vibeone/internal/client/model_adapter_benchmark.go:531-549 buildModelAdapterTestErrorSummary 已按「HTTP 状态 · 错误类型 · 正文」提取，方向正确。缺口有两个：
1) :590-605 extractProviderErrorFields 只认 {"error":{"type","message"}}。error 为字符串，或使用顶层 message/detail/msg/error_description（国内厂商常见）时，解析失败，只剩「HTTP 4xx」。
2) 没有 status= 的传输失败（DNS、拒连、TLS）落到 :546-548 的「测试失败」，用户分不清是 Key 错还是网络不通。现有错误链可以 errors.As：adapter 直接返回 client.Do 的错误（agent/model/retry.go:35-41），测速代码直接返回 event.Err（model_adapter_benchmark.go:276-280）

**设计**：

1) extractProviderErrorFields 的 JSON 解码目标改成 map[string]any，按顺序取：
- error 是对象时取 error.type/error.message/error.code；
- error 是字符串时直接当正文；
- 顶层 message、detail、msg、error_description、error_msg；
- 都没有就保持空。
截断仍用 truncateRunes 120 字。
2) buildModelAdapterTestErrorSummary 在「无 status=」分支先调 reqdiag.ClassifyTransport：connect_failed 显示「测试失败 · 连不上上游 · DNS 解析失败 / 连接被拒绝 / TLS 证书错误」，idle_timeout 显示「测试失败 · 上游长时间无响应」。识别不了才落回「测试失败」。
3) 判据与 C14 共用 reqdiag，不另写第二套。若本项先于 C14 落地，就把 ClassifyTransport 先放进 reqdiag。
4) 前端 modelErrorSummary 与卡片结构不动

**默认行为**：

transparent_fix

**用户可见变化**：

模型测速失败时，摘要行对更多厂商能显示上游原话；网络或证书问题显示「连不上上游 · 原因」，不再只有「测试失败」。成功路径没有变化

**涉及文件**：

~/codes/vibeone/internal/client/model_adapter_benchmark.go、~/codes/vibeone/internal/client/model_adapter_benchmark_test.go；依赖或新增 ~/codes/vibeone/internal/reqdiag/class.go；i18n 若新增前端文案则补三份 locale（本方案摘要由 Go 生成中文，与现状一致）

**回归风险**：

1) TestErrorSummaryFallsBackWhenUndiagnosable 钉住 errors.New("boom") 必须得到「测试失败」，传输分类只认具体错误类型，不能把普通错误误判成「连不上」。
2) message[start:] 后面若跟有非 JSON 文本，解码会失败；现状也是如此，不能比现状退化。
3) 摘要同时写进 SummaryText 与 Error（model_adapter_benchmark.go:125-126），前端测试 ~/codes/vibeone/frontend/tests/modelEditorLocalAccount.test.mjs:199-200 断言卡片先显示摘要，结构不能变

**防回归测试**：

保持绿：TestErrorSummaryExposesUpstreamDiagnostics、TestErrorSummaryFallsBackWhenUndiagnosable、CLAUDE.md 基线 go test -run 'Discover|ProviderModels|LocalCodex|RequestHash|ErrorSummary' ./internal/client/、前端 tests/modelEditorLocalAccount.test.mjs。

新增：TestErrorSummaryReadsFlatMessageShapes（表驱动：error 为字符串、detail、msg、error_description）、TestErrorSummaryLabelsDNSAndRefusedAsUnreachable（构造 *net.DNSError 与 *net.OpError）、TestErrorSummaryKeepsPlainErrorsGeneric。

变异检验：把分类改成 strings.Contains("dial") 后，Plain 用例必须变红

**兼容与回退**：

只影响展示文本，测速结果只在内存（~/codes/vibeone/internal/client/service.go:113），没有持久化，回滚即恢复

**估工**：

0.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [unfounded] 无：只影响展示文本，传输分类排在 DeadlineExceeded 和 context canceled 判定之后；new-2 只新增文档和一条测试。
  - 修正：保持现有判定顺序。依赖 reqdiag 先落地。

**已知取舍（实现审查记录）**：

- reqdiag.ConnectCauseOf 把任何 *net.OpError（含 read 阶段）都归为 connect_failed。已连上、请求发完、等响应头时被上游 RST（部分网关 WAF 就这样拦），测速摘要标「连不上上游」，会把用户引去查 DNS 或代理；同一场景下上游正常关闭得到 EOF，仍是「测试失败」。relay 的 upstreamRequestFailure 用同一判据、结论一致，本项按「判据共用 reqdiag」不另写。后续在 reqdiag 区分 dial / proxyconnect 与 read / write 阶段（Phase A 或 Track R 合并时），测速与 relay 一起受益。
- error 对象缺 type、有字符串 code 时，摘要在正文前多出 code 一段（`{"error":{"code":"c","message":"m"}}` 从「HTTP 400 · m」变成「HTTP 400 · c · m」；文本里另有 type= 标记时 code 会顶掉它）。这是设计允许的加法，由 error-object-code-without-type 钉住，不属于「旧形状逐字不变」。


### C19 渠道模板增强：cn 厂商 Anthropic 协议预设、「获取 API Key」官方链接、Key 占位符、预设与用户 Provider 命名不冲突

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 2 项。cn 厂商 Anthropic 预设只收录能在官方文档确认地址的；核实不了的不加，并在提交说明列出。不得出现 aff/ref/invite/utm 参数。预设可选字段 openAIEndpoint 只给官方文档明确只支持 chat/completions 的厂商。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/channel_templates.rs:1-60：ChannelTemplate 带 api_key_url、api_key_placeholder，v1.2.1 由 PresetProvider 改名而来，用来和 DB 渠道区分。/tmp/silk-research/src-tauri/src/data/channel_templates.json:26-28、:53-55、:119-121、:141-143：共 6 条，其中国内厂商全部是 openai 协议；DashScope 在 v1.2.1 改成 https://dashscope.aliyuncs.com/api，拼出的是 /api/v1/chat/completions，不是兼容模式端点，不应照抄。/tmp/silk-research/src/views/ProvidersView.vue:116-127：applyTemplate 只覆盖地址与协议，名称为空才补，模型取并集。:130-137 用 openUrl 打开申请 Key 页面。:695 Key 输入框的占位符取自模板。

**HEAD 现状（4670350 时）**：~/codes/vibeone/frontend/src/data/providerPresets.js:4-63 有 58 条预设，region=cn 的 15 条（:19-33）全是 type openai；anthropic 型只有 :6、:34、:36、:39、:41、:43。预设没有 keyURL / keyPlaceholder 字段。~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue:116-123 的 applyPreset 语义已与 Silk 相同（只是不带模型）。:302 的 Key 占位写死 sk-...。:80-83 遇到 {} 占位符只提示、不拦截：Go 的 url.Parse 只会拒绝 host 里的花括号，Cloudflare 预设的 {account_id} 在 path 里，会被放行后打到上游。findPresetByBaseURL（providerPresets.js:69-73）只按 URL 反查，helicone、portkey、aihubmix 的 openai 与 anthropic 两条 URL 相同，永远返回第一条。~/codes/vibeone/frontend/src/components/clients/steps/StepChannel.vue:24-30 的空态只推荐中转站，跳到 /models?edit=-1 时不带协议；Models.vue:631 的 defaultType 跟着当前类型 tab 走。命名层面 VibeOne 已经把「预设」和「渠道」分开了，Silk 的改名不必照抄。

**设计**：

1）数据只追加：PROVIDER_PRESETS 条目新增可选字段 keyURL（官方控制台，不带 aff）和 keyPlaceholder，已有字段与 id 一律不动。再追加 deepseek-anthropic、zhipu-anthropic、moonshot-anthropic、minimax-anthropic、dashscope-anthropic（region cn，type anthropic）。候选地址 api.deepseek.com/anthropic、open.bigmodel.cn/api/anthropic、api.moonshot.cn/anthropic、api.minimaxi.com/anthropic、dashscope.aliyuncs.com/apps/anthropic 都是记忆值、未核实，必须逐家对照官方文档，核实不了的不加。anthropicEndpointURL（~/codes/vibeone/internal/backend/agent/model/anthropic.go:155-181）对无版本段的 base 会追加 /v1/messages；ApplyAnthropicCompatibleAuthHeaders 同时发 x-api-key 和 Bearer（:195-205），对国内厂商兼容。2）界面：预设下拉旁加「去获取 API Key」按钮，照 ~/codes/vibeone/frontend/src/components/clients/ClientDetailPanel.vue:206-211 的 Browser.OpenURL 写法。Key 输入框占位用 preset.keyPlaceholder，没有就用 sk-...。占位符拦截只放在 ProviderDrawer.handleSave（:214-228）里，不进共享的 validateProviders，避免波及其他保存路径。3）命名不冲突：applyPreset 填名时如果和已有 Provider 重名，用 buildNextName 加后缀（导出一个小 helper）。findPresetByBaseURL 加可选的 type 参数，resetDraft 传入 draft.type，不传时行为不变。4）StepChannel 跳转时带 type=anthropic，Models.vue 的 onMounted 读 query.type 设置 activeType，这样抽屉默认就是 Anthropic 类型。空态补一句「国内 DeepSeek、智谱、Kimi 等也提供 Anthropic 协议地址」。预设不带模型列表，因为模型 ID 变化快、维护成本高；如果核实某家 Anthropic 端点没有 /v1/models，再给那一条加 suggestedModels。

**默认行为**：

additive_ui

**用户可见变化**：

预设下拉多出约 5 条「国内 · Anthropic」。选中预设后出现「去获取 API Key」按钮和贴合厂商的 Key 占位。地址里还留着 {} 占位符时保存会被拦下并提示。Claude Code 接管页「没有 Anthropic 渠道」的空态多一句说明，按钮直接打开 Anthropic 类型的抽屉。已保存的 Provider 不受影响。

**涉及文件**：

~/codes/vibeone/frontend/src/data/providerPresets.js；~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue；~/codes/vibeone/frontend/src/components/clients/steps/StepChannel.vue；~/codes/vibeone/frontend/src/views/Models.vue；~/codes/vibeone/frontend/src/state/appState.js（导出命名 helper，可选）；~/codes/vibeone/frontend/tests/providerPresets.test.mjs；~/codes/vibeone/frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json

**回归风险**：

(1) providerPresets.test.mjs:5-6 断言正好 58 条，要同步改数。(2) findPresetByBaseURL 只加可选参数；resetDraft 的预设回显必须保持不变。(3) 新 Anthropic 预设的厂商能否接受 VibeOne Anthropic 适配器附带的 thinking、cache_control、anthropic-beta 未知。未收录模型的 ContextWindowTokens=0，Cursor 侧按 200K（~/codes/vibeone/internal/runtime/local_runtime.go:28），不会自动申请 1M beta（~/codes/vibeone/internal/modelcaps/capabilities.go:179-188），但仍需真机逐家测。(4) 产品原则「无导流」：keyURL 不得带 aff、ref、invite、utm 一类参数。(5) modelEditorLocalAccount.test.mjs:92-96 禁止 LocalAccountCard 出现 console.anthropic.com/settings/keys；链接放在 providerPresets.js 不会触发，但不能渲染进 LocalAccountCard。(6) 新文案漏译会让 i18nLocales.test.mjs 失败，catalog.json 不能手改。

**防回归测试**：

必须保持绿：providerPresets.test.mjs 三条（改数后）、modelEditorLocalAccount.test.mjs 全部（尤其 :44-58 依赖「第一个 SegmentedControl 是 Provider 类型」这个锚点）、clientBindings.test.mjs、tierMapping.test.mjs、i18nLocales.test.mjs、TestAnthropicEndpointURL、TestApplyAnthropicCompatibleAuthHeaders、TestFetchAnthropicProviderModelsPaginatesAndAllowsHeaderOverrides。新增四类：①keyURL 全部是 https，查询串不含 aff|ref|invite|utm（大小写不敏感）；②每个 (baseURL, type) 都能反查回自身；③新增的 cn Anthropic 条目 type=anthropic 且 baseURL 唯一；④对 ProviderDrawer.vue 做源码静态断言：handleSave 含占位符拦截，Key 占位绑定预设字段。变异检验：给任一 keyURL 加 ?aff=1，测试必须变红。真机 smoke：每个新增预设用真实 Key 走一遍「拉取模型列表 → 测速 → Claude Code 接管发一条」。

**兼容与回退**：

纯前端数据和界面，config.yaml 没有新字段。回退就是删掉数据条目和按钮；已经用新预设建好的 Provider 只是普通 anthropic Provider，不受影响。

**估工**：

1.5–2 人日（其中逐家核实地址约 0.5）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [unfounded] 无：复制 Provider 时设计已清空 id，并以 -1 追加。saveProviderAt 先按 id 定位、再按 index 定位，只要不沿用 props.index，就不会覆盖源 Provider。预设只做追加。
  - 修正：按设计实施，与 C18、C21、C20 串行修改 ProviderDrawer.vue。


### C22 模型发现差异标记（新发现 / 本次未返回）、批量启停、复制 Provider

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 3 项。「本次未返回」只做提示，不自动停用；复制 Provider 不沿用 props.index，local-codex 不提供复制。

**Silk 来源**：/tmp/silk-research/src/views/ProvidersView.vue:340-367 fetchModels：:361 用拉取结果整体替换模型列表，未返回的模型直接丢掉；:362 把新出现的模型设为选中。:384-405 的全选、反选、删除所选只作用于搜索过滤后的列表。Silk 没有「复制渠道」（rg duplicate/复制 只命中复制 Key 和地址）。

**HEAD 现状（4670350 时）**：~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue:152-169 mergeDiscoveredModels 会保留手工添加和本次缺失的模型（:166-167），比 Silk 安全；新发现的模型默认不启用（:164），但界面不标出哪些是新发现、哪些本次没返回。只能逐个 toggleModel（:205-208）。duplicateProviderAt 已经实现（~/codes/vibeone/frontend/src/state/appState.js:1756-1790），但没有任何 .vue 调用它，而且它会立即落盘一份同 Key 的副本。Go 侧有三条既有校验：不允许第二个 local-codex Provider（~/codes/vibeone/internal/backend/server/config/types_provider.go:102-105）；(url, modelID, apiKey, displayName, endpoint) 组合重复会被拒（types_modeladapter.go:122-125）；启用中的档位覆写指向已停用模型会被拒（types_client_binding.go:142-158）。

**设计**：

1）差异标记只存在草稿里。handleDiscoverModels 成功且列表非空时，在 merge 前后计算 discoveryDiff = {added, missing} 两个 Set，只放在抽屉组件内，resetDraft 时清空，不写进模型对象（normalizeProviderModel 的白名单本来也会丢掉它）。ProviderModelRow 加一个可选 prop mark（new 或 missing）显示小标签，搜索框旁加筛选「全部 / 新发现 / 本次未返回」。「本次未返回」只做提示，不自动停用，也不删除；Silk :361 那种整体替换明确不抄。2）批量启停：「启用当前列表」「停用当前列表」只作用于 visibleModels（含筛选结果）。停用前用 appState.clients 算出被启用档位覆写引用的模型，列出来并要求确认（Go 保存时本来也会拒，这里只是提前说清楚）。启用数超过 30 时提示 Cursor 模型列表会变长。3）复制 Provider：Models.vue 渠道卡展开后，在「编辑」旁加「复制」（~/codes/vibeone/frontend/src/views/Models.vue:445-458 附近），local-codex 渠道不显示。点击后以新模式 cloneFrom=index 打开 ProviderDrawer：草稿是源 Provider 的深拷贝，清空 Provider id、每个模型的 id 和 apiKey（占位写「填写新的 Key」），显示名和模型名按现有 buildNextName 规则（appState.js:1859-1871）加后缀，避免撞上 identity 键。保存走 saveProviderAt(-1, draft) 追加；保存前用 validateProviders([...其余 Provider, draft]) 做跨 Provider 校验，给出可读错误。不调用、也不修改 duplicateProviderAt，所以不会落盘同 Key 副本。

**默认行为**：

additive_ui

**用户可见变化**：

刷新模型列表后能看到「新」「本次未返回」标签和对应筛选；抽屉里多两个批量按钮；渠道卡多一个「复制」入口，复制后在抽屉里填入新 Key 再保存。已保存的配置不受影响。

**涉及文件**：

~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue；~/codes/vibeone/frontend/src/components/providers/ProviderModelRow.vue；~/codes/vibeone/frontend/src/views/Models.vue；~/codes/vibeone/frontend/src/state/appState.js（导出 buildProviderCloneDraft，复用 buildNextName）；新增 ~/codes/vibeone/frontend/src/state/providerDraft.js（diff、批量与复制的纯函数，便于测试）；新增 ~/codes/vibeone/frontend/tests/providerDraft.test.mjs；~/codes/vibeone/frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json

**回归风险**：

(1) modelEditorLocalAccount.test.mjs:44-83 对 ProviderDrawer.vue 源码做正则断言，重排模板可能打断锚点。(2) 批量停用全部后，validateProviders 会报「至少需要启用一个模型」（appState.js:656），这是预期行为。(3) 被档位覆写引用的模型停用后，Go 会拒绝保存，需要在 UI 上提前提示。(4) 复制模式不能沿用 props.index，否则 saveProviderAt 按 index 定位会覆盖源 Provider（appState.js:1705-1716）。(5) 复制 local-codex 会被 Go 拒绝，所以入口要隐藏。(6) 同 Key 复制且沿用原名会撞渠道唯一性，所以要按 buildNextName 改名。(7) 保存即生效：复制出的已启用模型会立刻出现在 Cursor 模型列表里。

**防回归测试**：

必须保持绿：modelEditorLocalAccount.test.mjs 全部、clientBindings.test.mjs、tierMapping.test.mjs、config 包的 clients_test.go 与 clients_resolve_test.go、TestNormalizeConfigMigratesLegacyAdaptersAndPreservesChannels。新增：discoveryDiff 纯函数测试（拉取失败或返回空列表时不打标）；钉子测试：mergeDiscoveredModels 之后，本次未返回的模型启用状态和参数都不变；批量操作只作用于筛选结果；能识别出被档位引用的模型；buildProviderCloneDraft 清空 id、模型 id 和 apiKey，名称加后缀，对 local-codex 返回 null；静态断言 Models.vue 的复制入口对 local-codex 隐藏。变异检验：把 merge 改成 Silk 式整体替换，钉子测试必须变红。

**兼容与回退**：

纯前端改动，不涉及 schema。回退删掉 UI 即可；复制出来的就是普通 Provider，不受回退影响。

**估工**：

1.5–2 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [unfounded] 无：复制 Provider 时设计已清空 id，并以 -1 追加。saveProviderAt 先按 id 定位、再按 index 定位，只要不沿用 props.index，就不会覆盖源 Provider。预设只做追加。
  - 修正：按设计实施，与 C18、C21、C20 串行修改 ProviderDrawer.vue。


### C21 能力解析值与来源展示（留空的上下文窗口和最大输出显示实际生效值，以及值从哪来）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 4 项。文案注明生效值只对 Cursor 路径成立。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/model_catalog.rs:1-5（目录只补空值）、:16-37（条目字段）、:55-70（缺文件就当空目录）、:101-128（重载失败保留旧缓存）。/tmp/silk-research/src-tauri/src/application/model_mapping_service.rs:34-82 的 merge：DB 有值优先，空值从目录补。Silk 同样不返回「值来自哪里」。种子 /tmp/silk-research/src-tauri/resources/model-catalog.json 只有 8 条，首次运行复制后就不再更新（/tmp/silk-research/src-tauri/src/lib.rs:233-250）。

**HEAD 现状（4670350 时）**：合并规则已经等价，而且更完整。~/codes/vibeone/internal/backend/server/config/types_provider.go:236-247 在投影时回填；modelcaps 按「精确 → 族前缀 → 未知」三级查找（~/codes/vibeone/internal/modelcaps/capabilities.go:5-7、:113-160）；运行时还有第三层默认值 200K / 65,536（~/codes/vibeone/internal/runtime/local_runtime.go:27-30、:459-480）。但界面看不到实际生效的值：ProviderModelRow.vue:150-166 的输入框占位只写「默认」；Models.vue:171-177 显示「上下文 默认」，因为前端的 flatten 不经过 modelcaps。modelcaps 也没有来源字段，rg Source 零命中。

**设计**：

1）modelcaps 新增 Explain(providerType, modelID)，返回 Resolution{Capability; Source: exact|family|unknown; MatchedKey}。Lookup 改为调用 Explain 再取 Capability，保证只有一套解析（common-mistakes「同一概念只能有一套解析」），而且返回值和改动前逐字节一致。2）新增 Wails 方法 ProxyService.ResolveModelCapabilities。入参是 []{Type, ModelID, ContextWindowTokens, MaxTokens}；返回 []{EffectiveContextWindow, EffectiveMaxOutput, ContextSource, MaxOutputSource, MatchedKey, Context1MCapable}，来源四选一：user / exact / family / runtime_default。运行时默认值从 internal/runtime 导出，client 里不再写第二份。整个方法是纯函数，不做 IO，也不写配置。3）前端：ProviderDrawer 打开时和模型列表变化时（防抖）批量调一次。ProviderModelRow 的占位按来源显示，例如「自动 · 200K（官方表）」「自动 · 400K（按 gpt-5 族推断）」「自动 · 200K（未收录，用默认值）」。Models.vue 的 modelParamsText 同步改。

**默认行为**：

additive_ui

**用户可见变化**：

模型调参里的「上下文窗口 / 最大输出」留空时，会显示自动取到的数值和来源；模型页的「上下文 默认」改成具体数值。请求行为不变。

**涉及文件**：

~/codes/vibeone/internal/modelcaps/capabilities.go；~/codes/vibeone/internal/modelcaps/capabilities_test.go；~/codes/vibeone/internal/runtime/local_runtime.go（导出默认值）；新增 ~/codes/vibeone/internal/client/model_capabilities.go 与对应 _test.go；~/codes/vibeone/frontend/src/services/clientApi.js；~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue；~/codes/vibeone/frontend/src/components/providers/ProviderModelRow.vue；~/codes/vibeone/frontend/src/views/Models.vue；i18n 三个 locale

**回归风险**：

(1) 如果 Lookup 重构改变了返回值，所有字段留空的用户都会受影响：max_tokens、1M beta 头、prompt cache 能力判断都会变（~/codes/vibeone/internal/promptcache/policy.go:69、~/codes/vibeone/internal/backend/agent/model/anthropic.go:1770、types_provider.go:238-239）。用全表黄金测试钉住重构前后 Lookup 完全相等。(2) 前端显示值必须和 Go 实际投影的值一致：只用同一个 Go 函数计算，不在 JS 里复制能力表。(3) 新方法挂在 ProxyService 上，需重新生成 Wails 绑定；不要碰 UsageService 的 19 个方法钉子（~/codes/vibeone/internal/bridge/usage_test.go:127）。(4) 新文案要补 i18n。

**防回归测试**：

必须保持绿：TestLookupExactAnthropicModel、TestLookupExactOpenAIModel、TestLookupGPT56AndNewerSupportsExplicitPromptCache、TestLookupFallsBackToLongestPrefix、TestLookupUnknownProviderOrModelReturnsZero、TestResolveTokensPrefersConfiguredValue、TestAnthropicBetaHeaders、TestAcceptsDisabledThinking、TestProviderProjectionPreservesPromptCacheOverridesWithoutChangingChannelID、promptcache/policy_test.go、bridge/usage_test.go、usageBinding.test.mjs。新增：TestExplainMatchesLookupForAllTableKeys（遍历 exact 表、prefix 表和若干未知 ID，断言 Explain 的 Capability 与旧 Lookup 相等）、TestExplainReportsSource、TestResolveModelCapabilitiesLayering（优先级 user > exact > family > runtime_default）、TestResolveModelCapabilitiesUsesRuntimeDefaults。变异检验：改 runtime 默认常量，视图结果必须跟着变。

**兼容与回退**：

没有持久化，也没有 schema 变更。回退就是删掉 RPC 和界面。

**估工**：

1–1.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 界面显示值与真实请求不一致：界面说「实际生效值」，但这只对 Cursor 路径成立。relay 用的是原始 ProviderModelConfig，AnthropicMaxTokens 为 0 时根本不封顶；modelcaps 回填只发生在 EffectiveModelAdapters 投影里。
  - 修正：文案标注「Cursor 路径」，或者让 RPC 按路径分别返回生效值；保留全表黄金测试。


### C18 OpenAI 端点形态「自动」（配置时判定，不持久化成新枚举）+ 首测 404/405 后降级到 chat + 双 /v1 规范化补齐透传路径

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 5 项。范围收窄：①测速失败 404/405 时显示「改用 /v1/chat/completions 并重测」按钮（ModelAdapterTestResult 加 httpStatus omitempty）；②透传路径的 /v1/v1 规范化（Claude 复用 anthropicEndpointURL 的版本判定、Codex 复用 OpenAIEndpointURL 规则）；③不做保存时自动探测（会新增计费出站请求，改变现有行为）。不新增 openAIEndpoint 枚举值。

**Silk 来源**：/tmp/silk-research/src-tauri/src/protocol/adapters.rs:135-165：v1.2.1 新增 build_url，去掉双 /v1 前缀；:40-70 的协议路径写死以 v1/ 开头。/tmp/silk-research/src-tauri/src/application/provider_service.rs:26-35 的 normalize_api_base_url 只认 /v1。/tmp/silk-research/src/views/ProvidersView.vue:325-328 保存前剥掉 /v1。/tmp/silk-research/src-tauri/src/application/model_fetcher.rs:17-24、:145-152 会解析 supported_endpoint_types，但前端只在 src/api/types.ts:79 声明了它，没有任何地方使用。/tmp/silk-research/src-tauri/src/gateway/middleware/resolve_route.rs:13-21、:404-422 的出站协议就是 protocols 列表里的第一个，没有 404 降级。所以「auto 三态 + 首测 404 降级」不是 Silk 的功能，而是 PM 红队的方案（~/codes/vibeone/docs/research/2026-09-16-pm-prioritization.md:92）。

**HEAD 现状（4670350 时）**：URL 规范化已经比 Silk 完备：~/codes/vibeone/internal/backend/agent/model/openai.go:301-332 的 OpenAIEndpointURL 能识别任意 /vN 版本段并去重，也接受直接填完整端点；anthropic.go:155-181 同理；provider_models.go:271-304 的发现 URL 也一样。仍有缺口的是端点形态的默认值：appState.js:301 和 :465 默认 /v1/responses；ProviderDrawer.vue:135 切换类型时也用 responses 兜底；providerPresets.js 里没有端点字段；~/codes/vibeone/internal/modelchannel/identity.go:45-59 只认三个值，空值归一成 responses；types_provider.go:194-195 遇到未知值直接报错。openAIEndpoint 是渠道 ID 的输入之一（identity.go:83-95、types_modeladapter.go:122）。relay 非补全路径是直接字符串拼接（~/codes/vibeone/internal/backend/relay/claude.go:113、codex.go:132），base 以 /v1 结尾时会拼出 /v1/v1/...（静态推断，例如 aihubmix-anthropic 预设的 https://aihubmix.com/v1）。OpenAIEndpointURL 没有表驱动测试，全仓只有 prompt_cache_test.go:545 一处调用。

**设计**：

0）不新增 openAIEndpoint 枚举值。按兼容契约，旧版读到未知值会在 types_provider.go:194 报错，再由 store.go 的 recoverCorruptLocked 把整份配置重置。所以「自动」是配置时做的一次判定，不作为状态写进配置。1）阶段一，只改失败分支：ModelAdapterTestResult 新增 HTTPStatus int（json:"httpStatus,omitempty"），在 buildErroredModelAdapterTestResult（model_adapter_benchmark.go:432-445）里用现成的 extractLabeledToken(message, "status=") 填。Models.vue 的失败行满足四个条件时显示「改用 /v1/chat/completions 并重测」：type=openai、端点是 /v1/responses、httpStatus 为 404 或 405、不是 local-codex。只有用户点击才改：saveProviderAt 改掉该模型的端点后再测一次。按钮旁如实提示：渠道标识会变化，旧会话里引用旧标识的请求会降级到最近一次使用的渠道，没有记录时会落到第一个渠道（~/codes/vibeone/internal/runtime/local_runtime.go:430-441），建议在 Cursor 里重新选一次这个模型。2）阶段二，只作用于新草稿。新增 ~/codes/vibeone/internal/client/provider_endpoint_probe.go，提供 ProxyService.ProbeOpenAIEndpoint。流程：先按 OpenAIEndpointURL(base, /v1/responses) 发一次最小的非流请求（max_output_tokens 16）；只有返回 404 或 405 时，才对 /v1/chat/completions 发一次最小请求。chat 返回 2xx、400 或 422 都说明端点存在，判定为 chat。其他情况一律 Decided=false、什么都不改：401、403、429、5xx、网络错误，或两边都 404。实现复用 netproxy.NewHTTPClient、ApplyCustomHeaders 和 redactProviderDiscoverySecrets；跳过 local-codex（types_provider.go:129-135 已强制它用 responses）和 /custom。ProviderDrawer 维护一个草稿内集合 autoEndpointModelIDs，只收本次抽屉里新加、且用户没碰过端点下拉的 openai 模型。保存前集合非空就探测一次，超时 8 秒；探测失败就按原来的默认值 responses 保存。结果用一行提示展示，可以撤销。已保存的模型永远不会被自动改。3）可选的预判来源：ProviderModelOption 加 SupportedEndpointTypes []string（omitempty），providerModelListResponse 解析同名字段。有值时直接用它给新模型预选端点，省掉探测；new-api 的取值集合要先查它的源码核实。4）URL：抽一个 ProviderPassthroughURL(base, rest)，规则是 base 末段为 /vN 且 rest 以 /vN/ 开头时，去掉 rest 里的版本段，和 OpenAIEndpointURL 规则 2 同口径；给 claude.go:113 和 codex.go:132 用。再为三套 URL 规则补「脏 base_url 样本表」表驱动测试（借 Silk adapters.rs 测试的写法）。这一子项和 relay 域改的是同一批文件，要协调。

**默认行为**：

behavior_change

**用户可见变化**：

已保存的模型不受影响。新加的 OpenAI 兼容模型，如果渠道不支持 /v1/responses，保存时会自动选 /v1/chat/completions，并给出一行可撤销的提示；保存新模型时会多 1–2 次极小的探测请求。测速失败且状态码是 404/405 时，多一个「改用 Chat Completions」按钮。以 /v1 结尾的渠道走透传的非补全路径时，不再拼出 /v1/v1。

**涉及文件**：

新增 ~/codes/vibeone/internal/client/provider_endpoint_probe.go 与对应 _test.go；~/codes/vibeone/internal/client/model_adapter_benchmark.go（HTTPStatus 字段）；~/codes/vibeone/internal/client/provider_models.go（可选的 supportedEndpointTypes）；~/codes/vibeone/internal/backend/agent/model/openai.go（ProviderPassthroughURL）；~/codes/vibeone/internal/backend/relay/claude.go；~/codes/vibeone/internal/backend/relay/codex.go；~/codes/vibeone/frontend/src/components/providers/ProviderDrawer.vue；~/codes/vibeone/frontend/src/components/providers/ProviderModelRow.vue（「自动」徽标）；~/codes/vibeone/frontend/src/views/Models.vue；~/codes/vibeone/frontend/src/state/appState.js（normalizeModelAdapterTestResult 收 httpStatus）；~/codes/vibeone/frontend/src/services/clientApi.js；~/codes/vibeone/frontend/src/components/guide/NetworkList.vue 与 ~/codes/vibeone/README.md:28 的「你配置的渠道」一行补上「保存新模型时检测端点」；i18n 三个 locale

**回归风险**：

(1) 如果把「auto」写进配置，旧版读到会整份重置；设计已规避，但要加钉子测试证明没有新增枚举值。(2) 改已保存模型的端点会让渠道 ID 漂移（identity.go:83-95）；只在用户主动点击时发生，并如实提示。(3) 选了 chat 后，Codex 经 relay 走 responses→chat 转换；转换遇到 web_search 等非 function 工具会直接报错，整轮失败（~/codes/vibeone/internal/backend/relay/openai_convert_request.go:253-266，PM #5.4 未修）。这不比 404 更差，但最好先修 #5.4，或在提示里写明。(4) 探测误判：OpenAI 对未知模型在两个端点都回 404，这时判不出来，保持默认 responses；只有 responses 是 404/405 且 chat 不是 404 时才切换。(5) 探测可能拖慢保存：上限 8 秒，失败直接放行。(6) 透传 URL 去重要用样本表钉住现有正确用例不变，例如 api.anthropic.com 没有版本段时仍是 base + /v1/...。(7) 新文案漏译会让 i18nLocales.test.mjs 失败。(8) 新增出站场景必须同时改 NetworkList.vue 和 README（common-mistakes「联网清单是单一真源」）。

**防回归测试**：

必须保持绿：TestProviderModelsEndpoint、TestDiscoverProviderModelsEndToEnd、TestDiscoverProviderModelsFallsBackForClaudeRelayOpenAIRoute、TestDiscoverProviderModelsDoesNotFallbackFromExplicitModelsURL、TestAnthropicEndpointURL、TestErrorSummaryExposesUpstreamDiagnostics、TestRequestHashTracksRequestShapingFields、TestNormalizeConfigMigratesLegacyAdaptersAndPreservesChannels、modelchannel/identity_test.go、go test ./internal/backend/relay/、modelEditorLocalAccount.test.mjs（「Provider 类型切换清除不适用的缓存与额外参数草稿」用正则锁定了 ProviderDrawer.vue 那段代码）、providerPresets.test.mjs、i18nLocales.test.mjs。新增：TestProbeOpenAIEndpointSwitchesOnlyOn404Or405，用 httptest 覆盖五种情况：responses 404 + chat 200 → chat；responses 401 → 不判；两边 404 → 不判；responses 200 → responses；chat 400 → chat。另加 TestProbeSkipsLocalCodexAndCustom、TestProbeRedactsKeyInErrors、TestOpenAIEndpointURLDirtyBaseTable（样本覆盖 /v1、/v1/、/v4、/api/v3、完整端点、大小写）、TestProviderPassthroughURLDedupesVersion、TestTestResultCarriesHTTPStatus。钉子测试：TestNormalizeRejectsUnknownOpenAIEndpoint；前端断言 buildConfigPayload 产出的 openAIEndpoint 只会是三个合法值之一。变异检验：把切换条件改成「任意非 2xx」，401 用例必须变红。真机 smoke：DeepSeek、智谱、Kimi 各建一个 OpenAI 兼容渠道，保存后检查端点选择，再让 Cursor 和 Codex 各发一条请求。

**兼容与回退**：

零 schema 变更、无迁移。回退就是删掉前端的「自动」集合和按钮；已保存的端点值都是旧版能读的三个值之一。新增的 DTO 字段都带 omitempty，旧前端会直接忽略。

**估工**：

阶段一 0.5–1 人日；阶段二约 1.5 人日；透传 URL 子项约 0.5 人日（需和 relay 域协调）。合计 2.5–3 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 渠道 URL 拼接；联网清单：透传 URL 去重如果对 Claude 和 Codex 用同一个 helper，Claude 侧会与 anthropicEndpointURL 的版本判定不同源。保存时的探测是新增的计费出站请求。HTTPStatus 字段之后会被 C20 落盘。改用 chat 端点后，Codex 会走转换路径，必须先有 C10。
  - 修正：Claude 的透传规则复用 anthropicEndpointURL 的版本判定，Codex 复用 OpenAIEndpointURL 规则 2，各自补一张样本表测试。探测项同步更新 NetworkList.vue 与 README。按 C10 → C18 → C20 的顺序实施。


### C20 测速结果持久化与过期标记、批量测速费用预警；工具往返探测（后置）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track M 第 6 项。测速结果持久化到 ~/.vibeone/data/model-tests.json（只存终态与元数据，不存原始响应，error 文本脱敏 apiKey 且跳过空 key），过期标记，批量测速达阈值时确认费用。测试一律注入路径并挂 testhome.Main。

**Silk 来源**：/tmp/silk-research/src-tauri/src/application/provider_service.rs:218-285：测试就是 GET {base}/v1/models，结果把 health_status 和 last_health_check_at 写进 DB（:269-276）。/tmp/silk-research/src-tauri/src/persistence/provider_repo.rs:130 是 update_health_status。前端只显示「正常 / 异常」（/tmp/silk-research/src/views/ProvidersView.vue:331-334），不显示检测时间，所以没有过期的概念。

**HEAD 现状（4670350 时）**：测速本身比 Silk 强：~/codes/vibeone/internal/client/model_adapter_benchmark.go:162-215 发的是真实流式生成，测首字时间和 t/s；:531-605 生成失败摘要。缺口在持久化：结果只存在内存里（~/codes/vibeone/internal/client/service.go:111-113；model_adapter_benchmark.go:386-404），重启就没了。结构体已经有 TestedAt 字段（:58）。费用方面：Anthropic 测速默认思考强度 xhigh、max_tokens 65,536（:760-767、:771-780）；Models.vue:308-316 的「全部测试」并发 10，没有任何费用提示。

**设计**：

1）新增 ~/codes/vibeone/internal/client/model_test_store.go，数据写进 ~/.vibeone/data/model-tests.json（appdata 新增 ModelTestResultsFilePath()），格式为 {version:1, results:[...]}。只存终态（success、error），字段包括 adapterID、requestHash、status、tokensPerSecond、firstTextTokenMS、totalDurationMS、outputTokens、tokensEstimated、summaryText、error、testedAt、httpStatus。RawResponse 不落盘，因为它可能含上游错误体。error 落盘前按 redactProviderDiscoverySecrets 的口径替换掉该适配器的 APIKey。最多保留 300 条（按 testedAt 截断）；读入时丢掉超过 30 天的和状态为 running 的。2）ProxyService 加一个 modelTestStorePath 字段，测试时可注入。在首次调用 GetModelAdapterTestResults 或 TestModelAdapter 时用 sync.Once 懒加载；文件有上限，成本和历史量无关，符合 common-mistakes「app.Run 前不做 O(数据) 工作」。storeAndEmit 在锁外写盘，用独立的 persistMu，写临时文件再 rename，权限 0600，同 ~/codes/vibeone/internal/license/store.go:50-68；不调用 Sync，避开 F_FULLFSYNC。文件损坏或 version 未知就忽略，下次写入时覆盖，绝不阻断启动。3）前端：Models.vue 成功行显示「测于 N 分钟 / N 天前」，超过 7 天（用常量）显示灰色「结果较旧」。匹配仍然按 requestHash，配置改动后自然回到「待检测」。4）费用预警：「全部测试」和单渠道测试在模型数达到 10 个时弹出确认，说明会对每个模型发一次真实生成请求、按渠道计费、开了思考的模型还会产生思考 token。新增 localStorage 键 vibeone.modelTestCostNotice 记录「不再提示」，读写用 try/catch 守卫。5）后置的工具往返探测（需用户主动开启）：单模型提供「检测工具调用」按钮，StreamRequest.Tools 里放一个无副作用的函数，看到 ModelEventKindToolCallDelta 或 PartialToolCall（~/codes/vibeone/internal/backend/agent/model/types.go:172-174）就算通过。它不进默认测速，也不进批量测速。

**默认行为**：

additive_ui

**用户可见变化**：

重启后模型页仍显示上次的测速结果和测试时间，较旧的结果显示为灰色。批量测速达到 10 个模型时多一次确认。失败详情（原始响应）重启后不再保留，需要重测才能看到。~/.vibeone/data 下多一个 model-tests.json。

**涉及文件**：

新增 ~/codes/vibeone/internal/client/model_test_store.go 与对应 _test.go；~/codes/vibeone/internal/client/model_adapter_benchmark.go；~/codes/vibeone/internal/client/service.go；~/codes/vibeone/internal/appdata/paths.go；~/codes/vibeone/frontend/src/views/Models.vue；~/codes/vibeone/frontend/src/state/appState.js（normalizeModelAdapterTestResult 收新字段）；i18n 三个 locale。后置项：新增 ~/codes/vibeone/internal/client/model_adapter_tool_probe.go

**回归风险**：

(1) 不先修 C20-0，持久化不会有任何可见效果。(2) 新路径必须经过 appdata 的测试 HOME 守卫；internal/client 已有 testhome.Main（main_test.go）。并行测试会共用同一个文件，所以测试一律用注入路径。(3) 隐私：文件里只有 FNV 哈希和渠道 ID 哈希，没有明文 Key；Windows 上根目录权限收紧是空操作（~/codes/vibeone/internal/appdata/root_permissions_windows.go:7），风险与 config.yaml 同级。(4) 旧的成功结果可能误导用户，用测试时间和灰显缓解。(5) 锁内写盘会拖慢并发 10 的批量测速，所以写盘放在锁外并合并。(6) 事件 model-adapter-test:updated 的载荷形状保持不变；只新增字段，绑定重新生成即可。

**防回归测试**：

必须保持绿：model_adapter_benchmark_test.go 全部、TestErrorSummaryExposesUpstreamDiagnostics、TestErrorSummaryFallsBackWhenUndiagnosable、modelEditorLocalAccount.test.mjs 中测试视图相关的 4 条、go test ./internal/appdata/ ./internal/testhome/（静态守卫）。新增：TestModelTestStoreRoundTripDropsRunningAndRawResponse、TestModelTestStoreIgnoresCorruptAndUnknownVersion、TestModelTestStoreCapsEntries、TestModelTestStoreRedactsAPIKey、TestModelTestStoreFileMode0600（仅 unix）、TestGetResultsLoadsPersistedOnce；前端加过期阈值和「测于」文案的纯函数测试。变异检验：删掉清空 RawResponse 的那一行，测试必须变红。真机：测速 → 退出 → 重开，结果仍在且时间正确。

**兼容与回退**：

数据放在独立文件，不进 config.yaml。删掉这个文件就回到旧行为。version 字段给以后的格式变更留了口子，遇到未知版本直接忽略。

**估工**：

1.5–2 人日（工具往返探测另计约 1.5 人日）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [unfounded] 无（这是修复）：已确认是 HEAD 回归：44d5539 给 JS 侧加了 promptCacheMode 和 anthropicImagePlacement 两段，Go 侧没加，两端哈希必然不同。modelTestViews 优先按 adapter.id 匹配，掩盖了一部分问题，但 isStale 判定会永远为真。方案 A 只改前端，没有持久化影响。
  - 修正：按方案 A 实施，并加跨语言黄金值测试。

- [needs_guard] 测速结果展示：持久化后，前端仍然优先按 adapter.id 匹配结果，配置改动后的旧结果在重启后依然会显示。如果 C20-0 没先落地，所有结果都会显示为过期。
  - 修正：必须排在 C20-0 与 C18 阶段一之后；补「hash 不一致时显示为过期」的前端测试；落盘前做脱敏时跳过空 apiKey。


## Track D：桌面

### C25 更新检查/下载/安装分离、失败原因分类、更新清单独立签名

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track D 第 1 项。只做阶段 A：检查/下载/安装分离（发现新版先确认再下载）、失败原因分类、更新弹窗不再只在 /relay 渲染但不得叠在激活页上。阶段 B（清单签名）不做。

**Silk 来源**：- 检查与安装分工：/tmp/silk-research/src-tauri/src/application/update_service.rs:1-10。检查只读 GitHub Releases 元数据，安装交给 tauri-plugin-updater。:120-178 check；:181-219 build_update_info 忽略草稿/预发布，并挑选平台资产。
- 失败分类很弱：:250-258 github_error_hint 只区分「匿名限额」与「空 body」。
- 不用插件 check 的原因：/tmp/silk-research/src/utils/updater.ts:1-17，发布缺 latest.json 时 404 会被误判为检查失败。:100-160 静默安装失败时降级为浏览器下载。
- 独立签名：靠 /tmp/silk-research/src-tauri/tauri.conf.json:26-31 的 minisign pubkey。
- 不可借：/tmp/silk-research/src/views/AboutView.vue:245-253 进入关于页就自动静默检查，违反 VibeOne「只许手动」。

**HEAD 现状（4670350 时）**：已比 Silk 分得清的部分：
- Start 只发 idle 并读上一轮回执（~/codes/vibeone/internal/updater/manager.go:92-97）。
- 检查只经 CheckNow(manual)（internal/bridge/window.go:59-68、internal/app/runner_tray.go:64-66）。
- 安装需确认（manager.go:179 起）。
- 必须有 sha256（manager.go:31-32、download.go:59-60,74-76,100-103），有停滞守卫，有安装回执（update_result.go:52-67）。

缺口：
1) 发现新版即下载（manager.go:160-177）。
2) 错误是原始英文串，emitError 直接透传：download.go:37「update manifest request failed」、:101「checksum mismatch」、errNoSupportedAsset。前端只本地化「已是最新」（frontend/src/state/appState.js:1531-1539）。
3) 清单与安装包同源，没有独立签名（download.go:22）。
4) 新发现的界面 bug：结果弹窗只在中继页显示，设置页点了看不到结论。
   - 弹窗在 frontend/src/App.vue:19-30，受 v-if="isMainWindow" 控制，而 isMainWindow = route.path==="/relay"（App.vue:56）。
   - 这是 2d0388b 把首页从 "/" 改为 "/relay" 后遗留的。
   - 检查按钮却在 frontend/src/views/Settings.vue:97-105,206。
   - 独立子窗口 OpenModelConfigWindow 等在前端零调用。

**设计**：

阶段 A（约 1 人日，先做）：
1) 弹窗位置：App.vue 不再按路由 /relay 判定，改为「主窗口」判定。可给子窗口 URL 加 window=secondary 标记，或用窗口名。弹窗在任意路由都可见。
2) 错误码：internal/updater 新增 error_codes.go，用 sentinel error + errors.Is 定出闭集 errorCode：
   - manifest_unreachable、manifest_not_found、manifest_invalid
   - no_platform_asset、checksum_missing、checksum_mismatch
   - download_stalled、download_failed、disk_write_failed
   - install_spawn_failed、previous_install_failed
   作为 StatePayload/ErrorPayload 的可选字段（omitempty）；原始串仍放在 error 字段作详情。
3) 前端映射：按 code 映射成中文，并补 en/ja/ru 译文。404 写成「找不到发布信息（仓库未公开或还没有发布）」，不冒充「已是最新」。
4) 只许手动：不新增任何启动检查、进入页面检查或轮询。

阶段 B（later）：
1) update.json 用 ed25519 独立签名，复用 pricing 已验证的信封与 current/next 双钥（~/codes/vibeone/internal/usage/pricing/trust.go:12-60），以及 scripts/release-usage-catalog 的离线签名流程。
2) scripts/release 生成 update.json.sig；客户端在解析清单前验签。
3) 从版本 N 起失败关闭；N-1 起所有发布都必须带签名。旧客户端会忽略多出的资产。
4) 私钥离线保存，不进 GitHub secrets。

不做：「检查后先不下载」可作可选小改。下载由用户手动触发，安装仍需确认，所以不列为必做。

**默认行为**：

transparent_fix

**用户可见变化**：

阶段 A：
- 在设置页点「检查更新」后，立刻看到「已是最新 / 下载完成可安装 / 失败」弹窗。
- 失败原因可读，并附原始详情。
- 启动时上一轮更新失败的回执弹窗，不再只在中继页出现。

阶段 B：正常情况无感。发布漏签时，N 版及以上会提示「更新清单签名校验失败」。

**涉及文件**：

阶段 A：
- 前端：~/codes/vibeone/frontend/src/App.vue、frontend/src/state/appState.js（读取 errorCode）、frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json
- Go：~/codes/vibeone/internal/updater/events.go、emit.go、manager.go、download.go、install.go；新增 internal/updater/error_codes.go 与 error_codes_test.go

阶段 B：
- 新增 internal/updater/manifest_signature.go
- 修改 download.go、~/codes/vibeone/scripts/release/main.go、~/codes/vibeone/Taskfile.yml（release:manifest 与上传清单）

**回归风险**：

1) 激活页弹窗：放开路由限制后，在 /activate 也可能弹出（托盘点检查更新时），需目测不挡激活输入。
2) 不要直接删掉主窗口判定：子窗口一旦启用会出现重复弹窗。
3) 启动回执弹窗：reportPreviousUpdate 在 ApplicationStarted 就发 prompt（update_result.go:66），放开后会在落地路由立即弹出，这是修正。
4) 前端容错：handleUpdate* 必须容忍旧 payload 没有 errorCode。
5) 现有钉子：sentinel 包装不得破坏 TestManifestWithoutChecksumIsRejected 对 errAssetChecksumMissing 的判定。
6) 阶段 B 是失败关闭的：发布漏签等于所有 N 版以上用户无法更新，release 脚本必须自检签名。
7) 产品原则：绝不能引入自动检查（CLAUDE.md、manager.go:92-93 注释）。

**防回归测试**：

必须保持绿（internal/updater）：
- TestDownloadSurvivesSlowLinkAndFailsOnStall
- TestManifestWithoutChecksumIsRejected
- TestPreviousUpdateResultIsReadThenCleared
- installer_scripts_test.go 7 条、installer_report_test.go 3 条、usage_update_test.go 4 条、packaging_test.go 2 条

需要新增：
1) TestStartNeverFetchesManifest：httptest 请求计数为 0，补上「只许手动」缺失的钉子。
2) 每个 errorCode 一条映射测试：404→manifest_not_found、停滞→download_stalled、摘要不符→checksum_mismatch。
3) 前端：主窗口判定纯函数在 /settings、/usage、/relay 下都返回 true。
4) 阶段 B：缺签名、错钥、篡改清单三种都拒绝，另测双钥轮换。
5) 变异检验。

真机 smoke：在设置页分别触发三种结果，各见一次弹窗。

**兼容与回退**：

- 阶段 A：都是可选字段加前端渲染位置，回退只需还原 App.vue 与 emit。
- 阶段 B：发布 N 版后不能撤回签名要求，否则 N 版用户永远无法更新。密钥丢失只能靠 next 钥轮换，必须先演练。

**估工**：

阶段 A 0.75–1 人日；阶段 B 2–3 人日，另需离线密钥与发布演练

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 激活页交互（A 阶段）；签名信任边界（B 阶段）：A 阶段：去掉 /relay 判定后，更新弹窗会叠在激活页上。B 阶段：价目表签名的载荷不含用途域，如果 update.json 复用同一把钥匙，两类签名产物无法区分。
  - 修正：A 阶段目测激活页，必要时延后弹窗。B 阶段使用独立的 key id 与钥匙对，或在签名载荷里加 purpose 字段。


### C27 前端渲染错误边界 + 前端错误写 app.log

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track D 第 2 项。吸收红队 blocking：ErrorBoundary 的 key 用 route.path（或不用 key、watch route.path 重置），query 变化不得重挂载；上报 catch 一切异常、防重入、失败不重试；新 bridge 方法限长限频写 logger.Errorf。

**Silk 来源**：错误边界仍在，没有被删除：
- 全局 handler：/tmp/silk-research/src/main.ts:10-14 app.config.errorHandler 只 console.error。
- 组件边界：/tmp/silk-research/src/AppContent.vue:146-155 onErrorCaptured 捕获后整页替换成「页面渲染出错」+ 重试（:253-263）。
- 缺陷：事件处理器出错也整页替换；切换路由不会复位。
- 不落盘：rg plugin-log / attachConsole 零命中。

输入说「Silk 错误组件已删除」，这是把两件事混了。v1.2.1（9ba6d0f）删除的是错误文案美化层 UserFriendlyError.vue、errorConverter.ts、user_friendly.rs。CHANGELOG Removed 段的理由是：它把上游 403「模型不在套餐内」改写成「API 密钥错误」，误导用户去改 Key。

**HEAD 现状（4670350 时）**：- 没有任何前端错误处理：~/codes/vibeone/frontend/src/main.js:36-43 createApp 后没有 errorHandler；rg onErrorCaptured / unhandledrejection 零命中；bootstrapAppState 的失败被直接吞掉（:41-43）。
- 日志拿不到：生产 WebView 的 console 用户拿不到，用户能回传的只有 app.log（common-mistakes「启动期失败只打固定文案」）。
- 隐私陷阱：frontend/src/services/clientApi.js:44-56 withApiLogging 会把 SaveUserConfig 的 payload（含全部 apiKey）和 LoadUserConfig 的结果打到 console。任何「把 console 转发到 app.log」的方案都会把 Key 写进日志。
- 其他约束：internal/logger 没有脱敏工具；app.log 上限 10000 行并会裁剪（internal/logger/logger.go:23-26）。

**设计**：

1) 捕获范围：main.js 注册 app.config.errorHandler、window 的 error 与 unhandledrejection。不 hook console。
2) 上报通道：新增 frontend/src/services/errorReport.js，上报 {kind, message, stack, info, route}，调用新的 WindowService.ReportFrontendError。
   - 挂在 WindowService，不动 UsageService 的 19 方法钉子。
3) Go 侧处理（新增 internal/bridge/frontend_error.go）：
   - 截断：message ≤500 字节，stack ≤2KB 或前 20 帧。
   - 脱敏：sk-*/sk-ant-*、Bearer、x-api-key、URL 查询里的 key=/token=、长 base64 串，一律替换为 [REDACTED]。
   - 限流：按内容 hash 60 秒去重，全局 ≤20 条/分钟。
   - 写入：logger.Errorf("[frontend] ...")。
   - 前端侧也做同样节流，防止 IPC 风暴。
4) 错误边界：新增 ErrorBoundary.vue，包住 frontend/src/layouts/MainLayout.vue:265 的 router-view，key=route.fullPath，切路由自动复位。
   - 只有 setup/render 错误才显示降级面板。生产环境 info 是 https://vuejs.org/error-reference/#runtime-0 或 -1（Vue 3.5 ErrorCodes：SETUP_FUNCTION=0、RENDER_FUNCTION=1）。
   - 事件处理器和 watcher 的错误只上报，不换页。
   - 边界内先上报，再 return false。
5) 降级面板：「这一页出错了」+「重试」+「打开日志目录」。用 Daybreak token，无圆角、无阴影，文案进 i18n，不向用户显示 stack。

**默认行为**：

transparent_fix

**用户可见变化**：

- 正常使用无变化。
- 页面渲染抛错时，显示「这一页出错了」面板，不再是空白或半截界面。
- app.log 多出带 [frontend] 前缀的错误行。

**涉及文件**：

- 前端入口与布局：~/codes/vibeone/frontend/src/main.js、frontend/src/layouts/MainLayout.vue
- 前端新增：frontend/src/components/ui/ErrorBoundary.vue、frontend/src/services/errorReport.js、frontend/tests/errorReport.test.mjs
- 前端修改：frontend/src/services/clientApi.js（导出调用）、frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json
- Go：~/codes/vibeone/internal/bridge/window.go；新增 internal/bridge/frontend_error.go 与 frontend_error_test.go

**回归风险**：

1) 日志泄露 Key：见现状，必须有脱敏测试并做变异检验。
2) 日志洪泛：前端错误刷屏会把 Go 侧关键日志挤出 10000 行窗口，必须限流。
3) 吞错：onErrorCaptured 返回 false 会阻断冒泡到 app.errorHandler，所以要在边界内先上报。
4) 打断编辑：事件处理错误如果也整页替换，会打断正在编辑的 Provider 抽屉；必须按 info 分级（Silk 的反例）。
5) 绑定生成：新增绑定方法后要 wails3 generate bindings -clean=true（bindings 不入库）。
6) 测试约定：新前端测试第一行要按顺序 import node:test、node:assert/strict、wailsSetup.mjs。
7) 初期噪音：unhandledrejection 上线后会暴露既有的未捕获 promise。限流后可接受，并作为后续清理清单。

**防回归测试**：

必须保持绿：
- 前端全部 29 个 *.test.mjs（npm test），含 i18nLocales.test.mjs、usageBinding.test.mjs（UsageService 仍为 19）
- Go：TestUsageServiceExportsExactlyNineteenMethods

需要新增：
1) Go 脱敏表驱动测试：覆盖 sk-ant-、Bearer、query key=、长 base64。
2) Go 截断、去重、限流测试。
3) 前端：render 错误显示面板；事件处理错误不换页；切路由复位；errorReport 节流。
4) 变异检验：去掉脱敏后，Key 样本断言必须变红。

真机 smoke：人为制造一次 render 错误，app.log 出现一行 [frontend]，且不含 Key。

**兼容与回退**：

纯新增，不涉及持久化；回退只需删除注册代码与新方法。

**估工**：

1–1.5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [blocking] 用量页总览/明细切换、指南页签切换等同一路由内的 query 导航：ErrorBoundary 以 key=route.fullPath 包住 router-view。UsageLocal 切换总览/明细、Guide 切换页签都靠 router.replace 改 query，代码注释明确依赖「路由复用同一组件，query 变化不重跑 setup」。按设计实施后，每次切换都会整页重新挂载：状态丢失，dashboard 重新查询，事件订阅重建。
  - 修正：key 改用 route.path（或匹配到的路由记录名），或者不用 key，改为 watch(route.path) 时重置错误态。新增测试：query 变化不触发重新挂载。

- [needs_guard] 前端稳定性与 app.log：在 ui-preview harness（无 Wails）、bindings 未生成或 WindowService 抛错时，上报调用本身会 reject，又触发一次 unhandledrejection，形成自激循环。
  - 修正：errorReport 内部 catch 所有异常，加重入保护，上报失败不重试；补对应测试。


### C12 上游手动代理（v1 全局，Provider 级后续）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track D 第 3 项。全局手动代理（mode: system|manual|direct，空值等于 system），默认 system，行为与现在逐字段一致；只在启动与保存时读盘；文案注明 Cursor 的 CONNECT 直通流量不经手动代理；同步 NetworkList.vue 与 README 联网清单。Provider 级代理不做。

**Silk 来源**：/tmp/silk-research/src-tauri/src/gateway/context.rs:28-29、:92-134（streaming_client_for：渠道 proxy_url 优先，回退全局 settings.proxy_url，按字符串缓存 reqwest Client）；models/gateway_settings.rs:67-70；application/provider_service.rs:48、:69、:96；middleware/dispatch_upstream.rs:31-35。
Silk 缺陷：
- context.rs:128 用 info 级别打印完整代理地址，可能含账号密码；
- Cargo.toml:55 的 reqwest 没有关闭默认特性，所谓「直连」客户端实际仍读环境变量与系统代理，与注释「网关不自动注入系统代理」不符（静态推断）；
- 配置变更要靠重启网关来刷新缓存。

**HEAD 现状（4670350 时）**：~/codes/vibeone/internal/netproxy/netproxy.go:160-193 是全局单一解析器：环境变量优先，其次系统代理。macOS PAC 只标记 pacIgnored、不解析（system_darwin.go:70-71），所以 PAC 用户实际是静默直连。
所有上游客户端都经过 netproxy：relay/host.go:55、agent/model/anthropic.go:151、openai.go:181、client/provider_models.go:109、updater/manager.go:84-85。回环地址永不走代理（netproxy.go:21）。
代理状态已经暴露到界面（client/lifecycle_state.go:34-50 → Relay.vue:134、CursorAccessCard.vue:45）。
配置里没有手动代理字段（config/types.go:43-55）。

**设计**：

v1 只做全局手动代理。

1) 存储不进 config.yaml。新文件 ~/.vibeone/data/network.json（0600，走 appdata 原子写），内容 {version:1, mode:"system"|"manual", url}。不进 config.yaml 的理由：
   - 不进入 NormalizeConfig / recoverCorruptLocked 链；
   - 不经 appState buildConfigPayload 往返——否则前端每次保存都会把字段抹掉，还会进 localStorage 缓存；
   - 旧版本完全无感。
2) netproxy 新增 SetManualProxy：
   - 在 buildProxySnapshot 最前面加 manual 来源，优先级 manual > env > system；
   - snapshot key 变化时沿用现有的 closeIdleProxyConnections；
   - alwaysNoProxyList 继续生效；
   - 校验：scheme 限 http/https/socks5/socks5h，必须有 host:port；拒绝 userinfo（v1 不支持账号密码，避免凭据进日志和界面）；拒绝指向本机 18080/18081/18082/18090（防环路）。
3) 启动时紧接 InstallDefaultTransport（runner.go:77）读这个小文件，成本是 O(1)。ProxyService 新增 GetNetworkProxySettings / SetNetworkProxySettings；不动 UsageService，避免两处方法数测试联动。
4) Status 增加 source=manual；Relay.vue / CursorAccessCard.vue 的代理提示多一档；设置页新增「网络」小节：跟随系统（默认）或手动，PAC 被忽略时提示可改用手动。
5) 作用范围如实写明：所有经 netproxy 的出站（模型渠道、模型发现与测速、授权、更新）。Cursor 自身经 MITM 直通的非白名单流量是否受影响需另核。NetworkList.vue 与 README 联网清单各加一句「设置了手动代理时，上述请求经由你填写的代理」。
6) Provider 级放后续：用 request context 携带覆盖值，ProxyForRequest 优先读 ctx（Transport 按代理 URL 分连接池）。Cursor 路径还需把字段投影进 ModelAdapterConfig，并同步 Manager 与 Store 两份已经漂移的 LegacyRuntimeSnapshot（config/manager.go:144-178 对比 legacy_runtime.go）。任何代理字段都不得计入 Provider ID 或渠道 hash。

**默认行为**：

opt_in_default_off

**用户可见变化**：

设置页多一个「网络/代理」小节，默认「跟随系统」，行为与现在完全相同。代理状态提示多一种「手动代理」来源。指南联网清单多一句说明。

**涉及文件**：

~/codes/vibeone/internal/netproxy/netproxy.go（buildProxySnapshot、Status）；新增 ~/codes/vibeone/internal/netproxy/manual.go 与测试；~/codes/vibeone/internal/appdata（network.json 路径 helper）；新增 ~/codes/vibeone/internal/client/network_settings.go；~/codes/vibeone/internal/client/lifecycle_state.go:34-50；~/codes/vibeone/internal/app/runner.go:77 附近；~/codes/vibeone/frontend/src/views/Settings.vue、services/clientApi.js、views/Relay.vue:134、components/cursor/CursorAccessCard.vue:45、state/appState.js:1157-1164（状态字段，不是配置字段）；frontend/src/components/guide/NetworkList.vue；README.md；i18n 的 en-US/ja-JP/ru-RU

**回归风险**：

①manual 优先于 env：原本靠 HTTPS_PROXY 工作的用户开启手动后改走手动代理——只在用户主动选择后发生。
②代理指向本机 MITM 会形成环路，必须拒绝。
③socks5h 语义依赖 Go 标准库 Transport，需要测试。
④授权心跳与更新检查也会走手动代理，代理不可用时会失败，界面要写清作用范围。
⑤状态新字段要进 appState 的归一化；代理地址不含凭据，可以缓存。
⑥新文件的读写测试必须挂 testhome.Main（common-mistakes「默认 go test 写进真实 ~/.vibeone」），且文件损坏不得阻塞启动。

**防回归测试**：

保持绿：internal/netproxy 现有测试、TestRelayForwardMarksProviderActivity、relay 全包、internal/updater、go test -run 'Discover|ProviderModels|LocalCodex|ErrorSummary' ./internal/client/、frontend 的 relayStatus.test.mjs、cursorCaSelectors.test.mjs、i18nLocales.test.mjs。

新增：
①mode=system 时 snapshot 与现在逐字段一致（旧行为钉子）。
②manual 优先于 env 和 system。
③回环目标不走 manual。
④拒绝 userinfo、非法 scheme、指向本机端口。
⑤文件缺失或损坏时视为 system，并记日志。
⑥Status 不含凭据。
⑦Set 之后空闲连接被关闭。

变异检验：把 manual 分支挪到 env 之后，测试必须变红。
真机：本机 socks5 代理 + 系统 PAC 设置下，Claude Code 经 relay、Cursor 经 18090 各发一次请求。

**兼容与回退**：

独立文件，旧版本会忽略它。删除 network.json 或选回「跟随系统」即完全回到现状。不涉及 config.yaml，也没有迁移。

**估工**：

全局手动代理 1.5–2 人日（含 UI、i18n、联网清单）；Provider 级另需 2–3 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 联网说明的准确性；netproxy 测试隔离：Cursor 非白名单流量走 CONNECT 直通，用的是 goproxy 的 ConnectDial，不经过 netproxy 的 Proxy 函数，手动代理对这部分不生效，文案不能写成「全部经由」。netproxy 快照每 1 秒按 TTL 重建一次，如果在重建里读 network.json，就成了每秒一次磁盘 IO。runner.go:77 安装默认 Transport 早于 :82 的 EnsureAssistantHome。
  - 修正：手动配置只在启动时和 Set 时读入内存，快照重建不读盘。文案写明 Cursor 直通流量不经手动代理。netproxy 新增的测试包挂 testhome.Main，并补「mode=system 时快照逐字段不变」的钉子测试。


### C28 配置导入导出与写入前恢复点

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track D 第 4 项。只做阶段 A：导出无凭据配置包（Wails 保存对话框，0600）+ 写入前恢复点（显式保存才留，后台写入不留，按数量上限清理）。导入（需要草稿态）不做。

**Silk 来源**：- 导出：/tmp/silk-research/src-tauri/src/application/config_transfer_service.rs:37-77。PortableProvider 把 Key 解密成明文；:69 用 std::fs::write 写文件，权限是默认值。
- 导入：:79-134。先校验 schema_version==1，再写 gateway.json，然后在事务里全量替换三张表。导入前没有自动备份，JSON 写成功但 DB 失败时也不回滚。
- 备份恢复：:136-200 backup_database / restore_database，只能手动触发。
- 界面：/tmp/silk-research/src/views/SettingsView.vue:146-230。导出前警告明文，导入前确认「会覆盖」；失败时只显示「导入配置失败」，吞掉了原因。
- 结论：Silk 没有「写入前恢复点」。

**HEAD 现状（4670350 时）**：- 无导入导出，无恢复点。
- 写盘方式：config.yaml 由 ~/codes/vibeone/internal/backend/server/config/store.go:153-171 用固定 .tmp 名原子写。
- 预留未用：repairPermissionsLocked（:173-191）的注释与 store_permissions_test.go:40-47 已经预留了 .bak-* 命名，但全仓没有代码生成 .bak-*。
- 反面教材：接管文件的 .bak 无限增长（internal/clients/fsutil.go:15-25）。
- 约束：
  - Provider ID 只在为空时由含 APIKey 的哈希生成（types_provider.go:116-118），客户端绑定按 ProviderID 寻址。
  - 非 local-codex 的 Provider apiKey 为空会被直接拒绝（:106-107），local-codex 最多一个（:102-105）。
  - 未知 client ID 或悬空绑定会被拒绝（types_client_binding.go:72、:109）。
- 可用能力：Wails v3 alpha.74 有原生 Open/Save 文件对话框（$GOMODCACHE/github.com/wailsapp/wails/v3@v3.0.0-alpha.74/pkg/application/dialog_manager.go:16-33），仓内尚未使用。

**设计**：

两阶段，都必须排在 C23 之后（同改 store.go 与 manager.go）。

阶段 A：恢复点（1–1.5 人日）
1) 触发：Store.Save 在两种情况下先把旧文件复制成 config.yaml.bak-<unix>：会删除 Provider（按 ID 比较），或任一 Provider 的 apiKey、baseURL、credentialSource 发生变化。
2) 存储：0600，按内容去重，固定只留最近 10 份，超出就删最旧的。
3) 不触发：SaveLastAgentModelHash 这类后台写不触发恢复点（Manager 区分后台写与用户写）。
4) 界面：设置页「本机文件」加「配置恢复点」行，列出时间与 Provider 数。
5) 恢复：二次确认后走正常的 Manager.Save；恢复前同样先给当前配置留一个恢复点。备份过不了 NormalizeConfig（例如来自更新的版本）就拒绝并说明，零写入。

阶段 B：导入导出（3–5 人日）
1) 导出走 Go 侧 SaveFile 对话框，直接写文件、不经前端。这样可以避开 withApiLogging 把 Key 打进 console。
2) 文件格式独立于 config.yaml：{kind:"vibeone-config", schemaVersion:1, providers:[…]}，文件 0600。
3) 默认包含 Key 并强警告。不含 Key 会被 apiKey 必填校验拒绝；草稿态设计之前不提供「不含 Key」选项。
4) 不导出：监听地址、clients 绑定、lastAgentModelHash、log 开关。前两类与本机相关，或会改写用户客户端文件。
5) 导入流程：解析 → 预览（新增 / 同 ID 将更新 / 不变）→ 按 Provider ID 合并，从不删除既有 Provider → 导入前自动留恢复点 → Manager.Save。
6) 保留导入文件里的 Provider ID，客户端绑定与渠道才稳定。schemaVersion 未知就拒绝；local-codex 冲突提前报错。

**默认行为**：

additive_ui

**用户可见变化**：

阶段 A：
- 设置页多一行「配置恢复点」。
- ~/.vibeone 下最多多出 10 个 config.yaml.bak-*（含 Key 明文，0600，位于 0700 目录内）。

阶段 B：设置页多出「导出 / 导入配置」。

**涉及文件**：

阶段 A：
- Go 配置层：~/codes/vibeone/internal/backend/server/config/store.go、manager.go；新增 internal/backend/server/config/restore_points.go 与 restore_points_test.go
- client：internal/client 新增 config_restore.go（ListConfigRestorePoints / RestoreConfigRestorePoint）
- 前端：~/codes/vibeone/frontend/src/views/Settings.vue、frontend/src/state/appState.js、frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json
- 卸载文档：~/codes/vibeone/README.md「完全卸载」、frontend/src/components/guide/GuideFooter.vue

阶段 B：
- 新增 internal/client/config_transfer.go 与测试
- 新增前端导入预览组件 frontend/src/components/settings/ConfigImportPreview.vue

**回归风险**：

1) 并发冲突：与 C23 改同一组 saveLocked/Load，必须串行。
2) 误触发：判据写错会导致每次 Save 都备份（forwarder 会自动写 hash），需要「后台写不触发」的钉子测试。
3) 明文 Key：.bak 含明文 Key，必须 0600，并写进卸载说明（common-mistakes「对外承诺写在文案里却没人核对」）。
4) 渠道 hash 漂移：导入时保留 Provider ID，但 apiKey 变化会让 Cursor 渠道 hash 漂移（internal/modelchannel/identity.go 的哈希含 apiKey），只能依赖 LastAgentModelHash 粘性容错。
5) 重建并发：恢复会触发 notify，relay 与 backend 随之重建，需要覆盖它与 StartProxy 并发的情况。
6) 不改绑定：导入的 Provider 与现有 client 绑定的 tier 冲突时，一律不改绑定。

**防回归测试**：

必须保持绿：
- store_permissions_test.go 三条（已覆盖 .bak-* 权限收紧）
- types_test.go：TestNormalizeProviderConfigsValidatesSelectionsAndStableIDs、TestNormalizeConfigMigratesLegacyAdaptersAndPreservesChannels
- clients_test.go、go test ./internal/modelchannel/
- 前端：frontend/tests/clientBindings.test.mjs、providerPresets.test.mjs

新增（阶段 A）：
1) 删 Provider 触发恢复点；SaveLastAgentModelHash 不触发。
2) 保留上限 10 份与内容去重。
3) 恢复往返逐字节一致。
4) 来自更新版本的备份被拒绝且零写入。

新增（阶段 B）：Provider ID 保留；不删除既有 Provider；未知 schemaVersion 拒绝；local-codex 冲突报错。

两个阶段都要做变异检验。

**兼容与回退**：

- 不改 config schema。
- 恢复点是旁路文件，删掉即可回退；旧版本会忽略 .bak-*。
- 导出文件自带 schemaVersion，可独立演进。

**估工**：

阶段 A 1–1.5 人日；阶段 B 3–5 人日

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] config.yaml 的写盘路径：与 C23 改的是同一组 Save/Load。降级状态下旧文件无法解析，「按 Provider ID 比较」的判据算不出来；后台写如果误触发恢复点，会让备份文件快速增长。
  - 修正：排在 C23 之后实施。旧文件无法解析时无条件留恢复点；加「SaveLastAgentModelHash 不触发恢复点」的钉子测试。


### C16 设置页「用量」分区（扫描/实时统计开关、价格表卡）+ 导出「另存为」+ 定向删除（分阶段）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Track D 第 5 项。设置页「用量」分区（扫描/实时统计开关、价格目录卡、采集健康）+ 导出另存为；同 PR 删除/拒绝 SetUsageAgentEnabled(true) 并改写对应 bridge 测试，方法数钉子两处同步；保存框等待不计入 bridge 预算。定向删除不做（缺逐请求列表）。

**Silk 来源**：/tmp/silk-research/src/views/LogsView.vue:178-191（save 对话框导出 CSV）、:160-167 与 :294（「清理 7 天前」无确认直接删除）、:295-300（仅「清空全部」有 Popconfirm）；/tmp/silk-research/src-tauri/src/application/log_service.rs:166-177（cleanup/clear_all）、:180-259（export_csv：file_path 由前端传入，只拦 ".."（:240-246），等于给 webview 一个任意路径写原语；:207-214 CSV 转义不防公式注入）；/tmp/silk-research/src/views/SettingsView.vue:305（日志保留天数）、:409（trace_enabled 开关，后端 Trace 未接通）；/tmp/silk-research/src-tauri/src/gateway/log_cleanup.rs:13-46

**HEAD 现状（4670350 时）**：后端能力齐全但没有界面。
- bridge 已暴露 ExportUsage(:241)、DeleteUsage(:247)、SetUsageOTelEnabled(:272)、CheckUsagePriceCatalogUpdate(:278)，见 ~/codes/vibeone/internal/bridge/usage.go。
- 前端状态层 ~/codes/vibeone/frontend/src/state/usageSettings.js:124-174 已有 setSourceEnabled/setOTelEnabled/checkPriceCatalogUpdate/exportCurrent/deleteIdentities，但 rg 显示除 tests/usageSettingsHealth.test.mjs 外零调用方。
- ~/codes/vibeone/frontend/src/views/Settings.vue（225 行）只有授权/外观/本机文件/关于。

陷阱：
1) SetUsageAgentEnabled(true)（bridge/usage.go:262-270）→ ~/codes/vibeone/internal/usage/agent/cleanup.go:81-88、:104-110 会调用 installer.Install，把已退役的 launchd agent 装回来（退役见 ~/codes/vibeone/internal/app/usage_desktop.go:80）。
2) 导出只写进内部 CAS blob：~/codes/vibeone/internal/usage/store/export.go:29-69，同一筛选范围只保留最新一份（:140-174），用户拿不到文件。CSV 列只有 token 总数、无费用（export_encode.go:118）；也不套用看板的 sessionCarriesActivity/recordHasUsage 过滤（query_filters.go:34-54 对照 dashboard_facts.go:164-168、daily_records.go:111-116），导出条数会和 KPI 对不上。
3) 删除按 identities（会话/请求 ID，单次 ≤1000，~/codes/vibeone/internal/usage/service/validation.go:15）。现有「详细记录」只有日×工具×模型聚合行，没有 identity；ListUsageSessions 已暴露但无界面。store 有 tombstone（delete.go:39-60），但 quick_tally 没有 tombstone 引用（rg 零命中）。
4) 价格表更新只影响新摄入，以及下次启动补价时尚未定价的行（~/codes/vibeone/internal/usage/runtime/reprice.go:16-21；~/codes/vibeone/internal/app/usage_agent.go:168-191 只在启动时跑一次）。
5) 联网清单与上手文案写着「目前界面上还没有开关」（~/codes/vibeone/frontend/src/components/guide/NetworkList.vue:77、:84；:11 注释说价格表检查无界面入口），并被 ~/codes/vibeone/frontend/tests/onboarding.test.mjs:82、:120-133 钉住

**设计**：

A 阶段（ship_next）
1) 新组件 ~/codes/vibeone/frontend/src/components/settings/UsageSettingsSection.vue。Settings.vue 只挂载，保持在 300 行以内。直接用 createUsageSettingsStore。行项：
- 「扫描 Claude Code 历史 / 扫描 Codex 历史」：setSourceEnabled。
- 「实时用量统计」：setOTelEnabled。开启前展示写入说明，文案与 state/onboarding.js 的 claudeCodeChanges/codexChanges 同源。停用失败时（overlay 的 rejectLeftoverCodexToken 拒绝且零写入，或 ApplyOTel 按 Claude→Codex 首错即返回）如实显示原因和「改回后重试」，不显示成功。
- 「价格表」卡：显示 settings.pricing.catalogVersion/effectiveAt，按钮「检查价格表」只手动触发。说明写成「新价格只用于之后新算的费用和尚未定价的历史记录（下次启动补齐），已算出的费用不变」。只显示纯文本，不引入 v-html。
- 未识别模型别名（pricing.unknownModels → setModelAlias），可选。
- 绝不挂 setAgentEnabled。Go 侧 SetUsageAgentEnabled(true) 改为直接返回错误「后台采集器已退役」，false 路径保持不变，现在没有界面调用方。
2) 导出另存为：
- 用量页头部已有 export 动作映射（~/codes/vibeone/frontend/src/state/usageDashboard.js:257-259）。点「导出…」后，先按当前 transportFilter 调 ExportUsage，再调新增的 UsageService.SaveUsageExport(artifactID)。
- 后端在 Go 侧弹系统保存框：app.Dialog.SaveFile().SetFilename(artifact.Filename).PromptForSingleSelection()（Wails v3 alpha.74：dialog_manager.go:28、dialogs.go:458-476）。dialog 以函数字段注入，测试可替换。
- 用 GetArtifact 分页流式写到目标目录的临时文件，再 rename，权限 0600。
- 路径永远不从 webview 传入（与 Silk log_service.rs:180-259 相反），用户取消时零写入。
- 界面说明导出的是「会话与请求明细」，口径与 KPI 不同。若要与「详细记录」表一致，可另加格式 daily_csv（只追加枚举值，复用 ListDailyRecords 的过滤与费用列），json/csv 语义不动。
3) 文案同步：NetworkList.vue 与 README「联网清单」的两行「目前界面上还没有开关」改为「设置 › 用量」；GitHub 行补「检查价格表」；onboarding.js 对应句同步；补 en-US/ja-JP/ru-RU 并重新生成 catalog。
4) 不改任何默认值：OTel 仍默认开启（~/codes/vibeone/internal/usage/types.go:171-177）。09-30 审计 C1 的「默认关闭」是另一项产品决策。
5) 不给 usage.Settings 加字段：它在 usage.db 中经严格解码（types.go:98-140），旧版本读到新字段会失败。也不给 config.yaml 加字段。

B 阶段（later）定向删除：
- 在「详细记录」行上打开抽屉，用 ListUsageSessions 按该行的日期/工具/模型列出会话。
- 多选（≤1000）→ 预览数量与日期 → 二次确认 → DeleteUsage。
- 展示 maintenancePending/maintenanceAction。
- 上线前先补「删除后 quick_tally 不让已删会话的 token 回到 KPI」的测试，必要时修 quick_tally 的排除条件。

**默认行为**：

additive_ui

**用户可见变化**：

A：
- 设置页新增「用量」分区：两个扫描开关、实时统计开关（带写入说明）、价格表版本与「检查价格表」按钮。
- 用量页新增「导出…」，弹出系统保存框。
- 指南联网清单与 README 中两处「目前界面上还没有开关」改为指向设置页；GitHub 行多「检查价格表」。
- 默认采集行为不变。

B：用量页可选中会话删除，删除前有预览与确认。

**涉及文件**：

新增 ~/codes/vibeone/frontend/src/components/settings/UsageSettingsSection.vue；改 ~/codes/vibeone/frontend/src/views/Settings.vue、views/UsageLocal.vue（导出入口）、state/usageSettings.js（新增 saveExport）、services/usageApi.js、state/onboarding.js、components/guide/NetworkList.vue、~/codes/vibeone/README.md、frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json；Go：~/codes/vibeone/internal/bridge/usage.go（SaveUsageExport、SetUsageAgentEnabled(true) 拒绝、UsageServiceConfig 注入 dialog）、~/codes/vibeone/internal/app/runner_usage.go（注入 app.Dialog）；测试钉子 ~/codes/vibeone/internal/bridge/usage_test.go:127、~/codes/vibeone/frontend/tests/usageBinding.test.mjs:27、frontend/tests/onboarding.test.mjs；B 阶段另加 components/usage/SessionDeleteDrawer.vue 与 ~/codes/vibeone/internal/usage/store/quick_tally.go 测试

**回归风险**：

1) OTel 开关直接改用户的 ~/.claude/settings.json 与 ~/.codex/config.toml（overlay）。界面必须如实处理 fail-closed 拒绝与部分生效（common-mistakes「ApplyOTel 首错即返回」已知取舍），否则会出现「界面说已关、文件里还留 token」。
2) 文案测试联动：onboarding.test.mjs 两个测试（「Claude Code 改动清单如实披露 OTel 导出设置」「联网清单如实说明 18082 收什么…」）钉着现有措辞，必须同批改，且不得把「可能含工具参数」等披露删掉。
3) UsageService 方法数在两处钉为 19，新增 SaveUsageExport 必须两处同改（兼容契约已写明）。
4) 若误把 setAgentEnabled 挂上界面，会把退役 agent 装回来。
5) 导出属于 mutation（persistExportArtifact 取 usageMutationMu，export.go:141），扫描进行中导出可能等锁到 mutationTimeout，界面要显示可重试错误而不是卡住。
6) 文件写入：目标目录可能是网络盘或无权限，临时文件必须与目标同目录，失败时清理。
7) B 阶段删除后，afterDelete 会重建桶缓存。common-mistakes「O(全库) 缓存构建挂在查询预算下」要求它不能拖垮查询；quick_tally 可能让已删数据短暂回到 KPI（未核实）。
8) Daybreak 规范：零圆角、零阴影、开关态颜色按语义色，模板不出现裸 hex

**防回归测试**：

保持绿：
- Go：TestUsageServiceExportsExactlyNineteenMethods（更新为 20 个，并改名）、TestDisablePreservesActiveRelayTakeover、TestInvalidJSONAndTOMLPerformZeroWrites、TestOriginalOverlayTakeoverRestoreDisableIsByteExact、internal/usage/overlay/codex_token_guard_test.go 全部、TestDeleteFactsFTSRefsAndTombstonesIdentity、TestDeleteCommitsWhenPostCommitMaintenanceFails、TestIngestFiltersTombstonedDependencySubtrees、TestRepriceRoundTripUpdatesAttemptAndBuckets、TestDashboardQueryDoesNotWaitForTheMutationLockOnceRegistered。
- 前端：tests/usageSettingsHealth.test.mjs、tests/usageBinding.test.mjs（改为 20）、tests/onboarding.test.mjs、tests/onboardingCopy.test.mjs、tests/i18nLocales.test.mjs、tests/theme.test.mjs、node --test "tests/usage*.test.mjs"。

新增：
- TestSetUsageAgentEnabledTrueRejectedNeverInstalls：fake installer 计数必须为 0。
- TestSaveUsageExportCancelledWritesNothing。
- TestSaveUsageExportStreamsAllPagesAtomically0600：多页 artifact，校验字节完整与权限。
- TestSaveUsageExportSignatureHasNoPathParam：反射断言参数里没有路径。
- 前端 tests/usageSettingsSection.test.mjs：源码中不出现 setAgentEnabled；价格表说明含「已算出的费用不变」；OTel 开关文案与 onboarding.js 同源。
- NetworkList 与 README 的 GitHub 行都含「检查价格表」。
- B 阶段：TestQuickTallyDoesNotResurrectDeletedSession。

变异检验：把保存路径改成从参数读、去掉取消分支时，对应测试必须变红。

真机 smoke：开/关实时统计各一次，diff 两份 CLI 配置；导出 CSV 用表格软件打开

**兼容与回退**：

只加界面，后端语义除 SetUsageAgentEnabled(true) 外不变（该路径没有界面调用方）。不新增任何持久化字段，降级到旧版本时无数据兼容问题。回滚只需删掉组件和新方法，并把方法数钉子改回 19。导出文件是用户自己保存的副本，与内部 blob 无关

**估工**：

A：3–4 人日（设置分区 1.5–2、另存为 1、文案/i18n/测试联动 0.5–1）；B：2–3 人日（会话抽屉 + quick_tally 核实）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] 现有 Go 测试（bridge 包）：设计把 SetUsageAgentEnabled(true) 改成直接报错。现有测试 TestUsageBridgeUsesBoundedContextsAndLocalAgentControl 断言 true 路径成功且 control.calls==1，改动后必然变红，而设计的「保持绿」清单没有列出它。
  - 修正：同一个 PR 里把该测试改写为断言 true 路径被拒、calls==0，并在 PR 中说明原因；方法数钉子两处同步改为 20。

- [needs_guard] 导出另存为：PromptForSingleSelection 会阻塞，直到用户关闭保存框。如果弹框和 GetArtifact 分页写盘被一起包在 bridgeCall(mutationTimeout) 里，用户挑目录超过预算，导出就会以超时失败。
  - 修正：先弹保存框，这段不计入预算；拿到路径后再进入有预算的导出与写盘。补一条「对话框耗时超过预算仍能成功」的测试。


### X1 热重载成功后通知前端刷新配置（既有遗留）

**来源**：第 0 批整批审查发现，已记入 docs/spec/common-mistakes.md「配置加载与热重载」的「既有遗留」。

**问题**：运行中用户手改 config.yaml，后端热重载成功，但 `Manager.Subscribe` 没有订阅者，前端不知道；之后在界面保存或启动服务会用旧界面状态覆盖手改内容。

**本次执行范围**：Track D 最后一项。ProxyService 订阅 backend host 的配置 Manager，**只在热重载（外部文件变化）成功加载时**发 `user-config:changed` 事件（前端 handleUserConfigChangedEvent 已存在）；显式保存路径已经自己发事件，不得重复或改变时序。补 Go 测试（热重载触发一次事件、显式保存不额外触发）与前端测试（收到事件后 appState 被刷新、不触发写盘）。

## Phase C（合并后）

### C17 诊断抽屉与可预览的脱敏诊断包（A：元数据；B：限时捕获正文，默认关；C：持久逐请求诊断表，延后）

**本次执行范围（覆盖下方设计中与之冲突的部分）**：Phase C（四条赛道合并后）。只做 A 阶段：诊断抽屉 + 可预览的脱敏诊断包（仅元数据：版本/OS/最近失败摘要/脱敏配置形态/app.log 末若干行），复用 C14 的脱敏器与 C16 的保存框原语。B、C 阶段不做。

**Silk 来源**：/tmp/silk-research/src/views/LogsView.vue:370-545（详情弹窗：Request ID、状态码、首字节/总耗时、重试、协议转换、渠道、模型、错误码、错误、大小、Token、Key 名）与 :148-157（复制详情 JSON）；/tmp/silk-research/src-tauri/src/application/log_service.rs:14-48（LogResponse）。Trace 未接通：/tmp/silk-research/src-tauri/src/gateway/trace_manager.rs:60-71 read_logs 直接返回空串（9cc53bb..99810ee 未改）；/tmp/silk-research/src/views/SettingsView.vue:409 的 trace_enabled 开关因此没有实效——不借

**HEAD 现状（4670350 时）**：VibeOne 没有逐请求列表 UI，也没有问题包。
- 唯一的抓包是隐藏开关 config.yaml 里的 log: true（~/codes/vibeone/internal/backend/server/config/types.go:44；manager.go:118-124）。前端只透传不展示（appState.js:828、:1002；.vue 零引用）。它只覆盖 forwarder，把完整 BidiAppend 正文、整段回放对话（agent/model/artifacts.go 的 llm_request）写进 history/<会话>/debug（~/codes/vibeone/internal/backend/forwarder/debug_recorder.go:168-178），目录 0755、文件 0644（:159、:162），永久保留，不脱敏。unix 上只有 ~/.vibeone 0700 兜底，Windows 无兜底（输入 B）。
- relay 没有任何正文捕获。
- usage.db 的 network_attempts 有 http_status（realtime/adapter_facts.go:198-210），RequestDetail 已暴露（~/codes/vibeone/internal/usage/detail.go:35-43），但 Cursor 请求不在 usage.db。
- 设置页已有「日志目录 · 打开」（~/codes/vibeone/frontend/src/views/Settings.vue:177-187）

**设计**：

A（ship_next，依赖 C14 的环形缓冲与 C16 的 Go 侧保存框原语）
1) 新组件 components/diagnostics/DiagnosticsDrawer.vue，从接管页、Cursor 页和设置页「本机文件」进入。上半部分是 C14 最近 50 条摘要列表，状态筛选在后端全量环形缓冲上做，避开 Silk「只筛当前页」的缺陷。点一行展示详情字段（参照 Silk 详情弹窗的字段组织）。
2) 新增 ProxyService.BuildDiagnosticReport(options) 与 SaveDiagnosticReport(options)，路径由 Go 侧保存框给出。报告内容是纯文本或 JSON：
- 应用版本、OS/arch、服务与 relay 运行态、端口；
- 配置形态：Provider 数量、类型、端点形态、每个 Provider 的模型数、客户端档位→Provider ID 绑定。不含 apiKey；baseURL 只留 host，默认勾选「隐藏地址」；
- C14 摘要；
- app.log 末 300 行；
- 用量 health 的 lastError；
- Cursor 证书状态。
3) 脱敏器复用 reqdiag/redact.go，覆盖：全部 Provider apiKey 精确匹配、codexauth.Token()、OTel usage token、授权凭据（license.json 中的激活码/令牌）、Cursor 账号 token、Bearer/sk-/x-api-key 片段、URL query 值。
4) 抽屉内先预览全文，再「复制」或「另存为」。不自动发送，不新增任何出站，联网清单不变。说明写成「可能含项目路径和模型名，请检查后再发」，不承诺彻底脱敏（common-mistakes「对外承诺写在文案里」）。

B（later，opt-in 默认关）
1) 「捕获接下来 10 分钟或 3 次请求」。状态只放在 ProxyService 内存里，不写 config.yaml（避开 recoverCorruptLocked 与 schema 兼容），重启即失效。
2) forwarder 的 debugRecorder.enabled() 改为 config.Log || capture.Active()。捕获期间写入 ~/.vibeone/diagnostics/capture-<ts>/（0700/0600，走 appdata 的安全写路径），旧 log: true 的落点与行为保持不变。
3) relay 增加请求体（去掉鉴权头）和响应前 64KB 的捕获，按次数或时间自动停止。
4) 启动后在后台清理 24 小时前的 capture 目录，不在 app.Run 之前做。
5) 问题包 B = A + capture 目录，预览列出文件名与大小，警示正文含代码与个人信息。

C（later）持久逐请求诊断表：前置是「两套用量合一」的结论。若只做 relay，在 usage.db 新增独立表 request_diagnostics（CREATE TABLE IF NOT EXISTS 的 015 迁移；不 ALTER 现有表，因为迁移每次 Open 都重放，~/codes/vibeone/internal/usage/store/sqlite.go:166-190）。

顺带的 transparent fix（可选）：debug_recorder 改为 0700/0600 写入。

**默认行为**：

additive_ui

**用户可见变化**：

A：接管页、Cursor 页、设置页新增「诊断」入口与抽屉，可以查看最近请求、预览并复制或保存诊断信息。
B：新增默认关闭的「限时捕获」按钮，开启后在本机生成带正文的捕获目录，24 小时后自动删除。
旧的 log: true 行为不变。

**涉及文件**：

新增 ~/codes/vibeone/frontend/src/components/diagnostics/DiagnosticsDrawer.vue、~/codes/vibeone/internal/client/diagnostics_report.go（含 _test）、复用 ~/codes/vibeone/internal/reqdiag/redact.go；改 ~/codes/vibeone/frontend/src/views/{TakeoverClient.vue,CursorClient.vue,Settings.vue}、services/clientApi.js、i18n/locales/{en-US,ja-JP,ru-RU}.json；B 阶段改 ~/codes/vibeone/internal/backend/forwarder/debug_recorder.go（enabled 与落点）、~/codes/vibeone/internal/backend/relay/（捕获钩子）、新增 ~/codes/vibeone/internal/appdata 下 DiagnosticsRootPath 与后台清理

**回归风险**：

1) 泄密是首要风险：问题包要是漏脱敏任何一种凭据（Provider Key、Codex OAuth、授权凭据、Cursor token），用户发给任何人就等于外泄。脱敏器必须用含全部凭据种类的夹具测试，并做变异检验。
2) app.log 本身可能已含历史上未脱敏的内容（例如上游错误体），所以读日志尾部也必须过脱敏器。
3) B 阶段若把捕获开关写进 config.yaml，会触发 silk-2.2 的整份重置链并带来跨版本降级问题，所以必须是纯内存状态。
4) 改 debugRecorder.enabled 会影响 BidiAppend 热路径（每次 append 都调 enabled，读的是 manager.reloadIfChanged）。新增的 capture.Active() 只能是原子读。
5) 捕获目录清理触及 usage 根之外的路径，要按 common-mistakes「secure 分支」原则走 appdata 安全删除，测试必须覆盖 secure 分支；启动清理不得放在 app.Run 之前（「构造函数里做 O(全部历史) 回填」教训）。
6) 新包解析主目录，测试必须挂 testhome.Main

**防回归测试**：

保持绿：
- forwarder 基线正则组（TestBidiAppend|TestKvResult|TestCheckpointBlob|…|TestConversationContextCache）；
- TestTranscriptProjectionChangeRequiresIndexVersionBump（不应受影响）；
- TestHomeResolvingTestPackagesCallTesthomeMain；
- ~/codes/vibeone/internal/backend/forwarder 中 debug_recorder 相关测试（log: true 的旧落点不变）；
- TestRelayUsageObserverPreservesAuthWithoutLoggingIt；
- 前端 tests/i18nLocales.test.mjs、tests/theme.test.mjs。

新增（A）：
- TestDiagnosticReportRedactsEveryCredentialKind：夹具含 Provider Key、Codex token、usage token、激活码、Cursor token、Bearer、sk-、URL query key。
- TestDiagnosticReportExcludesApiKeyAndHidesHostByDefault。
- TestDiagnosticReportTailsAppLogThroughRedactor。
- TestSaveDiagnosticReportCancelledWritesNothing。

新增（B）：
- TestCaptureFlagNeverTouchesConfigYAML：断言 config.yaml 字节不变。
- TestCaptureAutoStopsAfterNRequestsOrDeadline。
- TestCaptureDirPermissions：0700/0600，且在 secure 分支下测。
- TestStartupSweepDoesNotBlockNewHost：计时断言，参照 host_backfill 测试。
- TestLegacyLogTrueStillWritesHistoryDebug。

变异检验：删掉任一脱敏规则，对应夹具必须变红。

真机 smoke：用真实配置生成一次问题包，再人工 grep 自己的 Key 片段

**兼容与回退**：

A 只读、只加界面，回滚删入口即可。B 的开关只在内存里，没有持久化，回滚后旧版本完全不认识 capture 目录，可手动删除或交给下次启动清理。不新增 config/usage.Settings 字段，log: true 语义不变

**估工**：

A：2–3 人日（在 C14 之后）；B：4–6 人日；C：6–10 人日（另议）

**红队意见（必须吸收 blocking 与 needs_guard 的 fix）**：

- [needs_guard] Cursor BidiAppend 快速确认链路（B 阶段）；问题包可读性（A 阶段）：B 阶段把 debugRecorder.enabled() 改成 config.Log || capture.Active()，捕获期间会在 BidiAppend 和 RunSSE 热路径上同步写整份 bidi.raw 与 llm_request 的 JSONL，多子代理并发时会顶到 15 秒和 60 秒的预算。appdata 的 secure 原语只作用于 usage 根目录，~/.vibeone/diagnostics 用不上。A 阶段复用 C14 的脱敏器，同样有空串问题。
  - 修正：捕获写入改为异步、有界队列，队列满就丢弃；捕获目录放到 usage 根下，或改用 os 原语加 Lstat 校验；脱敏器跳过空串。

