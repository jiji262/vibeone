# VibeOne 约定

只写本项目特有、且必须跨会话保持的约定;通用规则不在这里重复。

## relay 与 forwarder 的错误/诊断契约

- **范围**:本机中继 `internal/backend/relay`(Claude Code 走 `/claude/*`,Codex 走 `/codex/*`,含 WebSocket)。Cursor 路径 `internal/backend/forwarder` 只产生诊断摘要,不经 HTTP 错误响应,所以没有下文的 `X-VibeOne-*` 头。
- **单一真源**:分类(class)与来源(origin)闭集只在 `internal/reqdiag/class.go` 定义。relay 响应头、诊断摘要、界面文案都引用它,不得另起一套。
- **防漂移**:本节带 `contract:*` 标记的四张表由 `internal/reqdiag/contract_doc_test.go` 逐项比对代码。改闭集、默认来源、状态码映射或摘要字段而不改这里,测试会红。第 4 节透传表没有自动测试,改透传行为的提交必须同步改表——Silk 就是文档写「原样透传」,实现却丢掉了 Content-Type 以外的全部上游头。
- **判定只看类型**:分类只按 HTTP 状态码、Go 错误类型(`errors.Is/As`)与已解析的上游错误帧 `type`/`code` 判定,不做错误 message 文本匹配。

### 1. 来源(origin)

<!-- contract:origins:begin -->
| origin | 含义 | 何时记 |
|---|---|---|
| `upstream` | 上游渠道回的错误 | 上游状态码 ≥400、上游流内报错、开流后读上游中断 |
| `vibeone` | VibeOne 自己产生的失败 | relay 自造错误;连不上上游、空闲超时、协议转换失败、内部错误 |
| `client` | 客户端主动放弃 | 客户端取消请求或断开连接 |
<!-- contract:origins:end -->

- 调用点知道来源时以调用点为准:relay 自造错误(`writeSelfError`)在摘要里记 `vibeone`,其中分类为 `client_cancelled` 的记 `client`。
- 调用点不知道来源时用 `DefaultOrigin(class)`,即下表「默认来源」列。成功请求没有来源。
- 响应头 `X-VibeOne-Error-Origin` 只出现在 VibeOne 自己写出的错误响应上,取值恒为 `vibeone`。分类为 `client_cancelled` 的自造错误也是这个值,因为响应确实是 VibeOne 写的。
- **排障口径**:响应带 `X-VibeOne-Error-Origin` 头,或 message 以「VibeOne：」开头(全角冒号),就是 VibeOne 侧问题。两者都没有,就是上游原话,包括经转换路径规范化或经本机 Codex 中文注释的上游错误。例外见第 5 节:转换路径开流后补发的 `response.failed` 沿用旧文案,不带前缀。

### 2. 分类(class)闭集

