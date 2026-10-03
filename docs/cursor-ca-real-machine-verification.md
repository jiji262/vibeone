# Cursor CA 模块 · 真机待验清单

Cursor 的 MITM 根证书模块（2026-08-20 落地，commit 范围 `2fc5c2e..d923ba0`）里有一部分代码
**只做到了编译级验证**：Windows 侧没有 Windows 机器可跑，macOS 侧的信任库往返探针会弹管理员
授权框、默认 env-gated 跳过。

这份清单列出所有**未在真实系统上跑过**的运行期假设。每条写明「怎么测」与「猜错了会怎样」。

> **验完就删。** 每验证一条就划掉；全部划完，这个文件应该被删除，而不是留着变成陈年 TODO。
> 若某条被证伪，改完代码后把结论写进 `docs/spec/common-mistakes.md`，不要只改这里。

**为什么单独立档**：本模块反复栽在同一类缺陷上 —— 包装外部命令（`security` / `certutil` /
`launchctl`）时，fake-command 单测能覆盖「调用顺序」，覆盖不了「外部工具对入参的真实约束」。
这条坑在本仓已发生**五次**（详见 `docs/spec/common-mistakes.md`）。env-gated 的探针不跑 = 不存在。

---

## 0. macOS：唯一能证明「移除证书」真的有效的测试

改动前 `RemoveCACertByFingerprint` 给 `security remove-trusted-cert` 传了 `-Z <指纹>`，而该子命令
的入参只有 `[-d] certFile` —— `-Z` 是 `delete-certificate` 的旗标。命令 100% 失败，失败又被降级成
日志吞掉，于是 admin 域信任条目永远删不掉，而 `find-certificate` 查 login keychain 看不到它们，
`Orphans` 永远报干净。修法是按指纹导出证书到临时文件再传路径。

- [ ] **0.1 真机往返测试**

  ```bash
  VIBEONE_PROBE_CERT=1 go test ./internal/cursor/ -run '^TestProbeRealKeychainRoundTrip$' -v
  ```

  测试会现场用 `openssl req -x509` 生成一次性自签证书（**不碰**应用真实 CA），install → 校验 →
  remove → 校验，并用 `security dump-trust-settings -d` 断言 admin 域条目确实被清掉；`t.Cleanup`
  无条件收尾，删除失败会打印手工清理命令。

  会弹一次管理员授权框，会写入你的登录钥匙串（随后删除）。**绝不能进 CI。**

  *猜错了*：C1 的修复没生效 —— 「移除证书」仍是假的，而安全说明里承诺「移除后 Cursor 自动
  回到直连官方」，等于对用户的虚假承诺。

- [ ] **0.2 把执行输出贴进 PR / 提交说明**

  这是硬规则：不贴输出就不能在任何文档里声称「已覆盖 `remove-trusted-cert` 的真实入参约束」。
  上一版文档就是在没跑过的情况下写了这句话，掩盖了 bug。

---

## A. Windows 探测原语（对应修复 I4）

`certutil` 的文本输出**会被本地化**，原实现认死英文标签 `"Subject:"` / `"Cert Hash(sha1):"`，
在中文 / 日文 / 德文 Windows 上会返回空集且 err 为 nil → 卡片显示「未安装」→ 用户点安装 →
UAC → `-addstore` 成功 → 再探测仍为空 → **UAC 死循环**。现改为读 `Cert:\LocalMachine\Root`
取 `Thumbprint`（纯 hex，与语言无关）。

- [ ] **A.1 `Get-ChildItem Cert:\LocalMachine\Root` 的实际返回形态**

  期望：每张证书一个 `X509Certificate2`，`.Thumbprint` 是 40 位大写 hex、无分隔符；
  `.Subject` 是未本地化的 DN（`CN=VibeOne Local Relay CA, OU=Local Relay, O=VibeOne`）。

  *怎么测*：装上证书后手跑那段 PowerShell，核对输出行数与格式。
  *猜错了*：I4 白修，UAC 死循环照旧。

- [ ] **A.2 不提权能否读 `Cert:\LocalMachine\Root`**

  期望：普通用户可读，**不弹 UAC**。
  *怎么测*：非管理员 PowerShell 里直接跑，看有无 UAC 弹框 / Access denied。
  *猜错了*：每次状态刷新都弹 UAC —— 比原 bug 更糟，必须立刻回滚。

