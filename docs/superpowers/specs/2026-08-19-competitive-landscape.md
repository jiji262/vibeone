# 同赛道竞品调研（2026-08-19）

方法：15 个 agent 五路并行扫 GitHub（`gh search` + `gh api` 核实 star/pushed_at）→ 70 个去重候选 → 深读 9 个（README + 目录结构 + issue 区真实抱怨）→ 1 个 critic agent 找覆盖盲区。所有 star 数与 issue 编号均为当日 `gh api` 实测，非记忆。

---

## 0. 三个必须先知道的结论

### 0.1 本项目 fork 自 leookun/cursor-byok，且 LICENSE 未改

已实证：

| 证据 | 内容 |
|---|---|
| `LICENSE` 第 3 行 | `Copyright (c) 2026 leookun` |
| 首个 commit | `f9ebae0 2026-08-05 feat: CursorHub 初始版本`（历史被压平） |
| `main.go` | 与上游逐字节相同（含 `package main` / `module cursor` / `EmbeddedResources`） |
| `internal/` | 上游 202 个文件中 168 个在本仓库同路径存在 |
| 目录 | `cursor-proxy-debugger` / `cursor-tab-server` / `prompt/` / `proto/` 结构一致 |

上游现状：**2402 star / 369 fork / MIT / 每月约 11 个版本 / 作者当天回 issue**。它免费且带广告变现。

两个后果：
1. **法务**：MIT 要求保留版权与许可声明。目前 LICENSE 首行仍是上游作者，分发形态（闭源 + License 收费）下的署名与来源披露是否到位，需要单独判定。
2. **舆情**：上游作者已置顶 issue #292：「这个工具好像被之前不少卖 cursor 破解的拿去二开了，logo 甚至都懒得改」。做付费闭源衍生品，被点名会直接吃社区反噬。

我们相对上游的净增量（这才是真正的产品资产）：
- 删：`internal/ads`、`internal/bridge/ad.go`、`window_author.go`（去广告去导流）
- 增：`internal/license`（激活码）、`internal/clients`（接管 CC/Codex/Claude Desktop）、`internal/backend/relay`（OpenAI↔Anthropic 互转）、`internal/modelcaps`、`internal/codexauth`
- 前端 IA 大幅扩展（上游只有 Home / Config / ModelConfig 三个 view，无 provider/model/client 三层概念）

### 0.2 我们身上有一个上游已修、我们没修的高危漏洞

**共享 CA 私钥随二进制分发。** 已实证：

- `internal/certs/ca.key` 被 git 跟踪，`ca.go:25-31` 用 `//go:embed` 编进二进制
- `internal/app/runner.go:66` 调 `certs.NewEmbeddedManager()`，即所有安装实例共用同一把根私钥
- 该根证书会被装进用户系统信任库

任何下载过本应用的人都能抠出私钥，为任意域名签发被所有用户系统信任的证书。

上游 2026-08-12 已修（issue #298 / PR #299 → `internal/certs/local_ca.go`）：首启动按安装实例生成 CA、私钥 `chmod 0600`、内置 `legacySharedCASHA256` 常量识别旧共享 CA 并自动轮换重装，还处理了「有 key 无 cert」的中断恢复分支。我们 fork 于 2026-08-05，在此之前。

代码 MIT，可直接移植，改动面局限在 `internal/certs` + `internal/app/runner.go`。

### 0.3 `applyCodex` 会静默清空用户的 `~/.codex/config.toml`

已实证：`internal/clients/codex.go:41` 的 `codexConfigForRelay` 用 `strings.Builder` 拼出**全新**一份 config.toml，`applyCodex`（第 78 行）`atomicWrite` 直接覆盖。用户的 `[mcp_servers]`、`approval_policy`、`sandbox_mode`、`[projects]`、自定义 profile 在点「接管」后从 live 文件消失。

同一个包里 `applyClaude`（`claude.go:72`）是合并写的——读 existing env 保留其他 key，还有 `TestApplyClaudeMergesEnvAndPreservesOtherKeys` 测试。只有 codex 路径是覆写，是历史遗留的不一致。

有 `backupFile` 兜底可手工恢复，但「用着用着 MCP 全没了」的投诉会直接打在付费产品的信任上。

---

## 1. 竞品全景

### 1.1 正面竞品（桌面 GUI + 接管客户端配置 + 本地 relay）

