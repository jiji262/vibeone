# 用量费用：精选价格表更新 + LiteLLM 社区价兜底

日期：2026-10-09
状态：设计已获用户批准，待审 spec

## 1. 背景与证据

用量页「预估费用 ≥$4.63，已定价 76 / 27,504 次调用」。用真实 usage.db 副本按模型统计(只读副本,用完即删)：

| 最近 24 小时 | 调用 | 已定价 | 原因 |
|---|---|---|---|
| `claude-opus-5-5` | 28,764 | 0 | `model_unpriced` |
| `gpt-5.6-sol` | 76 | 76 | — ($4.63 即这 76 次) |
| `gpt-6.1-sol` | 40 | 0 | `model_unpriced` |

全部历史未定价的模型：`claude-opus-5-5`(88,403)、`claude-fable-5-1`(8,105)、`gpt-5.3-codex-spark`(5,874)、`gpt-6-astra`(5,325)、`codex-auto-review`(2,033)、`claude-sonnet-5-5`(1,020)、`gpt-6-sol`(870)、`chatgpt/gpt-5.6-sol`(43)、`gpt-6.1-sol`(40)。

根因(均有代码证据)：

1. 内置精选表 `internal/usage/pricing/catalog/2026-08-17.json` 只有 22 个模型,不含上述新模型。
2. 匹配是 provider + billingSurface + 模型名的**精确匹配**(`catalog.go:147-157`),外加用户别名;不做前缀归一化,`chatgpt/gpt-5.6-sol` 也认不出。
3. 精选表唯一的更新渠道是 GitHub Release 的签名资产(`update.go:14`),而 jiji262/vibeone 是私有仓库、0 个 release,所有用户点「检查价格表」都得到 404→「没有可用更新」。精选表实际只能随应用版本更新。
4. 已安装的价格表会无条件遮住应用内置的新表(`catalog_current.go:13-19`,不比版本)。
5. 已算出的价格冻结在 `network_attempts`,补价只处理 `cost_covered=0 AND cost_micro_usd IS NULL` 的行(`store/reprice.go:21-23`),且只在启动时跑一次。

数据源核对(2026-10-09)：

- BerriAI/litellm `main` 的 `model_prices_and_context_window.json`(3,133,460 字节,4,504 条,最近提交 2026-10-09)：上述目标模型 9 个里有 7 个(缺 `gpt-5.3-codex-spark`、`codex-auto-review`);与精选表 22 个模型逐项比价,21 个完全一致。
- 唯一不一致的 `gpt-5.6-sol`：精选表 $5/$0.5/$6.25/$30,LiteLLM $4/$0.4/$5/$20。OpenAI 官方模型页现价 $4 / 缓存 $0.4 / 输出 $20、缓存写 1.25×,为促销价「至少持续到 2026-11-21」。**精选表过时,LiteLLM 正确。**
- Anthropic 官方定价页核对：Opus 5.5 = 4 / 5m 5 / 1h 8 / 读 0.20 / 20;Sonnet 5.5 = 2 / 2.5 / 4 / 0.10 / 10;Fable 5.1 = 10 / 12.5 / 20 / 0.25 / 50;与 LiteLLM 一致(缓存读分别为输入价的 0.05×、0.05×、0.025×,官方脚注确认)。Haiku 5.5 按单次请求输入长度分两档:≤100k 为 0.10 / 0.125 / 0.20 / 0.01 / 0.50,>100k 全部 ×5(LiteLLM 只有低档)。
- OpenAI 官方模型页核对：`gpt-6-sol` 2 / 0.2 / 2.5 / 10、`gpt-6.1-sol` 2 / 0.10 / 2.5 / 10、`gpt-6-astra` 10 / 1 / 12.5 / 50,三者均为「>272K 输入的整次请求:输入与缓存 ×2、输出 ×1.5」;与 LiteLLM 一致。`gpt-5.3-codex-spark` 无 API 模型页(404),`codex-auto-review` 为 Codex 内部模型,均无公开 API 价。
- claude-relay-service 拉的不是 LiteLLM 原版,而是 Wei-Shaw/model-price-repo 的二次镜像,并叠加大量硬编码修正与默认价;本设计不照搬其模糊匹配与「查不到按 $3/$15 计」。