<!-- contract:classes:begin -->
| class | 含义 | 默认来源 | 典型产生点(状态码) | 容量级(设计输入) |
|---|---|---|---|---|
| `ok` | 成功 | — | 上游 1xx–3xx;WebSocket 升级成功(记 101) | — |
| `client_cancelled` | 客户端已取消 | `client` | 拿到响应头前客户端 ctx 已取消(自造 502,等本机 Codex 并发槽位时为 503);开流后写回客户端失败 | 否 |
| `route_missing` | 未接管或渠道不可用 | `vibeone` | 档位解析不到渠道(自造 503) | 否 |
| `request_rejected` | 本机中继不支持该请求 | `vibeone` | chat→responses 反向转换、本机 Codex 渠道收到 chat、WebSocket 端点形态不一致(自造 503);入口跨站防护拦截(自造 403,默认不拦截) | 否 |
| `request_invalid` | 请求无效 | `upstream` | 上游其余 4xx;读请求体失败(自造 400) | 否 |
| `body_too_large` | 请求体过大 | `upstream` | 上游 413;请求体超过 64 MiB(自造 413) | 否 |
| `convert_failed` | 协议转换失败 | `vibeone` | responses→chat 转换失败或请求体不是 JSON(自造 400);解码上游响应失败或上游响应不是 JSON(自造 502) | 否 |
| `auth_invalid` | 鉴权失败 | `upstream` | 上游 401;本机 Codex 登录态缺失(自造 503) | 否(凭据级) |
| `permission_or_policy` | 无权限或被策略拒绝 | `upstream` | 上游 403 | 待定 |
| `not_found` | 地址或模型不存在 | `upstream` | 上游 404 | 待定 |
| `rate_limited` | 限流或额度不足 | `upstream` | 上游 429;Cursor Responses 流内限流/额度错误枚举 | 是 |
| `overloaded` | 上游过载 | `upstream` | 上游 503、529;Cursor Responses 流内过载错误枚举 | 是 |
| `upstream_error` | 上游出错 | `upstream` | 上游其余 5xx;转换路径上游流内 error 帧;Cursor Responses 未知流内错误枚举 | 待定 |
| `connect_failed` | 连不上上游 | `vibeone` | 拿到响应头前的连接层失败(自造 502),细分 proxy、dns、refused、tls、timeout、other | 待定 |
| `idle_timeout` | 上游长时间无响应 | `vibeone` | 空闲看门狗触发:拿到响应头前为自造 502,之后为流中途失败 | 待定 |
| `stream_interrupted` | 响应中途断开 | `upstream` | 开流后读上游失败;转换路径非流式响应读一半失败(自造 502);Cursor 路径首事件之后的读失败 | 否(已有输出) |
| `internal` | 内部错误 | `vibeone` | 构造上游请求或重写请求体失败、下游不支持 WebSocket(自造 500);上游 WebSocket 不支持双向流(自造 502) | 否 |
| `unknown` | 未知错误 | `vibeone` | 非法状态码;无法归类的传输错误;handler 没写任何响应;Cursor 摘要缺分类 | 否 |
<!-- contract:classes:end -->

- **容量级(设计输入)**:给未来档位备用候选(C09/F09)的「失败作用域」输入,当前代码不据此切换任何候选。「是」= 容量问题,换候选可能成功;「否」= 换候选无益或不得重放(请求本身的问题、凭据问题,或已向客户端输出);「待定」= C09 落地时按 requests.log 的实测失败数据再定。
- **自造错误的状态码不代表分类**:例如 `route_missing` 返回 503,但不是上游过载。判断分类看 `X-VibeOne-Error-Class` 头或摘要的 `class`,不要按状态码反推。

### 3. 判定规则

上游 HTTP 状态码按 `ClassifyHTTPStatus` 归类。区间行是「区间内没有单列的状态码」;小于 100 或大于 599 记 `unknown`。

<!-- contract:status:begin -->
| 上游状态码 | class |
|---|---|
| 100-399 | `ok` |
| 401 | `auth_invalid` |
| 403 | `permission_or_policy` |
| 404 | `not_found` |
| 413 | `body_too_large` |
| 429 | `rate_limited` |
| 400-499 | `request_invalid` |
| 503 | `overloaded` |
| 529 | `overloaded` |
| 500-599 | `upstream_error` |
<!-- contract:status:end -->

没有状态码的失败按以下顺序判定,先命中先返回。看门狗超时也表现为 ctx 取消,所以必须最先认看门狗。