| 项目 | ★ | 栈 | 客户端数 | Cursor | 变现 | 威胁 |
|---|---|---|---|---|---|---|
| farion1231/cc-switch | 128,247 | Tauri2+Rust / React | 8 | ❌ | 免费 + 30 家中转 aff 广告墙 | 5/5 |
| musistudio/claude-code-router | 36,724 | TS / Electron+CLI+Docker | 10 | 名义上（仅 OpenAI-compat） | 免费 + 渠道联盟码 | 5/5 |
| leookun/cursor-byok（**上游**） | 2,402 | Go+Wails3+Vue3 | Cursor 系 | ✅ MITM | 免费 + 应用内广告 | 上游，非竞品 |
| router-for-me/EasyCLIProxyAPI | 1,307 | Tauri2+Rust / React19 | 11 | ❌ | 免费（无 LICENSE） | 高 |
| Yimikami/cursor-byok | 53 | Go+Wails3+Vue3 | Cursor | ✅ MITM | 免费 AGPL-3.0 | 中低 |
| dengmengmian/agentgate-ai | 29 | Rust+Tauri2 / React | 7 | ❌ | 免费 MIT | 功能高 / 市场低 |
| NOirBRight/CodexHub | 16 | — | 4 | — | — | 低（设计有料） |
| Ninthless/StackFerry | 13 | Rust+Tauri | 多 | ❌ | 免费 | 低（实现有料） |
| ballast-ai/token-station | 3 | Rust CLI | — | ❌ | 免费 | 低（设计有料） |

### 1.2 critic 找出的六个盲区（五路检索全都没扫到）

1. **CometixSpace/CCursor（Cursor++）**，148★，`npx @cometix/ccursor install`，闭源、npm 分发、已建 Hub + LinuxDO Connect 设备授权。**在 Cursor 扩展宿主内跑 BYOK server 直接拦 ConnectRPC——零 MITM、零 CA。** 作者在 linux.do 原帖（80+ 页）明说要收费。这是与我们最像的竞品。
2. **Sakana-yuyu/cursor-byok（"Cursor助手"）**，75★，上游最大二开 fork，功能面是我们的超集（多了 Explorer 子代理 / 视觉委派 / Cursor Task 状态同步），免费，中文社区分发。
3. **yuaotian/antigravity-proxy**（3,631★，作者即 go-cursor-help 26,226★ 的作者）+ **OpsinTech/AntigravityProxyLauncher**（92★，DYLD 注入 + FakeIP + MITM）。灰产流量已从 Cursor 迁到 Antigravity，我们的客户端矩阵少了这一格。
4. **BYOK-native IDE agent**：Cline 66,464★ / Continue 35,538★ / Kilo 26,925★ / Roo 24,330★。用户「想用自己的 key」最省事的答案是换 agent，不是给 Cursor 装中转。这是真正的机会成本对手。
5. **买断制先例**：BoltAI（$52–300 买断 + 一年更新，Mac 闭源）、TypingMind（$39–79）。品类不同但证明「闭源 BYOK 桌面 App 能收钱」，是定价直接参照系。发现渠道 byoklist.com。
6. **Cherry Studio**（50,766★）——中文桌面 BYOK 的实际霸主，多渠道管理经验可直接抄。

---

## 2. 护城河复核

### 2.1 站得住的

**没人做 Cursor 私有协议。** cc-switch 的 tracker（issue #1855）明写「把配置存在内部数据库而非文件里的工具（如 Cursor）需要另一套接入方式，进度更慢」，5 个 Cursor issue 全被合并关闭；CCR 只有一条 `cursor-compat.ts`（OpenAI chat/completions 简化路径，代码里直接 `console.warn("simplified-missing-context")`）；EasyCLIProxyAPI 全仓 grep `cursor` 只命中 `cursor: wait` 的 CSS；AgentGate 的 `tools/` 下没有 `cursor.rs`。

cc-switch issue #2242 里用户原话最能说明市场：「cursor-byok 支持 cursor 使用 deepseek 等第三方模型，但界面设计不好看；我更希望 CCSwitch 也支持 cursor，一个 CCSwitch 解决所有常用软件原生不支持第三方模型的问题。」——**需求被 128k star 的项目公开挂着做不了，而我们已经做完了。**

### 2.2 被证伪的

**「只有 MITM 能接 Cursor」是错的。** Cursor++ 在扩展宿主内做到同等的 Cursor BYOK + 完整 Agent 模式，零证书零 MITM，安装只要一条 npx。护城河的正确表述是「不依赖扩展宿主 API 稳定性、不改 Cursor 安装目录」这个工程取舍，不是「只有我们做得到」。