## 2. 目标与非目标

**目标**

1. 精选表补齐新模型并修正过时价,用户截图里的费用立即准确。
2. 精选表不认识的模型,自动用 LiteLLM 社区价兜底,结果标为「近似」并注明来源;以后出新模型不再一片空白。
3. 用户能看见哪些模型未定价、哪些按社区价估算、哪些精选价与社区价不一致。
4. 不破坏现有功能：精选价永远优先;历史上按当时价格算出的费用不因正常调价而改变。

**非目标**

- 经本机中继转到其他厂商模型的调用(attempt.provider 与模型所属厂商不一致)的定价。
- 加速模式、美区 1.1×、Batch / Flex 折扣、区域溢价。
- Cursor 首页写死单价的粗估卡片(`CursorStatCards.vue`)。
- 复活精选表的 GitHub Release 渠道。

## 3. 已确认的决定

| 决定 | 结论 |
|---|---|
| 兜底数据源 | BerriAI/litellm 原版,固定 raw 地址 |
| 来源标记 | `network_attempts` 新增 `cost_source` 列 |
| 社区表更新后 | 重算按社区价算过的调用;精选价算过的不动,除非精选表对同一时段做了价格修正 |
| 自动拉取 | 每天最多一次;设置里给开关,默认打开;另有「立即更新」 |
| 精选价修正 | 精选表升级后,只重算「调用时刻适用的条目费率被修正」的调用(如 `gpt-5.6-sol`) |

## 4. 设计

### 4.1 精选表新版(`catalog/2026-10-09.json`)

- 用新日期文件替换 `2026-08-17.json`,改 `catalog.go` 的 `go:embed`;发布工作流要求目录里只有一个 json(`release-usage-catalog.yml:45-54`)。同步更新钉住旧版本号的测试。
- 新增条目(全部 provider 对应、surface `api`、global/default,sourceURL 指向官方页)：
  - `claude-opus-5-5`：4 / cacheRead 0.2 / cacheWrite5m 5 / cacheWrite1h 8 / 20。
  - `claude-sonnet-5-5`：2 / 0.1 / 2.5 / 4 / 10。
  - `claude-fable-5-1`：10 / 0.25 / 12.5 / 20 / 50。
  - `claude-haiku-5-5`：0.1 / 0.01 / 0.125 / 0.2 / 0.5,长上下文规则 scope `request`、threshold 100000、input ×5、output ×5。实现时核对 `requestInputTotal` 是否把缓存读写计入(官方口径:请求的全部输入 token,含缓存读写);不一致则修 `requestInputTotal` 的口径或在规则里注明。
  - `gpt-6-sol`：2 / 0.2 / cacheWrite 2.5 / 10,长上下文 request、272000、input ×2、output ×1.5。
  - `gpt-6.1-sol`：2 / 0.1 / 2.5 / 10,同上规则。
  - `gpt-6-astra`：10 / 1 / 12.5 / 50,同上规则。
- `gpt-5.6-sol` 修正为 4 / 0.4 / cacheWrite 5 / 20(保留现有 272k 规则)。实现时查 OpenAI 定价页或更新日志确定促销起始日:起始日即上线日则直接修正原条目的费率并新开版本;起始日晚于上线日则旧条目设 `effectiveTo`、新开一段。
- 每个新条目的 `effectiveFrom` 取官方上线日(实现时逐个核实并记录出处);查不到时取保守日期并在条目注释说明。早于 `effectiveFrom` 的调用沿用现有 `extrapolated_earliest`(近似)。
- **模型名归一化**：查价前去掉 `chatgpt/`、`openai/`、`anthropic/` 前缀(只影响查找键,库里存的原始模型名不变),精选与社区两路共用同一个归一化函数。
- **遮挡修复**：`CurrentCatalog` 在已安装表与内置表之间取版本较新者;已安装表损坏时回退到内置表并记 app.log,不再让全部定价失败。
- 精选表不收 `gpt-5.3-codex-spark`、`codex-auto-review`;两路都不认识时,界面标「无公开 API 价格」。

### 4.2 LiteLLM 社区价兜底

