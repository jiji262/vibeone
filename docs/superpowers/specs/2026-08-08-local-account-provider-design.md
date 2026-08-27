# CursorHub 本机账号渠道设计(Codex 官方订阅接入)

日期:2026-08-08
状态:已实现；2026-08-27 修订 Claude 侧产品边界

> **2026-08-27 产品修订:** Claude Pro/Max 订阅既不能作为 Provider 使用，也不再做本机账号检测或提示。运行时不得读取 `~/.claude.json` 的 `oauthAccount`；历史 Plan 中关于 Claude 只读检测的内容均由本修订废止。Anthropic 渠道仅保留用户主动配置的 Console API Key 或受支持云渠道。

上游文档:[多客户端接入设计](2026-08-08-multi-client-relay-design.md)(本文档是其延伸,§2 需按本文 §2.3 补一句限定)
排期:V1 三份计划(Plan 1/2/3)全部落地后启动,作为 **Plan 4**

## 0. 背景与目标

用户诉求原始表述:

1. 模型接入页面自动识别并显示本机已登录的 Claude 和 Codex 账号;
2. 这些账号(**包括官方订阅**)能在 CursorHub 内正常获取模型列表、正常配置使用。

用户同时明确:**若 2 不成立,则 1 无必要**。因此本设计以「2 是否成立」为前置判定,结论见 §1。

### 0.1 已确认的产品决策

| # | 决策点 | 结论 |
|---|---|---|
| 1 | Codex 官方账号 | **做**。作为统一 Provider 池中的一个新渠道种类接入 |
| 2 | Claude 官方账号 | **不做凭据复用，也不检测本机账号**。Anthropic 渠道仅使用用户主动配置的 Console API Key 或受支持云渠道(§9) |
| 3 | 实体归属 | 本机账号是 **Provider 池层的渠道**,不是 ClientBinding 层的「官方账号卡片」(与 z-switch 语义的区别见 §2.2) |
| 4 | 凭据存储 | 凭据**永不进入 config.yaml、永不进入前端 localStorage**;运行时注入(§4.2) |
| 5 | 主场景 | Cursor 与 Claude Code 消费 ChatGPT 订阅额度;Codex CLI 自身消费属次要场景 |
| 6 | type 取值 | 复用 `type: "openai"`,新增 `credentialSource` 字段区分,**不新增第三种 provider type**(理由见 §4.1) |
| 7 | token 刷新 | V1 只读不刷新,过期/失效引导用户跑 `codex login`(理由见 §3.3) |

### 0.2 z-switch 的实现原理(澄清)

调研起点是「z-switch 能自动读取本地 Claude/Codex 账号」。核实结论:**z-switch 做的是配置文件托管切换,不是凭据复用**,本设计无法从中借鉴任何代码。

| 环节 | z-switch 实际做法 | 证据 |
|---|---|---|
| Claude 官方账号 | 全仓零 Keychain 代码。切到「官方」= 把 8 个 `ANTHROPIC_*` 变量从 `~/.claude/settings.json` 的 env 段删掉,让 Claude Code 回落原生登录态 | `src-tauri/src/live.rs:90-96`,实现共 7 行 |
| Codex 官方账号 | 把 `~/.codex/auth.json` 剔除 `OPENAI_API_KEY` 后**整份文件快照**到 `~/.z-switch/official/codex-auth.json`(0600),切回时整份写回。全程不解析 JWT、不用 token 发任何请求 | `src-tauri/src/official.rs` 全文 |
| 官方账号 + 本地代理 | **显式三层绕过**。`switch_in_place` / `set_app_routing` / `proxied_provider` 均对官方卡直接 `clear_target` | `src-tauri/src/proxy.rs:801`,注释原文即「官方账号始终由客户端直连」 |
| 模型列表 | 官方账号不参与,`model_fetch.rs` 仅服务静态 API Key 渠道 | `src-tauri/src/model_fetch.rs` |

即:z-switch 从未验证过官方账号能被第三方程序调用。本设计所依赖的全部可行性结论,均来自本次独立实测(§3)。

## 1. 可行性判定

