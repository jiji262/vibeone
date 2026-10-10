# VibeOne 常见错误

## Usage 历史采集

### 在首个写入后才决定重复副本

- **根因**：Codex live/archive 的完整度选择按候选逐个执行；Coordinator 又会按阶段和 mtime 重排，较新但较小的 live 文件可能先写入。
- **为何漏检**：collector 单测沿用 Discover 的 size 顺序，且绕过 `Scanner` 的 history wrapper。
- **预防**：同一轮所有通过磁盘预检的候选必须先完成 `PrepareScanRun`，冻结 duplicate/replay 计划后才能首次 Ingest。任何 wrapper 都要保留 `PrepareScanRun`、`ScanPlanner`、`PagedScanner` 的可选能力。
- **回归入口**：真实测试链必须覆盖 `Scanner → historyCollector → Coordinator → Codex`，并断言只保留完整 archive 的 root artifact。

### 把冻结前缀误当成严格元数据快照

- **根因**：Discover 后 rollout 正常 append 会改变 size/mtime；若 Prepare 阶段要求元数据完全相等，就会拒绝仍然有效的冻结前缀。
- **预防**：同一文件 ID 的增长使用 `candidatePrefixStillValid`；读取、哈希和 checkpoint 仍以 Discover 时冻结的 size 为界。同尺寸替换或文件 ID 改变必须重试。

### schema 防护只考虑「目录放错」，没考虑升版与改名

- **现象**：capture-spool 里残留一份用旧 schema 写的 `.wal` + `.state`，`OpenCaptureSpool` 直接失败。四个打开方（relay worker、gap sink、RealtimeHook、每代 OTel）全部起不来；`RealtimeHook` 的失败还会让 `startComponents` 整体中止，整个用量页不可用。
- **根因**：`ErrSchemaMismatch` 被刻意排除在坏尾隔离之外，用来防止 capture 与 fanout 打开对方的目录。防的是「放错」，没考虑「同一个 spool 的 schema 变了」。
- **规则**：schema 不匹配要分两种。命中兄弟 spool 的 schema 仍然 fail-closed；未知 schema 整组 rename 进 `quarantine/`，只挪不删，隔离区有独立上限并从 spool 预算里剔除（否则隔离字节不可回收，最终把采集额度吃光）。
- **降级**：捕获打不开不得让整个用量运行时起不来——`RealtimeHook` 降级启动并后台退避重试，健康字段用数值（`captureQuarantinedGroups` / `captureQuarantinedBytes` / `captureSpoolUnavailableSince`），因为各层清洗器只改字符串。
- **反直觉**：`quarantineReserve()` 这个名字指的是「留给隔离与 state 的物理上限」，不是隔离区配额；隔离区上限要另设常量。

## OTel 恢复

### capture snapshot ID 与恢复 planner 不一致

- **根因**：`FanoutPlanner` 默认生成随机 snapshot ID，测试或生产若分别重建 planner，capture envelope 会引用 catalog/registry 中不存在的 ID。
- **预防**：先持久化 `ExporterSnapshotCatalog`，再把返回 ID 显式传给 capture-time planner；历史恢复只按该 ID 加载，不能回退到当前 exporter 配置。
- **容量规则**：canonical exporter snapshot 相同则复用 durable ID；配置不同仍受 catalog pressure 保护，不能为腾空间删除仍可能被未 ack capture 引用的条目。

## 持久索引代际

### 只实现代际写入，不实现代际回收

- **根因**：`discovery_record_generations` 每次重新 inspect 都新建一份完整代际并切换 active 指针；旧代际立刻不可达，但只有 `AbortRecordStages` 会删行（且仅限 staging）。
- **为何漏检**：内存版 `ephemeralDiscoveryRecords` 有 `collectInactive`，SQLite 版没有；单测只断言 winner 正确，从不断言表行数。
- **预防**：任何「stage → activate → 旧代际作废」的持久结构，落地时必须同时写有界回收（单趟 ≤ 4096 行）并接在 activate / prune / invalidate 三个入口后；新增测试必须断言行数收敛，而不只是查询结果正确。

### bump `index_version` 会让旧行永久孤儿

- **根因**：`Load` / `Prune` / `Invalidate` 全部按 `(source_id, index_version, parser_version)` 限定作用域。把 `claude-discovery-v1` 改成 `v2` 后，旧行既读不到也删不掉，每个历史文件留下一条最大 1 MiB 的 payload。
- **预防**：凡是 bump `index_version` / `parser_version` 常量，必须在同一次改动里加 migration 清理被取代的旧作用域行。migration 每次启动都会重跑，清理语句要写成幂等的限定删除。

## 用量 agent 注册（macOS）

### 用 fake 命令测系统集成，真机路径从未跑过

- **根因**：`installer_darwin*_test.go` 全部注入 `run: recorder.run`，真实 `launchctl` 一次都没被调用；`assertDarwinInstallCommands` 还把 `filepath.Ext(staged) != ".tmp"` 写成断言，等于把 bug 钉死在测试里。
- **表现**：打包版启动即弹 `usage agent is unavailable: no such file or directory`（`{"Cause":2}` 是裸 `syscall.Errno(2)`）。agent 本身健康，`--usage-agent` 前台跑能秒建 socket；坏的只有 launchd 注册。
- **规则**：`launchctl bootstrap` 只接受 `.plist` 结尾的路径，否则一律 `Bootstrap failed: 5: Input/output error`。预提交暂存文件必须是 `.usage-agent-<hex>.plist`（保留前导点，避免崩溃残留被登录期扫描自动加载）。
- **预防**：凡是包装 `launchctl` / `schtasks` / `security` 这类外部命令的安装器，至少留一条**真机往返测试**（install → 校验 → uninstall → 校验），fake-command 单测只能覆盖编排顺序，覆盖不了外部工具的入参约束。
- **模板落地**：`internal/cursor/cert_probe_darwin_test.go`（`TestProbeRealKeychainRoundTrip`）是本仓库第一条这类真机往返测试。它**已写好但尚未被执行过** —— env-gated 默认 `t.Skip`，所以「覆盖了 `security` 对入参的真实约束」这句话在有人真机跑过并贴出输出之前不成立（下一条坑就是这么漏的）。它现在的价值是**模板**，不是**证据**。后续任何包装系统级证书 / 密钥 / 计划任务命令的代码，照此模板写一条，三条约束缺一不可：
  1. **一次性自签证书**：现场用 `openssl req -x509 -newkey rsa:2048 ...` 生成，绝不能用应用自己的真实 CA（`~/.vibeone/data/ca.crt`）—— 探针污染的是探针自己的证书，不是产品资产。
  2. **`t.Cleanup` 无条件收尾**：无论前面的断言是否失败都要执行清理（删除钥匙串里的探针证书），清理本身失败时不能吞掉，要在错误信息里打印手工清理命令（如 `security delete-certificate -Z <fingerprint> -t login.keychain-db`），否则开发机上会静默堆积测试证书。
  3. **env-gated，默认跳过**：`VIBEONE_PROBE_CERT=1` 才运行，未设置时 `t.Skip`；绝不能出现在 `go test ./...` 的默认路径或 CI 里 —— 它会真的动本机登录钥匙串并弹出系统授权框，无人值守环境跑不过，CI 环境更是污染源。

### 「fake 命令测不出入参约束」本仓已第二次发生：`remove-trusted-cert -Z`

- **第一次**是 launchctl 的 `.plist` 后缀（见上一条）。**第二次**：`RemoveCACertByFingerprint` 给 `security remove-trusted-cert` 传了 `-Z <指纹>`，而它的入参只有 `[-d] certFile` —— `-Z` 是 `delete-certificate` 的旗标。命令 100% 失败。
- **为什么潜伏到最终全分支 review**：三层遮蔽叠在一起。①失败被无差别 `logger.Infof` 降级，函数照样返回 `nil`，上层以为移除成功；②`InstallCACert` 用 `add-trusted-cert -d` 写的是 **admin 域**，而 `ListOurCACerts` 走 `find-certificate` 只看 login keychain，**看不到 admin 域信任条目** → `Orphans` 永远报干净；③唯一能抓到它的真机探针是 env-gated 的，从没跑过。结果是用户看到「未安装」，系统里躺着一条永远删不掉的机器级信任设置，而安全说明里承诺的「移除后自动回到直连」在 macOS 上是假的。
- **预防（硬规则）**：凡新增包装 `security` / `certutil` / `launchctl` / `schtasks` 的函数，必须至少有一条**断言参数形态**的测试 —— 不是断言「命令被调用了」，而是断言「传了哪些旗标、最后一个参数是不是当时确实存在的文件」。范式见 `TestRemoveCACertNeverPassesZToRemoveTrustedCert`。
- **错误分级同样是硬规则**：包装外部命令时不能把失败一律降级成日志。合并输出里含 `Usage:` = 我们调用方式错了（参数非法），必须冒泡；只有「目标本来就不存在」这类语义失败才允许降级。一律降级等于把「参数写错」变成永久静默。
- **env-gated 探针不跑 = 不存在**：PR 描述里贴不出真机探针的执行输出，就不能在任何文档里声称「已覆盖真实约束」。

### SecureRemove 删不掉 unix socket，导致 agent 永远关不掉

- **根因**：`appdata.SecureRemove` 用 `openRegularAt`（`O_RDWR` + 必须是 regular file）钉住 inode 再 unlink；对 `agent.sock` 调 `open()` 返回 `EOPNOTSUPP`（"operation not supported on socket"）。
- **放大路径**：`removeRuntimeFiles` 失败 → `uninstallKnownLocked` 走 `rollbackRegistration` → **把刚卸载的 agent 又装回去**。用户侧表现为"关闭用量采集"永远失败，且 intent 已被写成 false，UI 与实际状态相反。
- **预防**：删除 usage root 下的非 regular 文件走 `appdata.SecureRemoveSocket`（`Fstatat(AT_SYMLINK_NOFOLLOW)` 校验 owner socket 后 `Unlinkat`）。新增任何"运行时文件清理"路径时，先确认目标可能是 socket/fifo/目录，而不是默认 regular file。

### 启动期失败只打固定文案、丢掉 error

- **根因**：`prepareDesktopUsageServices` 的 `onPrepareFailure` / `onReconcileFailure` 是 `func()`，真实 error 被丢弃，`app.log` 里只剩"用量采集器注册修复失败"一句，无法定位。
- **预防**：fail-open 的降级钩子必须接 `error` 并连原因一起记日志。用户能回传的只有 `app.log`，钩子吞掉 cause 等于把线上问题变成不可诊断。

## OTel overlay 接管字段

### 改接管字段的写入值,旧版本写进用户文件的值必须被认作「我们的」

- **背景**(2026-09-30):Codex overlay 过去强制写 `log_user_prompt = true`,VibeOne 又会把收到的数据原样转发到用户原来配置的导出地址——提示词原文因此可能离开本机。改为强制 `false`(Codex 默认即 `false`,`codex.user_prompt` 只带 `[REDACTED]` 与长度,用量统计不读提示词)。
- **三个陷阱**:
  1. **接管键集合不能变**:`ensureNoOwnedDrift` 按键集合比对 `LastAppliedOwned`。把 `log_user_prompt` 从 `codexOwnedFields` 删掉,所有已生效的老用户下次启动都会报 `DriftError`。
  2. **恢复路径只认本二进制的写入值**:`restoreCodex` 用当前代码重算 applied 表判定「是不是我们的」。只改写入值的话,旧版写进去的 `true` 会被当成用户改动保留下来,永远留在文件里。修法是 `legacyCodexAppliedValues`(只收 `log_user_prompt → true` 一项;放宽到任意值会吞掉用户真实改动,变异测试钉着)。
  3. **`writeStateExpected` 会从写出的文件重算全部接管指纹**:在漂移状态下做「只改一行」的写入(升级用户在旧版期间改过别的接管字段),若照常写 manifest,会把用户的漂移吸收成「我们的」,下次 Enable 就会覆盖用户改动。要用 `stateWrite.onlyOwnedKey` 只刷新指定键。
- **升级后要刷新 `OverlayFingerprint`**:Enable 沿用旧 manifest 时,文件逐字节等于上次输出才刷新;否则 Disable 走不了快路径,慢路径对部分布局无法逐字节还原(留下 0 字节文件、点号行挪位)。
- **规则**:凡改 overlay 接管字段的写入值,同一次改动里必须:保持键集合不变;把旧写入值加进恢复与漂移判定的「我们的」集合;为「旧版已生效 → 升级后 Enable / 直接 Disable / Compose / 旧版期间用户改过别的字段」各写一条用真实旧版状态构造的测试(范式:`internal/usage/overlay/codex_prompt_privacy*_test.go`),并做变异检验。
- **已知取舍**:`OverlayControl.ApplyOTel` 按 Claude → Codex 顺序 Enable,首个错误即返回;Claude 侧有漂移时 Codex 的旧值降级轮不到。只有用户同时把 Codex logs exporter 改到自己的 collector 才会外流,概率很低,暂不改运行时的错误语义。

### 根级点号键 + 冲突恢复生成非法 TOML(已修,2026-10-01)

- **现象**:用户原配置用根级点号键(如 `otel.exporter = "none"`、`otel.log_user_prompt = true`),overlay 生效期间任何接管字段记了冲突(例如把 `trace_exporter` 改成 `"none"`),Disable 永久失败:`restore Codex OTel table: … duplicate or conflicting table "otel"`,本机 token 留在 config.toml 里。新旧版本都受影响,与提示词无关。同一路径下「用户删掉某个接管行」也会被插回原值。
- **根因**:同一组接管键在原文件里有两种写法——`[otel]` 表(`owned.Table`)与根级点号键(`owned.RootOwnedAssignments`)。慢路径逐键合并只作用在 `[otel]` 表上,随后 `insertCodexRootAssignments` 把根级点号赋值**不看冲突、不看表是否还在**整段插回。冲突让 `[otel]` 表留了下来时,根级 `otel.x` 与 `[otel]` 表头在 TOML 里是重复定义同一张表;冲突字段的原值也被插回,覆盖了用户的改动。同一条慢路径里 `filterRemovedCodexSections`(codexcompare.go)早就按冲突过滤 `[otel.x]` 子表,根级赋值却漏了同一条规则。
- **修法**:`restoreCodexRootAssignments`(codexroot.go):先按冲突过滤(且只认写入方收进来的 `otel.<接管键>` 形态);结果里还有 `[otel]` 表时,把剩余赋值改写成表内相对键(只去掉首段 `otel` 与其后的点,其余键段、引号、取值、行尾注释原样)写进这张表;`[otel]` 表没了但还剩 `[otel.x]` 子表(用户把某字段改写成子表)时,在第一个子表前新建 `[otel]` 表放它们——本仓校验器不接受「根级点号键 + 同前缀表头」;都没有时照旧插回根部,保持原写法。
- **为何漏检**:恢复测试几乎都用 `[otel]` 表写法的原文件;根级点号键只在「无冲突」流程里测过(fast path 或空表分支恰好绕开了插回冲突)。直到对抗式测试把「点号原文件 × 冲突」两个维度组合起来才暴露。
- **规则**:同一份数据存在多种表示(表 / 点号键 / 子表)时,恢复与合并的每条规则(冲突过滤、保留用户改动、去掉本机凭据)必须对**每一种表示**各实现一遍,并各有一条「× 冲突」的测试。新增 overlay 恢复分支时,先列出原文件的全部写法,再与「无冲突 / 有冲突 / 用户删行」交叉成测试矩阵(范式:`codex_dotted_restore_test.go`、`codex_prompt_privacy_adversarial_test.go`)。
- **后续(2026-10-03 已修)**:当时记下的三条既有限制都已修复,见下一条。

- **残留外观差异**(既有行为,新旧代码一致):慢路径(无冲突但文件被改过)下,点号键后面紧跟其他表时空行位置不同;夹在点号行之间的注释会被提到前面,带缩进的点号行会留下一行空白。语义不变;稳态的 Enable/Disable 走指纹快路径,逐字节一致。

### 写法规整只做了一半:表头注释、点号改写、点号表作前缀、混写非接管键(已修,2026-10-03)

- **现象**(四条,全部探针复现):①生效期间表头被改成 `[otel] # mine`,停用「成功」但 token 留在文件里;②生效期间整张 `[otel]` 表被改写成根级 `otel.x = …`,同上;③原文件 `otel.x = …` + `[otel.y.z]` 子表,启用被拒;④原文件 `otel.environment` 与 `otel.exporter` 混写,启用被拒(`generated Codex overlay is invalid: duplicate or conflicting table "otel"`)。
- **根因**:①`exactCodexRoot` 拿整行重走严格的 `canonicalTOMLHeader`,而同包 `parseCollectedHeader` 早就容忍行尾注释——同一个「找 [otel] 表」有两套解析,严格的那套认不出就当没有这张表;②恢复只从 `[otel]` 表读当前接管值,点号写法的当前值被当成缺失、全记冲突,而冲突清洗只处理「存在」的字段;③校验器 `makeTOMLHeaderPrefix` 不接受点号键所建的表作表头前缀,比 TOML 1.0 严;④apply 只把**接管**键从根部收走,非接管 `otel.*` 留在根部,随后追加的 `[otel]` 表与之重复定义。
- **修法**:①直接用 `collectTOMLHeaders` 已解析的 `header.canonical`;②③④共用 `moveCodexRootOTelIntoTable`(codexroot.go):把根部 `otel.*` 改写成表内相对键并入 `[otel]` 表——apply 用它收编剩余的非接管键,restore 在合并前用它规整用户的点号改写;新建的 `[otel]` 放在**第一个表头之前**(追加到文末会让 `otel.resource.x` + `[otel.resource.attrs]` 这类原文件变成「点号键扩展表头隐式建出的表」,codex 与校验器都拒绝);校验器按 TOML 1.0 允许点号表作前缀、仍拒绝被表头重新定义。上一轮为绕开校验器写的「只剩子表时新建 `[otel]` 表」分支随之删掉,原值回到根部保持点号写法。
- **与写法无关的兜底**(`rejectLeftoverCodexToken`,codexrestore.go):逐种写法规整永远补不全——评审与对抗测试又找出 6 种 codex 能读的等价改写(多段点号键、把 exporter 展开成 `[otel.exporter.otlp-http]` 子表、根级内联 `otel = {…}`、删掉 `[otel]` 表头、注释掉 exporter 行……),停用都会「成功但留 token」。现在恢复结果只要还含本机 usage token(且原文件自己不含),就拒绝且零写入。这条兜底才是规则②真正成立的保证,规整只负责让常见写法能成功停用。
- **顺带**:校验器曾接受原样的控制字符、DEL 与单独的 CR(`checkTOMLRawBytes` 补上,TOML 1.0 不允许,codex 同样拒绝);又曾拒绝多行字符串里的 CRLF、以及行尾反斜杠后跟空白或 CRLF(Windows 下常见,codex 接受,已放开)。
- **第三轮评审再抓一个**:新建 `[otel]` 改放到第一个表头之前后,`removeCodexSeparator` 不看自己删的是不是空行——最常见的「`model = …` 紧跟 `[mcp_servers.x]`」原文件在生效期间被改写成点号键时,把上一行的换行删掉、两行粘成一行,停用被拒。现在只删真正的空行。教训:改了某段内容「放在哪」,要回头查所有按「前一个字节」做判断的收尾逻辑。
- **外部判定**:改校验器前先用真机 codex 判定(`CODEX_HOME=$(mktemp -d)` 放入待测 config.toml,跑 `codex mcp list`;解析失败会打印 `failed to load bootstrap configuration`)。codex 0.154 接受「点号键 + 子表」「表头注释」,拒绝「重复 [otel]」「点号键后再写 [otel] 表头」,与 TOML 1.0 一致。**校验器只能比 codex 更严,不能更松**——更松会让我们写出 codex 读不了的配置。
- **为何漏检**:每条都只在「某种写法 × 某个流程」的组合下出现,而测试矩阵按单一维度铺(只测表写法的冲突、只测点号写法的无冲突)。上一轮的对抗式测试把它们找了出来,当时以 skip 记账而不是放过。
- **规则**:①同一概念(找 [otel] 表、读当前接管值)只能有一套解析;新增解析入口前先 grep 现成的那一套。②overlay 要求「启用前、生效中、停用后」三个时刻对同一组写法给出同一个结论:能启用的写法必须能停用干净,生效期间用户改成的任何 codex 能读的写法,停用结果只能是「成功且无 token」或「拒绝且零写入」,绝不能「成功但留 token」——靠末端兜底保证,不靠穷举写法。③碰到「比规范更严/更松」的校验器,以真机工具的判定为准做差分测试(范式:`codex_overlay_layouts_adversarial_test.go` 的 `ValidatorMatchesCodex`,外部判定用 python3 tomllib + `CODEX_HOME=$(mktemp -d) codex mcp list`),再决定改到哪里;校验器只能比 codex 严,不能比它松。
- **仍存在的限制**(都是 fail-closed:拒绝且零写入,不会出现「停用成功却留 token」;但被拒期间 token 仍在用户文件里,直到用户改回):①TOML 1.1 写法(跨行内联表、内联表尾逗号、`\e`/`\x` 转义、省略秒的时间)与文件开头的 UTF-8 BOM,codex 0.154 接受、本仓拒绝(BOM 要让 overlay 各个扫描器一起认,单独放开校验器不够)——原文件这样写时无法启用;生效期间改成这样时停用被拒,要用户改回。②生效期间把 `[otel]` 改写成点号键后,Enable/Compose 会把四个接管键都报成漂移(`ownedFingerprints` 只读 `[otel]` 表),值其实没变;停用不受影响。③只有非接管点号键(如 `otel.environment`)的原文件,改过文件后停用会变成 `[otel]` 表写法;规整出的 `[otel]` 放在第一个表头之前,原本写在该表头上方的注释(如 `# MCP servers`)会落到 `[otel]` 上方。都只在慢路径出现,稳态停用仍逐字节还原。

