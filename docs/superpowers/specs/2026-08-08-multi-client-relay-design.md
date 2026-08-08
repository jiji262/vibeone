# CursorHub 多客户端接入设计(合并 z-switch 功能)

日期:2026-08-08
状态:已评审通过,待实现计划

## 0. 背景与目标

z-switch(`~/codes/z-switch`,Tauri 2)为 Claude Code / Codex / Grok 三个 CLI 客户端提供 API 中转站一键切换:默认原子改写客户端配置文件,可选本地 `127.0.0.1:8899` 纯透传代理实现免重启热切换。

本设计将 z-switch 的能力合并进 CursorHub,目标:

1. 统一 Provider 池:一个中转站只录入一次,所有客户端共享。
2. CLI 客户端(V1:Claude Code、Codex)经本地中继接入,切换 Provider 免重启热生效。
3. 保留 z-switch 的核心交互爽点(卡片一键切、托盘切换)与安全机制(原始快照、写前备份、原子写)。

### 已确认的产品决策

| # | 决策点 | 结论 |
|---|---|---|
| 1 | 信息架构 | 统一 Provider 池 + 按客户端分配(不按客户端隔离) |
| 2 | 接入机制 | 仅中继模式;停用接管/退出应用时恢复客户端原始配置(不做 z-switch 的直连写入双模式) |
| 3 | 中继能力 | V1 同协议路由 + 模型映射;anthropic↔openai 协议互转留 V2 |
| 4 | V1 客户端范围 | Claude Code、Codex,及 Claude 桌面 App / VS Code 扩展 / 跳过引导三个联动开关;Grok 不进 V1 |
| 5 | 切换范式 | 每客户端一个主 Provider 一键切换 + 逐档位可覆写 |
| 6 | 商业策略 | 全部功能在现有激活闸门内 |
| 7 | 迁移策略 | 不做 ~/.z-switch 数据迁移,用户手动重建配置(冷启动摩擦由 3.6 的「现有配置收录」缓解) |
| 8 | 基座评估 | 评估过以 EasyAIConfig(Rust/Tauri)为基座反向合并,否决:其网关无流式/无 TLS 拦截/无模型映射,Go MITM 内核不可复用,前端为 42K 行单文件 vanilla JS;改为选择性吸收其三块资产(见 §9) |

## 1. 端口与服务形态

**共进程、共生命周期,不共端口。** 新增第三个监听 `relayListenAddr`,默认 `127.0.0.1:18081`。

| 监听 | 端口 | 语义 | 是否可承载 CLI 流量 |
|---|---|---|---|
| MITM 代理 | 18080 | HTTP 代理(CONNECT + 劫持 `*.cursor.sh`) | 否——CLI 发 origin-form 请求,与代理语义冲突 |
| Cursor backend | 18090 | Cursor 私有协议(`aiserver.v1.*` 约 90 条路由 + mock 端点) | 技术可行但不采用——CLI 的 URL 写死进客户端配置文件,必须与用户可改的内部端口解耦 |
| Relay ingress(新) | 18081 | OpenAI / Anthropic 兼容 HTTP | 是 |

路径前缀标识客户端(z-switch 已验证的模式):

- `POST /claude/v1/messages`(Anthropic 形态)
- `POST /codex/v1/responses`、`POST /codex/v1/chat/completions`(OpenAI 形态)
- `GET /healthz`

「启动服务」开关统一起停三个监听;激活闸门在现有两处(路由守卫 + `StartProxy`)不变,relay 同受闸门约束。

## 2. 概念模型

三层结构,前两层为现有模型,原样不动:

```
Provider(统一池,「模型接入」页维护,权威状态)
  └─ Model(逐模型调参:endpoint / thinking effort / extra params / token 上限)
       └─ ClientBinding(新,每客户端一份)
            ├─ enabled            接管开关
            ├─ primaryProviderID  主 Provider(一键切换的对象)
            ├─ tierOverrides      逐档覆写:档位别名 → {providerID, modelID}
            └─ integrations       Claude 桌面 App / VS Code 扩展 / 跳过首次引导
```