**Codex(ChatGPT 订阅)可行;Claude(Pro/Max 订阅)不可行。**

判定基于本机真实凭据的 HTTP 实测,非推断。

### 1.1 Codex:可行

| 验证项 | 结果 |
|---|---|
| 模型列表 | `GET /codex/models?client_version=X` → **200**,返回 9 个模型 |
| 推理 | `POST /codex/responses` → **200**,完整 SSE + usage |
| 任意 system prompt | 塞入自定义 instructions,模型严格遵循(可控性验证通过) |
| 任意工具定义 | Cursor 风格 `cursor_edit_file` 工具 → 200,流中产生真实 `function_call`,参数为 `{"path":"README.md","content":"# Hello\n"}` |
| `code_mode_only` 模型 | `gpt-5.6-luna` / `sol` / `terra` 三个旗舰均 **200** 且正常调用自定义工具 —— 该标记**不限制第三方工具定义** |
| 无效 Bearer 对照 | 401,证明上述 200 是真实鉴权而非旁路 |

CursorHub 场景的要害在于「Cursor 发来的是任意 system prompt 与任意工具定义,而非 Codex CLI 的固定格式」。上述第 3、4 项专门验证了这一点:**服务端不校验、不覆盖 system prompt,不限制工具 schema**。

### 1.2 Claude:不可行

| 验证项 | 结果 |
|---|---|
| 本机凭据可得性 | 遍历 328 条 `Claude Code-credentials*` Keychain 条目,**只有 `mcpOAuth`,订阅令牌 `claudeAiOauth` 根本不落盘** |
| 伪 OAuth Bearer → `/v1/messages` | 401 `OAuth access token is invalid.`(证明 OAuth 是独立鉴权路径,非死路) |
| 有效订阅令牌 → `/v1/messages` | 400 `This credential is only authorized for use with Claude Code...`(≥4 个独立社区复现,本机因无令牌未能亲验,标注为**未本机验证**) |

叠加合规判定:Anthropic 官方文档明文禁止第三方开发者代用户路由 Free/Pro/Max 额度,并保留不经预先通知执法的权利(`https://code.claude.com/docs/en/legal-and-compliance`);已有真实封号案例。**技术不通 + 条款禁止,双重否决。**

OpenAI 侧相反:ToS 无「OAuth 仅限官方客户端」专条,但禁止共享凭据与绕过速率限制。**本设计限定为「用户本机、用户自己的账号、单机自用」,不做多用户或凭据池化**,落在其容忍区内。

## 2. 概念模型

### 2.1 在三层结构中的位置

沿用上游文档 §2 的三层结构,本机账号是 **Provider 层**的一个新渠道种类:

```
Provider(统一池)
  ├─ 普通 Provider        credentialSource = ""            凭据 = 静态 apiKey
  └─ 本机 Codex 账号      credentialSource = "local-codex" 凭据 = 运行时 OAuth(不落盘)
       └─ Model(私有端点发现的 9 个模型)
            └─ ClientBinding(与普通 Provider 完全一致,无特殊逻辑)
```

作为 Provider,它自动获得三条消费路径,无需额外接线:

1. **Cursor → MITM → 本机账号**(主场景:把 ChatGPT Pro 额度接进 Cursor);
2. **Claude Code → relay → 本机账号**(次场景,依赖 V2 的 anthropic↔openai 协议互转,V1 阶段不可用);
3. **Codex CLI → relay → 本机账号**(可行但绕,见 §2.3)。

### 2.2 与 z-switch「官方账号卡片」的区别

两者名字相近、语义相反,评审时须区分:

| | z-switch 官方账号卡片 | 本设计的本机账号 Provider |
|---|---|---|
| 语义 | 退出接管,恢复配置让客户端直连官方 | 新增一条上游渠道,由 CursorHub 持凭据发请求 |
| 层级 | 客户端配置层 | Provider 池层(CursorHub 的上游) |
| 凭据 | 不读取,只做文件快照/还原 | 运行时读取 OAuth token 并注入请求头 |
| 受益方 | 仅该客户端自己 | 所有接入 CursorHub 的客户端 |

### 2.3 对上游文档 §2 的修订