## Bidi 上行通道

### BidiAppend 把「ack」绑在「actor 处理完成」上,高负载时被 mitm 判成 502

- **现象**:Cursor 偶发 `RetriableError: [unavailable] HTTP 502`;app.log 成串 `ERR 转发失败… timeout awaiting response headers`,路径全部是 BidiAppend,集中一两分钟后自愈。
- **根因链**(2026-08-27 真机 96 条 502):多会话同时切 turn → 会话 actor 单线程做慢命令(MB 级 context 全量重写 + F_FULLFSYNC + 全量 prompt Compile)→ BidiAppend 经 appendSeq 按 seqno 串行化 + `postStreamCommandWait` 同步等 actor,三层等待均无超时 → 同请求后续 append 排队 >60s → mitm 内部转发 `ResponseHeaderTimeout`(60s) 到点,`mitm/service.go` 以 502 回给 Cursor。同管道的 kv_result(checkpoint blob 确认,5s 预算)一并被堵,超时触发 `finishAfterCheckpointSyncFailure` 直接终结 turn(用户看到 Cancelled)。
- **修法**:①BidiAppend 快速 ack——seq 校验后异步投递(`dispatchInboundIntentAsync`),排队+入队共用 15s 预算(远小于 mitm 60s),预算耗尽/mailbox 饱和返回 CodeUnavailable 让 Cursor 稍后重试;②kv_result 纯记账内联完成(`applyCheckpointBlobResult` 只动 stream.mu 保护的 map),收尾经 `streamCommandCheckpointSync` 回 actor,blob 超时兜底先查 ready 再判失败;③superseded cancel 改有界等待,消除双 actor 互相 cancel 的 AB-BA 死锁。
- **规则一(无界等待)**:协议语义是 fire-and-forget ack 的入口,handler 里不允许出现任何无界等待;每加一层等待都要能回答「谁先超时、超时后客户端看到什么」。内部跳的超时(这里是 mitm 60s)是硬约束,业务层预算必须显著小于它。
- **规则二(序号器双出口)**:序号推进(Release)与归还(Abort)必须分开——只有「消息真正被消费/入队」才推进;失败一律推进的话,客户端重试同 seqno 会被判 stale 静默丢弃。
- **规则三(异步化配套)**:把同步 handler 改异步 ack 时,「已 ack 的命令」静默蒸发是红线:actor 退出必须 drain mailbox 残留并向 onError/result 发 interrupted;入队成功后要复查 done(select 在 done 与 mailbox 同时就绪时随机选边,「入队成功」可能是假的)。
- **为何漏检**:既有测试全部直接调 handler 或在 actor 内部测,从没有「actor 卡住时从 handler 入口打进来」的用例。wedged-actor 手法(手工设置 ActorMailbox 不启动消费者)已入 `bidi_dispatch_test.go`,新增 bidi 入口路径照此覆盖。

### request_id 复用只填空状态,不复活执行器、不清旧代产物

- **根因**:Cursor 会复用 request_id 开启后续 turn,但 `OpenStream` 复用路径只填空 map,不复位 terminal Status 与 actor 通道;actor 因终态退出后 done 已关,`ensureStreamActor` 见通道非 nil 不再拉起 → 复用后所有派发确定性 interrupted(run 得 500),直到 30s 保留期把流整个移除。
- **修法**:①OpenStream 复用路径:流处终态则复位 Status/Phase、截断 Backlog、清 TimerTokens 与 PendingCheckpoint(+BlobWrites)、停 cleanup timer;done 已关则摘除 actor 通道(与终态判定是两个正交条件);②ensureStreamActor 点用自愈:done 已关且流非终态 → 换新通道重启 actor,终态流保持死通道返回 interrupted;③双 actor 不变式:只在 done 已关(actor 必然已退出)时换通道,且全程 stream.mu 下 check-and-set。
- **规则(复活对称性)**:复活终态资源时,凡是「终结路径清理过、新生路径会重建、或能自主行动」的状态,复活路径必须同样清理。**计时器最优先**——旧 turn 的 orphan/checkpoint 计时器走无条件取消语义,漏清 token 会在新 turn 出生窗口(run 命令尚未处理时)把它误杀。
- **superseded cancel 代际语义**:`TurnEpoch` 在 OpenStream 与 ConversationID 同锁盖章(dispatch 顺序=代际顺序);superseded cancel 携带发起方代际,目标更新则忽略(较新者胜出),用户 cancel(epoch=0)永远生效——消除近同时双 run 经有界等待超时后互杀的问题。并发对决测试 20 轮钉住「恰好旧者死、新者活」。

## 会话历史持久化

### 每追加一条事件就整份重写 context.json,并发子代理一多就把整个后端拖死

- **现象**(2026-08-31 真机):Cursor 报 `An unexpected error occurred`,app.log 两分钟 61 条 `转发失败… net/http: timeout awaiting response headers`,路径全是 BidiAppend。VibeOne 常驻 300%+ CPU、3.2 GB physical footprint,到 18090 有 **1130 条 ESTABLISHED + 1941 条 TIME_WAIT**、1849 个 fd。
- **触发条件**:plan 模式的子代理扇出。真机 `subagent_type_name=explore/generalPurpose` 的会话同时活着 **~150 个**(`find ~/.vibeone/history -maxdepth 2 -name context.json -mmin -3 | wc -l`),每个 context 0.2–2 MB。
- **定位的关键一步**:`curl -w '%{time_total}' http://127.0.0.1:18090/healthz` —— 一个零工作量的 handler 实测 **0.13–5.3 s**,而 TCP connect 只要 0.4 ms。这一条就把「某把锁卡住了 BidiAppend」排除掉,证明是**整个进程被 CPU/GC 饿死**。怀疑单条路径慢之前,先拿最便宜的 handler 量一次基线。
- **根因**:`AppendEntries` 追加一条事件的成本是 O(整个会话),而且重复很多遍——读回整份 context.json 并 `json.Unmarshal`、`json.Marshal` 后再 `json.Indent` 出第二份全量副本、`append(data,'\n')` 为一个字节再复制一遍、`cloneConversationFile` 把整条历史深拷贝出来只为了把 `Entries` 置空、两次 `syncDirectory`(macOS 上是 F_FULLFSYNC,单次 10–30 ms)。基准实测:往 1.22 MB 的 context 追加一条,**61–102 ms / 9.2 MB 分配 / 5669 次分配**。
- **修法**:①`conversationContextCache` 把已解析的 entries 常驻内存,按 `(size, mtime)` 指纹校验,命中即免去读盘+反序列化;②context.json 改紧凑写(`writeJSONFileAtomicCompact`);③去掉纯浪费的深拷贝与 `append(data,'\n')`;④目标文件已存在时不再 fsync 父目录(临时文件本来就没 Sync 过,这条路径的语义一直是「尽力而为的原子替换」);⑤`appendSequenceTracker` 的过期清扫从「每次 BidiAppend」降到 30s 一次;⑥mitm 到 backend 的 client 设 `MaxIdleConnsPerHost`(默认值 2 导致上面的连接风暴)。修后:**6.2–8.9 ms / 2.1–2.4 MB / 1052 次分配**,`LoadConversation` 从 8.5–12.6 ms 降到 0.16–0.31 ms。
- **规则一**:任何「每个事件都要把聚合体整份重写一遍」的持久化,成本是 O(历史长度 × 事件速率 × 并发会话数)。单会话下看不出来,多会话扇出会以三次方的姿态爆掉。落这类结构时先问:**同一份数据在一次写入里被完整遍历/序列化/拷贝了几遍?**
- **规则二**:`encoding/json` 序列化 `json.RawMessage` 时会对它跑一遍 `compact` 校验——profile 里 `json.appendCompact`+`stateInString` 占了修后剩余 CPU 的 59%。用 RawMessage 存大载荷时,全量重写的下限就在这里,真要再降只能改成追加式日志。
- **遗留**:context.json 仍是全量重写。彻底解法是追加式(JSONL)历史 + 周期快照,但会牵动 compaction / rewind / ReplaceEntries / 导入,单独立项。
- **回归入口**:`internal/backend/forwarder/file_store_bench_test.go`(单会话 append/load + 48 会话并发轮次)、`context_cache_test.go`(外部改写必须失效、返回值不得污染缓存、按字节 LRU)。

## 启动路径

### 构造函数里做 O(全部历史) 的回填,主窗口每次启动等 26 秒

- **现象**(2026-09-30 真机):每次打开 25–26s 才出现主界面;app.log 里 logger.Init 首行到「应用版本」(ApplicationStarted)恒定 25–26s 空档。窗口出来后服务状态、首页指标还要再卡约 20s。
- **定位**:从 shell 起第二个实例——单实例检查在 `application.New` 里,慢段在它之前,第二实例会完整重放这一段——第 3/8/22 秒各发一次 SIGQUIT 取 goroutine 栈(Go 栈回溯靠 pclntab,strip 过的发布包照样能用)。三次都停在 `NewHost → rebuild → forwarder.NewService → SyncAllCursorTranscriptsBestEffort`。
- **根因**:transcript 回填(2391 会话 / 1.5GB:逐个解码 context.json、重写 Cursor transcript、F_FULLFSYNC,内容不变也写)挂在 `NewService` 构造函数上;`NewHost` 在 `app.Run` 之前同步构造;`Host.Start` 持 `runMu` 重建时再跑一遍,`GetState` 被卡。实测主要成本是 JSON 解码(0 写入时仍要 20s),不是 fsync。
- **为何漏检**:功能来自上游,开发机历史小时看不出来;「Host.Start 前置构建 rebuild 23s」曾被当作高负载现象记下(见「退出钩子不与启动流程串行」),没追到 rebuild 里到底在做什么。
- **修法**:回填移出构造函数,由 Host 在服务起来后后台跑一次(`host_backfill.go`:Stop 取消并有界等待;Stop 超时后再 Start 会补跑)。`BackfillCursorTranscripts` 用指纹索引(state/context/transcript 的 size+mtime、目录是否存在)零 IO 跳过,字节相同不写。真机:`NewHost` 26s → 20ms;回填首次 20s(后台)、之后 353ms。
- **规则一**:`app.Run` 之前执行的任何构造函数,成本必须与用户数据量无关。新增构造期工作先问「它会随历史长大吗」,会就挪到后台,并交给有生命周期的属主(能取消、能等退出)。
- **规则二**:同步工作挪到后台,「启动时没有并发写者」这个隐含前提随之消失。本例暴露两处:读快照在锁内、写在锁外(旧快照覆盖实时写入);`includeLatestStatus` 补的状态行与 Cursor 自己追加的 `turn_ended` 叠成两行。后台化必须重审锁范围与语义冲突:读-判-写放进同一把会话锁;本进程实时写过的会话交给实时路径。
- **规则三**:指纹只覆盖输入文件,不覆盖代码。投影输出变了必须 bump `transcriptBackfillIndexVersion`;`TestTranscriptProjectionChangeRequiresIndexVersionBump` 把全部输出分支钉在一个哈希上。
- **反直觉**:只读 state.json 预筛不可靠——真机 1262 个 state 里没有 transcript 目录的会话,1243 个的目录在 context 的 `request_context` 条目里(`normalizeLoadedConversation` 会恢复)。
- **测试教训**:带「跳过标记」的夹具会让守护测试空转。经实时路径落盘的会话自带 live 标记,回填直接跳过,于是把同步回填塞回 `NewService`,测试照样通过。夹具必须先 `simulateProcessRestart`,守护测试一律做变异检验。并发测试别靠时间窗口:用进程内锁表的等待者数(`refs>=2`)做确定性握手,高负载下漏检率从 7–59% 降到 0。

### 构造函数里 fire-and-forget 起写盘 goroutine,建 host 的测试与临时目录清理赛跑(2026-10-08 已修)

- **现象**:`internal/client` 的 C17A 诊断测试在全量并行下偶发 `TempDir RemoveAll cleanup: unlinkat …/001/.vibeone[/history]: directory not empty`;12 进程并行 `-count=40` 时 12/12 失败。
- **根因**:`forwarder.NewService` 构造时 `go` 起 history 维护(`MkdirAll(history)` + 建锁文件),没有属主,Stop 不等它。`Host.rebuild`(NewHost、Start、未运行时 SaveConfig)每次新建服务就再起一个。测试临时 HOME 的 `RemoveAll` 刚删掉 `.vibeone/history`,维护又把它建回来,`rmdir(.vibeone)` 就报 ENOTEMPTY。
- **为何漏检**:维护只跑约 1ms,单跑恰好在清理前结束;不建 host 的测试碰不到。失败时 dump 栈也抓不到它——`RemoveAll` 返回时它早已退出。
- **定位手法**:用 `-overlay` 给 GOROOT 的 `testing.go` 加清理计时与残留清单,给维护 goroutine 加起止时间,再按时间窗口对齐:8/8 次失败的残留都是 `.vibeone/history`,而且都是该测试自己的维护落在 `RemoveAll` 窗口内。维护前加 20ms 延迟可以确定性复现:旧代码每个测试的临时目录删完后都被重建(62 个),新代码 0 个。
- **修法**:`NewService` 不再起后台工作;维护改为 `RunHistoryMaintenance(ctx, root)`,由 `backend.Host` 在 rebuild 时后台启动,并记下每一轮——被换掉的旧服务那一轮也记(`host_maintenance.go`)。Stop 在 `runMu` 内取消,锁外按调用方 ctx 有界等待,与 `host_backfill.go` 同一套路。
- **规则一**:构造函数里不得用 `go` 起任何会写盘的后台工作,要交给有 Stop 的属主。属主可能多次重建组件时,每一轮都要记账,不能只记最新一轮。
- **规则二**:测试建出带后台工作的对象,就要在 Cleanup 里 Stop 它(`newTestBackendHost` / `stopBackendHostAtCleanup`)。Cleanup 后进先出,注册要晚于临时 HOME 的 `t.TempDir()` / `t.Setenv`,这样 Stop 才排在删目录之前。间接建出来的也算:`ensureRelayHost` 会顺带 `ensureBackendHost`,只 Stop relay host 不够。
- **清扫手法**:按 grep `NewHost` 清扫会漏掉间接调用(首轮就漏了 `TestAttachUsageObserverReachesLazilyCreatedRelayHost`)。用 `-overlay` 让每一轮维护记下创建栈、被取消时打标、阻塞到被取消为止,再在 `testhome` 的 `m.Run` 之后打印从没被取消的轮次。这样能按包列全,不靠时间窗口。
- **规则三**:「Stop 必须等后台工作」用阻塞 seam 加栈握手判定(`waitUntilStopBlocks`),不靠 sleep。变异检验时,去掉 Stop 里的等待或 rebuild 只记最新一轮,`TestStopWaitsForEveryInFlightHistoryMaintenance` 都必须变红。

## 配置加载与热重载

### 加载失败就「留档 + 写默认」,热重载把运行中的渠道清空,前端再把空配置写回

- **现象**(2026-10-07 复核,44d5539 引入、未发布):config.yaml 写坏一次,下一个热重载周期运行中的全部 Provider 消失,界面零提示。
- **根因一(后端)**:`Store.Load` 解析失败或 `NormalizeConfig` 失败都走 `recoverCorruptLocked`——原文件改名、写回默认配置。热重载第一轮失败后文件已被改写成默认值,第二轮指纹变化,加载到空配置。`SaveLastAgentModelHash` 还会在用户改文件的中途用旧配置覆盖它。
- **根因二(前端镜像过期)**:后端修好后,前端并不知道——`Manager.Subscribe` 没有任何订阅者,热重载不通知前端。前端仍拿着降级期间的默认配置,`startService` 启动前照常 `persistUserConfig`,把空 Provider 写回刚修好的文件;此时文件能加载,也不留副本。再叠一层:配置健康状态的初值等于「健康」,启动时若先加载配置、后同步状态,两次调用之间被修好的文件会被当成一直健康,恢复检测落空。
- **修法**:
  - 加载失败只另存一份按内容去重的 `.corrupt-<纳秒>` 副本,不改原文、不写默认值;
  - 热重载失败保留上次有效配置并进入降级态,后台写入只改内存;
  - 显式保存前总是先留副本,覆盖后保留副本路径提示;
  - 失败原因写进 app.log;
  - 前端在降级解除时整份重载配置,`startService` 等重载完成再写;启动时先同步服务状态再加载配置。
- **规则**:①加载失败的路径一律不写盘,写盘只能是用户的显式动作。②后端状态在前端有镜像时,后端的「降级 → 恢复」必须让前端镜像整份刷新,否则下一次「保存当前界面」就是用过期镜像覆盖磁盘。③状态初值不能和某个真实取值同义(同下文「探测类状态的默认值」)。
- **既有遗留(未修)**:正常运行中用户手改 config.yaml,后端热重载成功,前端同样不知道;之后在界面上保存或启动服务,会用旧的界面状态覆盖手改内容。修法同规则②,但会改变正常路径,需单独立项。
- **回归入口**:`internal/backend/server/config/manager_health_test.go`、`manager_archive_test.go`、`store_decode_test.go`;`frontend/tests/startServiceConfigRecovery.test.mjs`(用 `@wailsio/runtime` 的 `setTransport` 记录真实绑定调用,方法名从生成的 bindings 反查)。

### 拿「降级态」当「磁盘能不能覆盖」的判据,后台写入覆盖了节流窗口内刚写坏的文件(2026-10-08 已修)

- **现象**:用户手改 config.yaml 存了个错字,500ms 热重载节流窗口内 Cursor 切了 agent 模型,`SaveLastAgentModelHash` 用内存里的旧配置覆盖了用户的文件(只剩 `.corrupt-` 副本),横幅还说「无法加载的 config.yaml 已被本次保存覆盖」——用户根本没保存过。
- **根因**:后台写入只问「是否降级」,而降级标记要等热重载探测到坏文件才置位,节流窗口内刚写坏的文件不在降级态。显式保存与后台写入又共用同一个写盘流程,「覆盖前留副本 + 记 `ArchivedPath`」这类只属于显式保存的副作用被一并带给了后台写入。
- **修法**:后台写入专用的 `Store.Save` 在 `store.mu` 下先用 `decodeConfig` 查磁盘原文,无法加载就拒写、留副本并返回 `*CorruptConfigError`;`Manager.saveBackground` 收到后照热重载失败处理(进入降级态、只改内存),取内存配置、写盘、记失败全程持 `reloadMu`。`ArchivedPath` 只由显式 `Save` 设置。
- **规则**:「能不能覆盖磁盘」要在写盘的同一把锁下现场查,不能借用异步探测留下的结论(降级标记、指纹、节流后的快照),它们只说明「上次看时」。写盘入口按调用者分开,覆盖与提示类副作用只属于用户的显式动作。
- **既有遗留(未修)**:节流窗口内用户手改成**能加载**的内容,后台写入仍会用内存旧配置覆盖它(`TestSaveLastAgentModelHashNeverLeavesRestorePoint` 的夹具正是这一情形)。修法是后台写入前绕过节流重载一次,会改变正常路径,需单独立项。
- **回归入口**:`manager_background_write_test.go`(`holdReloadThrottle` 把上次热重载时间推到未来,确定性复现节流窗口,不靠 sleep)。

## relay 直通流与诊断

### 把「读上游出错」当成「请求没完成」,已收口的响应被断流(2026-10-08 已修)