- **拿到响应头之前**(`ClassifyTransport`):空闲看门狗已触发 → `idle_timeout`;客户端 ctx 已结束或错误是 `context.Canceled` → `client_cancelled`;连接层错误 → `connect_failed`;其余 → `unknown`。
- **开流之后**(`ClassifyStreamRead`):看门狗 → `idle_timeout`;客户端 ctx 已结束 → `client_cancelled`;其余 → `stream_interrupted`。
- **Cursor 路径**(`ClassifyError`):错误带上游状态码时按状态码归类;Responses 流内 `error`/`response.failed` 以 `UpstreamStreamError` 保留结构化 `type`/`code`,先于通用流中断判定,未知值记 `upstream_error`,没有 HTTP 错误状态码时保持 status=0,不伪造 429/503;data 里没有 `type`、只有顶层非 null `error` 的帧(见第 5 节)同样处理;`code`、`message` 类型不符不得让整条流变成解码错误,数字 `code` 按文本取值,`error` 本身是字符串时当作 message;其余错误按空闲看门狗超时 → `idle_timeout`;`context.Canceled` → `client_cancelled`;已收到首个事件 → `stream_interrupted`;连接层错误 → `connect_failed`;其余 → `unknown`。
- **流内错误枚举**(`ClassifyUpstreamStreamError`,先 code 后 type):code=`server_is_overloaded` 或 type=`service_unavailable_error`/`overloaded_error` → `overloaded`;code=`rate_limit_exceeded`/`usage_limit_reached`/`insufficient_quota` 或 type=`rate_limit_error`/`usage_limit_reached`/`insufficient_quota` → `rate_limited`;其余 → `upstream_error`。只认结构化字段的精确枚举值,不匹配 message。
- **连接成因**(`ConnectCauseOf`,按此顺序):Op 为 `proxyconnect` 的 `*net.OpError`(net/http 连网络代理失败的包装,里层仍是拒连、DNS、超时等原始错误,所以最先认)→ proxy;`*net.DNSError` → dns;TLS/x509 错误 → tls;`ECONNREFUSED` → refused;`net.Error` 超时 → timeout;其余 `*net.OpError` → other。前五种在自造错误 message 里分别附「网络代理连接失败」「域名解析失败」「对方拒绝连接」「TLS 握手失败」「连接超时」,other 不附。模型测速摘要用同一套措辞(`TestConnectCauseLabelsMatchRelayHints` 守护)。

### 4. 响应透传

| 路径 | 状态码 | 响应头 | 正文 | VibeOne 标记 |
|---|---|---|---|---|
| 直通(`forward.go` 的 `copyResponseHeaders`,含上游错误;本机 Codex 渠道的 401/429/400 见下两行) | 上游原值 | 上游全部头,只去掉逐跳头 Connection、Keep-Alive、Proxy-Authenticate、Proxy-Authorization、Te、Trailer、Transfer-Encoding、Upgrade | 逐字节流式转发,不读不改 | 无 |
| 本机 Codex 渠道 401(`interceptLocalCodexUnauthorized`) | 401 | 同直通,另删 Content-Length | 上游原文,最多读 64 KiB;含 `token_invalidated` 时把本机凭据标为失效 | 无 |
| 本机 Codex 渠道 429/400(`interceptLocalCodexAnnotatedError`) | 上游原值 | 只有 `Content-Type: application/json`;上游头(含 Retry-After)不带回 | 最多读 64 KiB,改写成客户端错误结构:`error.type` 为 `api_error`,message 为 `local codex upstream status=N body=<上游原文>`,429 与非字段级的 400 前面再加中文提示 | 无,摘要来源记 upstream |
| 转换路径 responses→chat 的上游非 2xx(`writeNormalizedOpenAIError`) | 上游原值 | `Content-Type` 固定为 `application/json`;只带回 Retry-After、Retry-After-Ms、X-Request-Id、Request-Id,以及 `x-ratelimit-*`、`anthropic-ratelimit-*` 前缀头(`copyUpstreamErrorHeaders`) | 规范化为 `{"error":{"message","type","param","code"}}`:message 取上游 `error.message`,没有就取整个正文;type 取上游值,没有就按状态码映射 | 无 |
| WebSocket 升级失败,即上游非 101(`forwardWebSocketError`) | 上游原值 | 同直通 | 原样 | 无 |
| VibeOne 自造错误(`writeSelfError`) | 沿用改造前的取值 | `Content-Type: application/json`、`X-VibeOne-Error-Origin: vibeone`、`X-VibeOne-Error-Class: <class>` | Claude 用 Anthropic 结构,Codex 用 OpenAI 结构(例外:WebSocket 升级阶段的两条 `internal` 错误固定用 OpenAI 结构);`error.type` 恒为 `api_error`;message 为 `VibeOne：<人话>[，<连接成因>]（<原文>）` | 有 |

