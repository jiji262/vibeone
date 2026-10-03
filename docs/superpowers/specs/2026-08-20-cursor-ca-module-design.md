# Cursor CA 证书模块设计（2026-08-20）

状态：待用户审阅
关联：[上游同步记录](../handoff/2026-08-19-upstream-sync.md)（08-19 落地的每安装实例独立根 CA）

本设计经过 6 个只读 agent 对代码逐条核实 + 1 轮对抗性查漏，59 条初始断言被证伪或部分证伪。
下文每条技术断言都标注了 `文件:行号`；标注「实测」的结论由本机命令验证过。

---

## 0. 与已批准设计的差异（请重点看这节）

初版设计在核实后有两处**改动了你已经选定的选项**，理由都是「原方案在系统层面做不到」：

### 0.1 「指纹漂移自动静默修复」→ 改为常驻的「重新安装证书」按钮

你选的是自动静默修复。核实结论是它**做不到**，而且做出来也不可靠：

| 障碍 | 证据 |
|---|---|
| 修复必然弹系统授权框 | macOS `security add-trusted-cert`（`internal/cursor/darwin_cert.go:107-115`）、Windows 提权 `certutil -addstore`（`internal/cursor/windows_cert.go:172`） |
| 「用户取消」与「真失败」区分不了 | 实测 `security error -60006` 文本走 `SecCopyErrorMessageString` 会被本地化，英文子串匹配在非英文 macOS 上必然失效 |
| 自动修复会 no-op | `darwin_cert.go:131` 的 `if installed { return nil }`：证书已在库时直接返回，漂移提示会常驻不消 |

**改为**：漂移检测保留（就是你要的「按 CN 枚举」能力），但不自动执行安装。检测到当前指纹不在信任库时，卡片显示「需要重新安装」+ 一个按钮。孤儿证书单独列为只读的 `Orphans` 列表。

净效果与你的意图一致（能检测、能清理），少掉一整套不可靠的自动分支。

### 0.2 「从信任库推断用户是否同意过」→ 删掉这个需求

初版用「信任库里有没有我们的旧证书」来推断用户同意过。核实后发现这是自造需求：

**按钮本身就是同意。** 按钮可用性只依赖 `Trusted`，不需要「同意过」这个概念。删掉它省掉一整个推断分支。

顺带：`ProxyState.CursorSettingsApplied`（`internal/client/lifecycle.go:18`）是个**已经死掉**的持久化字段 —— 经 `proxy:state` 事件抵达前端并写进 localStorage（`appState.js:986/1197/1244`），但全前端无任何组件消费它（grep 仅 3 行，全是赋值）。本次顺手删掉。

**其余你选定的都保留**：完全解耦 ✓、证书模块放 Cursor 页 ✓、macOS + Windows ✓、一次做完 ✓、按 CN 枚举能力 ✓。

---

## 1. 动机

### 1.1 现状问题

证书安装绑死在启动服务里。`internal/client/lifecycle_start.go:105` 在 MITM 代理起来后调 `ApplyCursorSettings()`（`internal/client/cursor.go:12-48`），它按序做五件事：

```
EnsureCACertFile → EnsureLegacySharedCACertRemoved → switch GOOS{ EnsureCACertInstalled;
  darwin 额外 SetSystemNodeExtraCACerts } → WriteUserProxySettings → setCursorSettingsApplied(true)
```

由此产生四个问题：

1. **无解释的系统弹窗**：用户点「启动服务」，看到的是一个没有任何上下文的 macOS 钥匙串授权框 / Windows UAC。前端对证书**零感知**（`grep -rniE "cert|证书|caCert" frontend/src/` 无命中）。
2. **证书失败连带阻断其他客户端**：ApplyCursorSettings 在 `syncClaudeIntegrations()`（:110）和 `applyEnabledClients()`（:114）之前，失败走 `fail(..., rollback=true)`（`lifecycle_start.go:35-49`）停掉 proxy/relay/backend。而 Claude Code / Codex / Claude Desktop 走 18081 明文中继，**根本不需要这张 CA**。
3. **Linux 当前是坏的**：`internal/client/cursor.go:29-42` 的 switch 只有 `windows` / `darwin` 两个 case、无 default，但 :43 的 `WriteUserProxySettings` **无条件执行**。Linux 上 Cursor 被指向 `127.0.0.1:18080`、`*.cursor.sh` 被 MITM，而根 CA 从未进入任何信任库 → TLS 必然失败。本设计的门禁顺带修掉它。
4. **半装状态无法自愈**：`darwin_cert.go:131` 的 `if installed { return nil }` —— 证书在钥匙串但信任被用户改成「永不信任」时永久跳过重装，用户侧表现为 Cursor 永远 TLS 失败而应用显示「已安装」。