- **现象**:直通流中途失败改为 `panic(http.ErrAbortHandler)` 之后,上游在 `message_stop` / `response.completed` / `data: [DONE]` 之后不写 chunked 终止块或 RST 断开(部分网关、CDN 如此),main 上客户端读到正常结束,改后被断流:Codex 整轮重试(重复请求与计费),摘要把成功请求记成 `stream_interrupted`。非流式 JSON(非流式补全、count_tokens)按 chunked 发完后同样断开、完整的压缩事件流同样断开,也都被断流。
- **根因**:完成与否看的是传输层(`streamCopy` 有没有 readErr),而请求的完成判据在协议层(终止事件是否已整帧写给客户端、JSON 顶层是否已闭合)。
- **为何漏检**:旧行为钉子只有「上游干净结束」,计划里的回归风险只列了「正常 EOF 被当成失败」,没有「已完成 × 传输层不干净」这个组合。第一轮修复只按协议事件铺了事件流;非流式 JSON 只钉了 `Content-Length` 版本(Go 读到声明长度就返回干净 EOF,本来就不受影响),真正受影响的 chunked 版本没测;压缩流被归为「识别不了就照新处置中断」,文档却写成与 main 一致。
- **规则**:改变传输错误的处置(中断、重试、记失败)时,新处置只用在**能确认没完成**的响应上,识别不了的一律沿用旧处置。按「响应形态(事件流 / chunked JSON / `Content-Length` / 压缩实体 / 非补全路径)×收尾方式(干净 / 无终止块 / RST / 空闲超时)」铺矩阵,每格一条经真实 HTTP 连接的测试(范式 `relay/stream_terminal_test.go`、`relay/stream_body_verdict_test.go`);仍与旧行为不一致的格子逐条写进 conventions §5,不能笼统写「与 main 一致」。

### 连接成因只看里层错误,把代理的锅甩给上游

- net/http 经代理时把连代理失败包成 Op 为 `proxyconnect` 的 `*net.OpError`,里层仍是 `ECONNREFUSED` / DNS / 超时。按里层判成因,代理没开就会写成「对方拒绝连接」。判定成因先认是哪一跳失败;判据集中在 `reqdiag.ConnectCauseOf`,relay 与测速摘要共用。

### 新增「每种组合只记一次」的日志照抄了一半

- 剔除工具日志用包级 `sync.Map` 去重、`%s` 写客户端 type:能伪造 app.log 行,去重集合无界增长。同包的入口观察、清单外路径早就是 `onceSet`(64)+ 只记类别。新增这类日志直接复用 `onceSet`,外来字段截断后用 `%q`。

## 客户端接管还原

### 没有快照时只给一条没有出路的错误,「待还原」的残留永远还原不掉(已修,2026-10-08)

- **现象**:Codex 接管中异常退出、快照条目又丢了(删过数据目录等),托管清单一直标「指向本机中继」,启动残留提示条每次启动都回来,全部还原 / 卸载前清理每次都报「客户端 codex 尚未保存原始快照」。
- **根因**:`RestoreWithoutSnapshot` 对 Claude 只剥我方值,对 Codex 直接转交 `Restore` 报错——同一状态在两个客户端上两套结论;清单判「待还原」(`liveIsManaged`)与还原路径能处理的范围对不上,形成死循环。
- **规则**:①界面会标成「待还原」的状态,还原路径必须有一个能让它消失的结局:成功,或拒绝且错误写明手工出路(删哪几行、备份在哪)。「每次都报同一句没有出路的错误」不算 fail-closed。②没有基线时只剥无歧义的我方值(占位 key、模板证据),并且比捕获清洗更保守:捕获清洗解析不了就清空(改的是快照副本),直接改 live 时解析不了必须一个字节都不写;没有占位 key 的 auth.json 逐字节不动(可能是接管期间重新登录的凭据)。范式:`internal/clients/codex_no_snapshot.go`。
- **测试**:用真实 Apply 造现场再 `ForgetSnapshot`,断言还原后清单不再 pending、下次启动的 `CaptureLaunchResidue` 为 clean(`internal/client/restore_all_codex_residue_test.go`)。

### 陈旧条目只在「全部还原」里认,停服、退出、停用接管照旧拿旧快照覆盖(已修,2026-10-08)

- **现象**:main 上停用接管从不删快照条目。升级后开关仍开着、本次会话服务没起来(自启被授权闸门拦下、端口被占),用户重新 `codex login` 后退出 VibeOne 或点「停用接管」:auth.json 被几个月前的快照整份覆盖,新登录丢失;Claude 侧会把用户删掉的旧 `ANTHROPIC_API_KEY` 补回去。
- **根因**:陈旧判定(`RetireStaleSnapshot`)只接在全部还原的调用方 `restoreClientForAll`,停服 / 退出(`restoreCapturedSnapshotLocked`)与停用接管(`restoreClientLocked`)没有;停用前的预演 `RestoreConflicts` 也不认,三选一里「恢复接管前的值」成了无效选项;前端完成提示按停用前的 `snapshotCaptured` 说「已还原」。
- **修法**:归档判定挪进两个共用的 Locked 函数开头(`retireStaleSnapshotLocked`),归档后直接返回、不再交给无快照恢复——陈旧判据(能严格解析、不含任何我方值)比无快照恢复的触发条件严,交过去只会是 no-op,却要再读一遍 live;预演对陈旧条目返回空;完成提示按这次返回的 `lastRestore` 判(`state/restoreChoice.js` 的 `disableDoneText`)。
- **规则**:①保护性判据加在所有入口共用的那一层,不加在某个调用方;加之前列出全部入口(这里是停服、退出、停用、全部还原)各写一条测试(`restore_all_stale_test.go` 的 `staleEntryActions`)。②前端「已完成某事」的提示按后端这次返回的结果判,不按调用前的状态猜。
- **测试替身**:`failingFinishOverlay` 注释说「真实实现此时会回滚 live」,实际没回滚;生产代码开始读 live 判陈旧后,它造出了现实里不存在的「live 已恢复、条目还在」现场。模拟回滚语义的替身必须真的回滚,注释不算。

## 界面文案与状态口径

### 对外承诺写在文案里,却没人回到代码核对

- **现象**(2026-09-30 PM 审计):指南写「VibeOne 没有服务端」「请求不过任何第三方」「只改用户级配置，随时一键还原」,证书卡写「两者都在停止服务或移除证书时自动还原」、手动删证书指向 certmgr.msc。逐条对照代码,至少 7 处与代码相反或误导:授权服务器会上送设备信息;Cursor 设置是删键而不是还原;装的是系统级根证书;Windows 证书在 `Cert:\LocalMachine\Root`(certmgr.msc 只看当前用户);macOS 只删钥匙串里的证书会留下 admin 域孤儿信任设置。
- **根因**:文案是按「想做到的样子」写的,代码后来变了或从没做到;没有任何测试把文案和 Go 侧事实绑在一起。
- **规则**:凡是关于「数据去哪、改了用户什么、怎么撤销」的句子,写之前找到对应代码行;依赖尚未修的后端行为时写「现在的如实版」,不提前写修好后的承诺。能从 Go 源码取到的事实(证书 CN、路径)用测试直接读 Go 常量比对(范式:`frontend/tests/onboardingCopy.test.mjs` 读 `internal/certs/fingerprint.go` 的 `CASubjectCommonName`),再做一次变异检验确认测试会红。
- **隐藏一个字段 ≠ 隐藏这个取值**(2026-10-08,诊断信息「隐藏上游地址」):第一版只把摘要与配置形态的 `host=` 字段写成 hidden,文案也说「请求摘要里不写渠道的 host」;可连不上上游时的错误原文是 `Post "https://<host>/v1/messages": dial tcp: lookup <host>`,同一个 host 照样在 `error=` 里,app.log 的失败行又再写一遍。隐藏或脱敏某个取值前,先列出它还会嵌在哪些自由文本里(错误原文、lastError、日志),按取值替换而不是按字段名置空;测试夹具要把取值放进自由文本,只放在结构化字段里的夹具证明不了「隐藏」。
- **新入口复用旧动作,文案跟旧入口的如实版本走**(2026-10-08,全部还原确认框):全部还原与停止服务是同一套恢复,接管页、恢复方式选择、Codex 页都写了「auth.json 整份恢复」,新确认框却另写一句概括「只还原接管改写的几项」,把接管期间重新登录的凭据会被换掉这件事藏了起来。新入口触发已有动作时,先 grep 已有入口怎么描述同一动作,照它的口径写,并用测试钉住关键短语(范式:`managedFootprint.test.mjs` 的确认框测试)。
- **联网清单是单一真源**:指南 `NetworkList.vue` 与 README「联网清单」必须同步改;新增任何出站请求(含本机 OTel 转发到用户原导出地址这类间接出站)都要在两处各加一行。
- **列举式文案读起来就是完整清单**(2026-10-08,出站代理作用范围):设置页、指南、README 只列了五类请求,漏掉价格表检查、Cursor 转发与账号、OTel 转发——它们走 `http.DefaultClient` / 克隆 `http.DefaultTransport`,启动时被 `netproxy.InstallDefaultTransport` 接管,同样受手动 / 直连管辖。列举「作用于哪些请求」时逐行对照联网清单;`netProxy.test.mjs` 的 `PROXY_SCOPE_BY_ROW` 要求清单每一行都表态,三处共用同一句,不经 netproxy 的直通连接要单独写明。

### 同一个「已接入」概念,三处各算各的

- **现象**:中继页页头写「1 / 3 个工具已接入」,旁边却是「本机中继没有运行」;同页「开始使用」清单又说 Cursor 还没接入。
- **根因**:CLI 的计数走 `clientStatusTone`(不看服务是否运行),Cursor 只看证书,清单另要用户手动确认——三套判据散在三个文件里。
- **规则**:状态判定集中在 `state/onboarding.js`,并且**把两种语义起成两个名字**:`toolConnected`(技术上此刻是否走本机中继,给中继页与侧栏)与 `checklistToolDone`(上手是否完成,给清单,Cursor 需要用户确认、与服务是否运行无关)。停服暂停态只认 `uiClients.takeoverPaused`。新增任何「已接入 / 已完成 / 已暂停」展示前,先在这两个模块里找现成判据,找不到就加在那里,不要在组件里再写一份。

### 探测类状态的默认值写成「不支持」,「还不知道」无从区分

- **现象**:启动时开始使用清单闪现一下又消失,Cursor 行闪一下绿色。
- **根因**:`createEmptyCursorCAStatus().state` 默认 `"unsupported"`,探测回来之前的「未知」与真实的「不支持」同值,依赖它的判定只能二选一地猜。
- **规则**:异步探测得到的状态,默认值必须是独立的「未知」(本仓用空串),界面展示的兜底(`cursorCAState` 的 `|| "unsupported"`)放在派生层。凡是会因状态未知而出现/消失的 UI,先判未知再判取值。

## 前端组件

### 把系统字体拷进仓库打包分发(2026-10-10 已修)

- **现象**:`frontend/src/style/fonts/PingFang-Medium.ttf`(约 11 MB)从初始提交起就被 `@font-face` 引用、随 macOS 与 Windows 包一起分发。字体自己的 name 表写着版权 `Apple Inc.`、许可说明 `Apple Inc internal use only. Do not distribute.`。
- **根因**:为了让中文在各平台字重一致,直接从 macOS 系统字体目录拷了一份。界面规范只写了 Source Sans 3 + IBM Plex Mono,没人回头核对这个中文回退字体的许可。
- **规则**:`fonts/` 只放许可明确允许再分发的字体(当前两款都是 SIL OFL 1.1);中文回退到各平台自带字体(PingFang SC / Microsoft YaHei UI / Noto Sans CJK SC),不打包。引入任何第三方字体、图标、数据文件前,先读它自带的许可字段(字体看 name 表的 0、13、14 号记录),再决定能不能进安装包。
- **许可要随包可见**:允许再分发不等于可以光秃秃地分发。OFL 1.1 条款 2 要求每份副本带版权声明与许可正文,且用户能方便地看到;打包的 woff2 只在 name 表里留了 OFL 链接。现在每款字体在 `fonts/` 配一份 `OFL-<Family>.txt`(取自官方仓库,只统一换行、去行尾空格),经 `?raw` 打进前端包,在设置 › 关于与激活页底部展开查看(未激活、授权到期的用户进不了设置页,同样在用这些字体)。
- **回归入口**:`frontend/tests/fontLicenses.test.mjs`(目录白名单、`@font-face` 引用、正文与 tailwind 字体栈)、`frontend/tests/fontNotices.test.mjs`(每款字体都有带版权方的 OFL 全文且正文哈希等于 1.1 原文、两处页面无条件接入)。
- **说明**:git 历史里仍有这份文件;仓库是私有的、也没有发布过安装包,所以只从当前树删除,不改写历史。

### 在 `<Select>` 上写 class,Vue 静默丢掉,布局悄悄变了

- **现象**(2026-10-08 审查):渠道抽屉的预设下拉挪进横排后写了 `class="min-w-0 flex-1"`,实际缩成文字宽度(520px → 约 210px),宽度还随选项变化。静态断言只查文案,全绿。
- **根因**:`Select.vue` 的模板是 `div` + `Teleport` 两个根节点,又没有转发 `$attrs`;多根组件不会自动继承 class/style,Vue 只在开发模式打一条 Extraneous non-props attributes 警告。`StepMapping.vue` 的 `class="mt-1 max-w-[220px]"` 一直是同样不生效的状态(改成生效会改变现有布局,只登记不修)。
- **规则**:布局类写在包住 `<Select>` 的普通元素上。`frontend/tests/selectAttrs.test.mjs` 钉住两件事:Select 仍是多根且不转发 `$attrs`;src 下除登记过的 StepMapping 外不许在 `<Select>` 上写 class/style。将来要给 Select 转发 `$attrs`,先想清楚 StepMapping 的布局会跟着变。
- **验证手法**:仓库没有组件挂载设施,但 `vue/compiler-sfc` + `vue/server-renderer` 能在 Node 里把组件 SSR 成 HTML;再配上构建出的 CSS 放进浏览器量宽度,布局回归就能拿数字对比,不靠肉眼。

### 抽屉里用 `showModal` 做确认,弹窗被抽屉盖住

- **事实**(2026-10-08,C22 设计时核对):全局确认弹窗 `Modal.vue` 的遮罩是 `z-999`,`Drawer.vue` 的面板是 `z-9999`、遮罩也是 `z-999` 且在 DOM 里更靠后。两者都 Teleport 到 body,抽屉打开时调 `showModal`,弹窗整个被抽屉遮罩压暗,右半边(确认按钮所在)被抽屉面板盖住,点到的是抽屉遮罩,抽屉直接关掉。
- **规则**:抽屉里的二次确认写成抽屉内的行内确认块(范式:`ProviderModelBatch.vue` 停用前列出被档位引用的模型);确实要用全局弹窗,先关抽屉,或者把弹窗层级调到抽屉之上并检查所有现有调用方。
- **验证手法**:要验证点击后的状态变化,不必装 jsdom。用 `@vue/runtime-core` 的 `createRenderer` 写一个节点是普通对象的最小渲染器(元素对象补 `addEventListener` 空实现,`v-model` 才不报错),再加一个把 `.vue` 经 `compileScript({ inlineTemplate: true })` 编成 ESM 的 `registerHooks` 加载钩子,就能在 Node 里挂载组件、直接调用按钮的 `onClick`、断言状态。这套已收进 `frontend/tests/vueMount.mjs`(范式:`providerModelBatch.test.mjs`)。
- **反直觉**:不要在 `warnHandler` 里直接抛错。Vue 的 `warn` 没有 try/finally,抛出后 `isWarning` 停在 true、依赖追踪停在暂停状态,同一进程里之后的警告全被吞掉(实测第一个警告之后的用例照样全绿)。`vueMount.mjs` 先收集警告、在 `unmount` 时统一抛出,所以每个挂载测试结尾都要调用 `unmount`。
- **Teleport**:`Select`、`Drawer` 等组件用了 `<Teleport to="body">`,自定义渲染器不提供 `querySelector` 时挂载即抛 `Cannot read properties of null (reading 'toString')`(Vue 格式化「目标无效」警告时对 null 调 toString)。`vueMount.mjs` 让它返回一个游离节点,Teleport 的内容不进 `root`,`textOf(root)` 看不到下拉层。

### 行内组件保存后再 emit,父组件收不到

- **事实**(2026-10-08,C18 设计时核对):模型页的测速行按 requestHash 生成 key、按 hash 找测速结果。改了进 hash 的字段(端点、显示名等)并保存后,旧行连同里面的组件立刻被卸载、换成新行。Vue 3.5 的 `emit` 第一句就是 `if (instance.isUnmounted) return`,在 `await saveProviderAt(...)` 之后再 emit 会被静默丢掉,后续动作(如重测)永远不发生,也没有任何警告。
- **规则**:保存后还要继续做事的行内组件,把后续动作作为函数 prop 传进来,在 await 之前就拿到引用(范式:`ModelEndpointFallback.vue` 的 `retest`);不要依赖保存之后的 emit。

### 页面级错误边界接管了子组件的错误,局部故障被放大成整页故障

- **现象**(2026-10-08 批量审查):`ErrorBoundary` 对子树里任何 setup/render 错误都换成「这一页出错了」。某个图表或抽屉子组件读到意外数据抛错,整页连同抽屉里未保存的草稿一起被卸载;数据到了也不恢复,「重试」再抛同一个错。没有边界时 Vue 只把出错的那个组件渲染成空,其余照常,数据到了还能自愈。
- **根因**:设计时只比较了「页面根组件出错」这一种情况(原来是整页空白,边界确实更好),没对照子组件出错时「没有边界」的失败半径。Teleport 不改变组件父链,抽屉里的错误同样冒泡到页面边界。
- **规则**:加错误边界或任何降级前,先按出错位置列出「没有它时」的表现;边界只接管原来就整页空白的情况(`useErrorBoundary` 只认页面根组件,中间只允许隔着 `RouterView`),其余错误只上报。测试要同时覆盖根组件与子组件两种出错位置,并经真实 `RouterView` 挂一次(范式:`errorBoundary.test.mjs`)。

## 前端测试

### 测试文件漏 import `wailsSetup.mjs`，且没有 test runner

- **根因**：`src/state/*.js` 会传递性引入 `@wailsio/runtime`，该模块在顶层读 `window.location.origin`；Node 下必须先 import `tests/wailsSetup.mjs` 造 stub。
- **为何漏检**：`frontend/package.json` 长期没有 `test` script，`frontend/tests/*.test.mjs` 谁都没跑过，一个 `window is not defined` 的崩溃潜伏了整条分支。
- **预防**：新增 `frontend/tests/*.test.mjs` 第一行 import 顺序固定为 `node:test` → `node:assert/strict` → `./wailsSetup.mjs` → 业务模块；改动前端后跑 `npm test`（`node --test "tests/*.test.mjs"`）。

### 中文文案打包后是 i18n 对象，按文案做比较在 Node 测试里通过、在应用里不成立

- **事实**（2026-10-08，C21 核对打包产物）：`plugins/static-i18n-plugin.js` 把 `src/` 下 JS/Vue 里含汉字的字面量换成 `localized(id, 源串)`，含汉字的模板字符串换成 `localizedTemplate(...)`。前者按 id 缓存，同一句返回同一个对象；后者每次调用都新建一个对象。`node --test` 跑的是没经过插件的源码，拿到的是普通字符串。
- **后果**：`labelA === labelB`、`Set.has(label)`、`switch (label)` 这类按文案比较的逻辑，测试全绿；打包后遇到模板字符串永远为假，遇到普通字面量又碰巧为真，更难发现。
- **规则**：分支判断只用来源码、枚举值这类不含汉字的值，文案在最后一步拼出来展示（范式：`state/modelCapabilities.js` 的 `autoLimitsHint` 比较 `contextSource`，不比较 `sourceLabel(...)` 的结果）。返回文案的函数用 `""` 表示「不显示」：i18n 对象在 `v-if` 里是真值。

### 同一个中文短词在两处意思不同，共用一条译文

- **事实**（2026-10-08，C17 评审）：catalog 的 key 是 `sha256(源串)`，同一个源串全仓只有一条译文。诊断抽屉的「复制」（拷到剪贴板）复用了模型页「复制渠道」按钮的「复制」，英文界面显示成 Duplicate。i18n 完整性测试只查 key 齐不齐，组件测试按中文源串找按钮，两边都抓不到。
- **规则**：新增「复制 / 查看 / 打开 / 删除」这类短词按钮前，先在 `catalog.json` 里查这个源串的 `refs`；已有引用且意思不同，就换一个更具体的源串（本例改为「复制全文」），并用测试钉住该条目只属于自己的组件、译文是想要的意思（范式：`diagnosticsDrawer.test.mjs` 末尾的守护测试）。