上游文档 §2 现有表述:「官方账号语义:中继模式下『切回官方』=『停用接管』…… 不引入 z-switch 的官方账号卡片实体」。

该表述约束的是 **ClientBinding 层**,本设计新增的是 **Provider 层**,二者正交,不构成矛盾。但它隐含的「官方 ⇔ 停用接管」二分在本功能落地后不再成立(接管开启时也能经 relay 消费官方额度)。**需在上游文档 §2 补一句限定**:

> 停用接管 = 客户端直连官方;官方账号额度亦可作为上游 Provider 被 relay 消费。二者不互斥,但同一时刻 `~/.codex/auth.json` 的权威持有者唯一(见本文档 §4.2)。

## 3. 上游契约(实测)

以下全部为本机实测结果,是实现的硬约束。端点无任何官方兼容性承诺,须视为可能随时变化。

### 3.1 端点与路径

| 用途 | 方法与路径 | 备注 |
|---|---|---|
| 模型列表 | `GET https://chatgpt.com/backend-api/codex/models?client_version=<ver>` | 缺 `client_version` → 400 `Field required` |
| 推理 | `POST https://chatgpt.com/backend-api/codex/responses` | **无 `/v1` 前缀** |
| 标准平台端点 | `GET https://api.openai.com/v1/models` | **403 缺 scope,不可用** |

access_token 的 scope 为 `openid / profile / email / offline_access / api.connectors.read / api.connectors.invoke`,**不含标准 API scope**。这解释了 403,也意味着**只能走 chatgpt.com 私有端点,没有退路**。

### 3.2 请求体参数白名单

| 参数 | 约束 | 实测 |
|---|---|---|
| `temperature` / `top_p` / `max_output_tokens` / `metadata` | **必须剥除** | 各自单独传入 → 400 |
| `store` | **必须 `false`** | 传 `true` → 400 |
| `stream` | **必须 `true`** | 传 `false` → 400 |
| `role: "system"` | **必须转换** | → 400。改用 `role: "developer"` → 200;或提取到 `instructions` |
| `instructions` | 可选 | 不传 → 200 |

代价:**放弃采样控制与输出上限控制**。Cursor 常规请求携带 `temperature` / `max_tokens`,适配层必须无条件剥除。

### 3.3 凭据契约

| 项 | 实测值 |
|---|---|
| 存储位置 | `~/.codex/auth.json`(权限 0600,明文,无 Keychain 门槛) |
| 结构 | `auth_mode` / `OPENAI_API_KEY` / `tokens{id_token, access_token, refresh_token, account_id}` / `last_refresh` |
| access_token 有效期 | **10 天**(JWT `exp` 实测:签发 08-08,过期 08-18) |
| 订阅等级 | JWT claim `chatgpt_plan_type`,本机为 `pro` |
| client_id | `app_EMoamEEZ73f0CkXaXp7hrann` |
| 必需请求头 | **仅 `Authorization: Bearer` 与 `Content-Type`**。`originator` / `chatgpt-account-id` / `OpenAI-Beta` 实测均非必需 |
| User-Agent | **无影响**。`claude-cli/2.1.19`(CursorHub 现有伪装 UA)、`codex_cli_rs/0.146.0`、`cursorhub/1.0` 三者均 200 |

**关键风险 —— 服务端可提前作废令牌**:实测遇到一次 `HTTP 401 token_invalidated`,当时 JWT 尚有 3.3 天有效期、`auth.json` 文件未被改动(mtime 与 `last_refresh` 均为 7 天前)。即**本地完全无法预判令牌是否仍然有效**,只能等请求失败才知道。

这直接决定了决策 7(V1 只读不刷新):

- 主动刷新会轮换 refresh token,与 Codex CLI 互相踢下线;
- 本地过期判断不可靠(JWT 未过期不代表可用);
- 因此 V1 的策略是:捕获 401 → 标记该 Provider 为「需重新登录」→ 引导用户跑 `codex login`,**不重试、不自行刷新**。

### 3.4 并发约束

快速连发请求会触发偶发 400(同一请求单发时稳定 200)。实现须限制对该渠道的并发,并对偶发 400 与参数错误 400 做区分(后者响应体含明确的字段级错误)。