### 1.2 目标

- 首次使用时，用户在**看得懂的说明**之后主动点击，才触发系统授权
- 证书状态（有没有、是不是当前这张、有没有孤儿残留）在界面上可见
- 未装证书不影响 Claude Code / Codex / Claude Desktop
- 提供移除入口

---

## 2. 核心改动：三段职责拆分

`ApplyCursorSettings` 当前把三种生命周期不同的东西捆在一起。拆成三段：

| 段 | 内容 | 由谁驱动 | 撤销 |
|---|---|---|---|
| **A 持久信任** | ca.crt 落盘、信任库 install / remove | **仅用户显式点击** | 仅「移除证书」按钮 |
| **B legacy 清理** | 删除两张私钥已泄露的旧共享 CA | **启动时无条件执行**（见 2.1） | 不适用 |
| **C 会话态** | `NODE_EXTRA_CA_CERTS` set/clear + Cursor `settings.json` 写/清 | 随服务 start / stop | 随服务停止 |

对应函数：

```go
// internal/client/cursor.go
func (s *ProxyService) EnsureCursorCATrust() error        // A：用户点击时
func (s *ProxyService) RemoveCursorCATrust() error        // A：用户点击时
func (s *ProxyService) ApplyCursorProxySettings() error   // C：StartProxy 第 8 步
func (s *ProxyService) ClearCursorSettings() error        // C：保持现状，不改
```

`ApplyCursorSettings` 当前无前端消费者（`frontend/src/` 对 bindings 零引用，仅 `internal/bridge/proxy.go:191-198` 透传），**直接删除**，不留兼容外壳。

### 2.1 legacy 清理必须留在启动路径（重要）

`EnsureLegacySharedCACertRemoved` 今天的**唯一调用点**就是 `internal/client/cursor.go:25`。如果跟着 CA 单元一起挪到「用户点击时」，08-19 那个安全清理会退化成「等用户哪天点一下」。

平台不对称，必须分开处理：

- **macOS**：`security delete-certificate -Z <fp> -t login.keychain-db`（`darwin_cert.go:78-84`）是**未提权**普通 exec，启动时无感执行 ✓
- **Windows**：`runElevatedCertutil("-delstore", ...)`（`windows_cert.go:104`）要 UAC，**不能**在启动时静默弹框 → 降级为：检测到 legacy 存在时在卡片上显示告警条 + 并入「重新安装证书」按钮一起处理

### 2.2 门禁条件

`StartProxy` 里 `ApplyCursorProxySettings` 的执行条件是**三支**，不是两支：

```go
switch {
case !status.Supported:              // Linux 等：放行，维持现状（否则是行为回归）
    apply()
case status.Trusted:                 // 已信任：正常接管
    apply()
case status.ProbeFailed:             // 探测失败：既不写也不清，维持现状 + 原因落 UI
    skip()
default:                             // 未信任：跳过，Cursor 直连官方
    skip()
}
```

`ProbeFailed` 这一支不能省。`isCACertFingerprintInstalled` 在 `security` 出错时返回 error（`darwin_cert.go:57-58`）；登录钥匙串被锁、MDM 限制等瞬时故障下，fail-closed 会让 Cursor 静默直连，fail-open 会写了代理设置却没信任导致全部 TLS 失败 —— 两边都坏，只能维持现状。

**跳过不是错误**：返回 `nil error`，不得写进 `lastError`。`emitState()`（`internal/client/lifecycle_state.go:88-99`）在 Running 为真时会清空 LastError，它承载不了运行期软警告。跳过状态经 `GetCursorCAStatus` 独立表达。