- **人话来源**:自造错误的「人话」取自 `relay/self_error.go` 的 `selfErrorSummaries`,没有条目的分类用「请求未完成」。
- **唯一出口**:底层 `writeAnthropicError` / `writeOpenAIError` 只允许 `self_error.go` 引用(`self_error_static_test.go` 守护)。新增错误出口时,自造错误走 `writeSelfError`,加了注释的上游错误走 `writeAnnotatedUpstreamError`。
- **降级告知**:转换路径剔除了 chat 渠道不支持的工具时,响应带 `X-VibeOne-Warning: dropped-tools=<类型列表>`,成功响应也带。
- **请求方向**:转发上游时剥掉客户端的 Authorization、X-Api-Key、Api-Key(占位凭据)、Cookie、Host、Content-Length 与逐跳头,再注入真实凭据和 Provider 自定义头。WebSocket 同规则,但保留 Connection 与 Upgrade。

### 5. 流中途失败

- **直通流**:响应头已按上游状态发出后,上游读失败或空闲超时,且**能确认正文没收完**时,默认 `panic(http.ErrAbortHandler)` 中断连接,不写 chunked 终止块。客户端看到断流,保留它按断流自动重试的语义。摘要错误文本追加「已中断与客户端的连接」。
- **以下情况原样收尾,不算中途失败**:正常结束、上游本就回了 ≥400、写回客户端失败、客户端自己断开,以及**已收口**的正文。
- **完整性判定**(`stream_terminal.go`、`stream_terminal_line.go`、`stream_json_body.go`,只看已写给客户端的字节):
  - 补全路径的未压缩事件流:客户端协议的终止事件已经整帧(以空行收尾)写给客户端即已收口,否则算没收完。行尾按 SSE 认 `\n`、`\r`、`\r\n`。`event:` 行逐行判定;一帧有多行 `data:` 时按 SSE 用 `\n` 拼成一份再判定(Codex、openai 与 Anthropic 的 SDK 都这样解析,上游把一个 JSON 美化成多行时照样识别),单看某一行像不像终止事件不算数。终止事件:
    - Claude `message_stop` / `error`,Responses `response.completed` / `response.failed` / `response.incomplete` / `error`:认 `event:` 行,或 data 顶层的 `type`(嵌套字段、增量文本里的同名字样不算)。
    - OpenAI 的两种形态(Responses 与 chat)另认 openai-python / openai-node 对任何流都认的结束:`data: [DONE]`,或 data 顶层带非 null 的 `error`(vLLM、LiteLLM、OpenRouter 流中报错的写法,SDK 读到即抛错;嵌套字段、增量文本里的同名字样不算)。Anthropic 的 SDK 按 event 名分派、不认这两样,Claude 形态也不认。
    - chat 还认一个块里全部 choice 都带非 null、非空串的 `finish_reason`(不发 `[DONE]` 的上游;取值不限字符串;其后 include_usage 的 usage 块不影响)。`n>1` 时上游按 choice 分块结束,第一个 choice 的结束块就判为已收口,此后被截断按正常结束(与改动前一致,只是少中断一次)。
    - 超过 64 KiB(`maxTerminalLineBytes`)的行,以及一帧拼起来超过 64 KiB 的 data,都只缓存前 64 KiB,从前缀里读 data 顶层的 `type`(OpenAI、Anthropic 都把它写在第一个字段,只发 data 行的上游一样能识别)。前缀里读不出 `type` 的帧,以及 chat 的超长块(`finish_reason` 写在 delta 之后),见下文「识别不了」。
  - 未压缩的 JSON 正文(`application/json` 或 `+json` 结尾,任何路径,含非流式补全与 count_tokens):顶层对象或数组已闭合(之后只有空白)即已收口;停在值中间算没收完。只数括号与字符串边界,不校验语法。已知局限:标成 JSON 的多值正文(如 NDJSON)恰好断在第一个值之后,与完整的单值正文逐字节相同,只能判为已收口(结局与改动前相同,摘要记 `ok`);写出第二个值后才能认出是多值,按识别不了处理。
  - 已收口之后上游才读失败或空闲超时(不写 chunked 终止块、RST 等),按正常结束处理:不中断连接,摘要按状态码记 `ok`、不带错误文本,与改动前一致。非事件流按 `Content-Length` 收完时读正文本就得到正常结束,不经这条判定。