### 3.5 模型清单

9 个模型,其中 4 个标记 `tool_mode: "code_mode_only"`:

```
gpt-5.6-sol         code_mode_only      gpt-5.5              -
gpt-5.6-sol-wm      code_mode_only      gpt-5.4              -
gpt-5.6-terra       code_mode_only      gpt-5.4-mini         -
gpt-5.6-luna        code_mode_only      gpt-5.3-codex-spark  -
codex-auto-review   code_mode_only
```

`code_mode_only` 经实测**不限制第三方工具定义**(§1.1),推测仅为 Codex CLI 的 UI 提示,不作为约束处理。

## 4. 技术架构

### 4.1 为什么复用 `type: "openai"` 而不新增 provider type

新增第三种 type 会同时触发六处白名单校验,且失败模式是**静默抹除**而非报错:

- `internal/backend/server/config/types.go:619-628` `normalizeModelAdapterType` 只认 openai/anthropic,其余返回空串;
- `internal/backend/server/config/types.go:193` type 校验直接拒绝;
- `internal/backend/agent/model/router.go:127-134` provider switch 只有两个 case;
- `internal/modelchannel` `NormalizeOpenAIEndpoint` 对非 openai 一律返回空;
- `frontend/src/state/appState.js:31` `SUPPORTED_MODEL_ADAPTER_TYPES` 白名单;
- `frontend/src/state/appState.js:490` `normalizeProvider` 把非白名单 type **静默抹成空串**,随后 575-577 报「类型仅支持 OpenAI 或 Anthropic」—— 报错信息与真实原因不符,极难排查。

改用 `type: "openai"` + 新增布尔性质的 `credentialSource` 字段,改动面从六处降到两处。

### 4.2 凭据流转(核心设计)

**铁律:OAuth token 永不进入 `Config`、永不进入前端状态。**

三个必须遵守的理由,每一条都会造成真实故障:

1. **Provider ID 漂移** —— `buildProviderConfigID`(`internal/backend/server/config/types.go:201-203`)把 APIKey 算进 hash。token 轮换 → Provider ID 变 → `clients.primaryProviderId` 与 `tierOverrides` 全部悬空 → 配置保存直接报错。
2. **Channel ID 漂移** —— `modelchannel/identity.go:83-95` `BuildChannelID` 同样把 apiKey 纳入 sha256,且有**三个生成点**(`config/types.go:519`、`runtime/local_runtime.go:162`、`client/model_adapter_benchmark.go:651`)。Cursor 侧把该 hash 当模型名持久化,漂移后旧 hash 请求会被 `config/resolver.go:40-42` 直接拒绝。
   **注意**:CLAUDE.md 所述「漂移容错在 `internal/runtime`」在此处**踩空** —— `local_runtime.go:389-401` 的容错挂在 `FixedChannelService` 上,而生产路径走 `config/resolver.go`,那里**没有任何容错**。
3. **前端明文落盘** —— `frontend/src/state/appState.js:1123-1155` 的 `watchSyncEffect` 每次状态变化都把含全部 apiKey 的 payload 序列化进 localStorage `cursor-client:runtime-state:v2`。token 写进 provider.apiKey 等于明文落盘到 WebView 存储。

因此凭据走独立通道:

```
新包 internal/codexauth(唯一权威持有者)
  ├─ Load()      读 ~/.codex/auth.json,解析 tokens 与 JWT claims
  ├─ Token()     返回当前 access_token(内存,带 RWMutex)
  ├─ Status()    账号状态:ok / expired / invalidated / not-logged-in
  └─ MarkInvalid() 收到 401 token_invalidated 时置状态

Config 中只存: credentialSource: "local-codex"    ← 无凭据字段
运行时注入点:  internal/backend/agent/model/router.go:53
              resolved.APIKey 赋值处,按 credentialSource 改为从 codexauth.Token() 取
```

选 `router.go:53` 而非更下游的原因:`modeladapter.Stream` 在 `openai.go:413-416` 会因 `req.APIKey` 为空**直接报错返回**,早于任何 Codex 专用逻辑。注入必须发生在该校验之前。