### 2.3 `NODE_EXTRA_CA_CERTS` 归 C 段（会话态）

它写的是会话级 env（`settings.go:72` = `os.Setenv` + darwin `launchctl setenv`），不是信任库。归属依据是**对称性**：`ClearCursorSettings` 在每次退出无条件调 `ClearSystemNodeExtraCACerts`（`cursor.go:51-55`）。若把 set 划进 A 段（只在点按钮时跑），会形成「退出清、启动不设」的不对称 → `NODE_EXTRA_CA_CERTS` 从此消失 → Cursor 的 Node 侧丢掉 CA 而 Electron 侧因钥匙串信任仍正常，**半坏且极难归因**。

约束：`SetSystemNodeExtraCACerts` 在 Windows 返回错误（`settings.go:72` 的 default 分支），拆分时**不得**把它提到 `switch GOOS` 外面，否则 Windows 启动直接失败。配一条断言测试。

---

## 3. 状态模型

```go
// internal/client/cursor_ca.go
type CursorCAStatus struct {
    Platform     string   `json:"platform"`     // darwin | windows | other
    Supported    bool     `json:"supported"`    // 能否自动安装（Linux 为 false）
    Trusted      bool     `json:"trusted"`      // 当前 CA 的指纹在信任库中
    ProbeFailed  bool     `json:"probeFailed"`  // 探测本身失败（区别于「未信任」）
    Fingerprint  string   `json:"fingerprint"`  // 当前 CA 的 SHA-256，大写无分隔
    NotAfter     string   `json:"notAfter"`     // RFC3339，展示用
    Orphans      []string `json:"orphans"`      // 同 CN 但指纹不等于当前值的残留（SHA-1）
    LegacyShared []string `json:"legacyShared"` // 两张私钥已泄露的旧共享 CA 中仍在库的
    LastError    string   `json:"lastError"`
}
```

派生成 5 个展示态（纯函数，可表驱动测试）：

```go
func DeriveCursorCAState(s CursorCAStatus) CursorCAState
// unsupported | untrusted | ok | needs_attention | error
```

| 态 | 条件 | 语义色 | 文案 |
|---|---|---|---|
| `unsupported` | `!Supported` | idle | 该平台暂不支持自动安装 |
| `error` | `ProbeFailed` | danger | 无法检测证书状态 |
| `untrusted` | `!Trusted` | warn | 未安装证书 |
| `needs_attention` | `Trusted && (len(Orphans)>0 \|\| len(LegacyShared)>0)` | warn | 已安装，但检测到残留证书 |
| `ok` | 其余 | accent | 已安装 |

### 3.0 两个动作的完整契约

按钮只有两个，但每个都是复合操作。契约写死，避免实现时只做一半：

**`InstallCursorCA`**（`untrusted` 显示「安装证书」，`needs_attention` 显示「重新安装证书」，两态执行同一套动作）：

1. `EnsureCACertFile` —— ca.crt 落盘（幂等，内容不同才重写）
2. 删除 `LegacyShared` 里仍在库的旧共享 CA（私钥已泄露，优先级最高）
3. 删除 `Orphans` 里的同 CN 残留（CA 轮换留下的孤儿可信根）
4. 安装当前 CA —— **必须强制执行**，不能被 `darwin_cert.go:131` 的 `if installed { return nil }` 短路。
   present-but-untrusted（证书在库但信任被改成「永不信任」）时必须重跑 `add-trusted-cert`
5. 重新探测并返回新的 `CursorCAStatus`

第 2、3 步让 Windows 的 legacy 清理有了归宿（见 2.1：Windows 不能在启动时静默弹 UAC），一次 UAC 授权把三件事一起做完。

**`RemoveCursorCA`**：

1. 先 `ClearCursorSettings()` 并置 `cursorSettingsApplied=false`（顺序见 5.1）
2. 删除当前 CA + `Orphans` + `LegacyShared`
3. macOS 必须两步：`remove-trusted-cert -d` + `delete-certificate -Z <fp> -t`，只做后者会留 admin 域孤儿信任条目
4. **不删** `~/.vibeone/data/ca.crt` 与 `ca.key` —— 那是应用自己的资产，删了下次启动重新生成，反而产生新孤儿