### 用 `vueMount.mjs` 挂载带 `Modal` 的组件，`v-show` / `Transition` 直接抛错

- **事实**（2026-10-08，C20 费用确认框）：`Modal.vue` 用了 `v-show` 和 `<Transition>`，两者都来自 runtime-dom：`v-show` 写 `el.style.display`，`Transition` 要 `classList` 和 `requestAnimationFrame`。`vueMount.mjs` 的节点是普通对象，挂载即报 `Cannot read properties of undefined (reading 'display')`；补上 `style` 也会卡在 `Transition`。
- **规则**：弹窗类组件把状态与结算放进 composable 单独测（范式：`useModelTestCostConfirm.js`），组件只剩模板；模板里的文案与结构用 `vue/server-renderer` 的 `renderToString` 断言，Teleport 的内容在 `context.teleports.body` 里（范式：`modelTestCostConfirm.test.mjs`、`modelTestPins.test.mjs`）。不要为了能挂载去给 `vueMount.mjs` 补 DOM 动画相关的桩。

### 夹具用了生产接线造不出的形态，死分支被测成「已覆盖」

- **现象**（2026-10-08 批量审查）：模型页测速行的「配置已改动」标记永远不会出现。判定要求「结果按渠道 ID 命中、hash 却不一致」，可模型页的行来自 `flattenProvidersToModelAdapters`，`id` 恒为空，只能按 requestHash 命中，命中即 hash 相等。守护测试手写了 `{id: "ch"}` 的适配器，生产从不产生这种形态，测试全绿。
- **规则**：给派生层判定写测试，至少一条用真实接线（与页面同一组 `toAdapters` / `getRequestHash`）造输入；夹具里出现某个字段前，先确认生产路径会填它。设计与红队意见冲突时以设计为准（C20 设计第 3 点：匹配按 requestHash，配置改动后回到「待检测」），这一档已删，范式见 `modelTestFreshness.test.mjs` 的「模型页接线」用例。

## Artifact 分段读取

### 在 chunk EOF 时过早返回整个 artifact EOF

- **根因**：底层 chunk 到达 EOF 只代表当前 segment 结束，不代表 manifest 中的后续 segment 不存在。
- **预防**：`artifactChain.Read` 必须在 segment 边界推进到下一 chunk，并分别验证每段实际长度与 manifest `byte_length`；至少覆盖两段、精确边界与跨边界 append。

### Dashboard 查询混入全局 mutation 锁,扫描期间必超时

- **根因**：`GetDashboard → ensureBucketCache` 每次查询都 `usageMutationMu.LockContext`;而扫描 ingest 每批次持同一把锁(还做增量桶重建)。首扫几小时内锁近乎常驻,查询排队 15s 超时,界面只见 `context deadline exceeded`。
- **对照 vibe-usage**：它的查询读预聚合 state.json,天然与采集解耦。VibeOne 的等价性质是「WAL 快照读 + 预聚合 bucket 缓存」——**查询路径绝不允许出现 usageMutationMu**。已注册时区走无锁 EXISTS 快路径;实测 3.7GB 库全表聚合仅 0.17s,锁才是唯一瓶颈。
- **预防**：新增任何查询入口先 grep `usageMutationMu`,读路径命中即设计错误。锁名单里只允许真实写操作。

### 扫描只发终态事件,进度条整场冻在 0

- **根因**：`usage:scan-progress` 只在 `finishCandidateRun` 写一次;首扫 5893 个文件跑数小时,期间 completed 恒为 0。
- **预防**：coordinator 经可选接口 `ScanProgressSink` 每候选完成后节流(1s)上报 partial 报告;`PricedIngest`/`IndexedIngest` 必须透传该可选接口,否则包装链外探测不到 sink。进度上报独立短事务、不拿 mutation 锁、失败不打断扫描。

### 启动维护同步挡在 store.Open,首个查询必超时

- **根因**：`recoverMaintenanceOnOpen` 同步做 blob CAS 对账(扫 2.6GB+ 盘),`deleteStartupTimeout=30s` 每次启动都打满;进程内运行时下它挡住 Open,首个 RPC 30s 预算内等不到就绪,界面报 `usage agent is unavailable: context deadline exceeded`。真机探针实测:`store.Open` 31.8s,其余装配 <0.4s。
- **预防**：启动维护是错误全吞的尽力而为语义,没有资格阻塞 Open——后台 goroutine 执行,Close 先 cancel 再等 done。断言「Open 触发的恢复已生效」的测试必须先调 `AwaitStartupMaintenance()`。新增任何 Open 期工作前先问:首个查询等得起吗?
- **反方向同样要等(2026-10-08 补)**:后台化之后,测试在 Open 之后亲手造「后台维护会处理的状态」——删除维护标记、启动对账标记、CAS blob 与孤儿——也必须先 `AwaitStartupMaintenance()`。否则负载一高,后台维护晚于测试才跑,替测试把标记清掉、把孤儿回收掉;单跑全绿,并行压测(32 进程 × 20 轮)32 份日志全红。`openTestStore` 已默认等待;直接调 `Open` 的测试要自己补。生产路径上后台维护替用户收尾是正确行为,错的只是测试以为拿到的是静止的库。
- **补漏要按全仓 grep,不按包(2026-10-08 再补)**:上一轮只扫了 store 包,`internal/usage/integration` 的 `TestDBFailpointRollsBackFactsCursorAndCAS` 漏掉,并行压测约 13% 失败。症状换了一种:它用 `appdata.UsageDatabasePath()`(生产路径,后台要写对账标记、跑对账),再用**没有 busy_timeout 的旁路连接**装触发器、跑 `Reconcile`,与后台写事务重叠就是即时 `database is locked (5)`。修法同上,每次 `Open` 后先等;不要给旁路连接加 busy_timeout 了事——那只让写锁排队,后台对账(会回收无引用 blob)仍与测试交错,CAS 断言不再确定。确认手法:overlay 在 `recordMaintenanceGap` 提交前 sleep 300ms 放大写锁窗口,旧测试 5/5 必红。
- **诊断手段**：`internal/app/usage_probe*_test.go` 是 env-gated 真机探针(`VIBEONE_PROBE_REAL_RUNTIME=1`),分阶段计时启动;怀疑启动慢先跑它,不要猜。

### 把尽力而为的清理挪进对账前段,一个删不掉的文件拖垮整次启动维护

- **现象**(2026-10-08 评审):缓存会话回收从「首次打开 blob 时顺手删、错误全吞」挪进 `localBlobStore.Reconcile` 后,死会话快照只要能读不能删(0400、不可变标记、Windows 只读属性),对账就在 CAS 回收之前返回错误:孤儿 blob 不收,`startup_reconcile_failed` 缺口一直挂着,文件不改回来每次启动都一样。main 上同一个文件只是静默留着。
- **根因**:挪位置只搬了逻辑没搬语义。原位置「失败只是晚点删」,新位置成了 `return nil, err`,次要清理继承了主流程 fail-closed 的错误传播;回收内部又在第一个删除失败处返回,一个文件挡住所有死会话。
- **规则**:把步骤挪进别的流水线前,先问它在原位置失败的后果;次要清理只让 ctx 结束冒泡,其余失败连原因写 app.log(启动维护的报告没人读)。逐个文件尽力删时,删不掉快照的会话保留租约,不在拿不准时多删。失败路径用包级 seam 造(先例 `removeQuarantinedUsageFile`,回归入口 `blob_cache_reclaim_failure_test.go`)。

### 派生库损坏时修库不如重建

- **事实**：2026-08-13 真机 usage.db 出现 `database disk image is malformed`(多棵 B-tree rowid 乱序+孤儿页),诱因是多进程并发写+SIGKILL 窗口。`.recover` 会带回静默错数据。
- **原则**：usage.db/blobs/spool 全部是 Claude/Codex 落盘 JSONL 的派生缓存(vibe-usage 同理:state 可随时重建)。损坏就整体移作备份、让全量重扫重建,不要修。

### 进度条把「事实条数」当成「文件数」显示

- **现象**：进度显示 `16610/7110`,completed 远超 total。
- **根因**：`Discovered` 是候选文件数,而 `Imported` 各采集器单位不同 —— Claude 分页写入器每 flush 一批报 `len(requests)`(逻辑请求数)、Codex 每文件报 `1`、legacy 报事实条数;`mergeReport` 又逐页累加。用 `Imported+Deduplicated+Skipped` 当完成度等于拿请求数除以文件数。
- **预防**：进度用专门的 `CollectReport.CompletedCandidates`(与 Discovered 同为候选单位),由 coordinator 在每个候选扫完后 +1,且**不进 mergeReport 累加**(分页 emit 每页并入一次,累加会重复计数)。`Imported/Deduplicated/Skipped` 的事实语义保持不变。
- **陷阱**：scan-progress 载荷要穿过两道 `DisallowUnknownFields` 严格解码(`agent.sanitizePersistedEvent` 的 fields 白名单、`bridgeScanEvent` 的 wire 结构),新增字段必须三处同步,否则整条事件流被拒。

### 结构上不存在的分量报成「未知」,整片定价被否

- **现象**：面板「已定价尝试 0/12122」;真机 30797 条 OpenAI 尝试全部 `cost_unknown_reason=canonical_usage_unknown`。
- **根因一**：Codex 的 `token_count` 载荷穷举了全部 input 分量,协议里**没有 cache-write 这个概念**(OpenAI 自动缓存不单独计写入)。`tokenTotals.usage()` 把 `InputCacheWrite` 留成 nil,而 `requiredUsageKnown` 遇到「费率存在但 token 未知」一律拒绝——gpt-5.6-* 目录带 `cacheWrite` 费率,于是全灭。
- **根因二**：`requestInputTotal` 要求五个 cache-write 分量全部非 nil,但 `ValidateTokenUsage` 规定 generic 与 TTL 两种表示**互斥**(OpenAI 用 generic、Anthropic 用 5m/1h)。只报 generic 的源永远算不出请求输入总量,长上下文规则整片 `long_context_dimension_missing`。两个缺陷叠在一起,只修一个仍是 0。
- **规则**：`nil` = "采不到",`0` = "确实没有"。来源协议里结构上不存在的分量必须报已知 0;把它当未知,等于让保守规则否掉整条记录。反过来,未使用的那半种表示是「不适用」而非「未知」,求和时不能要求它非 nil。
- **别走的弯路**：不要为了让覆盖率好看去删目录里的费率。`TestGenericOpenAICacheWriteUsesGenericRate` 明确断言该费率是刻意的——费率没错,错的是来源层的 nil。改钱的语义之前先读锁住它的测试。

### 抽完语义字段又把整行原文再索引一遍,搜索索引吃掉 73% 的库

- **现象**：首扫极慢,usage.db 涨到 2.79 GB、WAL 1.27 GB,而扫描只推进到 1405/7112。
- **实测定位**(`sqlite3 usage.db "SELECT name,SUM(pgsize)/1048576 FROM dbstat GROUP BY name ORDER BY 2 DESC"`)：
  `search_origin_documents` 1576 MB + `usage_origin_fts_data` 679 MB = **全库 92%**;真正的用量数据 `network_attempts`+`logical_requests` 只有 104 MB(6%)。
  再按字段拆:`raw_json` 340762 条 / 1179 MB,占被索引文本的 **96%**,而 prompt+response+tool 合计仅 47 MB。
- **根因**：`incremental_extractor.go` 先 `extractJSONFields(line)` 抽出语义字段,紧接着**无条件**把整行原文再作为 `raw_json` 文档追加(JSONL 每行一次、单条 JSON 一次)。同一份内容索引两次:一份明文进 `search_origin_documents`,触发器再喂一份进 FTS5 倒排。原文在 blobs/ 里本来已经 gzip 存过。
- **为什么直接导致慢**：索引在扫描关键路径上(`indexed_ingest.go` 每批 ingest 后同步 `IndexArtifacts`),且 `CompleteSearchIndexJobStream` 抢进程级 `usageMutationMu`。FTS5 插入是页面重写大户——实测 1.36 GB WAL 合并回主库后**主库零增长**,写的全是同一批页面。
- **规则**：全文索引只收**语义字段**;原文只在抽不出任何语义字段(未知形态)时才整行入索引,否则永远搜不到。要支持原文级检索就存 (chunk_id, offset, length) 按需回 blobs 解压,不要落第二份明文。
- **诊断手法**：怀疑库膨胀先跑 `dbstat` 按表、再按业务字段 `GROUP BY` 拆一层。本例两条 SQL 就把 92% 定位到一个字段上,比读代码猜快得多。

### 每个子实体都建一条「整文件范围」的搜索 origin

- **现象**：单个 402 KB 的 artifact 上有 500 条 search origin,且**只有 1 个不同区间**——整文件被索引 500 遍。
- **根因**：`makeObservations`(collector/claude/facts.go)为每个 request 各发一条 observation,全部共享同一 `artifactID`;`syncSingletonSearchOriginTx` 又给每条都建 origin,范围是 `EndOffset=size`(整文件)。含 N 个 request 的会话文件 → N+1 条区间相同的 origin,索引工作量对「单文件 request 数」二次方放大。
- **同时是功能 bug**：`searchStatement`(store/search.go)没有 `DISTINCT`,一次匹配因此返回 N+1 条内容相同的命中,各自归给不同 request。而所有 origin 范围都是整文件,**真正命中哪个 request 从未被定位**——per-request 归属是假的。
- **规则**：singleton origin 的范围是整文件,所以每个 artifact 只能有一条。要做子实体级定位就必须给出**真实的字节区间**,而不是给每个子实体复制一份全文件范围。折叠时优先选 session 主体(整文件范围唯一真正支撑的粒度),没有则保留首条,否则该文件彻底搜不到。
- **诊断手法**：`SELECT artifact_id, COUNT(*) n, COUNT(DISTINCT start_offset||'-'||end_offset) FROM search_index_origins GROUP BY artifact_id ORDER BY n DESC` —— `n` 远大于不同区间数即为重复覆盖。正常分段应满足 `n == distinct_ranges`。

### 逐行表把常量宽键原样存进每一行

- **现象**：`discovery_record_winners` 在 28 个源文件上写出 296017 行,连同两个索引占 188 MB(全库 46%)。
- **根因**：每行完整存了 `source_id`/`index_version`/`parser_version` 三个重复字符串 + 平均 155 字节的绝对路径,而这套宽键还被主键和 `path_idx` 各复制一遍。
- **拆解**：宽键其实是**两个独立维度** —— 主键用 `(source_id,index_version,parser_version)`(不含 path),`path` 只是「哪个文件胜出」的值。分别驻留成整数后 188 MB → 26 MB。
- **规则**：一张表若每行都重复同一组常量串,先问它们是不是维度而非数据。驻留成整数查找表,行和索引一起变小;索引收益通常比表本身更大(`path_idx` 从约 200 字节/行降到约 12 字节/行)。
- **migration 必须幂等**:migrations 每次启动全量重跑。这里的做法是让 006 的 `CREATE TABLE IF NOT EXISTS` 在下次启动重建空的旧表、007 搬 0 行后再 DROP —— 代价是每次启动建一张空表又删掉,换来 007 不依赖「旧表是否还在」。
- **诚实记账**:磁盘降了 32%,但**每候选耗时没变**(5.36s → 5.77s,属噪声)。写入量不是这批文件的瓶颈。别把体积收益说成速度收益。

### busy_timeout 救不了 SQLITE_BUSY_SNAPSHOT(517)

- **现象**：进度条长期冻在同一个数(1405/7138),分母还在涨。看起来像"慢",其实是**扫描失败后停住**,每次重启同样失败在同一处。
- **定位**：`sqlite3 usage.db "SELECT * FROM scan_runs ORDER BY rowid DESC LIMIT 5"` —— state=`failed`、completed=1405/7440,errors 里 69/74 条是 `database is locked (517)`。**怀疑扫描慢,先查 scan_runs 的 state,不要盯着文件数猜。**
- **根因**：517 是 `SQLITE_BUSY_SNAPSHOT` —— 延迟事务先取读快照,之后升级为写时发现别人已提交,SQLite **立即**失败。`busy_timeout` 只对锁等待(5/SQLITE_BUSY)生效,对 517 完全无效。
- **触发者**：`RecordScanProgress` 刻意绕开 `usageMutationMu`(注释还写着"busy timeout 会序列化写入",错的),于是能在 ingest 事务的「读」与「写」之间提交,让 ingest 拿到 517。
- **修法**：DSN 加 `_txlock=immediate` —— 写事务 `BEGIN IMMEDIATE`,开事务即取写锁,不存在升级窗口,冲突退化成 busy_timeout 等待。**只影响写**:modernc 驱动对 `opts.ReadOnly` 跳过 immediate(`tx.go:23`),读路径仍走 WAL 快照读。前提是读路径必须显式 `sql.TxOptions{ReadOnly: true}`。
- **规则**：新增任何不持 `usageMutationMu` 的写入者前,先确认 `_txlock=immediate` 仍在。单写者锁 + 延迟事务的组合只要漏掉一个写入者,就会让**其他所有**写事务随机 517。
- **测不到的原因**：性能探针用单连接全新库,没有并发写入者,永远复现不了 517。并发故障必须专门写并发测试。

### macOS 上 os.File.Sync 是 F_FULLFSYNC,别放进批量写入热路径

- **定位手法**：CPU profile 只覆盖了总时长的 47%——一半以上时间在阻塞,on-CPU 采样看不到。给探针加墙钟采样(每 10ms `runtime.Stack(all)` 统计各 goroutine 阻塞点)后,最大单一阻塞点立刻现形:blob 写入路径的 `Fsync` 占 120s 扫描墙钟的 23%。**注意采样器自身是 stop-the-world,会把被测对象拖慢 ~3 倍——定位阻塞点时开,比较吞吐时必须关。**
- **根因**:Go 的 `os.File.Sync()` 在 darwin 上发 `F_FULLFSYNC`(强制磁盘缓存落盘,每次 10-30ms)。每个 blob 写完 Sync 一次,大文件的候选一个就要多花数秒。
- **判定它多余的依据**(缺一不可,新增 fsync 前也按这四条想):① 该数据是派生缓存,损坏按既定原则整体重建;② 内容寻址 + gzip CRC,截断可在读取/对账时检测;③ `FinalizeUsageAtomic` 在 rename 前本就做普通 `unix.Fsync` + rename 后 fsync 父目录,顺序保障没变;④ usage.db 本体只是 `synchronous(NORMAL)`,单给 blob 做全量落盘换不来整体一致性。
- **吞吐对比的坑**:探针扫的是活的 ~/.claude 历史,当天的会话文件又大又新、排在队首,跨天的 per-candidate 数字不可比;按 imported/s 对比才有意义。

### 前端拼后端参数没走清洗层,撞上严格解码整个请求被拒

- **现象**:详细记录表报 `could not parse argument #0: unknown JSON field "range"`。
- **根因**:`ListDailyRecordsQuery.Filter` 是 `DashboardFilter`(DisallowUnknownFields 严格解码),而视图直接把 `toUsageParams(query)` 的输出传了过去——它含 `range` 等前端态字段。同批还犯了第二个同类错:`scan` 传了不存在的 `mode:"incremental"`(合法值只有 `scan`/`rebuild_index`)。
- **规则**:凡是发往 usage 后端的 filter/request,一律经 `transportFilter`/`scanRequest` 等清洗 helper,不手拼字面量。severity 不是"字段被忽略"而是"整个请求被拒"——严格解码是刻意的,别绕。

### 把「出数字」绑在「存证据」的流水线上,首扫数小时无数可看

- **对照**:vibe-usage 每文件只做一遍轻解析(抽 token 行→30 分钟桶,内存聚合),9.5GB/1.4 万文件**8.9 秒**出全量数字;完整管线(证据 CAS/逐行 discovery/事实/索引/定价)同样数据要数小时。两者不是优化差距,是工作量差一个量级——把用户要的"快速看到数字"绑在后者上是架构错位。
- **解法**:双通道。quick_tally 表存轻解析桶行(migration 009,quicktally 包),扫描开始与完整管线并行跑;dashboard 查询把 quick 行折成 cachedRow 合入。**收敛规则是设计核心**:文件一旦有 collector_cursors checkpoint,它的 quick 行即被 `NOT EXISTS` 排除——完整数据逐文件顶替估计值,零删除簿记,天然不重复计数。
- **边界**:quick 只有 token 维度(无费用/会话/时长,这些 KPI 随完整管线渐进);文件部分消化期间该文件短暂低估(checkpoint 首页落地即让位),分钟级收敛,可接受。
- **教训**:用户说"vibe-usage 很快出结果"时,先对齐它**做了多少事**再谈优化——在五层管线里抠常数,不如给出数路径单开一条轻通道。