档位与客户端相关:Claude Code 为 haiku/sonnet/opus/fable 四档,Codex 为单档(main)另加客户端专属字段 `reasoningEffort`。「跟随主 Provider」的自动匹配规则:在主 Provider 的已启用模型中按模型 ID 关键词(haiku/sonnet/opus/fable)匹配对应档;无命中的档回退到该 Provider 首个启用模型。

- **Cursor 不进 ClientBinding 体系**:保持现状(MITM 接入,模型清单 = 全部渠道投影)。V2 再评估统一。
- **官方账号语义**:中继模式下「切回官方」=「停用接管」——恢复原始快照,客户端直连官方。不引入 z-switch 的官方账号卡片实体。开启接管前若检测到 Codex `auth.json` 含 OAuth 登录材料(tokens / access_token / refresh_token / id_token,或 auth_mode 非 apikey),提示用户"登录态将被快照保存,停用接管时找回"。
  - **限定(2026-08-08 补,见[本机账号渠道设计](2026-08-08-local-account-provider-design.md) §2.3)**:本条约束的是 ClientBinding 层——客户端侧不做「官方账号」卡片。官方账号额度另可作为**上游 Provider** 被 relay 消费(Plan 4),二者正交、不互斥;但同一时刻 `~/.codex/auth.json` 的权威持有者唯一。因此「官方 ⇔ 停用接管」不是全局二分,仅在客户端配置层成立。
- 协议兼容约束:Claude Code 只能绑定 anthropic 型 Provider,Codex 只能绑定 openai 型 Provider(V1 无协议互转)。

## 3. 界面与交互

### 3.1 导航

`01 总览 / 02 模型接入 / 03 客户端接入(新) / 04 功能介绍`。

### 3.2 「03 客户端接入」列表页

每客户端一行卡片,风格对齐 `ModelConfig.vue` 的 Provider 行:

- 状态脊线:绿 = 接管中,灰 = 未接管,红 = 接管异常(外部漂移/服务未运行);
- 客户端图标、名称、当前主 Provider 名、已映射档位 chip、中继活跃度("最近请求 N 秒前");
- 接管开关(Switch)、进入详情按钮。

**空态设计**:首次进入不显示空表,而是本机检测结果——已安装客户端(探测 `~/.claude`、`~/.codex` 存在性)显示"检测到,可接管";未安装的显示灰卡 + 官方安装链接。

### 3.3 客户端详情页(`/client-editor?id=claude-code`)

复用 `/model-editor` 左右分栏模式(340px | 1fr):

- **左栏(sticky)**:接管开关、中继地址(只读)、集成开关(仅 Claude Code:桌面 App / VS Code 扩展 / 跳过引导)、「恢复官方配置」按钮、「检测并修复」按钮。
- **右栏·主 Provider 选择器**:统一池中协议兼容的 Provider 以卡片列出,点卡即切,热生效无需重启客户端。
- **右栏·档位映射表**:
  - Claude Code:haiku / sonnet / opus / fable 四档;
  - Codex:单档 + reasoning effort;
  - 每档默认「跟随主 Provider」(切主时按模型名启发式自动匹配预填,可改);
  - 可展开覆写为任意兼容渠道模型;覆写档显示「已覆写」徽标,切主 Provider 时覆写保持不变。徽标保证覆写可见性,防止"切了没生效"的困惑;
  - **别名对照展示**:每档同时显示写入客户端的稳定别名与当前真实指向,如 `cursorhub-sonnet → code.sora.locker / claude-sonnet-4-6`,消除用户在客户端里看到别名时的困惑。

**首次接管流程(向导式,三步)**:

1. **收录现有配置**:读取客户端 live 配置(如 `~/.claude/settings.json` 的 `ANTHROPIC_BASE_URL/KEY`);若与统一池中某 Provider 匹配则预选其为主 Provider;不匹配则提示"检测到现有第三方配置,一键收录为新 Provider"(预填 URL/Key,用户确认后入池)。这是决策 7(不做 z-switch 数据迁移)下的冷启动缓解:最常用的 Provider 天然从客户端配置里来。
2. **选主 Provider + 确认档位映射**(默认预填,通常直接下一步)。
3. **应用并验证**:写入接管配置后自动发一条真实流式测试请求(复用现有 Provider 测试能力),显示首字延迟与回包片段——打通即证明生效,用户无需去客户端里手动验证。