### 3.1 砍掉的字段与理由

| 砍掉 | 理由 |
|---|---|
| `Expired` / `NotBefore` | `NotAfter: now.AddDate(10,0,0)`（`local_ca.go:134`）让过期在 10 年内不可达。`NotAfter` 保留供展示 |
| `Subject` | 是 `local_ca.go:128-131` 写死的常量，前端硬编码即可 |
| `FilePresent` | ca.crt 是 `s.caCertPEM` 的导出物（`settings.go:44-53` 内容不同就重写），运行期删掉它 MITM 照常工作。它不是有意义的用户可见状态 |
| `StaleTrusted` | 被 `Orphans` 取代 —— 后者是列表，能表达「装了当前的同时还留着两张旧的」这种 6 态枚举结构上表达不了的情况 |

---

## 4. 信任探测（这块最容易做错）

### 4.1 `verify-cert` 不能单独用作信任探测（实测）

| 测试对象 | `security verify-cert -c <crt> -p ssl` |
|---|---|
| A 当前已安装的 CA | `rc=0` certificate verification successful |
| B **未安装**的历史共享根证书（已作废的那张，指纹 `D12446…120C`） | `rc=0` certificate verification successful ← **假阳性** |
| C 现场新造的自签根（必定未装） | `rc=1` `CSSMERR_TP_NOT_TRUSTED` |

已用全钥匙串搜索确认 B 的指纹 `91D513898BAB…` 不在 login / System / SystemRoots 任何一个库，`dump-trust-settings` 三域也都是 0 条。

**假阳性来自 B 与当前 CA 的 Subject 完全相同**：链构建按名字找锚点，同 Subject 的已信任根被当成了 B 的锚。而我们的 CA 轮换恰恰产生一串同 Subject 的证书 —— 用 `verify-cert` 会把已轮换掉的旧证书报成「已信任」，**正是我们要检测的那个失败模式**。

### 4.2 正确原语：按 CN 枚举

```bash
security find-certificate -a -Z -c "VibeOne Local Relay CA"
# → SHA-1 hash: 556F94D1F23087CF7AA3EBD58348E53495DA3D04
#   keychain: "/Users/…/login.keychain-db"
```

本机实测 15ms，一条命令同时给出 `Trusted`（当前指纹是否在返回集里）与 `Orphans`（返回集里指纹 ≠ 当前值的）。

> 探测只按 `certs.CASubjectCommonName` 这一个 CN 查询，exit 44 视为空集。早期泄露私钥的
> 共享根证书不走 CN，只按 `legacySharedCASHA1s` 指纹识别并强制轮换。

Windows 侧对应 `certutil -store Root` 全量枚举 + 解析 —— 现有的 `certutil -verifystore <thumbprint>`（`windows_cert.go:70`）只能回答「这个指纹在不在」，给不出 CN 维度，**必须新增**。

同时修掉 `windows_cert.go:73-79` 把「查不到」和「查失败」都映射成 `(false, nil)` 的问题 —— 新语义下它会变成 UAC 死循环：门禁关闭 → UI 让用户点安装 → UAC → `-addstore` 成功 → 同一个探测仍返回 false → `windows_cert.go:183-186` 报「已执行但未找到证书」→ 用户在 UAC 里循环。

### 4.3 前置重构

1. **CA 主题提成导出常量**。现在是 `local_ca.go:128-131` 的字面量，探测端要按 CN 查询，必须共享同一个值：
   ```go
   // internal/certs
   const CASubjectCommonName = "VibeOne Local Relay CA"
   ```
2. **新增跨平台 SHA-256 指纹函数**：`func FingerprintSHA256(certPEM []byte) (string, error)`（大写无分隔 hex，over `cert.Raw`）。让 `isLegacySharedCA`、`logMITMCAInfo`、UI 三方共用。
   注意 `internal/cursor/settings.go:54` 的 `sha256.Sum256(certPEM)` 哈希的是 **PEM 文本**，与 `cert.Raw` 的哈希数值不同，不可混用。
   darwin/windows 的 SHA-1 版仅保留给系统命令用（`security` / `certutil` 只认 SHA-1 thumbprint）。