### 「新文件优先」排序让增量扫描的观感变成「每次从头扫」

- **现象**:用户报告"每次打开都从头开始扫描"。真机核实:checkpoint 1579→2494 在稳定增长(**增量并没有失效**),但最新一轮 skipped=0——5812 个候选里 2494 个能秒跳,一个都没轮到。
- **根因**:`classifyAndOrderTargets` 按 mtime 新在前。未扫的新会话文件永远插队,已 checkpoint 的垫底;每轮启动都从最重的开始,中途被打断(装包重启/暂停)时能秒跳的从没轮到。进度条每次从 0 慢慢爬 = 观感"从头扫"。
- **修法**:排序首键改为「已有 checkpoint 的候选在前」(`CheckpointScopeLister` 一次取全量 scope 集,包装链透传)。启动后进度条先秒冲已扫部分,再啃新文件;每轮重启的有效推进也最大化。
- **教训**:增量系统的排序要按「能否续跑」分层,不能只按数据新旧。"新在前"对首扫直觉正确,对断点续扫是反的。诊断口径:`skipped` 长期为 0 而 checkpoint 在涨 = 排序问题,不是增量失效。

### 长阶段的产物攒到末尾一次性持久化,中断即全部作废

- **现象**:「每次打开都从头扫」在排序修复后依然存在。真根因:claude 的 prepare 阶段(几千个新文件的全文读+SHA256+逐行解码)把 inspection 结果攒到批量 `CommitRecordStages` 才写 discovery_index;中途被打断(重启/暂停)→ `abortPlannedStages` 清掉全部 staging → 下次几千个文件的预检从零重来。这一两个小时里进度条纹丝不动。
- **对照**:codex collector 本来就逐条 Upsert——所以真机上 codex 早早扫完,坑只在 claude。
- **修法**:每个候选的 inspection 完成即 `Upsert` 单行 entry(幂等,fail-open);`loadPersistentInspection` 靠它复用,重启后已检文件秒过。staging/winner 的批量生命周期不动(批量 commit 里的 upsert 保留为正确性锚点,每 entry 写两次是刻意冗余)。为什么不逐个 commit stage:每次 CommitRecordStages 都全量重建整个 source 的 winner 投影(30 万行级),逐文件 commit 5800 次不可行。
- **规则**:任何按小时计的批处理阶段,其昂贵的中间产物必须逐单元幂等落盘,「大事务保证一致性」与「进度可恢复」要分开设计。诊断口径:重启后同一批文件被再次全文读取(fullReads 不为 0)= 恢复路径断了。

### 相关子查询按无索引列反查,数据量到位后整页超时

- **现象**:首扫完成后 dashboard 报 `context deadline exceeded`,整页无数据。扫描期间一直正常。
- **根因**:quick 合成的排除条件 `NOT EXISTS (SELECT 1 FROM collector_cursors c WHERE c.path=q.path)`——`collector_cursors` 的 PK 是 (collector_id, scope),`path` 无索引。首扫完成 = cursor 行涨到 7 千+,1.4 万 quick 行的相关子查询实测 **39.9s**,15s 查询预算直接爆。扫描期间 cursor 行少,没暴露。
- **修法**:migration 010 补 `collector_cursors(path)` 索引;回归测试断言 `EXPLAIN QUERY PLAN` 命中该索引——"慢"没法单测,查询计划可以。
- **规则**:新增任何 JOIN/EXISTS 条件时,核对被反查列有没有索引,并想一遍「这张表在数据量到位后有多大」——开发期的小库测不出这类退化。

### KPI totals 直查事实表 + 跳过要重读文件:库到位后双双超时

- **现象**:首扫完成当天,打开应用整页报 `usage agent is unavailable / context deadline exceeded`;横幅又显示从 0 开始"重新同步"。
- **根因 A(查询)**:dashboard 顶部 KPI 的 totals 直接对 41 万行事实表跑 4 条聚合 SQL——单条 attempt totals 在 5.9G 库上实测 20.8s(冷页随机读,CPU 仅 9%),15s 预算爆。而 rankings/趋势早就走数千行的桶缓存毫秒级。**修法**:totals/快照价费用全部改从桶缓存行内存聚合(`totalsFromCachedRows`/`snapshotCostFromCachedRows`),与 rankings 同源同口径;`pricingMode=current` 重定价保留事实表路径。
- **根因 B(跳过)**:预检对元数据完全匹配的文件仍要 open+读头尾+SHA 验证(~1s/个),5800 个文件=每次启动 1.6 小时的"验证式跳过"。**修法**:对齐 vibe-usage 语义——path/size/mtime/fileID/fileStamp 全部匹配即直接信任,实测二遍 0.8ms/文件,启动跳过 1.6h→约 5s。被放弃的防护是「同尺寸+同 mtime+同 inode 原地改写」,现实中编辑/追加都会改 mtime;真发生时 ingest 游标尾校验仍兜底。
- **教训**:①「精确口径」与「桶投影口径」双轨并存时,所有整页查询必须走同一轨(桶),事实表只留给下钻;②增量系统的"跳过"必须是零 IO 的,任何 per-file 读验证都会把启动成本变回 O(全库)。

### 「跳过」路径里的完整性指纹按行读全量数据,skip 比想象慢一千倍

- **现象**:零 IO 元数据信任上线后,扫描进度仍 ~18s/文件——「所有数据都有了,为什么还这么慢」。
- **根因**:元数据信任跳过前要核对 winner 指纹,而旧 `WinnerDigest` 是把该文件全部 discovery winner 行分页读出、逐行 SHA256。大会话文件上万 winner 行,一次 skip 读几万行 → 跳过成本回到 O(该文件历史行数),比被它守护的"零 IO 跳过"贵三个数量级。
- **修法**:指纹改为单条聚合 SQL `agg1:count-sumLine-sumOffset-sumScore`(COUNT/SUM 在索引内完成,O(1) 往返),对行增删、胜者切换、行号/偏移漂移都敏感;内存态 discovery 同格式。存量 checkpoint 里的旧 `sha256:` 值由 collector 侧 `winnerStateMatches` 升级信任(非 agg1 前缀=旧格式,直接视为匹配),unchangedBatch 的 checkpoint 回写自动升格,避免为换指纹格式触发全量重扫。
- **规则**:防护性校验自身的成本必须远小于它防护的操作;fast path 里任何"读 N 行做校验"都要换成聚合/常数级指纹。换指纹格式时优先「旧格式信任 + 顺路升级」,不做迁移、不触发重扫。

### 跳过路径每文件仍写两笔事务,写锁争抢把 skip 拖回秒级

- **现象**:聚合指纹上线后实测聚合查询仅 ~5ms/文件,但扫描仍 ~2s/文件。
- **根因**:每次 skip 无条件回写 checkpoint(unchangedBatch 恒带 Checkpoint),经 store.Ingest 走一遍完整写事务;与 Relay/OTLP 采集共用 `usageMutationMu` 写锁,采集活跃时每笔写都要排队。「跳过」的成本从读变成了写。
- **修法**:①`stateFromMetadata` 判定 stored 指纹与当前逐字节一致 → `stateClean`,skip 不带 checkpoint;旧 `sha256:` 格式仅升级那一次回写。②`IngestBatch.Empty()` 短路:空批在 coordinator 层直接 return,连写锁都不碰。契约测试:`TestSkipUpgradesLegacyWinnerDigestThenGoesWriteFree`。
- **规则**:fast path 的判据要落到「零 IO + 零写事务」双零;任何"每单元一笔小写"在有并发写方(采集/摄入)的系统里都会被写锁放大成主要成本。

### 用系统 sqlite3 直接打开应用正开着的 WAL 库,应用 SIGBUS 崩溃

- **现象**:验证期间应用三次"静默退出",无崩溃报告、app.log 停在启动完成。前台启动才抓到 `fatal error: fault / SIGBUS`,栈在 modernc sqlite `_walFindFrame` 读 WAL-index。
- **根因**:modernc/sqlite mmap 了 `-shm`(WAL-index)。外部 sqlite3 CLI 打开同一 live 库(哪怕 `-readonly`)可能触发 WAL recovery / shm 重建,应用侧 mmap 视图被截断 → SIGBUS → 整个进程死。崩溃时机与 CLI 采样一一对应。
- **修法(验证协议)**:永远不用 CLI 碰 live 库。采样一律「cp usage.db + -wal + -shm 到临时目录,查副本」;cp 是纯读,不 attach shm,安全。
- **另记**:连着快速 quit→relaunch 会踩 18090 端口交接竞态(旧实例未释放,新实例 loopback 自检拒连后退出)——重装脚本必须等端口释放再 open。

### 退出钩子不与启动流程串行,teardown 插进启动中途执行

- **现象**:快速 quit→relaunch 后应用"打不开"。日志:启动的 `net.Listen` 前置构建在高负载下跑了 23s,期间 quit 到达,`clearSystemNodeExtraCACerts` 等 teardown 先跑了,随后启动继续完成端口绑定,teardown 又把刚绑定的 listener 关掉 → 健康轮询报出误导性的「进程内健康检查成功,但 loopback 拒连」→ 进程随 quit 退出,看起来像静默崩溃。
- **根因**:`ShutdownForQuit` 不拿 `lifecycleMu`,与持锁执行中的 `StartProxy` 完全并发;且 `Host.Start` 的 `net.Listen` 遇 EADDRINUSE(旧实例晚释放端口)立即失败,无重试。
- **为什么之前没发现**:正常操作下启动只需 1-2 秒,quit 不会撞进启动窗口;只有高负载(启动膨胀到 20s+)叠加立即 quit 才触发。
- **修法**:①退出顺序契约——先置 `quitting`(新启动拒绝)、`cancelInflightStart()`(在途启动的长阶段立即放弃),再拿 `lifecycleMu` 执行 teardown;`StartProxy` 拿锁后重查 quitting。②`Host.Start(ctx)` 端口被占按 12s 窗口退避重试,永久性错误立即失败,ctx 取消立即放弃。③时间敏感断言直接打在 `listenWithRetry` 单元上,别隔着 rebuild 的十几秒测计时。
- **规则**:凡是「启动流程」与「退出/停止流程」共享资源(端口、全局配置注入、系统设置)的,两者必须在同一把生命周期锁下串行,且退出要能取消在途启动——"退出时各 Stop 都是 no-op 所以不用锁"的推理在启动尚未完成时不成立。

### 用量数据把同一份 session 存了四遍,29GB 全是衍生拷贝

- **现象**:~/.vibeone 膨胀到 31GB。构成:blobs CAS 12G(session JSONL 原文切段 gzip)+ claude-raw-bodies 11G(经 settings.json 注入 OTEL_LOG_RAW_API_BODIES 让 Claude Code 自己落的完整 API body,写后永不清理)+ usage.db 6G(其中搜索/FTS 层 4G,search_origin_documents.content 又存了 2G 原文)。加上 ~/.claude/~/.codex 源文件,同一数据在盘上四份。
- **对照**:vibe-usage 全部本地落盘 31MB——config 111B + 上传去重哈希 1MB + codex 聚合缓存 30MB,零原文拷贝。
- **关键验证**:token/费用/明细全部只依赖事实表(logical_requests/network_attempts/sessions 的 token 列)+ quicktally 轻解析;blobs/raw-bodies/FTS 不参与任何用户可见功能(搜索与 artifact 下钻在前端均为死代码)。
- **修法(facts-only)**:①`usage.RetainRawEvidence=false` 截断三条写入路径(collector retainRaw、adapter storeEvidence、overlay 不再注入三个内容型 env 且 apply 清除存量残留);②迁移 011 用标记表一次性清空证据/搜索表(迁移文件每次启动重放,无条件 DELETE 会在每次重开库时误删——已踩);③迁移后 freelist>20% 触发 VACUUM 收缩文件。保留路径测试用 usagetest.WithRawEvidence 翻开维持覆盖。
- **规则**:凡是"从用户已有数据衍生"的存储(拷贝/索引/证据),先问三件事:谁读它、删了什么功能会坏、有没有 retention。三个答案都拿不出的落盘一律不写;只删文件不改写入侧是白删——下次扫描会原样灌回。

### FTS5 大规模清空的三个坑(011 迁移返工两次)

- **坑 1(迁移重放)**:本仓迁移文件每次启动全量重放,清理类 DML 必须用标记表限定一次,否则每次重开库都会误删运行期数据——store 的 crash/reopen 测试当场抓出。
- **坑 2(特殊命令形态)**:FTS5 的 `INSERT INTO fts(fts) VALUES('delete-all')` 不能写成 `INSERT..SELECT..WHERE` 来附加条件——不被识别为特殊命令,在应用内直接报错、整个迁移事务回滚,店面表现为"用量库根本没打开"。条件化的特殊命令只能放 Go 侧按标记执行。
- **坑 3(墓碑放大)**:external-content FTS 由 AFTER DELETE 触发器逐行同步,而 fts5 的行删除=把原文再索引一遍作为删除记录——真机 883MB 倒排删完反涨到 1.5GB。正确顺序:先 DELETE 内容表(触发器随它去),收尾对整表发一次 'delete-all' 复位。
- **验证方式**:动真机库前先在副本上彩排——env 门禁的 probe 测试(`VIBEONE_PROBE_PRUNE_DB=<copy> go test -run TestProbePruneRealCopy`)直接调用 store.Open 走真实迁移+VACUUM,拿到 6161MB→1266MB/5min 的实测再上真机。

### 「本轮快照」拍在写入它的阶段之前,快照永远是旧的

- **现象**:winner 指纹批量预加载上线后,集成测试里未变化文件全部被误判为"变了"重新解析。
- **根因**:快照在 `PrepareScanRun` 入口拍,而 planning 阶段(`CommitRecordStages`)随后才把本轮的 winners 提交进仓库——无持久 discovery index 的场景(集成 fixture 的内存仓库、异常恢复)下,快照拍到的是空仓库,跳过判定全部 mismatch。生产库因 winners 跨进程持久而偶然掩盖了这个时序错误。
- **修法**:快照挪到 planning 提交之后。此后本轮只有「变化文件」的摄入会再改 winners,而这些文件在指纹核对之前就因 size/mtime/snapshotID 不匹配走了重扫路径,不会消费快照——快照的一致性窗口与消费方的前置条件对齐。
- **规则**:做批量预加载快照时,先画清楚「本轮还有谁会写这份数据、写发生在哪个阶段」,快照必须拍在最后一个会被快照消费方观察到的写之后;「生产库上测不出」的时序错误要靠无持久层的 fixture 暴露。

### 研究同类项目的结论(2026-08-16,ccusage/TokenTracker/vibe-usage)

- 跳过一个未变化文件的成本上限是「一次 stat」:TokenTracker 6000 文件级的 sync 常态是全量 readdir+stat(百毫秒)+ 零字节读取;ccusage 干脆不做增量,把全量扫描压到 330ms。任何 per-file DB 点查/文件重开都不达标。
- UI 永远读聚合快照,扫描不可见:两者都没有「进度条挂 19 分钟」的概念。进度 UI 只该在有真实摄入时出现。

### facts-only 只改了解析端开关,分页收尾仍按全长构建空 manifest

- **现象**:facts-only 上线后真机每轮 claude 扫描 failed:`build Claude raw manifest: artifact manifest ranges do not cover total bytes`,有新内容的文件全部摄入失败(codex 侧同洞,只是恰好没有变化文件没暴露)。
- **根因**:`RetainRawEvidence=false` 只接进了解析阶段(retainRaw 不再累积 raw 段),分页收尾 emitClaudePagedFinal/emitPagedFinal 仍无条件构建 manifest——空 segments 配全长 TotalBytes 必然校验失败。测试没接住:全部分页测试都 `usagetest.WithRawEvidence(t)` 跑在旧模式下,facts-only 的分页收尾零覆盖。
- **修法**:两侧分页收尾加与解析端同一开关的门:不保留 raw 时只发 session + checkpoint(与非分页路径 makeBatch 的 rawRetained=false 同构);新增两条 facts-only 契约测试(不开 WithRawEvidence)。
- **规则**:加行为开关时,沿数据流把«生产者-消费者»两端一起改;为旧行为保留的测试开关(WithRawEvidence)会让默认路径失去覆盖——每个开关的«默认档»必须至少有一条端到端测试。

### 定价三重设计叠加成「费用永远为空」:严格 nil 拒算 × 摄入冻结价 × 无补价通道

- **现象**:预估费用恒为「—」。25 万条 attempts(全部 anthropic 系)cost 为 NULL,`cost_unknown_reason='canonical_usage_unknown'`,而目录里模型与费率齐全。
- **根因**:三个各自合理的设计叠加成死局。①定价器要求条目每个费率对应的 token 分量**非 nil**,而 claude-code 数据源结构上就没有 reasoning 输出拆分(output_tokens 即总输出,与 reasoning 同价)和「未分类缓存写」字段——每条 attempt 被一票否决;②摄入冻结价策略(ingest_merge 无条件保留旧 cost)让引擎修复只作用于新数据;③没有任何历史补价通道,目录更新也没有重算钩子。
- **修法**:①引擎内 `canonicalizeUsageShape` 把「结构性缺失」与「未知量」区分:同价维度缺失按 0(reasoning),anthropic 旧格式总量转未分类走 TTL 区间;全字段缺失仍拒算。②新增独立补价通道 `RepriceStored`(绕开 Ingest,复用摄入侧同一 priceAttempt 逻辑)+ store 的 `ApplyRepricedAttempts`(同事务写回冻结价+落快照+重建桶缓存——桶里的 cost 是快照拷贝,不重建就"价变桶没变");agent 启动 hook 后台自愈,真机一次补齐 251,665 条。
- **规则**:①「严格拒算」的每个必填分量都要对照真实数据源核对:数据源结构上给不出的字段,拒算就是把整个功能判死;上线前先对真库查一把 `GROUP BY cost_unknown_reason`。②凡有「冻结/只写一次」语义的数据,必须同时设计补写通道,否则上游任何修复都到不了存量。

### 按 JSONL 行计数 = 把一次 API 调用算 N 次(Claude 虚高 2 倍)

- **现象**:同机与 vibe-usage 对账,30 天总量 32.86B vs 51.9B。逐层拆解后发现两边都错,方向相反。
- **Claude 侧(我们错)**:Claude Code 把一次 API 调用按 content block 拆成多行 JSONL,每行 uuid 不同,却带**同一份** usage(或流式中途快照:input/cache 完全相同、output 从 5 递增到 90)。我们的 discovery record key 是行 uuid(`discovery_records.go`),于是同一次调用的输入/缓存被重复累加。真机 30 天:按行 28.09B,按 uuid 去重 23.65B,按 (message.id, requestId) 去重 **11.86B**。修法:record key 改 `message.id+requestId`(ccusage 等的事实标准),winner 机制按 score 自动选中最终那条完整记录;两者都缺才回退行 uuid。
- **Codex 侧(vibe 错,我们对)**:subagent 会话有独立 rollout 文件,其 token_count 事件与父会话文件中的**逐字节相同**(实测重合 99.4%),只是外层时间戳不同。我们的内容级去重收敛到 8.28B,与全局按 info 载荷去重的 8.17B 吻合;vibe 的前缀式 replay-skip 抓不到这种形态,虚高约 3.6 倍。
- **规则**:①「一行 = 一次调用」是错的假设——去重键必须取**上游返回的调用身份**(message id / request id),不是日志行标识;②对账要**逐来源拆开**,总量接近可能是两个方向相反的错误互相抵消。

### 迁移里写死当时的版本号,又每次开库重放

- **现象**:索引版本升到 v3 后,重启永远复用不了 discovery 索引,每个文件重新全量预检。
- **根因**:`006_discovery_records.sql` 有一句 `DELETE FROM discovery_index WHERE index_version <> 'claude-discovery-v2'`,本意是一次性清理 v1 残留,但迁移文件每次开库重放——新写入的 v3 行每次启动被删光。
- **修法**:该清理钉上一次性标记表(与 011/012 同一模式);回归测试断言「当前版本行跨重复开库存活」。
- **规则**:每次重放的迁移里,任何带**具体版本号/时间点**的清理都必须用标记表钉成一次性,否则它会在未来某次升版时变成静默的数据橡皮擦。

### 「不确定就拒算」把预估类功能判死:目录起始日与长上下文维度