**外部漂移检测**:接管期间每次写盘前(及定期轮询时)校验 live 文件是否仍与预期一致;发现被外部工具(z-switch 残留、手工编辑)改动时,列表页脊线转红,详情页给出"配置被外部修改"提示与二选一动作:重新应用 / 停用接管。

### 3.4 总览页与状态条

- 请求链路图 `A · CLIENT` 从硬编码 "Cursor" 改为多客户端聚合(显示已接管客户端数);
- 状态条增加中继地址展示。

### 3.5 托盘

增加每客户端子菜单:列出该客户端可用的 Provider,CheckMenuItem 勾选当前主 Provider,点击即热切(z-switch 托盘切换的移植)。

### 3.6 「02 模型接入」增强:Provider 预设目录

新增 Provider 时提供预设下拉(数据来自 EasyAIConfig 的 62 条 Provider 目录,含 BaseURL/协议/区域/兼容性元数据,纯静态数据搬运),选中预设自动填 BaseURL 与类型,用户只需填 Key。降低统一池的录入成本,亦服务 3.3 的收录流程(按 BaseURL 反查预设命名)。

### 3.7 关键用户旅程(设计依据)

Persona:已激活用户,同时用 Cursor + Claude Code + Codex,持 2-3 个中转站 Key。JTBD:所有 AI 编码工具用上自己的渠道,切换不打断工作流。

| 阶段 | 关键时刻 | 情绪风险 | 对应设计 |
|---|---|---|---|
| 发现 | 打开「客户端接入」页 | 空表困惑 | 3.2 空态安装检测 |
| 首次接管 | 录入成本 / "会不会弄坏我的配置" | 畏惧 | 3.3 收录现有配置 + 快照提示("接管前配置已快照,可随时恢复") |
| Aha | 首次切换后确认生效 | 不信任("真切了吗?") | 3.3 验证测试 + 3.2 活跃度信号 |
| 日常 | 一键切/托盘切 | — | 3.3 主 Provider 卡片、3.5 托盘 |
| 异常 | 客户端突然报错 | 恼怒、归因困难 | 3.3 漂移检测、4.5 启动自愈、「检测并修复」 |
| 退出 | 停用接管 | 担心回不去 | 恢复后明示"已恢复至接管前配置(快照于 <日期>)" |

## 4. 技术架构

### 4.1 稳定别名(热切换的关键设计)

z-switch 热切的最大限制:模型名已落盘进客户端配置,切到模型名不兼容的上游即失效。本方案的解法:**写进客户端配置的模型名是稳定别名,永不改变;别名 → 渠道模型的映射存在 config.yaml,切换只动映射,零磁盘客户端侧 IO**。

- Claude Code(`~/.claude/settings.json`,只合并 env 段,保留 statusLine/hooks/permissions 等):
  - `ANTHROPIC_BASE_URL=http://127.0.0.1:18081/claude`
  - `ANTHROPIC_MODEL=cursorhub-sonnet`、`ANTHROPIC_DEFAULT_HAIKU_MODEL=cursorhub-haiku`、`ANTHROPIC_DEFAULT_SONNET_MODEL=cursorhub-sonnet`、`ANTHROPIC_DEFAULT_OPUS_MODEL=cursorhub-opus`、`ANTHROPIC_DEFAULT_FABLE_MODEL=cursorhub-fable`
  - `ANTHROPIC_AUTH_TOKEN=cursorhub-relay`(固定占位符,兼作「检测并修复」的识别标记)
- Codex(`~/.codex/auth.json` + `config.toml` 双文件):
  - `base_url=http://127.0.0.1:18081/codex/v1`、`model=cursorhub-main`、`wire_api="responses"`(固定)、auth 写占位 key。

代价(接受):客户端 UI 状态栏显示别名而非真实模型名。