3. **删除逻辑抽成 `removeCACertByFingerprint(fingerprint string) error`**（两平台各一份 + stub），让 `EnsureLegacySharedCACertRemoved` 复用，避免两份删除路径。

---

## 5. 并发与生命周期（不能照抄「退出钩子」那条坑的解法）

`InstallCursorCA` / `RemoveCursorCA` 是**第二个写方**，与启动/停止并发。

**不要塞进 `lifecycleMu`。** `ShutdownForQuit`（`internal/client/lifecycle_stop.go`）是裸 `s.lifecycleMu.Lock()` 无超时，而 Wails `OnShutdown: desktop.shutdown`（`internal/app/runner.go:167`）同步调它。用户点安装 → 系统授权框弹出 → 不理它 → 点退出 → **应用挂到用户回应为止**。

正确形状：

- 独立的 `certMu sync.Mutex`，只串行化 Install / Remove / Status
- 外部命令前后各查一次 `s.quitting.Load()`（`internal/client/service.go:53-67`）
- 退出时**不等**证书操作，只拒绝它之后的状态写入
- 所有 cert 路径的 `exec.Command` 改成 `exec.CommandContext`（当前 `internal/cursor` 全是裸 `exec.Command`，`cancelInflightStart` 打断不了）

> 与 `docs/spec/common-mistakes.md`「退出钩子不与启动流程串行」同族但**解法相反**：那条要求串行，这条要求隔离。实现时不要照抄前一条。

### 5.1 移除顺序

`RemoveCursorCA` 必须 **先清代理设置，再删信任**。反过来会留一个窗口：Cursor 仍指向 18080、MITM 仍在跑并用一张不再被信任的根签叶证书 → 用户看到 TLS 报错而不是「退回官方」。

服务运行中执行移除：内部先调 `ClearCursorSettings()` 并置 `cursorSettingsApplied=false`，再删信任。删信任失败或被取消只回落到「已装但未接管」，无损。

**退出时不清证书**（保持现状）。理由写进代码注释：不清 → 下次启动门禁放行 → 自然恢复；清 → 每次启动都弹授权框，不可接受。

---

## 6. 接口

```go
// internal/bridge/proxy.go —— 保持一行透传，与既有 22 个方法一致，不写 bridge 测试
func (s *ProxyService) GetCursorCAStatus() CursorCAStatus
func (s *ProxyService) InstallCursorCA() (CursorCAStatus, error)
func (s *ProxyService) RemoveCursorCA() (CursorCAStatus, error)
```

- **禁止**把 CA 探测放进 `GetState` / `emitState` 路径 —— 那是 10 秒心跳（`MainLayout.vue:22`），等于每 10 秒一个 `security` 子进程
- 刷新时机只有三个：进 Cursor 页（`CursorClient.vue:39-42` 的 `onMounted`）、Install/Remove 之后、`proxy:state` 事件（`appState.js:998-1004` 已有推送通道）后
- 加短 TTL 缓存，安装/移除后主动失效
- 删除旧的 `ApplyCursorSettings` bridge 方法（`internal/bridge/proxy.go:191-198`）。它当前无前端消费者（`frontend/src/` 对生成的 bindings 零引用），删除安全，不留兼容外壳
- 生成绑定：`wails3 generate bindings -f '' -clean=true`（`build/Taskfile.yml:77`），生成物纳入同一次提交
- 前端封装加进 `frontend/src/services/clientApi.js` 并套 `withApiLogging`（该文件 :57-70）

---

## 7. 前端

### 7.1 新组件 `CursorCertificateCard.vue`

全宽 section，插在 `CursorClient.vue:65` 与 `:66` 之间（grid 之后、`RelayModeCard` 之前）。视觉序列：接入方式/账号 → **证书** → 中继开关 → 统计。

不放进 `CursorAccessCard` —— 它是「标签:值」的半宽行语法（`CursorAccessCard.vue:33-35`），装不下「状态 + 条件按钮 + 授权前提示条 + 失败原因条」。