- **现象**:token 与 ccusage 逐项吻合,费用却只有它的 0.44–0.54x。真机 18.6 万条 attempt 无费用。
- **两个根因,同一思维定式**:①目录条目有 `effectiveFrom`,早于该日期的调用一律 `model_unpriced`——但那些调用真实发生并计费过,只是我们的目录没建那么早(opus-4-8 在 6/17 前 6,969 条、opus-5 在 8/5 前 14,275 条全部落空);②长上下文规则的语义是「**超过**阈值才乘倍率」,而实现把「维度未知」当成「可能超阈值,不敢算」——gpt-5.5 的 session 维度采集器根本算不出来,拒算不是「等数据补齐」而是永久为空(67,476 条)。
- **修法**:①模型条目全部晚于调用时间时,回退到最早已知价并标 `extrapolated_earliest`;但只要有任一条目的起点不晚于调用时间就不外推——那是「价格已下线」的真实缺口,不该向前套用。②维度未知按基础档计价,标 `long_context_dimension_assumed_base`。两者都把 Confidence 从 Exact 降为新增的 `approximate`,假设写进 Rule 里可排查。
- **规则**:标着「预估」的功能,拒算不是保守而是把功能判死;正确做法是**出数 + 披露假设**(rule/confidence),让口径可审计。反过来,不能因为要出数就抹掉真实的数据缺口——「目录建得比调用晚」(可外推)与「价格已下线」(不可外推)必须区分。

### 对账时把第三方工具当真值:ccusage 的 OpenAI 缓存折扣用错了代际

- **现象**:token 与 ccusage 逐项吻合(1.00–1.05x),费用却只有它的 0.77x,且比值在三个窗口恒定。
- **定位**:逐模型比对——Anthropic 全部 **1.00x 精确吻合**(opus-4-8 $13,905 vs $13,871),只有 OpenAI 系 0.37–0.53x。反解 ccusage 的隐含缓存读费率:sol $1.24(我们 $0.5)、terra $0.50(我们 $0.2)——恰好是 **0.25×input**。
- **结论**:官方 prompt-caching 指南写明 GPT-5.x 全系缓存输入是 **0.1×input**;0.25× 是 GPT-4.1 / o3 世代的折扣。ccusage 把旧代折扣套到了新模型上,是它的 bug,**不能回灌进我们的目录**。已加回归守卫 `TestGPT5CachedInputIsTenPercentOfInput`。
- **顺带核实**:长上下文阈值 272K,倍率 input×2 / output×1.5;5.6 系按 request 计、5.5/5.4 按 session 计,与目录里的 scope 一致。真机平均请求输入 120–144K,只有 2.7% 越过阈值——「维度缺失按基础档」的假设在这份数据上与精确计算同解。
- **规则**:三方对账时,**逐模型/逐分量拆到能反解单价的粒度**才能判断谁错;总量比值恒定 = 系统性费率差,总量比值随窗口漂移 = 计数/去重差。别因为对方 star 多就默认它是真值。

### 相关性事实漏进用量视图:otel 空壳行与幽灵会话

- **现象**:用量页「详细记录」冒出一行工具叫 `otel`、模型与项目皆空、数字全零;「会话数」也被虚高(真机当天 107 个会话里 42 个是空壳,占 39%)。
- **根因**:OTel 遥测通道(Claude Code 经 OTLP 推来的 user_prompt / tool_decision 等事件)带 session/request id 但不带任何 token。采集层**必须**把它们物化成会话/请求——events 表对 session_id/request_id 有外键,不建父级就会孤儿化(`realtime` 的最小相关性契约有测试钉着)。于是「为了让事件有父级而建的骨架」直接漏进了用量视图。
- **修法**:不在采集层丢弃(会破坏外键与既有契约),而在**展示/聚合层**加与来源无关的判据:①详细记录只列有 token 或有费用的行(`recordHasUsage`);②会话数只计有消息、有时长或有 token 的会话(`sessionCarriesActivity`,三处调用点统一)。
- **判据别用「有时长」**:第一版把 `EndedAt>StartedAt` 当作活动证据,结果 42 个壳全部照旧放行——遥测骨架的首尾就是两个事件的时间差(真机 0~1 秒)。**会话「有多长」不能证明它「做过什么」**,只认消息数、活跃秒、token 三选一。
- **过滤只在重建时生效**:判据加在聚合读侧,存量桶缓存仍带着旧计数,需要一次性迁移作废桶缓存(migration 013)让历史数据也走新判据。
- **规则**:同一张事实表同时服务「相关性骨架」与「用量统计」两种读者时,骨架不能默认对统计可见。过滤要放在读侧并写成来源无关的判据——按来源名单排除会在下一个通道接入时重犯。

### O(全库) 的缓存构建挂在查询预算下 = 永久失败的死循环

- **现象**:清空桶缓存注册表后,用量页连报 111 次 `context deadline exceeded`,而且**每次打开都报**——不是慢,是永远好不了。
- **根因**:首次建桶缓存要全量重算(真机 41 万事实行 30~40 秒),但它继承了 dashboard 查询的 15 秒预算。于是每次查询都在同一处超时、事务回滚、缓存一行都没建成;下次查询重来一遍,构成死循环。注册表非空时走快路径,所以这个坑只在缓存被清空后才踩到。
- **修法**:①构建用自己的预算(`bucketCacheBuildTimeout`),`context.WithoutCancel` 剥离调用方 deadline,再用 `context.AfterFunc` 只透传主动取消(退出时仍可中断);②进门先查 `ctx.Err()`,已死的调用照旧一行不写(全仓 mutation 的既有契约,不能被剥离 deadline 顺带绕过);③迁移改成定向删 `source_tool='otel'` 的桶行,根本不清空注册表。
- **规则**:凡是**成本随数据量增长**的初始化(建缓存、建索引、首次投影),都不能挂在按请求计的超时下——要么给独立预算,要么挪到后台预热。判据:「这段代码的耗时会不会随用户数据长大?」是则不能共用查询预算。
- **修法①写错了一半(2026-10-08 补)**:回调写成 `func() { if ctx.Err() == context.Canceled { cancel() } }`,紧接着又 `ctx = buildCtx`。Go 闭包捕获的是变量不是值,回调读到的是永远不会被取消的 buildCtx,主动取消从来没传进去过——构建停在写锁上时应用退出,它照样等到拿锁、把整库重建跑完。修法:先 `caller := ctx`,AfterFunc 注册在 caller 上、回调也只读 caller。
- **只修闭包还不够**:冷缓存时 dashboard 的 15 秒查询 deadline 总比构建先到期,之后调用方 ctx 的 Err 恒为 DeadlineExceeded,应用退出再取消它的父 ctx 也传不进来。所以构建改从 `Store.lifetime` 派生(`Close` 开头取消,后台启动维护共用),应用退出经关库直接叫停构建;调用方 ctx 只额外透传主动取消。
- **关库叫停也不够早(2026-10-08 补)**:agent 关停先关 IPC server、再停 scheduler,最后才倒序跑 hook,持有数据库的 owner hook 排在最后。构建在此之前一直占着全局写锁和 IMMEDIATE 事务,被取消的扫描写结果(`recordOutcomeResilient`,独立 5 秒预算)排在它后面,白耗关停预算还丢结果。修法:hook 可选实现 `agent.ShutdownPreparer`,关停一开始(server、scheduler 之前)就调用;owner 借它调 `Store.CancelBackgroundWork()`——只取消 lifetime、不关库,`Close` 仍兜底。规则:凡是会占住共享锁的后台工作,叫停点要放在「依赖这把锁的关停步骤」之前,不能挂在资源释放(关库)上。
- **为何漏检**:取消测试在 `go call(ctx)` 后立刻 cancel,几乎总是落在入口的 `ctx.Err()` 检查,透传路径从没被走到;20ms 的 deadline 测试在空闲机器上构建先跑完,deadline 根本没机会透传。两个方向都只在「调用已停在锁上」时才测得出来。
- **测试手法**:先轮询 goroutine 栈,确认调用停在 `(*mutationLock).LockContext` 上再取消;测「deadline 不透传」用实现 afterFuncer 钩子的测试 ctx,到期时同步派发回调,再等 `created by context.(*afterFuncCtx).cancel` 的 goroutine 全部跑完才放锁。透传过的话构建 ctx 已经结束,LockContext 只可能返回错误,结论与调度快慢无关(范式:`bucket_cache_cancel_test.go`)。
- **规则**:闭包里读 ctx 之后又给 ctx 重新赋值,是同一个 bug 的模板;要在回调里用调用方 ctx,先存成不再改动的局部变量。

### Go 的 time.Local.String() 不是 IANA 时区名

- **现象**:桶缓存预热跑完了,`bucket_cache_timezones` 里却是一行 `Local`;用户打开页面用 `Asia/Shanghai` 查,照样冷缓存,40 秒白花。
- **根因**:未设 `TZ` 时 `time.Local.String()` 返回字面量 `"Local"`,而前端拿的是 `Intl.DateTimeFormat().resolvedOptions().timeZone`(IANA 名)。两侧用不同的键写/读同一份缓存。
- **修法**:解析 `/etc/localtime` 软链接取 `/zoneinfo/` 之后的部分,并用 `time.LoadLocation` 验证;`TZ` 是 IANA 名时优先采纳,POSIX 风格(`CST-8`)不采纳;都拿不到就**跳过预热**——宁可不热身,也不建一份没人查的全量缓存。
- **规则**:任何跨语言/跨进程共享的缓存键(时区、locale、机器标识),两侧必须用同一套命名标准,并各写一条测试钉住;`String()` 方法给的是人读的名字,不保证是协议名。

## 测试设计

### 一个超时旋钮同时承担「必须超时」和「必须成功」两个断言方向

- **现象**:`internal/usage/runtime` 的 `TestFanoutShutdownDeadlineRetainsPendingHealth` 在 `go test ./...` 全量并行时偶发失败,单独跑 200 次全绿。
- **根因**:`FanoutHookConfig.FinalDrainTimeout` 被 `finalDrainContext()` 用在**每一次** `drainAndClose()` 上,而测试两次 shutdown 的要求相反 —— 第一阶段(上游 503)要它超时,所以设成 20ms(小于 `DrainInterval` 默认 25ms,保证 `drainUntilEmpty` 必撞 deadline);第二阶段(上游恢复)要它成功,却继承了同一个 20ms,要在里面跑完 `Replay → Reschedule → HTTP 往返 → Ack → PendingCount`。
- **放大路径**:`AttemptTimeout: 10ms` 卡住 HTTP 往返,一旦超时 `scheduleRetry()` 把 `NextAttempt` 推到 `fanoutRetryDelay()` 之后 —— 而它**最小 1 秒**,20ms 预算内不存在第二次机会。生产默认 2s / 25ms(约 80 次重试)不受影响,所以是测试缺陷不是产品缺陷。
- **为何漏检**:`-count=200` / `-cpu=1` / `-race` 全都复现不出——它们改的是并发度和速度,不是**调度延迟**。必须并行跑多个测试二进制才复现(48 进程 × 30 次 → 32 次失败,约 2%)。另外用 `grep -E "^(ok|FAIL|---)"` 过滤 `go test` 输出会把 `t.Fatalf` 的消息行(以空白开头的 `file:line:`)一起滤掉,只看到 `--- FAIL` 而定位不到是哪一阶段。
- **预防**:一个超时值只服务一个断言方向。要「必须超时」用小值,要「必须成功」用宽预算,两者不能共用一个字段。本包正确范式在同一文件:`TestFanoutTimeoutFinalizerWaitsForHealthWorkerBeforeClose` 用调用方 ctx 制造超时、用 `waitForFanoutClose` 轮询验证成功侧。给「必须成功」路径设预算前,先看清它依赖的重试退避下界。
- **复现手法**(调度敏感 flake 通用):

  ```bash
  go test -c -o /tmp/x.test ./internal/usage/runtime/
  for i in $(seq 1 48); do /tmp/x.test -test.run TestXxx -test.count=30 > /tmp/out/$i.log 2>&1 & done; wait
  grep -h -- '_test.go:' /tmp/out/*.log | sort | uniq -c
  ```

  改前改后跑同样负载对比失败数,才算证明修好了。

### 1 秒「必须完成」守卫:负载一高就误报,平时又多半守不住它声称守的东西

- **现象**(2026-10-08):`internal/usage/store` 里一批 `time.After(time.Second)` / `elapsed > time.Second` 断言,单跑全绿,并行压测成片红。插桩实测:快照构建的长尾 97–99% 是 F_FULLFSYNC,最长 1.14s;加上 reader 关闭时的目录 fsync,整个等待窗口最长 1.79s。
- **根因一(误报)**:窗口里有 F_FULLFSYNC、目录 fsync、SQLite 写事务,1 秒是性能预算,不是挂起守卫。被守护的回归都是**永久阻塞**,预算大小只决定失败要等多久,不决定能否检出。修法:包级 `hangGuardTimeout`(10s,`hang_guard_test.go`),只用于必须完成方向。同负载对比:修复前 12/12 份日志失败,修复后 0/12。
- **根因二(空守)**:几处计时断言测不到它注释里写的回归——启动恢复「取消传到对账」在空 CAS 上照样很快(把对账改成 `WithoutCancel` 的变异体在旧测试上是绿的);原始 body 的取消测试几乎总落在入口 `ctx.Err()` 检查(把 `LockContext` 改成 `Lock()` 的变异体 20 次只抓到 1 次);20ms deadline 测试在空闲机器上构建先跑完(继承 deadline 的变异体是绿的)。计时断言只是在「推断」行为,换成**直接观察行为**:包一层记录调用时 `ctx.Err()`、非阻塞探测锁令牌、首次 `Done()` 即「已停在 LockContext 的 select 上」的测试 ctx、按调用栈识别握手点。
- **陷阱**:`database/sql` 的 `Rows.initContextClose` 会在调用方 ctx 上 `WithCancel`,经 afterFuncer 钩子先于产品自己的 `context.AfterFunc` 注册——「第一次 AfterFunc 注册」不能当握手。
- **规则**:①改任何计时断言前先做变异检验,确认它在旧代码上真能抓到回归;抓不到就换成确定性观察,而不是调数字。②必须完成方向一律用 `hangGuardTimeout`,要「等它超时」的另设常量。③压测对比要让修复前后两个二进制**同时**跑,负载才可比。

### 快照缓存的会话租约:GC 偷偷放锁、1ms 探测一钮两用、死会话的原文快照永不回收

- **GC 放锁(仅测试,d386a3f 已修)**:`TestBlobSnapshotCacheKeepsActivePeerSnapshots` 的 peer 只靠局部变量存活;GC 回收它后 `*os.File` 的 finalizer 关掉 fd,flock 随之释放,恢复就把活着的对端当死会话清掉。并行压测偶发,恢复前强制 GC 可 20/20 复现。**规则**:靠 fd 持锁的测试对象要显式活到结束(`t.Cleanup` 里放锁),断言前主动 `runtime.GC()`,结论不靠 GC 时机。
- **一个 1ms 旋钮两用**:恢复拿 1ms 的 `AcquireFileContext` 探测租约,同一个 deadline 既要「空闲必须拿到」又要「被占必须放弃」;它加锁成功后若 ctx 已过期还会把锁放掉。调度慢 2ms,死会话就被当成活的(覆盖层插 `time.Sleep(2ms)` 稳定复现)。**修法**:`filelock.TryAcquireFile` 只试一次,被占返回 `ErrLocked`,其余错误不属于 `ErrLocked`,一律当活着不删。`AcquireFileContext` 成功后的 ctx 复查不能动:`agent/intent.go` 的 `operation()` 不带 ctx,那是它唯一的取消点。**规则**:「探测锁是否空闲」不是「限时等锁」,不要用短 deadline 模拟非阻塞。
- **死会话快照永不回收**:facts-only 下生产从不打开 blob,只在首次打开时跑的恢复永远轮不到;`cleanStaleBlobTemps` 又按 `isSessionManagedBlobCache` 跳过会话文件。真机 `tmp/` 里 8 月的解压原文快照一直躺着。**修法**:每次 Open 都跑的启动对账在临时文件清扫里回收(`blob_cache_reclaim.go`):持恢复守卫扫描,租约能拿到锁即死会话,先删快照再删租约;找不到租约的快照是孤儿,直接删;调用方自己的会话按名字跳过。没有任何会话文件时不碰守卫,取消中的对账不得留下守卫文件。**规则**:只挂在「首次使用」上的清理,功能一关就永远不跑,要挂到每次启动都会走的路径上。
- **锁序陷阱**:`ensureSession` 持 `cache.mu` 等恢复守卫,所以自己的会话名(`sessionLease`)必须在拿守卫之前读,反过来会死锁。
- **顺带**:`internal/filelock` 的 fd 计数辅助在 darwin 上从来没生效——`os.ReadDir("/dev/fd")` 逐项 `fstatat`,列目录用的 fd 届时已关,整次 EBADF,fd 泄漏断言一律静默跳过。现改为只读名字;泄漏测试还要先停 GC,否则 finalizer 会替漏关的 fd 收尾。

### 默认 go test ./... 写进开发者真实 ~/.vibeone,还执行真实 launchctl

- **现象**:真实 `app.log` 混进测试文案;`~/.vibeone/data/usage/blobs` 多出测试 blob;`~/.vibeone-rawbody-tests` 常驻;internal/backend 的测试按真实 history 里的绝对路径**改写了 `~/.cursor/projects/*/agent-transcripts`**,并删掉 history 下的旧版残留;internal/client 的 7 个测试真的执行 `launchctl unsetenv NODE_EXTRA_CA_CERTS`。
- **根因**:①`logger.Init` 是 `sync.Once`,**第一个**打日志的测试决定 app.log 与 crash.log 落点,之后 `t.Setenv("HOME")` 的测试照样写进去;②逐测试 `t.Setenv` 覆盖不到「测试进程已经初始化过的全局状态」;③外部命令没走 `runCommand` 注入点(`exec.Command("launchctl", …)` 直调),隔离 HOME 挡不住系统级副作用。
- **为何漏检**:单跑某个测试时它自己设了 HOME,看起来是隔离的;默认顺序下 relay 包的 logger 碰巧绑到某个 `t.TempDir`,只有 `-run`/`-shuffle` 才暴露;空 HOME 下 history 为空,backend 的删除与 transcript 回写根本不触发——必须预置 fixture 才复现。
- **规则**:
  1. 凡测试包(直接或间接)依赖解析主目录的代码,必须有 `TestMain` 调用 `testhome.Main(m)`;`internal/testhome` 的静态守卫按 import 图强制,appdata 的运行时守卫在测试进程解析到真实主目录时 panic。
  2. env-gated 真机探针用 `testhome.RealHome(t, env, reason)`,且只能 `-run` 每一级锚定单独运行(`^TestX$`、`^TestX$/^sub$`):RealHome 只还原环境变量,logger 等进程级缓存不会还原。
  3. 包装 launchctl/security/certutil/schtasks 的调用一律走 `runCommand`;测试进程中 `defaultRunCommand` 默认拒绝,探针用 `allowSystemCommands(t)` 显式放行。
- **反直觉**:`login.keychain-db` 这类相对钥匙串名按 `$HOME` 解析,钥匙串探针不能脱离真实 HOME;darwin 默认构建里 `user.Current()` 走 libc 不看 `$HOME`,`-tags osusergo`/无 cgo 时却回退读 `$HOME`;测试里 exec 的 `go` 命令会随 HOME 把 GOCACHE/GOPATH/GOENV 落进临时目录,go 遥测子进程还会在删除后把目录重新建出来(`GO_TELEMETRY_CHILD=2` 关掉)。
- **验证手法**:不隔离 HOME 跑全量,`-overlay` 替换 GOROOT 的 os/exec 记录并中和系统命令,前后对 `~/.vibeone`、`~/.cursor/projects` 做 Lstat 快照 diff;要证明「不写」必须用预置了数据的 fixture HOME,空 HOME 证明不了。

### appdata.SecureReadDir 的 DirEntry.Info() 按展示名重新 lstat，secure 分支必炸