- **识别不了的,与改动前一样原样收尾**(不中断、不补帧):压缩实体(`Content-Encoding` 非空且不是 identity;真被截断时,客户端解压会发现缺了压缩尾部,`stream_body_verdict_test.go` 以 gzip 验证)、非补全路径的事件流、终止事件所在的帧没等到空行就断开的事件流(严格的 SSE 客户端不派发这一帧,宽松的会照用;只限终止事件那一行已写出行尾,行尾都没写出的行可能停在半中间,按没收完中断,严格的客户端本来也丢掉这一行)、出现过读不出是否终止的超长 data(前缀里没有 `type`,或 chat 的超长块)而之后没收口的事件流、其他类型的正文、顶层是标量或闭合后还有内容的 JSON。摘要如实记上游读失败(`stream_interrupted` 或 `idle_timeout`),错误文本追加「无法判断响应是否完整，未中断连接」,所以这类请求即使客户端拿到了完整正文,也会出现在「最近失败」里。
- **补终止错误帧**:代码已实现,由 `streamFailureFramesEnabled` 关闭(默认 `false`,放开条件写在常量注释里)。开启后,只有「事件流、无压缩编码、已写字节停在 SSE 帧边界、补全路径」四条同时满足才补一帧,message 用自造错误格式,绝不补 `[DONE]`、`message_stop`、`response.completed` 这类成功终止符。
- **转换路径流**:上游流内 error 帧 → 补发 `response.failed`,message 为上游原话,记 `upstream_error`。读失败、空闲超时或未收口就断开 → 补发 `response.failed`,`error.type` 为 `server_error`,message 是原始错误文本,不加「VibeOne：」前缀(沿用旧行为)。

### 6. 诊断摘要与日志

每个 relay 客户端请求(`/claude/*`、`/codex/*`,含 WebSocket)和每次 Cursor 模型调用都交一条摘要(`reqdiag.Summary`)。入口防护拦截的请求,只有客户端路由的会记。

- **relay**:route 是 URL path,含 `/claude`、`/codex` 前缀,不含 query;status 是写给客户端的第一个状态码;ttfbMs、bytesOut 都按写给客户端的字节算;stream 看响应 Content-Type 是否 `text/event-stream`。
- **Cursor**:没有 providerId,只有 channelId;route 取请求前缀的 endpoint;成功时 status 记 200;stream 恒为 true。

**requests.log**

- 位置:`~/.vibeone/logs/requests.log`,与 app.log 同目录。
- 格式:JSON Lines,每行一条摘要,成功请求也写。
- 权限:文件 0600,目录 0700。
- 截断:行数窗口 5000 行(`requestsLogMaxLines`)。写入会超过窗口时,先截到只剩 (5000 − 本批行数 − 500) 行再追加,与 app.log 各自独立。
- 写入:后台 goroutine 批量写,不阻塞请求。队列 256 条,满了就丢弃并计数,所以文件不保证完整。启动服务时才开始写。

键如下(「非空时」= `omitempty`):

