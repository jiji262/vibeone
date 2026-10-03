# 2026-09-09 产品与技术评审：本轮未处理项

本轮跑了两次评审（改名 diff 审计 + 产品/技术审计）。已确认的问题里，
前端 UX + i18n、配置/路径/权限、可靠性/updater/日志、usage + cursor 信任
四组由并行 agent 当场修掉；**本文只记录本轮不做的那些**，避免丢失。

每条格式统一为「问题 / 证据 / 建议」。证据都是本次亲自读代码或跑命令核实过的，
核实不成立的已经剔除（见文末「查证后剔除」）。

---

## 1. macOS 未公证，新用户装完打不开（P0）

**问题**：下载 DMG 的用户首次打开会看到「VibeOne 已损坏，无法打开」，弹窗只有「移到废纸篓」。
这是当前唯一的、100% 复现的新用户流失点。

**证据**：
- `build/darwin/Taskfile.yml:207` 的 `codesign:adhoc` 只做 `codesign --force --deep --sign -`（ad-hoc）。
- `grep -rn "notarytool\|stapler" .` 全仓无命中 —— 从没做过公证。
- 兜底脚本 `build/dmg-extras/提示损坏？点我.command` 自身也在隔离区，双击同样被 Gatekeeper 拦。

**建议**：阻塞在「还没有 Developer ID Application 证书」，买证书之外的全部步骤已写成可执行方案，
见 `docs/superpowers/specs/2026-09-09-macos-notarization.md`。在那之前 README 的
「macOS 首次运行」一节是唯一的用户可用出路。

---

## 2. 两套并行的用量产品，数据与词汇都不一样

**问题**：应用里有两个「用量」入口，数据源不同、口径不同、词汇不同，用户无从判断该信哪个。

**证据**：
- 侧栏「用量」→ `/usage` → `frontend/src/views/UsageLocal.vue`，读 usage.db
  （KPI + 趋势 + 热力图 + 分布环 + 详细记录）。
- Cursor 页内标签 → `/clients/cursor/usage` → `frontend/src/components/usage/UsagePanel.vue`，
  读 `appState.homeMetrics`，源头是 `internal/bridge/metrics.go:114`
  `historymetrics.LoadUsageSummary(appdata.UsageFilePath())`，即
  `~/.vibeone/history/usage.json`，由 MITM 转发路径 `internal/backend/forwarder/usage_store.go` 写出。
- 词汇不一致：UsagePanel 只有「输入 / 输出 / 缓存读取 / 复制 CSV」，
  UsageLocal 是费用、会话、请求、模型分布那一整套。
- **桥已经搭了一半**：`internal/app/usage_agent_collection.go:40` 注册了
  `legacy.New(appdata.UsageFilePath())`，source id `vibeone-legacy`
  （`internal/usage/collector/legacy/collector.go:18`）——usage.json 其实已经被采进 usage.db 了。

**建议**：选一个真源，推荐 usage.db。usage.json 已在采集链里，缺的是：
① 给 usage.db 的筛选器补 Cursor 维度（`vibeone-legacy` 作为一个 source/client 可筛）；
② Cursor 页的「用量」标签改成跳 `/usage?client=cursor`（路由注释里已经预留了这个翻转，
见 `frontend/src/router/index.js` 「后端补上客户端维度后能原地翻转」）；
③ 删掉 `UsagePanel.vue` 与 `historymetrics` 的展示链路。
注意 usage.json 是**按天聚合的快照**，没有 per-request 事实，翻转前要确认
Cursor 维度在 usage.db 里能给出等价或更好的粒度，否则是功能倒退。

---

## 3. 用量设置整块后端能力没有任何界面

**问题**：`UsageService` 暴露了完整的设置面，前端也写好了状态层，但没有任何 Vue 组件消费它 —— 用户改不了。

**证据**：
- 后端方法齐全（`internal/bridge` 的 `UsageService`）：`GetUsageSettings`、`UpdateUsageSettings`、
  `SetUsageAgentEnabled`、`SetUsageOTelEnabled`、`CheckUsagePriceCatalogUpdate`、
  `ExportUsage`、`DeleteUsage`、`GetUsageHealth`。
- 前端状态层 `frontend/src/state/usageSettings.js` 把它们全都包好了
  （`settings` / `saveSettings` / `setAgentEnabled` / `setOTelEnabled` /
  `checkPriceCatalogUpdate` / `exportData` / `remove`）。
- `grep -rn "usageSettings" frontend/src --include="*.vue"` **零命中** —— 这个模块没有任何 UI 消费者。
- 对照：扫描控制是通的（`usageScanModel.js` 被 `UsageLocal.vue:22` import），所以不是"整块没接"，
  而是恰好设置这一块漏了。

**受影响的用户能力**：开关采集 agent、开关 OTel、增删自定义 source root、
改扫描间隔与回填天数、改模型别名、手动检查价格表更新、导出用量、删除用量。
其中「删除用量」的缺失还意味着用户没有清数据的出口。