**凭据来源的取舍**:接管开启后(上游文档 §4.1),`~/.codex/auth.json` 的 live 内容已被写成占位 key `cursorhub-relay`,真实 token 在 `~/.cursorhub/clients/original/` 的**冻结快照**里。两个来源都不可靠:live 是占位符,快照是死数据(不随 Codex CLI 自身刷新更新)。因此 `internal/codexauth` 必须持有自己的副本,并在 Plan 2 的接管流程中约定:**快照必须完整保留 tokens 段,且 `codexauth` 是唯一读取方**。

### 4.3 参数白名单裁剪

hook 点:`internal/backend/agent/model/openai.go` 的 `streamResponses`,在第 974 行 `body = bodyMap` **之前**插入 `sanitizeCodexResponsesBody(bodyMap)`。

选此处的三个理由:

1. 第 962 行 `requestBodyToMap` 已把「原生构造」与「`RequestBodyOverride` 直连透传」两条路径统一为同一个 `map[string]any`,974 行是唯一汇合点;
2. 它在 `ApplyOpenAIExtraParams`(969 行)之后 —— 用户在 UI 填的 extra params 里的 `temperature` 同样会被剥掉;
3. 原生构造路径已硬编码 `stream: true`(930)、`store: false`(931),但 `RequestBodyOverride` 路径**完全跳过** 926-958 构造块,这两个字段会保持 Cursor 原值,必须在汇合点强制覆写。

裁剪规则:删除 `temperature` / `top_p` / `max_output_tokens` / `metadata` / `previous_response_id`;强制 `store=false`、`stream=true`;`input` 数组中 `role: "system"` 改写为 `"developer"`。

附带须处理的两处既有逻辑:

- `shouldSendOpenAIMaxOutputTokens`(`openai.go:1888-1890`)规则是「模型名不含 gpt 才发」。`gpt-5.6-*` 含 gpt 恰好不发 —— 这是巧合而非设计,`codex-auto-review` 不含 gpt 会触发发送。裁剪逻辑不能依赖此巧合。
- `openAIModelSupportsPromptCacheKey`(`openai.go:182-184`)用同一判据但方向相反,会给 `gpt-5.6-*` 加上 `prompt_cache_key`,须验证该字段是否被上游接受(**未验证**)。

### 4.4 BaseURL 与端点拼接

`OpenAIEndpointURL`(`openai.go:298-329`)对 `https://chatgpt.com/backend-api/codex` + 默认 endpoint `/v1/responses` 会拼成 `.../codex/v1/responses`,而真实端点是 `.../codex/responses`;选 `/custom` 会拼成 `.../codex/chat/completions`,更糟。

处理方式:在 `sanitizeCodexResponsesBody` 同层新增 URL 覆写分支,`credentialSource == "local-codex"` 时直接使用固定端点 `https://chatgpt.com/backend-api/codex/responses`,绕过推导逻辑。

### 4.5 模型列表发现

最小侵入扩展点:`internal/client/provider_models.go` 第 77-78 行之间插入早退分支,而非改 `fetchProviderModelPage` 的鉴权分支。

理由:现有两条路径都走不通 ——

- 自动推导路径:`providerModelsEndpoint` 第 293 行显式 `parsed.RawQuery = ""`,**必然丢掉 `client_version`**;
- 显式 `modelsURL` 路径:保留 query,但拿不到动态 token。

同时该函数第 51-59 行把响应结构写死为 `{"data":[...]}`,而私有端点返回 `{"models":[...]}`,须独立解析。第 76 行现有的 `_ = s` 说明发现流程当前不依赖服务状态,接入 `codexauth` 后须删除该行并在 `internal/app/runner.go:76` 的构造点注入依赖。

**安全提示**:错误文案打码依赖 `redactProviderDiscoverySecrets`(第 366-378 行)显式传入 secrets。新分支必须把 access_token 传入,否则 401/403 的上游报错原文可能把 token 直接显示到 UI。

### 4.6 401 失效处理

`forward` 是「一发一收」,`host.upstream.Do` 成功后立即 `copyResponseHeaders` + `WriteHeader` + `streamCopy`,**一旦 WriteHeader 已发生就无法重试**。