<!-- contract:summary-keys:begin -->
| 键 | 含义 | 出现 |
|---|---|---|
| `at` | 请求开始时间(UTC) | 总是 |
| `client` | `claude-code`、`codex` 或 `cursor` | 总是 |
| `route` | 请求路由,见上文 | 非空时 |
| `requestId` | 与用量捕获同源的请求 ID | 非空时 |
| `tier` | 档位 | 非空时 |
| `providerId` | relay 解析到的 Provider | 非空时 |
| `channelId` | Cursor 路径的渠道 ID | 非空时 |
| `upstreamHost` | 上游 host,不含路径与 query | 非空时 |
| `model` | 目标模型 ID | 非空时 |
| `status` | HTTP 状态码 | 非空时 |
| `class` | 分类,见第 2 节 | 总是 |
| `origin` | 来源,见第 1 节 | 非空时 |
| `ttfbMs` | 首字节耗时 | 非空时 |
| `totalMs` | 总耗时 | 总是 |
| `bytesOut` | 写给客户端的字节数 | 非空时 |
| `stream` | 是否事件流 | 非空时 |
| `error` | 脱敏后截断的错误文本,规则见第 7 节 | 非空时 |
| `unknownPath` | relay 清单外请求的「METHOD 路径模板」 | 非空时 |
<!-- contract:summary-keys:end -->

摘要的 `error` 只记 VibeOne 知道的错误文本:自造错误的原文、转换路径与本机 Codex 429/400 的上游 message、流中途失败的原因。直通路径不读上游错误正文,这时 `error` 为空。

**最近失败**:每个客户端在内存里留最近 50 条失败(`ringCapacity`;class 不是 `ok` 也不是 `client_cancelled`),重启即清空。界面经 `GetRecentRequestSummaries` 读取,只认 `claude-code`、`codex`、`cursor`。

**app.log 可 grep 标记**(行内关键字):

| 关键字 | 写入方 | 频率 |
|---|---|---|
| `请求失败 client=` | reqdiag sink,`logger.Errorf` | 同一 (client, class) 10 秒内最多一行,下一行带 `suppressed=<被抑制条数>` |
| `请求摘要队列已满` | reqdiag sink,`logger.Errorf` | 同上节流,附累计丢弃数 |
| `启动请求摘要日志失败` | client,`logger.Errorf` | 启动服务时 |
| `relay 入口观察` | relay 入口防护,`logger.Infof` | 每种请求头组合进程内一行,最多 64 种 |
| `relay 监听在非回环地址` | relay 入口防护,`logger.Infof` | 启动时 |
| `relay 清单外路径` | relay 路径统计,`logger.Infof` | 每种组合进程内一行,最多 64 种 |
| `relay: chat 渠道不支持的工具已剔除` | relay 转换路径,`logger.Infof` | 每组工具类型进程内一行,最多 64 种;类型清单截到 256 字后用 `%q` 转义 |

失败行的格式:`请求失败 client=… class=… origin=… status=… route="…" provider="…" channel="…" model="…" total_ms=…`,后面可选 `suppressed=N`、`error="…"`。外来字段一律用 `%q` 转义,伪造不了换行。

### 7. 脱敏