**组件**：`internal/usage/pricing` 下新增社区价表类型、解析器、校验器、索引(不进 `ParseCatalog`:它要求官方来源域名、YYYY-MM-DD 版本、2 MiB 上限,社区表都不满足)。

**解析与过滤**：

- 只收不带前缀的 key、`litellm_provider` 为 `anthropic` 或 `openai`、`mode` 为 `chat` 或 `responses` 的条目;跳过 `sample_spec`。
- 每个条目必须有有限、非负的 `input_cost_per_token` 与 `output_cost_per_token`,否则丢弃该条目(不拒绝整表)。
- 单位换算：per-token × 1e6 → USD/MTok。精选表引擎的精度是 nano-USD/token(USD/MTok 三位小数);社区价按此精度四舍五入(误差 ≤0.5 nano-USD/token),结果本来就标「近似」。

**字段映射**：

| LiteLLM | Anthropic 条目 | OpenAI 条目 |
|---|---|---|
| `input_cost_per_token` | input | input |
| `output_cost_per_token` | output | output |
| `cache_read_input_token_cost` | cacheRead | cacheRead |
| `cache_creation_input_token_cost` | cacheWrite5m | cacheWrite |
| `cache_creation_input_token_cost_above_1hr` | cacheWrite1h;缺失时按官方规则取 2× input | — |
| `*_above_272k_tokens` | — | 长上下文规则:request、272000、倍率 = 高档/基础价,必须是干净的比值,否则不带长上下文规则 |
| `*_above_200k_tokens` | 与基础价相同视为扁平;不同则忽略该档(Anthropic 已于 2026-03-13 取消 4.6 及以后的 200k 溢价) | — |
| `provider_specific_entry`、`*_priority`、`*_flex`、`*_batches`、区域倍率 | 不用 | 不用 |

**查找顺序**(唯一入口,摄入、补价、`current` 投影、未定价队列共用,保证 `ResolveModel` 与 `Estimate` 落到同一条目)：

1. 精选表按归一化模型名精确匹配 / 外推(`LookupEffective`)。
2. 用户别名 → 精选表。
3. **仅当精选表完全不认识该模型名时**,查社区表(按归一化模型名 + provider 精确匹配)。精选表认识但调用时刻落在价格空档(「价格已下线」)时,不拿社区价填。

**结果标记**：社区价结果 `Confidence=approximate`,Rule 加前缀 `litellm+`(如 `litellm+base`、`litellm+request_input_gt_272000`),`cost_source='litellm'`。快照的 `catalogVersion` 为 `litellm:<sha256 前 12 位>`,sourceURL 为固定 raw 地址,不与精选表的 YYYY-MM-DD 版本冲突。

**性能**：社区表解析一次后常驻内存,以内容 sha256 作指纹;按归一化模型名建 map 索引;快照 ID 按条目缓存。精选表的 `CurrentCatalog` 同样加按 (size, mtime) 指纹的缓存,不再每批重读重解析。

### 4.3 落库、重算与统计

**迁移 015**：`network_attempts` 新增 `cost_source TEXT NOT NULL DEFAULT ''`(取值 `catalog` / `litellm` / 空)。迁移每次开库都会重放,`ADD COLUMN` 必须做成幂等(Go 侧先查 `pragma table_info`,遵循 common-mistakes「迁移里写死当时的版本号」「FTS5 大规模清空的三个坑·坑 1」)。SQLite 的 `ADD COLUMN` 只改元数据,与行数无关;迁移里只做这一件事。