**「接管客户端配置文件」对 Claude Desktop 已不成立**——cc-switch 已经支持 Claude Desktop 并自动写入本地网关地址与鉴权令牌。这条差异点只对 Cursor 成立。

### 2.3 定价现实

赛道内**没有成功的付费先例**，正面竞品全部免费（cc-switch/CCR/EasyCLI/AgentGate/上游）。但基础设施和意图都已出现（Cursor++ 的 Hub + 设备授权、作者公开收费意图），窗口在关。

免费竞品的变现方式是**渠道联盟分成**（cc-switch README 前 200 行是 30 家中转商 aff 链接，CCR 的 provider preset 与赞助商一一对应）。这天然与「中立中继」冲突，是我们收费但不导流的立足点——前提是产品质量撑得住。

---

## 3. 可借鉴清单（按优先级）

### P0 — 修我们自己的洞（两条，都已实证）

| 动作 | 估工 |
|---|---|
| 移植上游 `internal/certs/local_ca.go`：首启动按实例生成 CA、私钥 0600、`legacySharedCASHA256` 检测旧共享 CA 自动轮换 | M |
| `applyCodex` 改成定向合并（只覆写 `model` / `model_provider` / `model_reasoning_effort` / `[model_providers.custom]`），参考 AgentGate `toml_merge.rs` | M |

### P1 — 竞品最痛的坑，我们改一次永久免疫

| 动作 | 来源与证据 | 估工 |
|---|---|---|
| 配置写入全面改 key 级 merge + `lastAppliedHash` 漂移比对，冲突时弹「合并/覆盖/放弃」 | CCR #1577（每次会话抹掉用户 statusLine）、#1602（用户 10 天攒 109 个 backup） | M |
| 「释放接管 / 卸载还原」显式入口：列出被托管文件清单 + 逐个还原 + 一键 release-all，卸载流程强制走一遍 | CCR #1647（卸载后官方 ChatGPT 仍指向已死的 127.0.0.1:3456）、#1580（用户原话「keeping my apps hostage」） | S |
| 还原升级成**语义还原**：只摘我们的托管键、填回原值，保留用户接管后的其他修改；漂移判定改按格式反序列化比较而非字节比较 | EasyCLI `configuration.rs` 的 15 个 `build_restored_*` + `agent_config_semantically_equal` | M |
| macOS Developer ID 签名 + notarize + staple；Windows EV/OV 签名。且用量 DB / 日志绝不落在 .app bundle 内 | CCR #1667（adhoc 签名致自动更新永久失效）、EasyCLI #143（usage.db 落在 Contents/MacOS 破坏签名密封） | M |
| 写配置前检查目标是否 symlink/hardlink（`nlink>1`），是则原地直写而非 rename；凭证文件 chmod 0600 | EasyCLI `write_agent_bytes`；目标用户普遍把 dotfiles symlink 出去 | S |

### P2 — 差异化功能（免费竞品有、我们没有）

| 动作 | 来源 | 估工 |
|---|---|---|
| 熔断器三态（Closed/Open/HalfOpen）+ 故障转移优先级队列 + 切换去重。关键不变量：**连通性探测绝不触碰熔断器**，熔断只由真实流量成败驱动 | cc-switch `circuit_breaker.rs`、StackFerry `stream_check.rs` | M |
| 渠道模型健康检查：对每个模型发最小流式请求，收到首个 token 即停，批量 + 进度 + Healthy/Failed 汇总，UI 明写「会产生极少量费用」 | EasyCLI `apiAccess.health.*` | M |
| 用量看板加「会话日志回填」数据源：增量解析 `~/.claude/projects/*/*.jsonl` 等，去重后并入同一张表，加 DataSourceBar 显示各源贡献 | StackFerry `session_usage.rs`；解决「不走 relay 时看板是空的」 | M |
| Provider 余额/套餐额度查询（现成接口清单：DeepSeek/SiliconFlow/OpenRouter/Kimi/GLM/MiniMax/火山），错误语义 keep-last-good | StackFerry `balance.rs` + `coding_plan.rs` | S |
| 别名编进推理档位：`xxx-sonnet-think` 与 `xxx-sonnet` 指向同上游不同档位，让用户在客户端下拉框直接选 | EasyCLI `aliases.effort.*` | M |
| Codex `apply_patch` 协议桥（freeform custom tool → `virtual_apply_patch` function tool → 改写回）。不做这层，第三方模型在 Codex 里「能聊天但不会编辑文件」 | CCR `docs/en/configuration/routing.md` | M |