**建议**：在设置页加一个「用量」分区，直接消费 `usageSettings.js`（状态层已经写好并做了乐观更新
与 rebase，不用重写）。优先级：OTel 开关 + source roots + 删除 > 导出 > 价格表更新。

---

## 4. 本机端口无认证、无 Origin 校验，浏览器页面可 CSRF

**问题**：四个本机端口都只靠「绑在 127.0.0.1」做防护。绑回环挡得住局域网，
**挡不住用户浏览器里任意一个网页**：跨站的简单请求（`Content-Type: text/plain`，无预检）
能直接打进来。后果是任意网页可以消耗用户的 API 额度，或触发本机行为。

**证据**：
- 端口：`internal/backend/server/config/types.go:18-24` —— 18090 后端（Cursor 私有协议）、
  18080 MITM 代理、18081 relay；`internal/usage/otel/config.go:15` —— 18082 OTel。
- relay 路由无任何认证中间件：`internal/backend/relay/host.go` 的 `registerRoutes` 只挂了
  `/claude/` 与 `/codex/`，`NewHost` 里没有 auth wrapper。
- 入站凭据是**剥掉**而不是**校验**：`internal/backend/relay/forward.go:34`
  `strippedAuthHeaders = []string{"Authorization", "X-Api-Key", "Api-Key"}`，
  随后 `claude.go` / `codex.go` 用 `provider.APIKey` 重新签发上游请求 —— 典型的 confused deputy。
- 处理器不校验 Content-Type：`internal/backend/relay/claude.go` 的 `forwardClaudeRequest`
  直接对 body 做 `json.Unmarshal`，Content-Type 是什么都无所谓 → 满足 CORS 简单请求条件，无预检。
- 18090 同样没有 Origin/Referer 检查：`internal/backend/host.go:330` 的中间件链只有
  `Recover / ServerContext / PolicyMiddleware / ErrorEncoder`。
- **反例（说明这是可做的）**：OTel 接收端有 token 头
  `X-VibeOne-Usage-Token`（`internal/usage/otel/config.go` 的 `DefaultTokenHeader`），
  已经是四个端口里唯一带认证的。

**建议**：按 OTel 的做法统一：启动时生成一个进程本地随机 token，写进各客户端配置
（relay 的占位 key `vibeone-relay` 正好是现成的载体位），服务端校验；
同时对所有入口加 Origin/Sec-Fetch-Site 拒绝（有 `Origin` 头且非空一律拒 —— 本机 CLI 客户端不会带它）。
Origin 检查是几十行就能上的止血，token 是彻底解法。

---

## 5. 更新包没有独立签名

**问题**：自动更新只校验 SHA-256，而 checksum 与安装包来自**同一个来源**。
来源被攻陷（GitHub 账号被盗、release 被替换）时，攻击者同时改包和改清单，校验照样通过。

**证据**：
- `internal/updater/download.go` 从 `buildinfo.UpdateBaseURL + "update.json"` 拉清单，
  `UpdateBaseURL = "https://github.com/jiji262/vibeone/releases/latest/download/"`
  （`internal/buildinfo/buildinfo.go:7`）；安装包 URL 也来自同一份清单。
- 全包无签名验证：`grep -rn "ed25519\|Signature" internal/updater/*.go`（排除测试）零命中。
- 对照：价格目录走的是 Ed25519 + 内嵌公钥 + key ID 轮换表
  （`internal/usage/pricing/trust.go`）—— 同一个仓库里，价格表比可执行文件管得严。

**已在本轮修掉的那半**：原来 `expectedChecksum != ""` 才比对，清单漏写 checksum 等于不校验；
现在 `downloadUpdate` 开头 `assetChecksum(info.Asset) == ""` 直接返回 `errAssetChecksumMissing`。
剩下的签名缺口不受影响。

**建议**：把价格目录那套搬过来 —— release 时用离线私钥对 update.json 签名，
客户端用内嵌公钥 + key ID 轮换表验证，与 `trust.go` 共用同一套 envelope 结构。
与第 1 条（Developer ID 证书）可以合并成一次「发布链路可信化」的工作。

---

## 6. 授权指纹含主机名，改机器名就多占一个名额

**问题**：改 Mac 名称、或换网络后 DHCP 改了主机名，设备指纹就变，服务端当成一台新设备，
用户白白多占一个授权名额。

**证据**：`internal/license/fingerprint.go` 把 `host:` + `os.Hostname()` 计入指纹，
而同一文件的注释写着「指纹必须跨重启与升级保持稳定：一旦变化服务端就当成一台新设备，会多占一个名额」——
**实现与自己的注释矛盾**。同函数里的 `machine:`（`cursor.GetDeviceID()`）才是稳定源。