- **不回填**(实现时改,2026-10-09)：迁移前已定价的行保持空来源。所以空来源有两种含义:未定价,或 015 之前按精选表定的价;要区分看 `cost_covered`,不能用 `cost_source=''` 数未定价,也不能用 `cost_source='catalog'` 数精选价。读侧只认 `cost_source='litellm'`(近似统计、按来源选行、社区价模型清单),空来源与 `catalog` 对所有查询等价。回填要改写全部已定价行:真机副本(54 万 attempt、43 万已定价)上让 `store.Open` 从约 9 s 涨到 32~58 s,首个查询必超时。015 的 SQL 只剩 `DROP TABLE IF EXISTS cost_source_backfill_done`,清掉早期开发版建过的一次性回填标记表。旧行在被精选价修正或别名改官方价选中重算时(这两类按快照 ID 选行,不看来源),随写回从空来源改成 `catalog`,只改这一次。
- **不建索引,统计经快照索引定位**(实现时改,2026-10-09)：需要按来源快速统计的只有设置页「按社区价估算的模型」清单一处;补价选行以 `logical_requests` 为外层,用不到来源索引。给 `cost_source` 建全表索引的两种做法都试过,都不可取:放进迁移,升级后首次开库多阻塞 6~7 s(真机副本 54 万 attempt);挪到开库后的后台维护,`CREATE INDEX` 是一个自动提交的写事务,建索引的 6~8 s 里一直占着 SQLite 的写锁,比 busy_timeout(5 s)长,不走 `usageMutationMu` 的写入者(`RecordCollectorOutcome`、`RecordScanProgress`、`RecordDiagnosticGap`)恰在这段时间开写事务就会报 `database is locked`。所以迁移 015 只加列,不建索引。社区价统计改经快照定位:社区价行引用的快照 version 都是 `litellm:<sha12>:<hash>`(catalogVersion 前缀是 `pricing.CommunityVersionPrefix`;社区价行写回不看快照 ID,保留下来的旧快照同样是这个前缀),查询先在 `pricing_snapshots.version` 的唯一索引上取 `[litellm:, litellm;)` 区间,再经 `network_attempts_pricing_snapshot_idx` 取行,另判 `cost_covered=1 AND cost_source='litellm'`。区间上下界由 `pricing.CommunityVersionPrefix` 拼出(上界把末字符 `:` 换成 `;`),不写字面量。真机副本的查询计划是 `SEARCH a USING INDEX network_attempts_pricing_snapshot_idx` 加 `SEARCH pricing_snapshots USING INDEX sqlite_autoindex_pricing_snapshots_2`,不扫全表。

**写入**：`freezeAttemptPrice` 同时写 `cost_source`;Confidence 仍不单独落库,来源列加 Rule 前缀足以区分。

**重算触发与范围**：

| 触发 | 重算的行 |
|---|---|
| 启动 | 未定价(现有规则)+ `cost_source='litellm'` |
| 社区表内容变化(拉取成功且 sha256 改变) | `cost_source='litellm'` + 未定价 |
| 精选表版本升级 | 上一版本身未定价的行 + `cost_source='litellm'` 的行 + 「调用时刻适用的精选条目在新旧两版里费率不同」的精选价行 + 「经用户别名定价、该模型后来被精选表收录」的行(后两类按快照 ID 选,来源是 `catalog` 或 015 之前定价留下的空来源都会选中) |

- 写回规则:重算结果定出了价,并且金额、口径(Rule)、来源、快照 ID 至少一项变了才写回;什么都没变的不写,免得每次启动改写全部行、白白重建桶。
- 社区价行写回只比金额、口径、来源,不看快照 ID(实现时补,2026-10-09):社区价快照 ID 带整份原表的 sha256,上游几乎每天都改与本机无关的条目;只因快照变化就写回,等于每天改写全部社区价行、重建桶、堆积 `pricing_snapshots`。精选价行仍四项都比:只换了快照(条目被拆段、金额不变)的写一次,之后不再被修正判定选中。
- 社区价重算后若该模型在社区表里消失,保留原价(拿不准不删)。
- 精选价的正常调价表现为新开一段 `effectiveFrom`,调用时刻适用的条目费率不变,历史不动;只有同一时段费率被改(数据修正)才重算。
- 经别名定价的行在模型被收录后按官方条目重算,结果与今天新摄入同一调用一致;调用早于官方条目 `effectiveFrom` 时,按 `extrapolated_earliest` 得到近似价(实现时补入,2026-10-09)。
- 只判定由更旧版本精选表冻结的快照:当前表比冻结它的表还旧(例如已安装的新表损坏、回退到内置表)时,不拿旧表改写新表算出的价。
- 补价候选按调用时间分页,每页只涉及相邻时段的桶,增量重建的总代价不随页数放大。
- `ApplyRepricedAttempts` 改用增量桶重建(`rebuildAffectedBucketCachesTx`),只重建受影响的桶,不再整库重建。
- `RepriceStored` 改为逐页提交,不再把全部结果攒在内存里一次写。