- **不记正文**:摘要不含请求/响应正文;route 不含 query;upstreamHost 只有 host。
- **记录时**:用本次请求实际出现的秘密精确替换,包括客户端鉴权头 Authorization、X-Api-Key、Api-Key 的整值与去掉 scheme 的令牌部分、Provider 的 apiKey、实际发往上游的鉴权头、Provider 自定义头取值。替换后最多保留 2048 字。Cursor 路径记录时没有逐请求秘密,靠形态替换与输出时的秘密来源。
- **输出时**(写 requests.log、写 app.log、界面读取):再脱敏一遍,秘密来源是配置里全部 apiKey、自定义头取值与本机 Codex 令牌,外加曾经见过的旧秘密(最多 256 个,所以失败之后才轮换或删除的 Key 仍会被遮住)。最后才截到 200 字并补「…」。
- **按形态替换**:`Bearer <令牌>` 与 `Bearer:<令牌>` → `Bearer [REDACTED]`;`Basic <base64>` 只在解码后是含冒号的 UTF-8 文本(RFC 7617 的 `user:password`)时换成 `Basic [REDACTED]`,`Basic plan` 这类普通单词不动;`sk-` 后跟至少 8 个字符 → `[REDACTED]`;`eyJ` 开头的三段式 JWT → `[REDACTED]`;以 `api-key`、`api_key` 或 `apikey` 结尾的名字(`x-api-key`、`x-goog-api-key`、`OPENAI_API_KEY`、JSON 的 `apiKey`、query 的 `api_key` 等,不分大小写)后跟 `:` 或 `=` 的取值 → `[REDACTED]`(分隔符两侧任意层引号与 JSON 转义反斜杠一并跳过;取值止于空白、引号、`,`、`;`、`&`,反斜杠只在后面紧跟这些字符时才停——转义的收尾引号 `\"` 原样保留,值中间的反斜杠连同后半段一起遮住);任意 scheme 的 URL(含 `ws`/`wss`,斜杠可写成 JSON 转义的 `:\/\/`):userinfo(`user:password@`)换成 `[REDACTED]@`,未编码的 `@` 按最后一个算;query 整段去掉,`\u0026` 这类转义一并去掉,止于转义的收尾引号。
- **截断处的残留前缀**:截断与脱敏不总在同一层——外来字段在记录时截到 256 字,app.log 失败行的 error 由 sink 截到 200 字,当时还不认得的秘密(诊断信息才有的 OTel 令牌、授权凭据、Cursor 令牌)只剩省略号前的一段前缀。脱敏器认得某个秘密时,紧挨 `…` 的结尾若是它不短于 4 字节的前缀,同样换成 `[REDACTED]`(取所有秘密里最长的那段);不紧挨省略号的前缀不动。
- **短秘密不替换**:去掉首尾空白后短于 8 字节的秘密(含空串)不参与精确替换,否则会把正常文本打碎。
- **控制字符**:一律换成空格,压成单行。外来字段(route、requestId、tier、providerId、channelId、upstreamHost、model、unknownPath)限 256 字并清控制字符。
- **观察日志只记类别**:入口观察的 Origin 只记 scheme 类别;清单外路径只记 method 与路径模板(ID 类段折成 `{id}`,最多 8 段)。都不记 query、头取值与正文。
- **诊断信息**(诊断抽屉生成,`internal/client/diagnostics_*.go`):秘密来源在「输出时」之外(含 Recorder 记住的已轮换旧值,经 `RememberedSecrets` 也用于 app.log 尾部)再加 OTel usage 令牌(主令牌与写进 Claude/Codex 配置的两份派生令牌)、授权凭据(激活码两种写法、长短 token 的载荷与签名)与 VibeOne 的 Cursor 账号令牌,都从各自存放处只读取出,不创建、不改写。全文(含 app.log 末 300 行)收尾时逐行先脱敏、再截到 2000 字;host 在写入取值时就换掉(引号值、监听地址、app.log 行,同样先脱敏再换 host),收尾不再整行换——渠道 host 可能是 proxy、codex 这类与诊断信息自身标签同名的单段名,整行换会把标签一起换掉;最近失败读 `RecentUntruncated`,不用已截到 200 字的 `Recent`——先截断,只有诊断信息认得的秘密或 host 跨过边界时会留下前缀。自由文本字段先脱敏、换 host 再加引号:`%q` 的转义会让精确替换对不上,零宽字符转义出的 `\u200b` 还会让 host 的边界判断失效。配置形态不输出 apiKey 与请求头取值(不是输出后再遮),地址只给 host。默认隐藏地址:结构化的 host 字段写 `hidden`;已知 host(每个渠道 baseURL、modelsURL 的主机名与最近失败的 upstreamHost)在全文(含 app.log)里不分大小写换成 `[host]`,前后紧挨字母、数字、`-`、`_` 的是另一个名字,不换;本机地址(localhost、127.0.0.0/8、::1、0.0.0.0、::)不进名单,它们在每台机器上都一样,遮住护不住隐私,却会遮掉监听地址与「本机模型服务连不上」这类事实;名单外的地址(出站代理、已删除渠道)不换,界面文案照此写。新增任何凭据存放处,同时在 `diagnosticRedactor` 补来源、在 `diagnostics_fixture_test.go` 补一条夹具。