- [ ] **A.3 `$ErrorActionPreference='Stop'` + `exit 1` 能让 powershell.exe 非零退出**

  *怎么测*：把路径改成 `Cert:\LocalMachine\NoSuchStore` 跑一次，`echo $LASTEXITCODE`。
  *猜错了*：探测失败伪装成合法空集，`ProbeFailed` 分支仍然永远走不到。

- [ ] **A.4 `-like` 通配在真实 CN 上的行为**

  代码只按一个 CN 查询：`certs.CASubjectCommonName`。早期泄露私钥的共享根证书不按 CN 匹配，
  只按 `legacySharedCASHA1s` 里的指纹识别并强制轮换。

  *怎么测*：
  ```powershell
  Get-ChildItem Cert:\LocalMachine\Root |
    Where-Object { $_.Subject -like '*VibeOne Local Relay CA*' } | Measure-Object
  ```
  *猜错了*：漏判（同 A.1），或误把别人的根证书当孤儿删掉（严重）。

- [ ] **A.5 PowerShell 版本下限**

  代码假设 `Cert:` 提供程序与 `.Thumbprint` 可用（PS 2.0+，Win7+ 自带）。
  *怎么测*：目标最低版本 Windows 上 `$PSVersionTable`，再跑一次探测脚本。

- [ ] **A.6 输出编码**

  期望：`CombinedOutput` 拿到可按行 split 的 ASCII hex。若控制台代码页导致 UTF-16 或 BOM，
  解析会得到垃圾。
  *怎么测*：中文（GBK 代码页）与日文 Windows 上各跑一次，打印原始字节。

---

## B. Windows 提权 wrapper（对应修复 I8）

原实现 `catch { exit 1223 }` 把**任何**终止性错误都映射成「用户取消授权」，真实故障被伪装成
用户行为。现改为沿 `InnerException` 链找 `NativeErrorCode -eq 1223`，其余带原始输出冒泡。

- [ ] **B.1 UAC 取消时的真实 `NativeErrorCode` 与异常包装层数** ← 最不确定的一条

  *怎么测*：跑一次安装，在 UAC 弹框点「否」，打印整条异常链：
  ```powershell
  try { Start-Process -FilePath powershell.exe -Verb RunAs -ErrorAction Stop }
  catch { $e = $_.Exception; while ($e) { $e.GetType().FullName; $e.NativeErrorCode; $e = $e.InnerException } }
  ```
  *猜错了*：取消被降级成普通错误 —— UI 说「操作失败」而非「未完成，可重试」。比原 bug 轻
  （原来是反向误报），但仍是错的。

- [ ] **B.2 组策略禁 `RunAs` / `certutil.exe` 缺失时确实走 catch 且不是 1223**

  *怎么测*：把 `-FilePath` 指向不存在的 exe 跑一次，核对退出码为 1 且 stderr 有消息。
  *猜错了*：真实故障继续被伪装成「用户取消」，I8 白修。

- [ ] **B.3 外层 `exit $p.ExitCode` 是否可能 `exit $null`** ← 唯一已知未堵的洞

  `Start-Process -Wait -PassThru` 在某些 PowerShell 版本 / 场景下不回填 `ExitCode`。若为 `$null`，
  `exit $null` 退出码是 **0** —— **失败被报成成功**。

  内层脚本已有护栏（`windowsNormalizeLastExitCode`），**外层 wrapper 仍是裸的**
  （`internal/cursor/windows_elevate.go:72`）。

  *刻意没在盲改中加护栏*：没有 Windows 时加 `if ($null -eq $p.ExitCode) { exit 1 }` 有把
  「每次成功安装都判失败」的风险，比现状更糟。
  *怎么测*：正常安装一次 `echo $LASTEXITCODE`；再让 certutil 失败一次，看能否拿到非 0。
  *确认后*：若真会为 null，补那一行护栏。

---

## C. Windows 批量提权（对应修复 I3 与 D1）

原实现每张证书各自 `Start-Process -Verb RunAs` → 2 张 legacy + 1 张孤儿 = **4 次 UAC**，
且中途取消会留下「信任库被削一半、新证书没装上」而 UI 只说「用户取消」。现改为把整批变更
合成一个 PowerShell 脚本、单次提权执行。