### 4.2 新增组件(均在现有进程内)

| 组件 | 位置 | 职责 |
|---|---|---|
| Relay ingress | `internal/backend/relay`(新) | 监听 18081;按路径前缀识别客户端;解析 body 将别名替换为渠道真实模型 ID;注入渠道鉴权头(anthropic 按 x-api-key / authorization,openai 恒 Bearer);应用渠道级调参(extra params 合并、token 上限),与 Cursor 路径行为一致;SSE 流式直通不缓冲;复用 `config.Manager` 热加载与 `providerStreamIdleTimeout`;剔除逐跳头与客户端鉴权头 |
| Client takeover | `internal/clients`(新) | 表驱动客户端适配器(仿 `internal/cursor/settings.go` 的 Apply/Clear 模式):apply / restore;首次接管前原始快照存 `~/.cursorhub/clients/original/`;每次写盘前备份到 `~/.cursorhub/backups/`;全部走原子写;Claude 只合并 env 段;Codex 双文件写 + 失败回滚;live 文件非法 JSON 时拒绝写入绝不覆盖 |

**Plan 2 前置约束(2026-08-08 补,Plan 4 依赖)**:Codex 接管会把 live `~/.codex/auth.json` 写成占位 key,真实 OAuth 登录材料仅存在于 `~/.cursorhub/clients/original/` 快照中。Plan 4(本机账号渠道)要把该登录态用作上游凭据,因此 Plan 2 的快照实现必须满足两条:

1. Codex 快照**完整保留 `tokens` 段**(`id_token` / `access_token` / `refresh_token` / `account_id`),不得像 z-switch 那样只留可还原的最小子集;
2. 快照对 Plan 4 的 `internal/codexauth` **可读**,且约定 `internal/codexauth` 是该文件的唯一权威读取方——接管与本机账号渠道同时开启时,不得出现两条链路各自解析、各自刷新的竞态。

不满足这两条,Plan 4 落地时 Plan 2 的快照/回滚设计需返工。
| ClientBinding 配置 | `internal/backend/server/config/types.go` 扩展 | `Config.Clients`(map,key = 客户端 id)+ `Config.RelayListenAddr`;**必须进 Config struct**(归一化回写会静默丢弃未知字段);前端 `frontend/src/state/appState.js` 同步镜像 + 校验 |

### 4.3 Codex wire_api 处理

客户端侧固定写 `wire_api="responses"`;绑定渠道为 chat 形态(`OpenAIEndpoint=/v1/chat/completions`)时,relay 做 responses→chat 定向转换(OpenAI 家族内互转,边界已知)。这样切换不同形态渠道也无需重启 Codex。实现计划阶段需对照 `internal/backend/agent/model` 现有转换代码确认可复用面,并参考 EasyAIConfig 的转换矩阵实现(§9,含 SSE 与错误体翻译,有 22 个单测可对照移植)。

### 4.4 路由解析

请求进入 relay → 路径前缀定位 ClientBinding → 别名查 tierOverrides(命中覆写用覆写,否则用主 Provider 对应档模型)→ 得到 `{providerID, modelID}` → 从 `config.Manager.Current()` 取渠道连接参数。不引入渠道 hash(relay 按 providerID + modelID 直接寻址,避开 `modelchannel` 的 hash 漂移问题)。

### 4.5 生命周期与容错

1. 启动服务 = 18080 + 18090 + 18081 三监听一起起;启动时对所有 `enabled` 客户端重新 apply(幂等,兼作崩溃残留自愈)。
2. 停止服务 / 退出应用 → 自动 restore 所有被接管客户端(与 `ClearCursorSettings` 语义一致)。
3. 「检测并修复」按钮:检测客户端配置里的 localhost 残留 + 占位 key,一键恢复原始快照。
4. `relayListenAddr` 变更需重启服务(与现有两个 listenAddr 一致);变更后需对已接管客户端重新 apply。

## 5. 数据模型(config.yaml 扩展示意)