**建议**：主机名从指纹里去掉。`machine:` 取不到时再退回主机名（并在日志里标注降级），
不要把易变项无条件混进稳定标识。改动会让存量设备指纹漂移一次，需要配合服务端一次性重算或放宽名额。

---

## 7. 超出本仓自己硬上限的巨型文件与函数

**问题**：`CLAUDE.md` 写明「函数 ≤ 50 行；文件 ≤ 300 行」，实际大面积突破，
改动风险和 review 成本都被抬高。

**证据**（`find internal -name "*.go" ! -name "*_test.go" | xargs wc -l`）：
- 超 300 行的非测试文件 **68 个**。
- `internal/backend/forwarder/service.go` **3887 行**。
- `internal/backend/agent/bridge/exec/bridge.go` 3132 行、
  `internal/backend/agent/model/openai.go` 2331 行、`anthropic.go` 2093 行。
- `internal/backend/host.go` 的 `rebuildLocked` 单函数 **655 行**；
  `anthropic.go` 的 `Stream` 586 行、`openai.go` 的 `streamResponses` 777 行。
- `internal/usage/store`：170 个文件、22902 行、`*Store` 上挂 **115 个方法**（其中 53 个导出）。

**建议**：不做无差别重构。按「下次动到哪块就顺手拆哪块」推进，优先
`rebuildLocked`（655 行且是启动/退出竞态的现场，已经出过事故）与 `service.go` 里按职责可切的段落。
`internal/usage/store` 的 115 个方法应按领域切成若干接口（查询 / 摄入 / 维护 / 迁移），
调用方依赖窄接口而不是整个 `*Store`。

---

## 8. 已退休的后台 usage agent 注册代码仍在发布物里

**问题**：后台 agent（launchd LaunchAgent / Windows 计划任务）已经被 in-process runtime 取代，
桌面端每次启动都会主动**注销**它，但完整的**安装**代码路径还在，而且还留着一个能重新装回去的 CLI 入口。

**证据**：
- 退休是明确的：`internal/app/usage_desktop.go:78` 把 `reconcileAgent` 接到
  `retireBackgroundAgent`，其实现（`internal/app/usage_inprocess_start.go:84`）无条件调
  `cleanup.Uninstall`，注释写着「removes a LaunchAgent/Task registration left by an older build」。
- 安装侧仍在：`internal/usage/agent/installer*.go` 共 **2131 行**（darwin/windows/other 三分支
  + health + transaction + 测试），`InstallUsageAgent` 仍由 `internal/app/usage_modes.go:32` 挂在
  `--usage-agent-install` 命令行参数上 —— 跑一次就把刚被退休的注册装回去，
  与 in-process runtime 抢同一个数据库的 leader 锁。
- 注意：**卸载路径必须保留**（老版本留下的注册要靠它清掉），要删的只有安装侧。

**建议**：先删 `--usage-agent-install` 这个入口（`usage_modes.go` 的 `installAgent` 与
`agent.UsageAgentInstallArgument` 分支），把 `Installer.Install` 的可达性收窄到
`Cleanup.reconcileLocked` 的 `desired=true` 分支；确认该分支在桌面端永远不会被走到之后，
再整体删掉安装侧代码与对应测试。`docs/spec/common-mistakes.md` 里那几条 launchctl 的教训要保留，
它们对未来任何包装系统命令的代码仍然有效。

---

## 9. 请求热路径零测试

**问题**：`internal/mitm`（MITM 代理，Cursor 全部流量的入口）与 `internal/netproxy`
（出站代理解析，所有上游连接共用）**一个测试文件都没有**。

**证据**：`find internal/mitm internal/netproxy -name "*_test.go"` 空输出；
两个包合计 1662 行非测试代码。
对照：`internal/backend/relay`、`internal/usage/*` 测试密度都很高，所以这不是仓库习惯问题，是漏了。

**建议**：先补两类最便宜、回归价值最高的：
① `netproxy` 的 `parseDarwinProxyOutput` / `httpproxy` 规则解析 —— 纯函数，
表驱动即可，`alwaysNoProxyList` 的回环豁免必须钉死（漏了会把本机中继请求送回自己）；
② `mitm` 的 `ProxyServer.Start`/`Shutdown` 生命周期与端口占用分支 ——
`docs/spec/common-mistakes.md` 已经记过「退出钩子与启动流程不串行」的真机事故，
但那条修复的断言打在 `listenWithRetry` 上，mitm 侧同构逻辑仍无覆盖。

---

## 查证后剔除

- **「README 的 cursor-agent CLI 支持」不是遗漏而是虚假宣传**：全仓对 `cursor-agent` 的引用只有
  `internal/backend/server/upstream/mocks.go` 里一个 Statsig 特性开关常量名，没有任何 CLI 接入代码。
  代理是写进 Cursor 编辑器 `settings.json` 的 `http.proxy`
  （`internal/cursor/settings.go:154`），CLI 不读这份配置。该条已在本次 README 重写中删除。
