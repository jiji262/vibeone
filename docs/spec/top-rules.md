# VibeOne 顶层硬规则
违反会丢数据、出可见故障或拖垮启动;细节读行尾来源段。
## 数据正确性与持久化
- 加载失败的路径不写盘;覆盖磁盘只来自用户显式动作,且在写锁内现场查能否覆盖,不借降级标记、指纹等旧结论;后端从降级恢复时前端镜像整份重载。(→ common-mistakes「## 配置加载与热重载」)
- 改写或还原用户的客户端配置只能「成功且无残留」或「拒绝且零写入」;无快照时只剥无歧义的我方值,解析不了一字节不写。(→ common-mistakes「## OTel overlay 接管字段」「## 客户端接管还原」)
- 保护性判据加在所有入口共用的那层,每个入口各测一条;标「待还原」的状态必须能还原掉或报出手工出路。(→ common-mistakes「## 客户端接管还原」)
- 别的版本会读的持久数据只写旧解码器接受的子集,新字段放独立行;读时投影不落库,落盘取投影前的用户输入;兼容性核到旧版实际加载的数据与校验。(→ common-mistakes「## 用量定价」)
- 迁移每次开库重放:带版本号或一次性的清理用标记表钉死;bump `index_version`/`parser_version` 同次加幂等清理旧作用域行。(→ common-mistakes「## 持久索引代际」「## Artifact 分段读取」)
- 迁移只做 O(1) 元数据改动;回填、全表 UPDATE 改逐页短事务,大表索引先找可借的现有索引;都不进迁移,也不做成超 busy_timeout 的长写事务。(→ common-mistakes「## 用量定价」)
- usage.db/blobs/spool 是派生缓存,坏了移走重扫不修;新增衍生落盘先答出谁读、删了坏什么、何时清理。(→ common-mistakes「## Artifact 分段读取」)
- `nil`=采不到、`0`=确实没有,协议结构上没有的分量报 0;预估计价出数并披露假设,不一票否决;冻结类数据要有补写通道。(→ common-mistakes「## Artifact 分段读取」)
## 启动、锁与性能
- `app.Run` 前、构造函数、`store.Open` 里不做随用户数据增长的工作;挪后台交给能取消、会等它退出的属主,不起无属主的写盘 goroutine;后台化后读-判-写同锁。(→ common-mistakes「## 启动路径」)
- 查询热路径不拿 `usageMutationMu`,整页查询走桶缓存;随数据量增长的构建不挂请求超时,用独立预算。(→ common-mistakes「## Artifact 分段读取」)
- 新增不持 `usageMutationMu` 的写入者前确认 DSN 仍有 `_txlock=immediate`,读路径显式 ReadOnly 事务。(→ common-mistakes「## Artifact 分段读取」)
- 每事件/每文件热路径不整份重写聚合体、不调 `os.File.Sync`(macOS 即 F_FULLFSYNC);增量跳过必须零 IO、零写事务。(→ common-mistakes「## 会话历史持久化」「## Artifact 分段读取」)
- BidiAppend 这类 ack 入口不许无界等待,预算远小于 mitm 60s;序号推进与归还分开;actor 退出要 drain mailbox;复活终态流先清旧计时器与旧代状态。(→ common-mistakes「## Bidi 上行通道」)
## 系统集成、验证与测试
- 不用 sqlite3 CLI 打开 live usage.db(应用会 SIGBUS),cp db/-wal/-shm 后查副本。(→ common-mistakes「## Artifact 分段读取」)
- 包装 launchctl/security/certutil/schtasks 一律走 `runCommand`,测试断言参数形态;输出含 `Usage:` 必须冒泡,不一律降级成日志;env-gated 探针没贴输出不算覆盖。(→ common-mistakes「## 用量 agent 注册（macOS）」)
- 断言 usage 根下文件可删/可读的测试至少一条走 appdata secure 分支;`SecureReadDir` 结果只用 `Name()`/`IsDir()`。(→ common-mistakes「## 测试设计」)
- 依赖主目录的测试包必须 `TestMain` 调 `testhome.Main(m)`;默认测试不写真实 `~/.vibeone`、不执行真实系统命令。(→ common-mistakes「## 测试设计」)
- 一个超时值只服务一个断言方向,「必须完成」用 `hangGuardTimeout`;并发靠确定性握手不靠 sleep;守护测试做变异检验。(→ common-mistakes「## 测试设计」)
- 测试替身与生产同契约(并发互斥、各平台返回形态、回滚语义);夹具只用生产造得出的形态。(→ common-mistakes「## 测试设计」)
## relay / forwarder 与 prompt-cache 契约
- class/origin 闭集只在 `internal/reqdiag/class.go`;分类只看状态码、`errors.Is/As` 与已解析的上游 `type`/`code`,不匹配 message;增删按 §8 一次改完四处;改透传行为同提交改 §4 表。(→ conventions「## relay 与 forwarder 的错误/诊断契约」)
- 改传输错误处置只作用于能确认未收口的响应,识别不了的沿用旧处置;连接成因先认失败的那一跳。(→ common-mistakes「## relay 直通流与诊断」)
- 摘要与日志不记正文,route 不含 query,只记 host;外来字段限长并 `%q`;只记一次的日志复用 `onceSet`。(→ conventions「## relay 与 forwarder 的错误/诊断契约」)
- 先脱敏再截断,下游要认截断处的秘密前缀;隐藏取值按取值替换(含错误原文、日志);新增凭据存放处同步补 `diagnosticRedactor` 来源与夹具。(→ conventions「## relay 与 forwarder 的错误/诊断契约」)
- 重放历史只用入库 `CreatedAt` 渲染日期,不读当前时钟、不改写旧前缀;补齐按数值 index,不靠 map 遍历;推理元数据全同才合并;投影只在序列化边界,不改源消息、不丢加密推理。(→ conventions「## Cursor prompt-cache 请求稳定性」)
- 缓存 key 绑会话;本机前缀匹配不算命中,只认 cache-read usage;第三方 `auto` 不强加断点、不自动重试或切渠道。(→ conventions「## Cursor prompt-cache 请求稳定性」)
## 前端与对外文案
- 分支判断不比较中文文案(打包后是 i18n 对象),只比来源码/枚举;「不显示」用 `""`。(→ common-mistakes「## 前端测试」)
- 「已接入/已完成/已暂停」判定只放 `state/onboarding.js`;异步探测状态默认值用独立的「未知」(空串)。(→ common-mistakes「## 界面文案与状态口径」)
- 写「数据去哪、改了什么、怎么撤销」前先找到对应代码行;新增出站请求同时改 `NetworkList.vue` 与 README 联网清单。(→ common-mistakes「## 界面文案与状态口径」)