### P3 — 工程与增长

| 动作 | 来源 | 估工 |
|---|---|---|
| provider 预设改「单一真源 JSON + codegen」，一份 JSON 同时生成 Go 结构体 / 前端常量 / README 表格，带 `--check` 进 CI。顺手把定价表从代码挪进数据层 | AgentGate `provider-catalog/` + `generate-provider-catalog.mjs`；直接消除 CLAUDE.md 自认的「Go/前端双写」风险 | M |
| 定价接 models.dev 自动同步 + 本地覆盖；成本计算改 Decimal 不用 float | StackFerry `model_pricing.rs` | S |
| 补 `.github/workflows/release.yml`：tag 触发三平台并行构建、macOS lipo universal、每产物 `.sha256` sidecar。**我们目前根本没有 `.github/` 目录** | Yimikami `release.yml` | M |
| Deep Link 一键导入（`scheme://v1/import?resource=provider&...`）+ 导入确认弹窗 | cc-switch `src-tauri/src/deeplink/`；渠道商可在充值页放「一键导入」按钮，是它把中转商变成分销渠道的关键 | M |
| 「从 cc-switch 一键导入」迁移对话框 + 承诺不覆盖对方数据 | StackFerry `CcSwitchImportDialog.tsx`；迁移成本才是存量用户不换的真正理由 | M |
| 托盘菜单按客户端分子菜单，标题直接写「Cursor · 渠道名」带用量摘要，点一下即切 | cc-switch；切渠道是日频动作，开窗是纯损耗 | S |
| Effect scope 双档：「仅从本 App 启动时生效」（launch wrapper，不碰全局配置）vs「系统默认」，**默认给新用户 launch-only** | CCR `profiles.md`；CCR 做对了解法但默认档选错（默认 global），我们抄解法 + 反转默认 | M |
| 请求日志三旋钮：`bodyCapture=all\|errors\|none`、`maxBodyBytes`、`successSampleRate` + 日切清理 | CCR `observability.md`；把我们已有的 facts-only 策略变成用户可见能力 | S |
| 「可复现问题包」导出：会话级开关捕获下一条请求，打包脱敏 zip（原始/转换后报文 + 路由决策 + 上游错误），UI 给 raw vs converted diff | AgentGate；我们切 facts-only 后手上没证据，这是不破坏隐私原则的解 | M |

### P4 — 抄「不要做什么」

| 反面教材 | 我们的对策 |
|---|---|
| cc-switch 的共享片段用 **denylist**（不在名单上就吸进共享），导致 Bedrock 的 key 串到别的渠道（#6546 至 v3.20.0 仍复现） | 改 **whitelist**：显式勾选要共享哪些 key |
| cc-switch API Key 明文入 SQLite，作者拒绝加密（#1108 开了半年） | 我们已用系统钥匙串——把它写进对比表 |
| cc-switch #5405「【泄密】半夜不停请求」8 条评论没有结论，因为用量统计没做到「按调用方 + 请求明细」下钻，双方都无法自证 | 请求明细必须能按调用方下钻，这是信任基础设施不是功能 |
| CCR/上游/EasyCLI 全靠 aff 链接或广告变现，README 是广告墙 | 无广告无导流是我们唯一能收费的道德基础，别为短期收入破例 |
| 上游 `history_disk.go` 把完整 request body + SSE 回流无上限写盘 | 我们已切 facts-only（31G→1.7G），保持 |

---

## 4. 立刻可做的验证（2 分钟）

```bash
npx @cometix/ccursor status
```

亲眼确认 Cursor++ 在不装 CA 的情况下能覆盖 Cursor 的哪几个功能（Tab 补全大概率仍不行）。这一条实测直接决定 MITM 路线的溢价能否成立。

---

## 5. 本次调研的已知局限

- `gh search` 对 **npm 分发 / linux.do 社区分发 / 中文命名**的项目结构性失明（Cursor++、Windsurf++ 都是靠 critic 二次检索才找到）。候选池因此偏向「有英文自我描述 + GitHub topic」的项目，收录了 3★ 的微型项目却漏了 148★ 的直接竞品。
- 闭源商业产品（BoltAI/TypingMind/Cursor++）只做了定价与形态层面的了解，未实测。
- 上游同源关系的**法务判定不在本次范围**——只核实了 LICENSE 首行与文件重合度，未做合规结论。