因此:401 判定必须插在 `Do` 返回之后、`WriteHeader` 之前;判定到 `token_invalidated` 时调 `codexauth.MarkInvalid()` 并返回结构化错误。SSE 场景下「200 开头但流内报错」**无法重放**,只做状态标记。

## 5. 数据模型

```yaml
providers:
  - id: <稳定 hash,不含凭据>
    displayName: 本机 Codex 账号
    type: openai
    credentialSource: local-codex     # 新增字段;"" = 普通 Provider
    baseURL: https://chatgpt.com/backend-api/codex
    apiKey: ""                        # 恒为空,凭据不落盘
    models:
      - modelId: gpt-5.6-luna
        enabled: true
        openAIEndpoint: /v1/responses  # 形态标识,实际 URL 由 §4.4 覆写
```

配置层须改动的位置(**遗漏任意一处,字段会被静默丢弃或保存被拒**):

| 位置 | 改动 |
|---|---|
| `config/types.go:74-84` | `ProviderConfig` 新增 `CredentialSource string`,tag 带 `omitempty` |
| `config/types.go:178-188` | `NormalizeProviderConfigs` 的 `next := ProviderConfig{...}` 逐字段重建处必须抄录新字段 —— **不加则第一次保存后即从 yaml 消失** |
| `config/types.go:194` | apiKey 非空校验改为 `next.CredentialSource != "local-codex" && next.APIKey == ""` |
| `config/types.go:201-203` | `buildProviderConfigID` 的 identityParts 加入 CredentialSource(否则空 key + 固定 baseURL 易撞 ID) |
| `config/types.go:494` | `NormalizeModelAdapterConfigs` 的第二道 apiKey 门禁同步放开 |
| `config/types.go:300-347` | `EffectiveModelAdapters` 投影须携带该字段到 `ModelAdapterConfig` |
| `manager.go:144-177` / `legacy_runtime.go:15-39` | **两份重复的逐字段拷贝**,须同步;漏一处静默为空 |
| `frontend/src/state/appState.js:487-502` | `normalizeProvider` 对称新增字段 |
| `frontend/src/state/appState.js:581-583`、`645-647` | **两处** apiKey 非空校验同步放开(经三个保存入口触发) |
| `frontend/src/state/appState.js:163-171`、`183-204` | `buildModelAdapterIdentityKey` 与 `buildModelAdapterTestRequestHash` 须对本机账号忽略凭据 |

## 6. 界面与交互

### 6.1 模型接入页

本机账号**独立成一张置顶卡片**,插在 `ModelConfig.vue` 页头(327-329 行)与工具行(333-343 行)之间,**不混进 359-466 行的 Provider `v-for`**。

理由:该 `v-for` 卡片硬编码了 `maskSecret(provider.apiKey)`(377 行,空串渲染为 `-`)与 openai/anthropic 二选一图标(370 行);混入会渲染成「密钥为 `-` 的 OpenAI 行」。另需注意空态判定 `filteredProviders.length === 0`(347 行)不知道该卡片存在,须把卡片排除在空态判定之外,否则会出现「卡片 + 空态」同屏。

卡片四种状态:

| 状态 | 展示 | 主操作 |
|---|---|---|
| 未检测到 | 灰卡「未检测到本机 Codex 登录」 | 指引 `codex login` |
| 已登录可用 | 订阅等级(`pro`/`plus`)、令牌到期日、模型数 | 「启用为渠道」 |
| 已启用 | 绿色脊线、最近调用时间 | 进入模型编辑器 |
| 令牌失效 | 红色脊线「登录态已失效」 | 指引 `codex login` 后「重新检测」 |

编辑器(`ModelEditor.vue`)在 `credentialSource === "local-codex"` 时:隐藏 API Key 输入框(285 行)与 Base URL 输入框(289 行),改为只读的账号信息区;保留模型发现与勾选区(320-435 行)。

### 6.2 Claude 侧边界

模型接入页不检测、不展示本机 Claude Code 账号，也不读取 `~/.claude.json` 的 `oauthAccount` 或系统 Keychain。用户仍可像普通 Anthropic Provider 一样，主动配置 Console API Key 或受支持云渠道。