**统计**：桶缓存指标新增 `ApproximateAttempts`、`ApproximateCostMicroUSD`,升 `cachedBucketMetricsVersion` 并兼容读旧版本(参照 `knownCostForCachedMetrics` 的写法);Dashboard 的 `PriceCoverage` 同步带出这两项。

### 4.4 拉取与生命周期

**地址**：`https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`,写死;重定向只允许 githubusercontent 域。

**请求**：走 netproxy(手动 / 直连代理设置生效);固定、通用的 User-Agent,不带应用版本、设备信息、查询参数;带上次的 ETag 做 `If-None-Match`;超时 30 秒;响应上限 16 MiB。

**校验**：JSON 必须是对象;过滤后的可用条目 ≥ 50;可用条目数不少于上次好副本的一半;任一项不过就保留上次的好副本,只记 app.log。

**存放**：`~/.vibeone/data/usage/` 下的社区价表文件 + 元数据(ETag、上次尝试时间、上次成功时间、sha256、条目数)+ 独立锁,经 appdata 安全写原语原子替换;与精选表安装锁互不阻塞。

**内置副本**：发版时用脚本从原版过滤出 Anthropic / OpenAI 的可用条目,go:embed 进二进制,附 BerriAI 的 MIT 版权声明。读取优先级:下载的好副本 > 内置副本;下载失败绝不用内置副本覆盖已下载的好副本。

**许可声明随二进制分发**：仓库是私有的,对外分发的只有二进制;MIT 要求版权与许可声明随每份副本一起分发,只把 `community/NOTICE` 留在仓库里不算。所以 NOTICE 与内置副本一样 go:embed 进二进制(`pricing.CommunityNotice()`,测试钉住与文件逐字节一致),经 bridge 的 `GetUsageCommunityPriceNotice` 交给界面。它是嵌在桌面进程里的静态文本,不经用量 agent,agent 不可用、设置读不到时照样显示。没有另做打包期的资源拷贝:安装包与 .app 里放一份文本文件,用户并不会去找。

**生命周期**：新的定价维护 hook 替换现有 `repriceHook`(后者 Shutdown 只取消不等待,ctx 也不从 Store 生命周期派生)。

- Start：后台 goroutine 依次执行启动补价 → (开关打开且距上次成功 >24h)拉取 → 内容变化则重算社区价行。
- 之后每小时检查一次是否超过 24 小时,第一次检查加随机抖动。
- 实现 `agent.ShutdownPreparer`,关停一开始就取消;Shutdown 取消并在关停预算内等待退出(仿 `bucketWarmHook`)。
- 手动「立即更新」与自动拉取共用同一段逻辑,经同一个 owner 串行执行,不与启动补价并发。

**设置**：usage settings 新增 `communityPriceAutoUpdate`(bool,默认 true),同步扩 RPC 方向 settings JSON 的严格白名单。落库时它不进 key="usage" 那一行,存在 settings 表的独立行 `usage.communityPriceAutoUpdate`,理由见 §8「设置行保持 main 可读」。

**联网披露**(同一次改动里改完)：

- README「联网清单」与 `NetworkList.vue` 各加一行：raw.githubusercontent.com、每天最多一次(自动,可在 设置 › 用量 关闭)、普通下载请求。
- `PROXY_SCOPE` 三处(README、NetworkList、NetworkProxySection)与 `netProxy.test.mjs` 的 `PROXY_SCOPE_BY_ROW` 同步。
- `docs/release/usage-price-catalog.md` 第 3、32 行「启动与后台不联网」的说法改写;不触碰 `internal/updater` 的「应用更新只能手动」规则。

### 4.5 界面

**费用卡片**(`usageLocalModel.js` `partialCostView` / `UsageLocal.vue`)：

- 金额 = 精确 + 近似;仍有未定价调用时前缀「≥」。
- 有近似部分时,明细写「其中 $Y 按社区价估算」;仍有未定价时追加「未定价 N 次」。
- 「统计完成，数字已是精确值」这类文案在含近似费用时改为如实版本。
- 分支只看代码值(来源、规则码),不比较中文文案(common-mistakes「中文文案打包后是 i18n 对象」)。