- **现象**：`wal.quarantineUsage()` 早期实现直接对 `appdata.SecureReadDir` 返回的 `entry` 调 `entry.Info()` 取隔离文件的大小与 mtime；secure 模式（真机 `~/.vibeone` 路径）下必定 `ENOENT`。
- **根因**：`SecureReadDir` 用 `openat` 系列 fd 定位到目标目录后，靠 `os.NewFile(dirFD, relativeDir)` 包出一个 `*os.File` 再 `ReadDir(-1)`——`relativeDir` 只是给这个 `*os.File` 的展示名（相对 usage 根的路径），不是进程 CWD 下的真实路径。标准库 `os.DirEntry.Info()` 的实现是 `os.Lstat(filepath.Join(展示名, entry.Name()))`，按路径重新查一次，完全绕开了当初用来避免符号链接与越权访问的 fd。展示名对不上任何 CWD 可达路径，`Lstat` 必定 `ENOENT`。
- **规则**：`SecureReadDir`/任何基于 `os.NewFile(fd, 展示名)` 包出来的 `ReadDir` 结果，只能用其 `Name()` / `IsDir()`；要拿 size / mtime / 其它 `os.FileInfo` 字段必须另开一次 fd 相对访问（本仓做法：`wal.fileInfo(path)` 内部走 `wal.fsOpen` 打开后 `file.Stat()`，全程走 fd，不重新按路径查找）。
- **反直觉**：godoc 对 `fs.DirEntry.Info()` 没有任何“可能重新走文件系统路径”的警告，看起来是本地缓存字段；只有对着 `os.ReadDir`/`os.File.ReadDir` 的具体实现追一层才会发现它是按 `filepath.Join(dirname, name)` 现查的——`dirname` 是构造 `*os.File` 时给的名字，不是 fd。同一个坑在非 secure（相对 CWD 的真实路径）分支上不会炸，因为那时展示名恰好是可达路径，掩盖了问题只在 secure 分支存在。
- **验证手法**：`internal/usage/realtime/wal_quarantine_secure_test.go` 的 `TestSecureOpenQuarantinesForeignSchemaGroup` 专门在 secure 分支（`appdata` fd 沙箱）下触发隔离并读统计，能钉住这条路径；只在非 secure 分支跑测试测不出来。本仓 `internal/usage/runtime/exporter_snapshot_catalog_io.go` 同样调用 `appdata.SecureReadDir`，但只用了 `entry.Name()`，从未调 `.Info()`，侥幸没触发——新增任何消费 `SecureReadDir` 结果并需要文件元数据的代码前，先确认没有直接调 `.Info()`。

### 用 os.Remove 语义的测试去证明 appdata secure 删除路径,第三次栽在同一族坑上

- **现象**:隔离区淘汰改成「读不到元数据的条目也进组、也能删」之后,secure 分支(生产)上一个悬空符号链接就能让 `OpenCaptureSpool` 永久失败 —— 坏尾路径的 `reserveQuarantineBudget` 跑在 `fsTruncate` 之前,坏尾清不掉,每次启动同样报 `too many levels of symbolic links`。改动前那些条目被整条跳过,压根碰不到删除,所以这是改出来的回归。
- **根因**:`appdata.SecureRemove` 先用 `O_RDWR|O_NOFOLLOW` 打开目标钉住 inode 并要求 `S_IFREG`。对 WAL 段成立(本进程自己写的 regular file),对隔离区不成立 —— 隔离区按设计可见、鼓励用户手动清理,里面必然出现悬空符号链接(裸 `ELOOP`)、fifo/socket(`usage path is not a regular file`)。两者既非 `ENOENT` 也非 `fs.ErrPermission`,任何「只分级这两类」的错误处理都会把它们当真故障冒泡。修法是给隔离区专用一条不钉 inode 的 `appdata.SecureUnlink`(fd 相对 `Unlinkat`,不跟随末段,confinement 不变),与 `SecureRemoveSocket` 同一套路。**顺带**:`SecureRemove` 的 `O_RDWR` 还把 mode-0000 的文件误判成权限不足,而 unlink 只需要目录写权限 —— 同一个原语选错,两种残留都删不掉。
- **为何漏检(硬规则)**:`openCaptureSpool(root, …)` 是**非 secure** 分支,`os.Remove` 删悬空链接毫无问题;生产的 `OpenCaptureSpool` / `OpenFanoutSpool` 拒绝 root 覆盖,**永远**走 `openSecureSegmentWAL`。所以凡是断言「usage 根下某个文件能被删/能被读」的测试,必须至少有一条跑 secure 分支(范式:`t.Setenv("HOME", t.TempDir())` + `appdata.EnsureAssistantHome()` + `OpenCaptureSpool()`,见 `wal_quarantine_secure_test.go`)。本族坑本仓已第三次发生:①`SecureRemove` 删不掉 unix socket;②`SecureReadDir` 的 `DirEntry.Info()` 按展示名重新 lstat;③本条。三次的共性都是「非 secure 分支恰好成立,掩盖了只在 secure 分支存在的前提」。
- **另一条**:分级错误时「已经做了一半」要么回滚、要么让账重新按事实计算。`removeQuarantineGroupLocked` 逐个 unlink,撞上拒绝时前几个文件已经删了,调用方却按「整组没删」跳过 `total -= group.bytes` —— 拿虚高的账继续淘汰会多删一个本该留下的更新的组,收尾还写一条假的「仍超上限」告警。被拒分支上重新 `quarantineUsage()` 按磁盘计量即可,代价只在罕见路径上付。
- **再一条(同一状态两套结论)**:同一个软状态在两条路径上必须给同一个结论。隔离区超额按 §4.1 是「保留数据 + 告警」,写入后的淘汰照此只发 `retained`;而写入前的 `reserveQuarantineBudget` 腾不出空间时返回 `SpoolCapacityError{Reclaimable:false}` —— 对 capture 即 `Irrecoverable()`。因为它跑在 `fsTruncate` 之前,坏尾永远清不掉,spool 从此打不开且重启不自愈。**判据**:给某条路径加「放不下就报错」之前,先找到同一状态的另一条路径是怎么下结论的;两边不一致时,以「不会把系统卡死」的那一边为准。
- **验证手法**:每条修复都用 `go test -overlay` 做变异检验 —— 把被守护的那行改回旧写法,新测试必须变红、旧测试可能照旧绿(旧测试绿正好证明它没在守护这行)。不做变异检验就说不清「测试覆盖了这个修复」。造「删不掉但目录可写」的现场用 `chflags uchg`(darwin);把目录设成只读证不了这件事 —— 隔离产物的写入本身就会先失败,是另一个原因。

### 生产实现加了互斥,内存测试替身没加,全量测试偶发 fatal error

- **现象**:`go test ./...` 偶发 `fatal error: concurrent map writes`,栈在 `internal/usage/collector/claude`。`fatal error` 不是 `t.Fatal`——它直接打死整个测试二进制,同一次运行里**其余所有包的结果一并作废**,所以表现为"全量测试随机整片失败",而不是某个用例红。
- **根因**:`planCandidates` 用 4 个 worker 并发预检,注释写着「discovery staging 的 SQL 写自带全局互斥(store 的 usageMutationMu / 内存版的 mu)」——这句话对生产的 `ephemeralDiscoveryRecords`(有 `mu sync.Mutex`)成立,但对测试替身 `memoryDiscoveryIndex` 不成立:它的 `entries` map 与 `upserts` 计数器裸写。并发要求写在生产实现里,替身没跟上。
- **为何漏检**:包里只有一个测试用多候选调 `PrepareScanRun`(`TestInspectionPersistsPerCandidateBeforeBatchCommit`,2 个候选),其余全是单候选——单候选只有一个 worker 拿到活,并发窗口根本不开。默认 `go test ./...` 不带 `-race`,map 写冲突只有在两个 worker 恰好同时改 map 时才由 runtime 抓到。
- **别被复现命令带偏**:同包的 `TestDenseClaudeDiscovery*` 用的是真 SQLite `store.NewDiscoveryIndexRepository`(自带写锁),跑它一万遍也复现不出来。定位并发问题时先确认**哪个测试注入的是哪个替身**,不要按包名猜。
- **规则**:实现里任何「调用方会并发调我」的注释,都是对**所有**实现(含测试替身)的契约。新增或修改并发调用点时,把该接口在测试里的每个实现都过一遍;替身的同步方式与生产实现对齐(本包统一 `mu sync.Mutex`),并发计数器的读取也要加锁(范式见 `earlyUpsertProbe`)。
- **验证手法**:`go test -race -count=100 -run '^TestPrepare|^TestInspection' ./internal/usage/collector/claude/`。整包 `-race -count>1` 跑不了——dense(40 万条)与 128MiB append 两个测试在 `-race` 下会撞满 `go test` 默认 10 分钟 panic 超时,得单独给 `-timeout`。

### 系统对话框的假实现只照开发机的取消形态写,Windows 上取消被报成错误

- **现象**:Windows 上在「另存为…」里点取消,诊断抽屉、配置导出、用量导出都弹红色的「打开保存对话框失败: cancelled by user」。
- **根因**:Wails v3 各平台取消的返回形态不同。macOS、Linux 是 `("", nil)`;Windows 是 `("", cfd.ErrorCancelled)`,原文为 `cancelled by user`,由 `PromptForSingleSelection` 原样透传。调用方只把空路径当取消,带错误的一律包成「打开保存对话框失败」。
- **为何漏检**:测试用的假保存框只按 macOS 的形态返回 `("", nil)`,Windows 的取消形态一次都没进过测试。
- **修法**:`save_dialog.go` 分成两层。`showSaveDialog` 是测试替换点,原样返回 Wails 的结果;`promptSavePath` 在所有平台上把取消统一成 `("", nil)`。`cfd` 是 Wails 的 internal 包,只能按原文比对,所以由 `TestWindowsSaveDialogCancelTextMatchesWails` 对着 go.mod 钉住的 Wails 源码核对这段原文。
- **规则**:包装跨平台依赖时,先在依赖源码里逐个平台查清取消、失败分别怎么返回,假实现要把每个平台的形态都模拟一遍,不能只写开发机那一种。替换点要放在平台差异之下,让统一逻辑也在测试路径上。按原文认依赖的错误时,要加一条对着依赖源码核对原文的守卫,否则升级依赖后会悄悄失效。

## 用量定价

### 已安装价格表不比版本,把随应用发布的新精选表永远挡在外面

- **现象**(2026-10-09):`claude-opus-5-5` 等新模型全部 `model_unpriced`;即使内置表补齐了,装过旧表的用户照样看不到。
- **根因**:`CurrentCatalog` 只要已安装表存在就用它,不比版本;已安装表一旦损坏,所有定价直接报错。
- **规则**:多来源的同类数据(已安装 / 内置)取版本较新者;读不出的来源回退并记一次 app.log,不能让整个功能失败。
- **缓存**:`CurrentCatalog` 每批摄入、每次查询、每页补价都会调用,按 (内置表版本, 已安装文件大小, 修改时间) 缓存,指纹不变不重读;写入入口(`Check` 安装)显式作废,不依赖指纹恰好变化。缓存命中也返回深拷贝,调用方改返回值不能污染缓存。

### 新收录的官方模型名让用户已有的同名别名把设置页弄报错

- **根因**:别名键等于官方 ID 时,`ValidateAliasesAgainstCatalog` 报错,而 `GetSettings`、`UpdateSettings`、`persistOTel` 都要走 `BuildPricingSettingsView`。用户此前正是为未定价的新模型配的别名。
- **规则**:随数据升级而失效的用户配置要降级(去掉并让官方条目优先),不让整页报错。读写路径同一结论:`persistOTel` 这类写路径会带上存量别名,只在读路径降级的话,用户连开关 OTel 都会失败。界面只允许给未知队列里的模型配别名,写路径收不到这类新输入。改精选表时先想「哪些用户配置会因为这个新名字而变非法」。

### 精选价修正按快照整体判定

- 冻结的快照条目在新表里被「同路由、同费率、区间完整覆盖」的条目原样承接,才算不受影响;否则引用它的已定价行全部重算。重算出不了精确价的行保留原价;金额没变的行只换成新版快照,下一轮就不会再被选中。

### 第三方数据嵌进二进制,许可声明只留在仓库里(2026-10-10 已修)

- **现象**(最终审查):LiteLLM 社区价子集 `go:embed` 进二进制,MIT 声明 `community/NOTICE` 却只在仓库里;安装包、.app、界面都没有它,发布版二进制里搜不到「Berri AI」。发布文档却写着「附 MIT 声明随二进制发布」。
- **根因**:仓库是私有的,对外分发的只有二进制;「声明放在数据旁边」在开源仓库里成立,在这里不成立。测试只校验 NOTICE 文件的内容,没有校验它进了交付物。
- **修法**:NOTICE 同样 `go:embed`(`pricing.CommunityNotice()`),经 bridge 的 `GetUsageCommunityPriceNotice` 显示在 设置 › 用量 价格部分底部;它是静态文本,不经用量 agent,设置读不到时照样显示。
- **规则**:随二进制分发第三方数据或代码时,许可声明必须进同一个交付物,并且用户看得到;测试要钉住「交付物里有它」(嵌入内容与文件逐字节一致 + 界面渲染出原文),不能只钉住「仓库里有这个文件」。确认手法:`go build -tags production` 后 `grep -a -c -F 'Copyright (c) 2023 Berri AI'` 二进制,修前 0、修后 1。
- **回归入口**:`internal/usage/pricing/community_bundled_test.go`(`TestBundledCommunityNoticeIsEmbeddedVerbatim`)、`internal/bridge/usage_community_test.go`(`TestGetUsageCommunityPriceNoticeReturnsBundledNotice`)、`frontend/tests/usagePricingPanel.test.mjs`(设置没读到时声明也在)。

### 迁移里做随行数增长的工作,升级后首次开库从约 9 秒涨到 32~58 秒;挪到后台又挡住不走全局锁的写入者(2026-10-09 已修)

- **现象**:迁移 015 初版给 `network_attempts` 加 `cost_source` 列,同时把已定价行一次性回填成 `catalog`。真机副本(54 万 attempt、43 万已定价)上 `store.Open` 从约 9 s 涨到 32~58 s,首个查询必超时。去掉回填后,迁移里给 `(cost_source, id)` 建索引还要多阻塞 6~7 s。
- **根因**:迁移在 Open 里同步执行,随行数增长的步骤(改写全部已定价行,还逐行触发表上的触发器;给大表建索引)全部算进首次开库。开发库只有几十行,测不出来。
- **挪到后台同样不行**:把建索引挪到开库后的后台维护、持 `usageMutationMu` 执行,Open 是不慢了,可 `CREATE INDEX` 是一个自动提交的写事务,6~8 s 里一直占着 SQLite 写锁,比 busy_timeout(`sqliteBusyTimeoutMS = 5000`)长。`usageMutationMu` 只挡得住同样拿这把锁的写入者,`RecordCollectorOutcome`、`RecordScanProgress`、`RecordDiagnosticGap` 不拿它,恰在这段时间开写事务就报 `database is locked (5)`。
- **修法**:迁移只做 O(1) 的元数据改动(`ADD COLUMN`,Go 侧先判列在不在,保证重放幂等),不回填、不建索引。不回填是因为读侧只认 `cost_source='litellm'`,空来源与 `catalog` 对所有查询等价;代价是空来源同时表示「未定价」与「015 之前的精选价」,区分要看 `cost_covered`。要按来源统计的只有社区价模型清单一处,改借现有索引:先在 `pricing_snapshots.version` 的唯一索引上取 `pricing.CommunityVersionPrefix` 的前缀区间,再经 `network_attempts_pricing_snapshot_idx` 取行。这条查询依赖「社区价行引用的快照 version 都以该前缀开头」,改快照版本格式要同步改它。
- **规则**:①迁移里不做随行数增长的工作(回填、全表 UPDATE、给大表建索引)。②也不要把这类工作原样挪到开库后的后台:一个长写事务占写锁超过 busy_timeout,所有不走 `usageMutationMu` 的写入者都会失败(与「busy_timeout 救不了 517」「启动维护同步挡在 store.Open」同一族)。确实要改写存量行,走补价那样逐页提交的短事务。③要新的统计口径,先找能借的现有索引,并用 `EXPLAIN QUERY PLAN` 钉住不出现 `SCAN`。
- **验证手法**(真机副本上量 Open 耗时):按 live 库探测协议拷出三件套作源;每次测量前用 `cp -c`(APFS clonefile,秒级、不占双倍空间)克隆一份新的再开——迁移只在第一次开库时跑,同一份副本开第二次量到的是稳态,不是「升级后首次开库」。计时测试用 `go test -overlay` 挂进去,不提交;同一份计时测试在 main 上也挂一次,对同一个源克隆出来的副本对照,才能说多出来的秒数来自本次改动(本例回填版 32~58 s,最终版 9.7~9.9 s,与 main 一致)。`cost_source_probe_test.go` 直接打开传入的路径,不自己再拷一份,所以每次都要传新克隆。
- **回归入口**:`internal/usage/store/migration_cost_source_test.go`(三次重复开库幂等、不回填、断言没有以 `cost_source` 开头的索引)、`community_models_test.go`(`TestCommunityPricedModelsLocatesRowsThroughSnapshotIndex` 断言查询计划经快照索引、没有 `SCAN`)、env-gated 探针 `cost_source_probe_test.go`(打印 open+migrate 耗时)。

### 拿「整份外部文件的指纹」派生的快照 ID 判断价格变没变,上游每天改无关条目就改写全部社区价行(2026-10-09 已修)

- **根因**:补价写回判定 `sameFrozenPrice` 要求金额、口径、来源、快照 ID 全都不变才跳过。社区价快照的 version 是 `litellm:<sha12>:<hash>`,sha 取自整份上游原表;LiteLLM 上游几乎每天都改与本机无关的条目,每拉到一份新表,全部社区价行都因「换了快照」被写回,随之重建桶、堆积新快照,算出来的价其实一分没变。
- **修法**:社区价行只比金额、口径与来源,不比快照 ID;精选价行仍比快照(精选条目被拆段、金额不变时换一次快照,之后不再被修正判定选中)。保留旧快照 ID 的社区价行引用的快照仍以 `litellm:` 开头,上一条的社区价统计依赖这一点。
- **规则**:由「整份外部文件指纹」派生的标识(快照 ID、内容 sha、ETag)只说明「文件变了」,不说明「我用到的那部分变了」,不能用来判断要不要写回或重算;要比实际用到的那部分内容(这里是算出来的金额与口径)。
- **回归入口**:`internal/usage/runtime/reprice_community_stable_test.go`(`TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange`)、`reprice_scope_test.go`(`TestRepriceKeepsOnlyChangedPricedResults`:只换社区表不写;金额、口径或来源任一变化照写)。

### 补价按 attempt id 分页,每页都摊到全部历史,增量建桶变成「页数 × 全量」(2026-10-09 已修)

- **根因**:补价逐页提交,并增量重建这一页涉及的桶。attempt id 是 sha256 散列,按 id 分页时每页的调用均匀散在整个历史上,每页都碰到几乎全部的桶,增量重建退化成每页一次全量,整轮成本是页数 × 全量,还长时间占着写锁。
- **修法**:候选按 (请求时间, 请求 id, attempt id) 分页,`CROSS JOIN` 固定以 `logical_requests` 为外层,顺着 `logical_requests_time_id_idx` 走,不对全部候选排序;游标仍是上一页最后一条的 attempt id,续跑时反查它的位置,那条已被删掉就本轮停下、下次启动再补,不从头重来也不跳过。真机副本写回 188,557 行约 2 分钟。
- **规则**:增量重建的收益取决于每批数据的局部性,分页键要与重建的分区键(这里是按时间分的桶)同序。散列键(内容哈希、UUID)分页只适合每页互相独立、没有下游重建的工作。测试要直接断言「每个桶在整轮里只重建常数次」与「增量结果等于全量重建」,只断言候选不重不漏抓不到这类退化。
- **回归入口**:`internal/usage/store/reprice_paging_test.go`(`TestRepricePagesRebuildEachBucketBoundedTimes` 数桶的重建次数并与全量重建比对、`TestRepriceCandidateQueryWalksRequestTimeIndex` 钉查询计划、`TestListRepriceCandidatesPagesByCallTime`、`TestListRepriceCandidatesPagesWithinOneRequest`)。

### 真机探针在空库上假通过、把跨厂商调用算成失败(2026-10-09 已修)

- **假通过**:补价探针的环境变量指向副本目录,目录里没有 `usage.db` 时 `store.Open` 会新建一个空库,探针在空库上「补价后没有未定价调用」,照样通过。
- **假失败**:探针按模型名统计未定价调用,把 provider=anthropic 的 `chatgpt/gpt-5.6-sol`(Claude Code 经本机中继转到 OpenAI 模型的调用,设计里明确不定价)与 openai 自己的同名调用混在一起,补价行为正确却报失败。
- **守卫漏洞**:拒绝 live 目录的守卫按大小写敏感比对 `.vibeone` 段;macOS 默认的 APFS 不区分大小写,`.VIBEONE`、`.VibeOne` 就是 live 目录,`EvalSymlinks` 也不会把大小写规范化,于是会放行并直接连上 live 库(外部连接打开 live 库会让应用 SIGBUS)。
- **规则**:①真机探针先确认输入文件存在且非空再打开;任何「打开时不存在就新建」的入口(SQLite、配置文件)都会把「输入缺失」变成「空输入」。现有探针只判了存在(`os.Stat`),0 字节的文件同样会被当成空库,新写探针时把大小一起判上。②按 (provider, model) 计数,只对模型所属厂商自己的调用断言,跨厂商的行只打印。③路径守卫按整段、不区分大小写比对,并对解开符号链接前后的两个路径都判一次。④探针的断言本身也要有单测(下面的守卫与计数测试),否则它的「通过」与「失败」都不可信。
- **回归入口**:`internal/usage/runtime/reprice_probe_test.go`(`TestRepriceProbeGuardMatchesLiveDataCaseInsensitively`、`TestRepriceProbeAssertsOnlyOwnVendorCalls`)、`pricing_probe_source_test.go`(`TestProbeSourceDirRejectsVibeOneDirectories`)、`internal/usage/store/cost_source_probe_test.go`(`TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively`)。