照抄的既有范式：

| 要素 | 抄哪里 |
|---|---|
| 全宽卡外壳 | `RelayModeCard.vue:33` `<section class="flex items-center gap-4 rounded-2xl bg-card px-6 py-[18px] shadow-card">` |
| 异步操作 + busy 态 | `TakeoverControls.vue:44-63` 的 `run(action, successText, failTitle)`，失败走 `showModal({showCancel:false})` + `toUserError(error)`（`appState.js:1865-1868`） |
| 告警条 | `TakeoverControls.vue:127-130` `rounded-lg border border-warn bg-warn-tint px-3 py-2.5`（只有 border、不叠 `shadow-card`，避免 2px 复合边） |
| 按钮 | `variant="secondary" size="sm"`（卡内次要动作惯例） |

设计系统硬约束（CLAUDE.md §4）：`rounded-*` 编译成 0 是既有房规，照抄不要改也不要写 `rounded-[Npx]`；彩色底上的字用 `text-*-ink`；不引入新色。

### 7.2 状态选择器改在 `uiClients.js`（不是 `clientUiSelectors.js`）

`frontend/src/state/uiClients.js` 的 `cursorStatusTone(serviceRunning, routingMode)`（:22）与 `cursorStatusText(...)`（:27）增加证书态入参。文件头注释规定它零依赖、可被 `node --test` 直接单测 —— 保持这个性质。

改签名影响 4 处：`MainLayout.vue:51`、`Relay.vue:35-36`、`CursorClient.vue:26-27`、`frontend/tests/uiClients.test.mjs:26-35`。

**「未装证书」优先于「已旁路」判定**，且文案严禁复用「已旁路 / 已关闭本地中继」—— 用户没装证书时看到「已关闭本地中继」会以为是自己关的。

配套必改：

- `CursorClient.vue:21` 的 `TONE_BADGE = { ok, warn, idle }` 补 `danger`（`Badge.vue:6-10` 的 validator 允许 neutral/accent/danger/warn/info）
- `CursorClient.vue:34-37` 的 `scrollToRelayCard()` 用 `if (tone.value !== "warn") return` 把 warn 硬绑成「滚到 RelayModeCard」。证书态也是 warn，会滚错卡。判据改成显式的 `bypassed` 布尔，并给证书卡加 `certCardRef` 分流

### 7.3 中继页不改模板

只扩 tone 派生源（7.2 已覆盖），`Relay.vue` 模板一行不动，遵守「只读铁律」。`relayStatus`（`Relay.vue:60-64`）的「转发中」语义显式限定为「Claude/Codex 中继在跑」。

### 7.4 i18n 三步有序

1. 在 `.vue` / `.js` 里写中文字面量
2. `cd frontend && npm run build`（带 `--scan`）生成 sha256 前 16 位的新 ID
3. 按新 ID 往 `en-US` / `ja-JP` / `ru-RU` 三个文件填译文

顺序颠倒无效 —— ID 还不存在，且下次扫描会被 `mergeLocaleMessages` 丢掉。`zh-CN.json` 与 `catalog.json` 都不手改。

**改一个字的中文文案 = 换一个 ID = 三份译文作废**，所以文案定稿后再翻译。

长文案写法（`Relay.vue:52-57` 有相关注释）：短句放 `<script setup>` 的 computed 模板字面量；多段说明放 `showModal` 的单个 `\n` 字符串（`Modal.vue:51` 会处理换行）。**禁止**在 `<p>` 里插 `<span>` / `{{ }}` 切句子，会被扫描器拆成互不相关的翻译单元。

---

## 8. 安全说明定稿

首次安装前的说明（`showModal`，`showCancel: true`，确认即安装）。每句都可追溯到代码：