**设置 › 用量 › 价格**：

- 精选表版本;社区价表状态(sha256 前缀、上次成功时间、条目数)、自动更新开关、「立即更新」按钮与结果。
- 「未定价的模型」：模型、调用次数、原因(无公开 API 价格 / 其他)。`unknownModels` 补回被 adapter 丢掉的 count(`pricing/adapter.go:66-72`)。
- 「按社区价估算的模型」：模型、调用次数。
- 「精选价与社区价不一致」：模型、两边的费率。用于发现精选表过时,不影响计价。
- 底部一个可展开的块:「随应用附带的社区价格副本取自 BerriAI/litellm，按 MIT 许可分发 · 查看许可声明」,展开即 NOTICE 原文(见 4.4「许可声明随二进制分发」)。与三张清单不同,它不看设置读没读到。
- 现有说明「已算出的费用不变」「下次启动补齐」改写为如实版本。
- 新增文案补 en-US / ja-JP / ru-RU 翻译,重新生成 catalog.json。

## 5. 错误处理

| 情况 | 行为 |
|---|---|
| 网络失败、超时、非 200 / 304 | 保留现有副本,记 app.log,下个周期重试 |
| 响应超限、JSON 非法、条目过少、条目骤减 | 同上,不替换 |
| 单个条目字段非法 | 丢弃该条目 |
| 已安装精选表损坏 | 回退内置精选表,记 app.log |
| 社区表里没有、精选表也没有 | 保持 `model_unpriced`,界面标「无公开 API 价格」 |
| 关停时拉取或重算进行中 | 取消并在关停预算内等待退出 |

## 6. 测试与验证

**单元与集成(全部先写会失败的测试)**：

- 解析器 / 校验器：`sample_spec`、非法值、缺 input/output、骤减、超限、非对象 JSON。
- 字段映射：Anthropic 1h 缺失时的推导、272k 比值换算、200k 扁平 / 非扁平、精度四舍五入。
- 查找顺序：精选优先(含外推与价格空档两种情况)、别名、社区兜底、归一化前缀、provider 不匹配不兜底。
- 精选表新条目逐条与官方价比对的守护测试(延续 `TestGPT5CachedInputIsTenPercentOfInput` 的写法),Haiku 5.5 的 100k 档。
- 遮挡修复：已安装旧表 vs 内置新表、已安装表损坏。
- 迁移 015：重复开库幂等、旧库升级不回填、不给 `cost_source` 建全表索引;社区价模型统计的查询计划经快照索引定位、不扫 `network_attempts` 全表(EXPLAIN QUERY PLAN 断言),夹具里的社区价行要真的引用 `litellm:` 前缀的快照。
- 重算：三种触发的筛选范围、社区表模型消失保留原价、精选正常调价不动历史、精选修正重算、增量桶重建结果与整库重建一致。
- 拉取：httptest 覆盖 304、ETag、超限、非法 JSON 保留好副本、代理设置生效(仿 `TestDefaultClientCatalogCheckFollowsManualProxy`)、请求不带识别信息。
- 生命周期：Stop 等待、PrepareShutdown 取消、手动与自动串行。
- 前端：费用卡片三种状态文案、设置页三张列表、联网清单守护测试。

**变异检验**：精选优先、价格空档不兜底、`cost_source` 筛选、重算范围、校验规则、请求头,逐条用 `go test -overlay` 证明对应测试会红。

**真实数据验证**：按 live 库探测协议拷 usage.db 三件套到临时目录,用离线探针跑一遍新逻辑的补价,对比修复前后最近 24 小时与全部历史的费用、已定价数、近似数;用完即删。预期 28,764 次 `claude-opus-5-5` 调用全部按精选价定价。

**基线**：CLAUDE.md 验证基线全绿;独立审查(`superpowers:requesting-code-review`)通过。

## 7. 实施分批

1. 精选表新版 + 归一化 + 遮挡修复 + 精选价修正的重算(不依赖社区表,单独即可修好截图数字)。
2. 社区价表类型、解析、校验、映射、查找顺序。
3. 迁移 015、`cost_source`、重算范围、增量桶重建、统计指标。
4. 拉取、存放、内置副本、生命周期 hook、设置开关、联网披露。
5. 界面:费用卡片、设置页三张列表、文案与翻译。