### 别名价与回退表:历史调用该重算的没重算,不该改写的被改写(2026-10-09 已修)

- **别名改官方价**:旧表没有 `claude-opus-5-5` 时,用户配别名指向 `claude-opus-5`,调用按 opus-5 冻结。新表收录 opus-5-5 后,新调用按官方价(查价时官方条目优先于别名);历史行冻结的 opus-5 条目在新表里原样适用,修正判定永远不选它,同一个模型历史一个价、新调用一个价。修法:补价按 (快照, 原始模型名) 判定,当前表已在同一路由上把这个模型名收录为另一条官方条目,就只重算这些行(`supersededAliasModels`、`pricing.SnapshotModelSuperseded`);同一快照下按其它模型名定价的行不动。
- **回退表改写新价**:已安装的更新表读不了时,`CurrentCatalog` 回退到较旧的内置表;更新表冻结的快照在旧表里对不上,会被当成「精选价被修正」改回旧价,文件恢复后又改回来,历史费用随文件能不能读来回摆。修法:`judgeableSnapshot` 只放行冻结它的表严格早于当前表的快照(精选表版本是 YYYY-MM-DD,按字符串比较即按日期比较)。同版本也不判:同一版本的表冻结时已按同一规则查过价,判了只会每次启动原样重写。
- **规则**:①查价规则变了(如官方优先于别名),存量行的重算判定要覆盖「按新规则这行会落到另一条目」的情形,不能只判「当初那条目的费率变没变」。②拿当前数据改写历史前,先确认当前数据不比写下历史的那一份旧;回退态(新文件读不了、改用内置副本)只能用来算新数据,不能拿来改写旧数据。
- **回归入口**:`internal/usage/runtime/reprice_alias_supersede_test.go`(`TestRepriceStoredRepricesAliasPricedCallsOnceModelIsOfficial`、`TestSupersededAliasModelsSkipsSnapshotsFrozenByCurrentCatalog`)、`reprice_corrections_version_test.go`(`TestRepriceStoredKeepsPricesFrozenByNewerCatalog`)、`internal/usage/pricing/snapshot_supersede_test.go`、`internal/usage/store/reprice_snapshot_models_test.go`。

### 社区价格表本地副本坏了而上游没变,条件请求的 304 让它永远修不好(2026-10-09 已修)

- **现象**:副本损坏或一时读不出后,自动拉取与「立即更新」都报成功,计价却一直用内置副本。
- **根因**:三处叠在一起。①`conditionalETag` 只看副本文件在不在,上游没变时带 `If-None-Match` 换来 304,坏副本没有机会被重写;②上游回同内容的 200 时也只改元数据;③`Current` 读失败一次就把该 sha 永久记成坏副本,副本修好了也不再读。
- **修法**:带 `If-None-Match` 前与同内容分支都按元数据里的 sha256 核对副本内容(`payloadMatches`),对不上就不带条件、重写副本(changed 为真,触发补价);核对一致的 304 与同内容 200 清掉读失败标记;读失败标记只在一小时内有效(`communityReloadInterval`)。八条变异(不核对内容、不清标记、标记永不过期等)全部被新测试杀死。
- **规则**:条件请求(ETag / If-Modified-Since)的前提是「本地副本就是那个 ETag 对应的内容」,发之前先核对本地内容与元数据记的 sha,对不上就发无条件请求。「读失败」这类负面缓存必须有过期时间,并在拿到核对过的好副本时清掉,否则一次瞬时故障会变成永久降级。
- **回归入口**:`internal/usage/pricing/community_repair_test.go`(`TestRefreshRepairsCorruptCopyWhenUpstreamIsUnchanged`、`TestRefreshClearsReadFailureOnceCopyIsVerified`、`TestCurrentRereadsFailedCopyAfterReloadInterval`)。

### 严格解码 + 持久化读时投影 = 降级即整个用量功能不可用(2026-10-10 已修)

- **现象**:本分支构建写过一次用量设置之后,切回 main 构建,用量页整片不可用。main 的 `initializeUsageSettings` 把设置解码失败当致命错误,`unknown JSON field "count"` 一出现,agent 就起不来。
- **根因**:两个各自合理的设计叠在一起。①`Settings.UnmarshalJSON` 在每一层用白名单 + `DisallowUnknownFields` 严格解码,本意是防 IPC 边界上的脏输入,却也用在了读库上。②写设置时把整个 `usage.Settings` 原样 `json.Marshal` 进 settings 表,其中定价投影(未定价队列的 count / reason、社区表状态、价格不一致清单)每次读取都会由 `applyPricing` 重算,存下来没有任何读者,只是给旧版本解码器埋雷。新版本给投影加字段,旧版本读库就整份拒绝。
- **修法**:key="usage" 那一行只写用户自己的状态,键全在 main 的白名单内(`store/settings_persist.go`);本分支新增的 `communityPriceAutoUpdate` 放进 settings 表的独立行,同事务写、以 usage 行的 revision 判冲突;读取仍兼容旧版本写出的整份投影。存量旧行在启动时改写(`store.RewriteLegacySettingsRow`,接在 `buildUsageCollection` 读设置之前):行的原文与按当前形态重新编码的结果不是逐字节相同就改写一次,幂等,不发 usage:updated,失败只记日志、下次启动再试。
- **规则**:①读时会重算的派生数据不落库,只存用户输入。②会被别的版本读到的持久数据(用户来回切换构建、降级安装),写出的形态必须是旧版本解码器能接受的子集;新字段放独立的行或键,不往旧解码器会严格检查的对象里加键。③严格解码只放在 IPC 边界上;读库时一个解不开的字段不能让整个功能起不来,能降级就降级(独立开关行解不开时沿用旧值并记 app.log)。④改了持久化形态,存量数据要在启动时迁到新形态,不能等下一次写入:用户切换构建之前不一定写过。
- **为何漏检**:往返测试只在同一个版本里写、读,永远对得上;没有测试拿「另一个版本的解码器」核对写出的形态。第一版修复只改了写入形态,旧行要等用户下一次保存才改写,而设置只在用户操作时写入——装上新版本、不动设置就切回 main,照样起不来,「已修」在当时并不成立;测试都是「读旧行 → 手动写回 → 核对」,写回这一步恰好替代码做了它没做的事。
- **回归入口**:`internal/usage/store/settings_persist_test.go`(`mainSettingsWhitelist` 是 main 白名单的副本,`TestPersistedUsageSettingsRowIsReadableByMain` 递归核对写出的 JSON;main 改白名单要同步改这份副本)、`settings_legacy_rows_test.go`(main 与早期开发版写出的旧行能读、写回一次后变成 main 可读)、`settings_community_flag_test.go`(独立行的优先级、冲突时两行都不写)、`settings_rewrite_test.go`(启动改写:早期开发版与 main 的行改写一次、当前形态与解不开的行不动)、`internal/app/usage_settings_rewrite_test.go`(启动路径本身就把旧行改成 main 认得的形态,不经任何用户写入)。跨版本还要真机核对一次:用 main 的 `internal/usage` 包解码本分支写出的设置行。

### 只核对旧版本解码得过,没核对它用得了:别名指向新精选表里的模型,main 的设置页整个不可用(2026-10-10 已修)

- **现象**:在本分支上给未定价模型配别名 `mine → claude-opus-5-5`(本分支的新精选表收录了它),切回 main:设置行解码没问题,但设置页打不开、OTel 开关报错、保存设置也报错,`catalog update is incompatible with aliases: [mine]`。用户在 main 上连删掉这条别名都做不到,因为 main 的 UpdateSettings 也先跑同一步校验。
- **根因**:main 的 `GetSettings`、`UpdateSettings`、`SetOTelEnabled` 都先 `applyPricing`,拿 main 的当前精选表(没有已安装表时是它内置的 2026-08-17 表,装了表见下下条)跑 `ValidateAliasesAgainstCatalog`:目标必须是那张表里生效的官方模型,键不能是那张表里的官方模型名或其别名。上一条修复只按 main 的 JSON 白名单收键,`pricing.modelAliases` 的取值是「main 解码得过」的,却不一定是「main 校验得过」的。
- **修法**:写入时用 main 内置表的原样副本(`store/compat/main-catalog-2026-08-17.json`,测试按 SHA-256 钉住)和 main 同一个校验函数把别名分成两份:main 校验得过的留在 usage 行,其余放 settings 表的独立行 `usage.modelAliases.rejectedByMain`,与 usage 行同事务写、冲突时都不写;读取时并回,同一个键以 usage 行为准(那是用户切回 main 后在 main 上配的)。启动改写同样会把旧行里 main 校验不过的别名挪出去。(当时只按 main 内置表判定、按「全部条目都已生效」的时刻判定,两点后来都改了,见下下条。)
- **规则**:「旧版本能读」要核对到旧版本真正会用这份数据做的每一步——解码只是第一步,之后的校验(这里是拿旧版本自己的价格表校验别名)同样会让整个功能不可用。旧版本的校验依赖它自带的数据(内置表)时,把那份数据原样拷进来、按哈希钉住,用它判定,不要拿当前版本的数据代替。
- **为何漏检**:跨版本检查只做了 JSON 白名单,测试夹具里的别名目标恰好写的是 main 表里没有的 `gpt-6`,白名单检查照样通过——没有人拿 main 的价格表去校验写出的别名。
- **回归入口**:`internal/usage/store/settings_main_aliases_test.go`(逐条别名在 main 表下的结论是手工核对的、独立行的读写与优先级、启动改写挪出旧行里的别名、表用不了时全部另存);`settings_persist_test.go` 的 `checkMainReadable` 在白名单之外再用 main 的表跑一遍 `ValidateAliasesAgainstCatalog`。

### 「只存用户输入」存的却是投影后的别名:被新精选表吞掉的别名一保存就从库里消失(2026-10-10 已修)

- **现象**:用户在 main 上配了 `claude-opus-5-5 → claude-opus-4-8`(main 的精选表里没有这个模型)。装上本分支后只切了一下 OTel,或在设置页改了扫描间隔,这条别名就从库里没了;切回 main,这个模型的调用重新变成未定价,别名找不回来,也没有任何提示。
- **根因**:`applyPricing` 用投影结果整个替换 `settings.Pricing`,而投影的别名经过 `withoutSupersededAliases`,键已是本分支精选表官方模型名的别名被去掉了(设置页本来就不该显示它们)。persistOTel 与 UpdateSettings 随后把这份投影后的别名交给 CAS 落盘。前端又让问题更普遍:每次保存都带上设置页里看到的整份别名,看不到的那些它没法带。
- **修法**:投影另外报出库里那些被隐藏的别名(`SettingsProjectionInput.StoredAliases` → `PricingSettingsView.HiddenAliases`);`applyPricing` 返回该落盘的别名 = 设置页可见的别名 ∪ 被隐藏的别名,落盘用它,返回给前端的仍是可见的那份。被隐藏的别名在本版本只读:前端看不到、改不了,保存其它设置不会删掉它们;它们能不能留在 usage 行由上一条的 main 判定决定。
- **规则**:同一个字段既是「用户输入」又会被投影改写时,落盘必须取投影之前的值;界面只拿到投影后的子集时,写回要把界面看不到的那部分原样保留,不能用「界面发来的整份」覆盖。
- **为何漏检**:service 测试用假的 Project,原样回一份固定视图,从来不会隐藏任何别名;只有接上真实精选表、库里存着被新表收录的别名时才出现。
- **回归入口**:`internal/usage/runtime/settings_hidden_alias_integration_test.go`(真实内置精选表 + 真实 store:切 OTel、照设置页的样子保存,都要保留被隐藏的别名,返回给前端的仍不含它)、`internal/usage/pricing/alias_hidden_test.go`。

### 按旧版本「内置」的价格表做兼容判定,没想到它也加载两个版本共用的已安装表(2026-10-10 已修)

- **现象**(复核):用户在 main 上配了 `claude-opus-5-5 → claude-opus-4-8`,到本分支点「检查价格表」装上 2026-10-09 表,再切回 main:设置页、OTel 开关、保存设置全部报 `catalog update is incompatible with aliases: [claude-opus-5-5]`,两个版本上都删不掉这条别名(本分支隐藏它;main 的 UpdateSettings 先跑同一步校验)。
- **根因**:上一条兼容修复按 main 内置表判定别名,而 main 的 `CurrentCatalog`(main:`internal/usage/pricing/catalog_current.go`)只要 `appdata.UsagePriceCatalogPath` 存在就用它,不比版本。本分支的 `Check` 装到同一个文件,校验时又先去掉了被新表收录的别名(`withoutSupersededAliases`),于是装上了一份 main 自己的 Check 会拒装的表;被隐藏的别名照样落盘(上一条),按内置表判定还留在 usage 行。
- **修法**:①判定照 main 的选表规则取表:已安装文件(`pricing.ReadInstalledCatalog`)在且解析得了就只按它判定,不在才用内置副本;读不出、解析不了全部另存。时刻取现在与之后每个条目的截止时刻:已安装的表不保证没有截止日期,生效时刻只会多放行,不用核对。②`Check` 安装前经 `UpdateConfig.BeforeInstall` 调 `store.PrepareSettingsForCatalogInstall`,按「main 现在加载的表与候选表都放行」先改写设置行,改写失败就不装;装上之后在同一把设置锁里立刻按新装的表再改写一次(`app.catalogCheckReprice`),新表认得、旧表不认的别名当场挪回 usage 行,失败只记 app.log、不让检查报失败。没选「拒装」:被隐藏的别名在本分支看不到也删不掉,拒装会卡住以后所有精选表更新。③启动改写走同一套判定,已经落进这种状态的用户启动一次本分支就恢复。
- **第一版修法自己又造了一个反方向的丢失**:文件在时要求内置副本与已安装表**都**放行,理由是「文件被删 main 就回到内置表」。可两个版本都没有删这个文件的代码(`git grep` 找不到任何删除调用),只有用户手工删才会发生;代价却是每次都会发生的:用户在装着 2026-10-09 表的 main 上配 `mine → claude-opus-5-5`(main 放行),本分支每启动一次,启动改写就把它挪进独立行,切回 main 别名没了、`mine` 的调用不再定价;在 main 上重配,下次启动本分支又挪走。现在只按 main 实际加载的那一张判定,上一版挪进独立行的这类别名在下次启动时挪回 usage 行。
- **规则**:①兼容判定以旧版本**实际加载**的数据为准:先读它的加载逻辑,列出它可能读到的全部来源,不要只看它内置了什么。②两个版本共用的文件(已安装表、配置、缓存)是新版本改写旧版本输入的通道;写这类文件之前,先让旧版本会拿它校验的其它数据(这里是设置行)对新内容兼容,顺序是「先改设置、再装文件」,反过来中途失败就留下旧版本读不了的组合。③为一个假想状态多加的保守判定,先 grep 有没有代码路径会进入那个状态;没有就不加。保守判定挪走的是用户自己的数据,「多判一张表」不是免费的,要拿它每次都会造成的丢失去比。
- **为何漏检**:兼容测试的判定器 `checkMainAcceptsAliases` 也只拿内置表校验,与被测代码犯的是同一个假设。判定器要照旧版本的加载规则写(`mainLoadedCatalog`),并有一条自测(`TestMainOracleUsesInstalledCatalogLikeMain`)。
- **回归入口**:`internal/usage/store/settings_main_installed_catalog_test.go`(装了新表时 usage 行按已安装表判定、启动改写、已安装表坏了全部另存、截止时刻、安装前改写)、`settings_main_installed_only_test.go`(目标只在已安装表里的别名留在 usage 行、上一版挪进独立行的挪回来、装着表时安装前按已安装表与候选表判定)、`internal/usage/pricing/update_before_install_test.go`(回调在安装前、失败不装)、`internal/usage/runtime/settings_installed_catalog_integration_test.go`(真实 service + store:切 OTel 后 usage 行过得了已安装表的校验,被隐藏的别名仍保留)、`internal/app/usage_price_update_config_test.go`(回调接到了 store)、`usage_catalog_install_aliases_test.go`(装上后不重启就挪回 usage 行、重排失败不让检查报失败)。`settings_main_installed_only_test.go` 的 `TestPrepareWithoutInstalledCatalogAlsoJudgesAgainstEmbedded` 钉住「安装前也看 main 现在加载的表」:只看候选表的变异会让它变红。跨版本真机核对:把本分支写出的行交给 main 的 `usage.Settings` 解码、`Updater.CurrentCatalog` 选表、`BuildPricingSettingsView` 校验,装与不装已安装表都要通过;修复前写出的行在装了表时复现 `incompatible with aliases`。
- **已知限制**(未修,写在 design spec §8):跨构建删除可能让独立行里的旧值复活(main 看不到独立行,记不下删除);安装前改写要拿 `usageMutationMu`,冷缓存重建桶缓存占锁 30~40 秒时点「检查价格表」可能超时失败,重试即可。

## 诊断信息

### 截断与脱敏不在同一层,秘密跨过截断边界只剩前缀;形态规则只认自己写出的写法(2026-10-08 已修)

- **现象**(C17A 安全评审):OTel 令牌、授权凭据、Cursor 令牌只有诊断信息的脱敏器认得,而外来字段在记录时已截到 256 字、app.log 失败行的 error 已由 sink 截到 200 字——秘密跨过边界时,诊断信息里留下它的前缀。另有一串等价写法整段漏出:`api_key=`、`apikey:`、`OPENAI_API_KEY=`、JSON 的 `apiKey`、URL userinfo、ws/wss 的 query、`Authorization: Basic`、`Bearer:token`、JSON 转义斜杠的 URL(`https:\/\/…?key=`),以及值里带反斜杠的 api-key 头(只遮到反斜杠为止,后半段漏出)。
- **根因**:①「先脱敏后截断」只在同一层成立;截断发生在不认得全部秘密的层(请求路径、sink)时,下游脱敏器拿到的只有前缀,精确替换对不上。②形态规则按 VibeOne 自己会写出的形态设计,没按上游错误体、用户配置、第三方日志的「名字变体 × 分隔符 × 转义层 × 位置(头 / query / JSON / URL)」铺用例。
- **修法**:`redactCutPrefixes` 认紧挨省略号的已知秘密前缀(不短于 4 字节,取所有秘密里最长的那段);形态规则补齐上述写法,api-key 取值里的反斜杠只在后跟终止字符(转义的收尾引号)时才停。
- **规则**:①截断层不认得全部秘密时,下游脱敏器必须认「截断处的秘密前缀」;省略号是截断留下的唯一痕迹,截断之后不要再改写或去掉它。②新增形态规则时,每条都配反例(散文、模型 ID、路径、无凭据 URL)并做变异检验;以常见英文单词开头的形态(`Basic`)不能只看前缀,要校验内容(解码后是含冒号的 UTF-8)——实测 /usr/share/dict/words 的 23 万词里只有 18 个生僻词会被误判,只看前缀则会遮掉 `Basic plan` 后面的词。

### 全文兜底换 host,把诊断信息自己的标签和监听地址也换掉了

- **现象**:默认隐藏地址时,渠道 host 是 `127.0.0.1`(本机 Ollama)或 `proxy` 这类单段名(docker 里常见),诊断信息里会出现 `[host]: running=… listen=[host]:18080`、`outbound [host]:`,`[recent failures]` 里的 `codex: 0` 也会变成 `[host]: 0`。排查本机中继问题最需要的回环地址与监听地址都看不到了。
- **根因**:收尾时整行做 host 替换,作用范围包括诊断信息自己写的标签和取值。名单也不排除本机地址。单段名会和标签撞名,回环地址会和监听地址撞名。
- **为何漏检**:夹具里的渠道 host 全是 `api.secret-host.example` 这类多段的公网式名字,不会和标签、监听地址撞上。
- **修法**:host 只在写入取值时替换,覆盖引号值、监听地址、app.log 行;收尾只脱敏、截断。本机地址(localhost、回环、未指定地址)不进名单,界面文案和页头同步写明。
- **规则**:「全文兜底替换」只适合秘密这类不会和模板文本撞上的值。替换对象可能是普通单词或通用地址时,只能在写入外来取值时替换,不能对整行做。替换名单只收真正需要隐藏的值,在每台机器上都相同的值(回环地址)不进名单。