```yaml
relayListenAddr: 127.0.0.1:18081
clients:
  claude-code:
    enabled: true
    primaryProviderId: ab12cd34ef56
    tierOverrides:
      haiku: { providerId: ff00aa11, modelId: some-cheap-model }
    integrations:
      vscodeExtension: true
      desktopApp: false
      skipOnboarding: true
  codex:
    enabled: false
    primaryProviderId: ab12cd34ef56
    reasoningEffort: high
```

前后端镜像:`normalizeClientBinding()` / `validateClients()` 加入 `appState.js`,与 Go 侧 `NormalizeConfig` 一一对应(双侧同步铁律沿用)。

## 6. 非功能要求

1. i18n:新增文案入 `zh-CN` 后 `npm run build --scan` 重扫 catalog,补 `en-US / ja-JP / ru-RU` 翻译。
2. 主题:全部新界面走纸墨双主题 CSS 变量,禁止裸 hex,方角 + shadow-print。
3. 验证基线:`go build ./... && go test ./...`、`cd frontend && npm run build`、`git diff --check`。
4. 产品原则不变:无广告、无遥测、更新仅手动触发。

## 7. 分期

- **V1**:第 1–6 节全部(Claude Code + Codex 接管、relay ingress、档位映射与覆写、首次接管向导与现有配置收录、验证测试与活跃度信号、外部漂移检测、Provider 预设目录、托盘切换、三个 Claude 联动开关、快照/备份/修复)。
- **Plan 4(V1 之后)**:本机 Codex 官方账号作为上游 Provider 接入,详见[本机账号渠道设计](2026-08-08-local-account-provider-design.md)。硬依赖 Plan 1 合入主干;界面部分建议与 Plan 3 同期实现,避免 Provider 编辑界面改两遍。Claude 官方订阅经实测与条款双重否决,不做凭据复用。
- **V2**:anthropic↔openai 协议互转(Claude Code 接任意 OpenAI 渠道)、Grok 接入、Cursor 纳入按客户端分配体系。

## 8. 风险清单

| 风险 | 缓解 |
|---|---|
| 客户端 UI 显示别名模型名 | 产品上接受;3.3 档位映射表提供别名→真实模型对照展示 |
| responses→chat 转换是 V1 最重的新代码 | 流式(SSE)测试覆盖先行;对照现有 `agent/model` 转换代码复用 |
| 写用户 `~/.claude` / `~/.codex` 配置是高敏感操作 | 快照 + 备份 + 原子写三件套先于流量接入落地;非法 JSON 拒写 |
| Config 归一化回写丢未知字段 | 新字段必须同步进 Go struct 与 appState.js,作为 PR 检查项 |
| 与 z-switch 并存互踩(两者都写客户端配置) | 3.3 外部漂移检测主动发现;文档明确提示用户停用 z-switch;修复按钮可恢复 |

## 9. 吸收 EasyAIConfig 的资产清单

评估结论(决策 8)详见会话记录;以下三块以「参考/搬运」方式进入本方案,不改变基座:

| 资产 | 来源(`~/codes/EasyAIConfig`) | 用途 | 成本 |
|---|---|---|---|
| 四向协议转换矩阵(anthropic↔openai-chat↔responses↔gemini,含请求/响应/SSE/错误体) | `src-tauri/src/provider_router.rs:2873-4172`(约 1400 行 Rust,22 个单测) | V1 responses↔chat 转换照抄逻辑翻成 Go;V2 anthropic↔openai 互转蓝本 | 1-2 周(V1 只需其子集) |
| 62 条 Provider 预设目录(BaseURL/协议/区域/兼容性元数据) | `src/lib/provider-catalog.js`(604 行纯数据) | 3.6 预设下拉 | 1 天 |
| 客户端配置写入规则与回归测试选题(同 URL 多 Key、非破坏合并、config-editor 保存行为等) | `src-tauri/src/codex.rs` / `config.rs`、`tests/*.test.js` | V1 takeover 实现对照;V2 扩 OpenCode/Gemini CLI 时直接抄格式 | 按需参考 |

注意:EasyAIConfig 的网关本体(无流式、blocking 模型)与前端(单文件 vanilla JS)**不搬**。