- [ ] **C.1 一次 UAC 授权确实只弹一次**

  *怎么测*：造出「2 张 legacy + 1 张孤儿」的状态，点一次「安装证书」，数弹框次数。期望 **1** 次。

- [ ] **C.2 `-EncodedCommand` 载荷被正确解码执行**

  *怎么测*：把内层脚本临时改成写一个日志文件，或安装后立刻查 Root 存储。
  *猜错了*：点了安装什么也没发生，而外层仍以 0 退出（静默失败）。

- [ ] **C.3 哨兵退出码 `0x43480001`（1128792065）不与 certutil 退出码相撞**

  *怎么测*：故意让 `-addstore` 失败（传不存在的路径）记录退出码；再让 `-delstore` 失败
  （删不存在的指纹）记录退出码。
  *猜错了*：一次安装失败被误读成「装好了只是没清干净」，UI 说成功而实际没装上。

- [ ] **C.4 `certutil -delstore Root <thumbprint>` 对「不存在的指纹」的退出码**

  影响 C.3 的判断，也影响用户是否会频繁看到「有残留」提示。

- [ ] **C.5 `& 'certutil.exe'` 能通过 PATH 解析**

  *怎么测*：提权 PowerShell 里 `& 'certutil.exe' -?`（确认 `System32` 在提权进程 PATH 里）。

- [ ] **C.6 certutil 起不来时新的 `try/catch` 确实能拦住**（对应修复 D1）

  `buildTrustChangeScript` 的内层脚本已包一层
  `$ErrorActionPreference = 'Stop'` + try/catch，并在每条 certutil 后插入
  `if ($null -eq $LASTEXITCODE) { $LASTEXITCODE = 1 }`，堵住这条链路：
  「certutil 起不来 → 异常被吞 → `$LASTEXITCODE` 保持 `$null` → `-ne 0` 判定为真 →
  `exit $null` → 退出码 0 → Go 侧误判成安装成功」。

  当前只断言到「生成的脚本文本」这一层（`internal/cursor/windows_elevate_test.go` 的
  `TestTrustChangeScriptWrapsWithErrorHandling`），运行期行为零验证。

  *怎么测*：把 `windowsCertutilExe` 临时改成不存在的文件名（或用 AppLocker 规则临时拦住真实
  `certutil.exe`），跑一次 `EnsureCursorCATrust`，确认：①提权子进程非零退出；②Go 侧识别成
  真实错误，而非「用户取消」或「清理失败可忽略」；③UI 报错，且**没有**写入 Cursor 代理设置。
  *猜错了*：若 `-ErrorAction Stop` / try-catch 在「进程根本起不来」场景下不生效（比如 AppLocker
  拦截产生的是操作系统级弹窗而非 .NET 异常），本条修复白修，回到「批量脚本退出 0、Go 侧认为
  安装成功、实际什么都没装」。

- [ ] **C.7 UAC 弹框程序名从 `certutil` 变成 `Windows PowerShell`** —— 这是**产品判断**，不是 bug

  批量化的必然代价（要在同一提权进程里跑多条命令）。需要决定：这个弹框文案能否接受，
  要不要在 UI 上提前告知用户。

---

## 已知遗留（刻意未动，非阻塞）

1. **`getCertThumbprint`（`internal/cursor/windows_cert.go:44`）是无人调用的死代码** ——
   先于本模块存在，未删以免扩大 diff。

2. **`isCACertThumbprintInstalled` 仍解析 `certutil -verifystore` 的输出** ——
   它只被 `EnsureLegacySharedCACertRemoved` 使用，而后者在 `lifecycle_start.go` 里被
   `goruntime.GOOS == "darwin"` 门禁挡住，**Windows 上是死路径**。它匹配的是 hex 指纹本身
   而非本地化标签，所以不构成 A 节那类问题；真要走通这条路径时再一并换掉。

3. **macOS 无法把多次移除合并成一次授权** —— 实测 `security remove-trusted-cert` 只接受
   **一个**证书文件（传两个直接 exit 2 并打印 usage），所以 darwin 侧 `ApplyTrustChanges` 保持
   循环，N 张残留就是 N 次授权框。安全说明已就此向用户预告。**这条已验证，不必再试。**