### 8. 改动清单

新增或删除 class、origin 时,一次改完以下几处:

1. `internal/reqdiag/class.go` 的常量与 `closedSet`。
2. 本文件第 1、2 节的表(`contract_doc_test.go` 守护)。
3. 前端 `frontend/src/state/requestDiagnostics.js` 的 `REQUEST_CLASS_LABELS` / `REQUEST_ORIGIN_LABELS`(`reqdiagClasses.test.mjs` 守护),并补三语 locale。
4. 可能作为自造错误出现的新 class,在 `relay/self_error.go` 的 `selfErrorSummaries` 补人话。

## Cursor prompt-cache 请求稳定性

- **历史日期**: `request_context` 以入库时的 `CreatedAt` 及其存储偏移渲染日期,不能在重放时读取当前时钟。旧条目可回退到已知会话创建时间;完全未知的日期省略,加载/追加历史不得把未知创建时间补成今天。后续每个新轮次(含没有用户消息的执行计划、恢复会话;预热除外)的当前日期追加在新上下文位置,不改写旧前缀;自动压缩保留当前轮的这一条。
- **推理元数据**: assistant 工具消息只有在推理签名、来源、Responses reasoning ID/status/summary 完全一致时才可合并。不同元数据保留独立消息;裁剪工具调用先按原始响应窗口配对,再合并,保证重复归一化结果一致。历史投影(`forwarder/projector.go`)先于路由层执行,同样不得合并各带一份 Responses 加密推理的调用;其他来源的推理文本按整次响应累加记录,拆开会与签名对不上,沿用合并。调用全部被剔除(没有结果、不回放的 `GenerateImage`、检查点不保留的工具)且没有正文时,连它的加密推理一起丢掉:上游要求 reasoning 项后面紧跟它产生的调用或正文。去留只看这条消息自己,不看前后,否则后面追加条目会改写已发出的前缀。同一份加密推理在一次请求里只发一次。
- **协议投影**: Chat Completions 在序列化边界把同一并行工具轮次投影为单个 assistant 调用消息和连续工具结果,保留可表示的文本/推理与调用顺序,不需要合并的推理逐字节保留,夹在工具结果之间的纯推理并入本轮的调用消息,不得因此让请求失败;Anthropic 把只因加密推理拆开的同轮调用并回一条;不得修改源消息或为了 Chat 丢掉 Responses 历史中的加密推理。
- **补齐顺序**: 上游遗漏工具完成事件时,Chat 按数值 tool index、Responses 按数值 output index 补齐,禁止依赖 Go map 遍历或索引字符串字典序;正常完成事件保持上游顺序。Chat 分片不带 index 时,带新 id 和函数名的另开一个调用;带 index 时只认 index。
- **缓存 key**: OpenAI key 支持判断复用 `modelcaps` 的隐式缓存能力,覆盖 GPT 与受支持 o3/o4 模型。自动 key 绑定会话而非单次请求,不同会话不共用;最终覆盖后的模型决定兼容性,保留受支持模型的显式 key。`off` 剥离 VibeOne 的缓存控制字段,不承诺关闭上游自身的自动缓存。
- **诊断边界**: 本机 stable-prefix 匹配只是复用条件,不是上游命中证明;实际命中只看已观测的 cache-read usage。第三方兼容端点的 `auto` 保持保守隐式策略,不能为追求命中盲目强加显式断点或保留时长,也不能增加自动重试/切渠道。