### 6.3 i18n

新增中文文案直接写在 Vue/JS 源码中,`npm run build --scan` 自动生成 catalog 并回填 zh-CN;`en-US` / `ja-JP` / `ru-RU` 的新 key 留空,须人工补译。注意 `appState.js` 中的校验错误串同样被扫描,新增校验文案一并处理。

## 7. 分期与依赖

**本功能为 Plan 4,排在 V1 三份计划之后。**

依赖关系:

1. **硬依赖 Plan 1**:`internal/backend/relay` 与 `internal/clients` 目前仅存在于 worktree `.claude/worktrees/multi-client-relay-plan1`(HEAD `eab6270`,8 个 commit),**主干 `main` 上尚不存在**。本功能复用其 `forward` 与 `ResolveClientTierTarget`,须待其合入主干。
2. **与 Plan 2 的资源竞争**:Codex 接管与本机账号 Provider 共享 `~/.codex/auth.json`。须在 **Plan 2 定稿前**插入一条前置约束:接管快照必须完整保留 tokens 段,且允许 `internal/codexauth` 读取。否则 Plan 2 的快照/回滚设计需返工。
3. **与 Plan 3 的界面耦合**:Provider 表单形态(无 Key 输入框、账号信息区)建议与 Plan 3 同期实现,否则 Plan 3 的 Provider 编辑界面要改两遍。

工作量估计:**3–5 人天**(Go 侧约 8 处改动 + 新包,Vue 侧约 6 处改动 + i18n)。

## 8. 风险清单

| 风险 | 严重度 | 缓解 |
|---|---|---|
| 令牌被服务端提前作废,本地无法预判 | 高 | §4.6 的 401 状态标记 + UI 明确引导重新登录;**不重试、不自行刷新** |
| 私有端点无兼容性承诺,随时可变 | 高 | 端点与参数白名单集中在单个 `sanitizeCodexResponsesBody` 与 URL 覆写分支,便于快速修正;失败时该渠道降级不可用,不影响其他渠道 |
| 放弃采样控制(temperature / max_tokens 被剥) | 中 | 产品上接受;UI 在模型编辑器明示「该渠道不支持采样参数」 |
| 与 Codex CLI 争夺凭据 | 中 | `internal/codexauth` 作为唯一权威持有者;V1 只读不刷新,不轮换 refresh token |
| 订阅配额耗尽导致 429 | 中 | 实测 Pro 为 7 天窗口且易耗尽;UI 展示 429 的 `resets_at`,并支持自动降级到其他 Provider |
| 新增配置字段被归一化静默丢弃 | 中 | §5 改动清单作为 PR 检查项;新增 `clients_test.go` 同款的字段存活测试 |
| 快速连发触发偶发 400 | 低 | 限制该渠道并发;区分偶发 400 与字段级参数错误 400 |

## 9. Claude 侧结论(不做凭据复用的完整依据)

保留此节以免后续重复调研。

1. **凭据不可得**:Claude Code 的订阅令牌由 harness 运行时注入,**不落盘**。本机 Keychain 328 条 `Claude Code-credentials*` 条目中只有 MCP token。第三方程序没有可读取的对象。
2. **服务端已拦截**:有效订阅令牌调 `/v1/messages` 返回 400,错误信息明确指出该凭据仅授权用于 Claude Code。拦截为多层(令牌 scope + 客户端指纹 + UA + 行为分析),伪造 system prompt / UA / beta header 均无法绕过。
3. **条款明文禁止**:见 §1.2。
4. **产品边界**:由于订阅账号无法成为可用 Provider，CursorHub 不读取或展示本机 Claude 账号元数据；用户需要主动配置 Console API Key 或受支持云渠道。
5. **既有先例**:2026-03 Anthropic 向 OpenCode 发出法律要求迫其移除 OAuth 插件;2026-04-04 起订阅额度不再覆盖第三方 harness。

若未来 Anthropic 开放官方审批通道(其文档中的 "Unless previously approved" 暗示存在此通道),可重新评估。