> **为什么需要这张证书**
> Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，VibeOne 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。
>
> **只解密 Cursor 的哪些流量**
> 仅 `*.cursor.sh`（任意子域）。Cursor 的其余请求（含 cursor.com、扩展市场、更新）以 CONNECT 隧道原样转发，不解密、不落盘 —— VibeOne 只能看到目标主机名和字节数，看不到内容。
>
> **接管范围**
> 不修改操作系统的全局代理设置，只写 Cursor 自己的 `settings.json`。注意：Cursor 的全部 HTTP 流量都会经由 `127.0.0.1:18080`，只是非 `*.cursor.sh` 的部分不解密。
>
> **这张证书是什么**
> 每台设备首次使用时独立生成，私钥只存在 `~/.vibeone/data/ca.key`（文件权限 600），不随安装包分发、不上传。
>
> **能力边界**
> 扩展密钥用法只有服务器认证（serverAuth），且 `pathlen:0` 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。
>
> **怎么撤销**
> 随时点「移除证书」，或在钥匙串访问里搜索 `VibeOne Local Relay CA` 手动删除。移除后 Cursor 自动回到直连官方。

### 8.1 逐句依据

| 句子 | 依据 |
|---|---|
| 仅 `*.cursor.sh` | `internal/mitm/service.go:636-658` `isWhitelistedRelayHost`，有效规则唯一一条 `strings.HasSuffix(host, ".cursor.sh")`（:654）；:651 的 api2/api3 精确匹配被后缀规则完全覆盖，是冗余分支 |
| CONNECT 隧道原样转发 | `service.go:419-424` 非白名单 `return goproxy.OkConnect, host`；goproxy v1.7.2 `https.go:135-190` 的 `ConnectAccept` 是 `connectDial` + 双向 `copyOrWarn`，纯字节隧道不终止 TLS |
| 不改全局代理 | 全仓 grep `networksetup\|setwebproxy\|ProxyEnable\|gsettings.*proxy` 只命中 `internal/netproxy/system_windows.go:35` 的**读**。写入只有 `WriteUserProxySettings` → Cursor 自己的 settings.json（`settings.go:230-254`） |
| 私钥 600 | `local_ca.go:98` `writeLocalCAFile(keyPath, keyPEM, 0o600)`，加载时 `:44` 二次 `os.Chmod(keyPath, 0o600)`。真机实测 `-rw-------` |
| serverAuth + pathlen:0 | `local_ca.go:126-144`；真机 `openssl x509 -ext` 实测：`Extended Key Usage: TLS Web Server Authentication`、`Basic Constraints: critical CA:TRUE, pathlen:0` |
| macOS 只勾 SSL | `darwin_cert.go:107-115` 的 `-p ssl` |

**不要写的两句**（初版有，已删）：

- ~~「`*.cursor.sh` **等** Cursor 官方域名」~~ —— 白名单只有这一条，没有第二个域名
- ~~「其余域名一律**直连**不解密」~~ —— 流量仍穿过 VibeOne 进程，「直连」是虚假承诺

不要在说明里宣称目录私有：`~/.vibeone` 与 `~/.vibeone/data` 实测都是 0755，保护来自文件 mode。

### 8.2 平台差异必须写进 UI

- **macOS**：装进**当前用户**登录钥匙串（`darwinLoginKeychainName = "login.keychain-db"`），只影响本用户
- **Windows**：装进 `Root` 存储（`windowsRootStoreName = "Root"`）+ UAC 提权，是**机器级**，影响这台机器的所有用户

移除操作的授权预告也要分平台：Windows 必须预告「会弹管理员授权」，macOS 只弹钥匙串口令框。

---

## 9. 可测性：先加 exec seam（不加就没法测）

**这是硬前置。** `t.Setenv("HOME", t.TempDir())` 只保证「查不到」，不保证「不写」—— `isCACertFingerprintInstalled` 恒返回 `(false, nil)` 后，`EnsureCACertInstalled`（`darwin_cert.go:133-146`）会继续真的执行 `security add-trusted-cert`，**在开发机上弹管理员授权框并卡住 `go test ./...`**。

给 `internal/cursor` 引入命令注入 seam（包级 `var runCommand = exec.CommandContext` 或 `CertOps` 接口），darwin/windows 的所有 `exec.Command` 改走它。

### 9.1 测试清单