每批独立审查、跑基线后再进入下一批。

## 8. 风险

- 社区表可能出错或被篡改(仅靠 TLS):只用于精选表不认识的模型、结果标「近似」、有骤减与数值校验、保留好副本、界面暴露「不一致」清单。
- 社区表新模型可能晚到:内置副本 + 精选表按版本补。
- 迁移改动 `network_attempts`:只加一列(幂等,只改元数据),不回填、不建索引,首次开库耗时不随行数增长,开库后也没有随行数增长的后台写;旧二进制读新库时多一列不影响(SQLite 按列名读)。代价有两条:空来源同时表示「未定价」与「015 之前的精选价」,区分要看 `cost_covered`;按来源统计没有专用索引,社区价模型清单靠「社区价行引用 version 以 `litellm:` 开头的快照」定位,这条不变式由 `snapshotIDFor` 与 runtime 的 `buildPricingSnapshot` 共同保证,改快照版本格式时要同步改这条查询。不建索引的理由:迁移里建要多阻塞 6~7 s;开库后后台建会在 6~8 s 里占着写锁,挡住不走 `usageMutationMu` 的写入者(超过 busy_timeout 5 s 就报 `database is locked`),见 §4.3。
- 桶缓存版本升级:兼容读旧版本,首次重建走后台,不挂在查询预算下。
- 新增自动出站请求:披露、可关闭、走代理、无识别信息。
- 设置行保持 main 可读:用户会在 main 构建与本分支构建之间来回切换,两者共用同一个 usage.db。main 的 `Settings.UnmarshalJSON` 逐层严格解码 key="usage" 那一行(顶层只认 sources / otelEnabled / scanIntervalMinutes / backfillDays / updatedAt / pricing,pricing 只认 catalogVersion / effectiveAt / officialModels / currentPrices / modelAliases / unknownModels,unknownModels 元素只认 provider / model),多一个键就整份拒绝,`initializeUsageSettings` 随之失败,整个用量功能起不来。做法:①这一行只写用户自己的状态,即 sources 的 enabled / roots、otelEnabled、两个间隔、updatedAt 与 `pricing.modelAliases`(`store/settings_persist.go` 的 `persistedSettings`);定价投影(精选表版本、官方模型、当前价、未定价队列、社区表状态与清单、价格不一致)一律不存,读时由 `service.applyPricing` 重算,前端与 RPC 拿到的 Settings 不变;`autoRoots` 没有任何写入方,也不存。②`communityPriceAutoUpdate` 存在独立行(value_json 为 JSON 布尔),与 usage 行同事务写入,CAS 仍以 usage 行的 revision 判冲突,冲突时两行都不写;读取时独立行优先,其次是早期开发版留在 usage 行里的同名字段,都没有按默认打开。③读取仍用本分支较宽的解码器,main 与早期开发版写出的整份投影都读得出来;启动时(`buildUsageCollection` 读设置之前)`store.RewriteLegacySettingsRow` 把不是当前形态的旧行改写一次,不等用户下一次保存——设置只在用户操作时写入,装上新版本不动设置就切回 main 的用户也要读得出来。④main 不只解码这一行,它的 GetSettings、UpdateSettings、SetOTelEnabled 还会拿 main 的当前精选表校验 `pricing.modelAliases`,校验不过设置页整个不可用。main 的当前精选表是已安装文件(`appdata.UsagePriceCatalogPath`,本分支「检查价格表」装的也是这个文件):文件在就用它,不比版本,解析不了直接报错;文件不在才用 main 内置的 2026-08-17 表。所以别名按 main 的判定分两份:main 校验得过的留在 usage 行,其余(目标不在 main 会加载的表里、或键是那张表里的官方模型名)放独立行 `usage.modelAliases.rejectedByMain`,同事务写、冲突时都不写,读取时并回,同一个键以 usage 行为准。判定照 main 的选表规则取表、用 main 同一个校验函数:已安装文件在且解析得了就只按它判定,目标只在这张表里的别名照样留在 usage 行;文件不在才用 main 内置表的原样副本(`store/compat/main-catalog-2026-08-17.json`,按 SHA-256 钉住)。两个版本都没有删这个文件的代码,装上之后 main 不会再回到内置表,所以不再要求内置表也放行——那样用户在装着新表的 main 上配的 `mine → claude-opus-5-5` 会被本分支每次启动挪出 usage 行,main 上每次都丢。时刻取现在与之后每个条目的截止时刻;内置副本用不了、已安装文件读不出或解析不了时全部放独立行。⑤「检查价格表」安装候选表之前,经 `UpdateConfig.BeforeInstall` 调 `store.PrepareSettingsForCatalogInstall`,按「main 现在加载的表(已安装文件,没有才是内置副本)与候选表都放行」把别名重新分一次并改写设置行,改写失败就不装;安装失败只是多挪了几条,下一次写入会按实际装着的表挪回来。装上之后(`app.catalogCheckReprice`,仍在 `CheckPriceCatalogUpdate` 的设置锁里)立刻按新装的表 `RewriteLegacySettingsRow` 一次,把新表认得、旧表不认的别名挪回 usage 行,不等下次启动——否则这期间切回 main(它加载的正是新装的表)看不到这些别名;这一步失败只记 app.log,不让「检查价格表」报失败(表已经装上,下次启动再改写)。不在 Check 里因此拒装:被隐藏的别名在本分支看不到也删不掉,拒装会卡住以后所有精选表更新。⑥落盘的别名是用户自己的,不是投影后的:投影会隐藏键已是本分支精选表官方模型名的别名(例如 main 上配的 `claude-opus-5-5 → claude-opus-4-8`),它们在本分支不起作用,main 却还要用。`applyPricing` 返回的落盘别名 = 设置页可见的别名 ∪ 库里被隐藏的别名(投影经 `StoredAliases` → `HiddenAliases` 报出);前端每次保存都带整份可见别名,被隐藏的那些它看不到也改不了,所以切 OTel、保存其它设置都不会删掉它们。代价:新增任何要落库的设置字段,都得先确认 main 认不认,不认就放独立行。已知限制两条:(a)跨构建删除可能让独立行里的旧值复活——本分支存了 X→T1(进独立行),切到 main 配 X→T2(进 usage 行)再删掉 X,中间没启动本分支,回来后读取时并回独立行,得到 X→T1;main 看不到独立行,记不下这次删除,无法彻底解决。(b)「检查价格表」的安装前改写要拿全局写锁 `usageMutationMu`,冷缓存重建桶缓存会占锁 30~40 秒,这期间点检查可能因超时失败,不会装上半套,重试即可。回归入口:`internal/usage/store/settings_persist_test.go`(`mainSettingsWhitelist` 是 main 白名单的副本,main 改白名单要同步改)、`settings_legacy_rows_test.go`、`settings_community_flag_test.go`、`settings_rewrite_test.go`、`settings_main_aliases_test.go`、`settings_main_installed_catalog_test.go`、`settings_main_installed_only_test.go`、`internal/usage/pricing/update_before_install_test.go`、`internal/usage/runtime/settings_persist_integration_test.go`、`settings_hidden_alias_integration_test.go`、`settings_installed_catalog_integration_test.go`、`internal/app/usage_settings_rewrite_test.go`、`usage_price_update_config_test.go`、`usage_catalog_install_aliases_test.go`。

## 9. 实现时要核实的事项

- 各新模型的官方上线日(`effectiveFrom`)与 `gpt-5.6-sol` 促销起始日。
- `requestInputTotal` 是否计入缓存读写(Haiku 5.5 的 100k 档口径)。
- 内置社区副本的体积(过滤后)与二进制增量。
- 迁移 015 的幂等写法与回填耗时(真机 41 万行级)。已核实(2026-10-09,真机副本 54 万 attempt、43 万已定价):回填让 Open 从约 9 s 涨到 32~58 s,迁移内建索引多 6~7 s,改到开库后后台建又会在 6~8 s 里挡住不走 `usageMutationMu` 的写入者;已改为不回填、不建索引,社区价统计经快照索引定位,见 §4.3。