| 层 | 测什么 | 怎么测 |
|---|---|---|
| `internal/certs` | `FingerprintSHA256` 纯函数 | 单测，用 testdata 两张证书 |
| `internal/cursor` | 命令编排顺序、输出解析（CN 枚举结果 → 指纹集合）、Windows 「查不到 vs 查失败」区分 | seam 注入 fake |
| `internal/cursor` | **真机往返**：install → 校验 Trusted → remove → 校验 | env-gated（`VIBEONE_PROBE_CERT=1`），**自带 uninstall 收尾** |
| `internal/client` | 门禁三支判定 | `func shouldApplyProxySettings(s CursorCAStatus) bool` 纯函数，表驱动 |
| `internal/client` | 5 态派生 | `DeriveCursorCAState` 纯函数，表驱动覆盖 Supported × Trusted × ProbeFailed × Orphans |
| 前端 | 状态选择器 | `uiClients.js` 纯函数单测，扩 `frontend/tests/uiClients.test.mjs` |

真机往返测试**是本仓库的第一条**（`internal/cursor/` 现只有 `state_db_test.go` 与 `atomic_write_test.go`，两个 cert 文件零覆盖）。它要成为模板，写法写进 `docs/spec/common-mistakes.md`。

darwin 的 remove 校验必须查 CN 枚举结果，不能只查 `find-certificate` 单指纹 —— `remove-trusted-cert -d` 与 `delete-certificate` 是两步，只做后者会留 admin 域孤儿信任条目。

---

## 10. 验证基线（本次新增交叉编译）

```bash
gofmt -l ./internal/ && go vet ./internal/...
go build ./...
GOOS=linux   go build ./internal/cursor/   # 新增：测漏 stub
GOOS=windows go build ./internal/cursor/   # 新增：测漏 stub
go test ./...
cd frontend && npm run build && npm test
git diff --check
```

现有基线只有宿主 GOOS 的 `go build ./...`，测不出漏写 stub。新增三个 bridge 方法**必须**同时补 `!windows && !darwin` 的 stub 实现，否则 Linux 编译断。

---

## 11. 明确不做

| 不做 | 理由 |
|---|---|
| 指纹漂移自动安装 | 见 0.1：必然弹系统授权框，取消/失败区分不了，且 `if installed` 会 no-op |
| `verify-cert` 作为信任判据 | 见 4.1：对同 Subject 的已轮换旧证书假阳性 |
| Linux 自动安装 CA | 各发行版信任库差异大、需 sudo，无现成代码。显示「暂不支持自动安装」，门禁放行 |
| 证书状态进 localStorage | 跨进程轮换后会显示上一枚 CA 的指纹。与 `relayRunning` 同规矩（`appState.js:1193-1194` 的注释就是因为这个坑） |
| 轮询证书状态 | 状态只在三个时刻变化，10 秒心跳等于每 10 秒一个 `security` 子进程 |
| 为可测性把 core 抽成接口 | 与既有 22 个 bridge 透传方法的惯例不一致 |

---

## 12. 已知未决

1. **`shouldRewriteHost` 与 MITM 白名单不一致**：`internal/backend/server/upstream/client.go:182-188` 接受裸 `cursor.sh`，而 `isWhitelistedRelayHost` 不接受（`HasSuffix(".cursor.sh")` 不命中裸域）。两处 host 判定漂移，本次不改，但安全说明按更严格的 MITM 白名单写。
2. **`CertificateForServerName`（`internal/certs/ca.go:82`）是生产死代码** —— 真正的叶证书由 goproxy 签发（`goproxy@v1.7.2/internal/signer/signer.go:53-65`，EKU 同为 serverAuth）。本次在注释里标明它不在生产路径上，不删。
3. **Windows 的取消语义未在真机验证**。`windowsUserCancelCode = 1223` 的捕获需要改 PowerShell 脚本为显式 `try/catch` + `exit $p.ExitCode`，否则 UI 的「未完成，可重试」在 Windows 上走不到。这条在 Windows 真机验证前不写进「已确认」。
4. **`SetSystemNodeExtraCACerts` 不是 Cursor 专属** —— 它设的是全局 `launchctl setenv`，撤销时会影响其他 Node 进程。文档需注明。
