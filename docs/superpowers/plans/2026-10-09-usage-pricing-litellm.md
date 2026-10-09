# 用量费用:精选表更新与 LiteLLM 社区价兜底 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用量页的预估费用不再大片空白:精选表补齐新模型并修正过时价,精选表不认识的模型用 LiteLLM 社区价兜底并标为「近似」,界面如实展示未定价、近似与价格不一致。

**Architecture:** 定价按「精选表 → 用户别名 → 社区价表」顺序查找(`pricing.ResolveWithSources`),精选表认识的模型永远不走社区价。每条调用的价格来源落进 `network_attempts.cost_source`(迁移 015),社区表内容变化或精选价被修正时只重算受影响的行并增量重建桶缓存。社区价表由新的定价维护 hook 每天最多拉取一次、失败后每小时最多重试一次(netproxy、ETag、校验后原子替换),拉不到时用内置副本。

**Tech Stack:** Go 1.x(modernc sqlite、Wails v3)、Vue 3 + Tailwind、node:test、Python 3(过滤脚本只在发版时运行)。

**Spec:** `docs/superpowers/specs/2026-10-09-usage-pricing-litellm-design.md`

## Global Constraints

- 精选价永远优先:精选表认识的模型(含价格空档、早于起始日的外推)一律不用社区价;社区价结果 Confidence 为 `approximate`,Rule 前缀 `litellm+`,catalogVersion 前缀 `litellm:`。
- 历史费用不因正常调价改变:只重算 `cost_source='litellm'` 的行与「调用时刻适用的精选条目被修正」的行;重算出不了已定价结果的行保留原价。
- 社区表地址写死 `https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`;重定向只允许 githubusercontent 域;走 netproxy;通用 User-Agent,不带版本、设备信息、查询参数;带 ETag;超时 30 秒;响应上限 16 MiB(`MaxCommunityTableBytes = 16<<20`)。
- 校验:过滤后可用条目 ≥ 50(`MinCommunityEntries`),且不少于上次好副本的一半;任一不过就保留上次的好副本。下载失败绝不用内置副本覆盖已下载的好副本。
- 自动拉取每天最多一次,失败后每小时最多重试一次(失败不记成功时间,定价维护 hook 每小时检查一次就会再拉;对外文案一律写「每天最多一次，失败后每小时最多重试一次」,与联网清单同一说法);设置 `communityPriceAutoUpdate` 默认 true,界面开关名「自动更新社区价格」、按钮名「立即更新」;三句公开失败文案:「无法连接社区价格表」「社区价格表未通过校验，已保留上次的副本」「社区价格表正在更新」。
- 无遥测;`internal/updater` 仍只允许用户手动触发,不得因本功能恢复启动自检或轮询。
- 联网披露同一次改完:README「联网清单」、`NetworkList.vue`、`PROXY_SCOPE` 三处与 `netProxy.test.mjs` 的 `PROXY_SCOPE_BY_ROW`。
- 迁移文件每次 Open 都重放:清理类语句写成幂等(`IF EXISTS`,或用标记表钉成一次性),并有「重复开库」测试。迁移里不做随行数增长的工作(回填、给大表建索引),也不把这类工作挪到开库后的后台:后台的长写事务会占着 SQLite 写锁超过 busy_timeout(5 s),让不走 `usageMutationMu` 的写入者报 `database is locked`。迁移 015 因此只加列,不回填、不给 `cost_source` 建索引;按来源统计经已有索引定位(社区价模型清单走 `pricing_snapshot_id`,见 Task 3.1、Task 4.9)。
- 生命周期:构造函数里不起 goroutine;后台工作交给有 Stop 的属主,关停一开始(`agent.ShutdownPreparer`)就取消,Shutdown 取消并在预算内等待;查询路径不得出现 `usageMutationMu`;成本随数据量增长的构建不挂在查询预算下。
- 编码上限:函数 ≤ 50 行、文件 ≤ 300 行、嵌套 ≤ 3、位置参数 ≤ 3(不计 ctx);禁止魔法数字;代码注释用简体中文。
- 前端:分支只看代码值,不比较中文文案;新增文案补 `en-US` / `ja-JP` / `ru-RU`,`catalog.json` 只由 `npm run build` 生成;模板禁裸 hex、无圆角、无阴影叠加、无渐变;新测试文件首行 import 顺序 `node:test` → `node:assert/strict` → `./wailsSetup.mjs`。
- Go 测试:涉及主目录的测试包有 `testhome.Main`;改计时或守护类断言先做变异检验;「必须完成」方向用宽预算(`hangGuardTimeout`)。
- 真机数据:永不打开 live `~/.vibeone` 库;探针 env 门控、默认跳过,只打开拷到临时目录的 usage.db(+ 存在时的 -wal/-shm),运行前征得用户同意,用完即删。
- 提交:作者 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local config);不加 Co-Authored-By 与任何 AI 署名;不更新 `docs/log.md`;代码、注释、文案、提交说明不出现外部配置管理工具的名字。
- 每批收尾跑 `CLAUDE.md` 的验证基线(含 linux / windows 跨编译),通过后再请独立审查。

## 执行顺序

五批串行,每批一个 worktree 分支合回 `feat/usage-pricing-litellm`,批内按 Task 顺序执行:

1. Batch 1:精选表新版、模型名归一化、遮挡修复、精选价修正重算(单独即可修好截图数字)
2. Batch 2:社区价表解析、校验、字段映射与统一查找入口
3. Batch 3:`cost_source` 列、重算范围、增量桶重建守护与近似统计
4. Batch 4:每日拉取、本地存放、内置副本、生命周期 hook、设置开关与联网披露
5. Batch 5:界面、文案与翻译、真机前后对比

每批的「下游锚点」表列出后续批次按原文替换的行,实现时逐字保留。

---

## Batch 1: 精选表新版、模型名归一化、遮挡修复、精选价修正重算

**目标**:截图里的数字不再依赖社区价表就能变准。具体做六件事:精选表升级到 `2026-10-09`;查价前去掉模型名的 `chatgpt/`、`openai/`、`anthropic/` 前缀;已安装的旧价格表不再遮住内置的新表,`CurrentCatalog` 按文件指纹缓存、不再每批重读重解析;启动补价改为逐页提交并增量重建桶缓存,同时重算「精选价已被修正」的已定价调用;新收录的官方模型名不再让用户已有的同名别名把设置页弄报错。

**依据**:spec §1、§4.1、§4.2(只做精选表 `CurrentCatalog` 的指纹缓存)、§4.3(只做精选价修正那一行与逐页提交)、§6。

**本批不做**:社区价表、`cost_source` 列、迁移 015、近似费用统计、拉取与生命周期、界面、最终的真机费用对比探针(Batch 5 Task 5.8)。

**全局签名(各批统一)**:`func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`。`Pricing` 不持有 store,所以 `repo` 由调用方传入。

**官方数据(2026-10-09 已联网核对价格;上线日在 Task 1.3 Step 0 按固定流程复核)**:

| 模型 | 输入 | 缓存读 | 缓存写 (5m / 1h 或通用) | 输出 | 长上下文 | effectiveFrom | 出处 |
|---|---|---|---|---|---|---|---|
| claude-fable-5-1 | 10 | 0.25 | 12.5 / 20 | 50 | 无 | 2026-09-01 | pricing 页;发布报道;弃用页 "Not sooner than September 1, 2027" |
| claude-opus-5-5 | 4 | 0.2 | 5 / 8 | 20 | 无 | 2026-09-22 | pricing 页;TechCrunch 2026-09-22;弃用页 2027-09-22 |
| claude-sonnet-5-5 | 2 | 0.1 | 2.5 / 4 | 10 | 无 | 2026-09-28 | pricing 页;发布报道;弃用页 2027-09-28 |
| claude-haiku-5-5 | 0.1 | 0.01 | 0.125 / 0.2 | 0.5 | request >100000 全部 ×5 | 2026-10-07 | pricing 页「Long context pricing」:"counts all of its input tokens, including cache reads and cache writes" |
| gpt-6-astra | 10 | 1 | 12.5 | 50 | request >272000 输入与缓存 ×2、输出 ×1.5 | 2026-09-03 | 模型页;API changelog Sep 3 |
| gpt-6-sol | 2 | 0.2 | 2.5 | 10 | 同上 | 2026-09-22 | 模型页;changelog Sep 22 |
| gpt-6.1-sol | 2 | 0.1 | 2.5 | 10 | 同上 | 2026-09-29 | 模型页;changelog Sep 29 |
| gpt-5.6-sol(促销) | 4 | 0.4 | 5 | 20 | 保留 272k 规则 | 2026-08-21 | changelog Aug 21:"GPT-5.6 Sol now costs $4 … and $20";模型页:"available at least through November 21, 2026" |

**effectiveFrom 一列是规划时的候选值**:其中 Anthropic 四个日期的依据是第三方报道与弃用页「Not sooner than」减一年的规律,不能直接当出处。实现时必须按 Task 1.3 Step 0 的流程逐个核实,并把出处 URL 写进提交说明。

**gpt-5.6-sol 怎么处理**:促销起始日(08-21)晚于上线日(08-05)。按 spec §4.1,原条目设 `effectiveTo=2026-08-21`,促销价另开一段。这样 `catalogDate`(2026-08-09)上的既有数学测试仍按 $5 计算,不用改。

**版本号钉子**:真正钉住内置表版本的只有 `catalog_test.go:149` 与 `update_test.go:62`。`cost_test.go:154,170` 与 `approximation_test.go:98,112` 是自造的合成目录,版本串只是标签;`cost_shape_test.go:50`、`approximation_test.go:22`、`store/daily_records_test.go:96` 是注释里的事故日期。这几处都不改。

**规划时已核实**:在 `/tmp` 下用 `git archive HEAD` 导出一份仓库副本,按本批 Task 1.1–1.9 的原文逐字落地(含 Task 1.3 的 JSON 改动),跑了 `go vet ./internal/usage/... ./internal/app/`、`gofmt -l`,以及 `./internal/usage/`、`store`、`runtime`、`pricing`、`service`、`integration`、`./internal/app/` 的测试,全部通过;`GOOS=windows go build ./internal/usage/pricing/` 与 `GOOS=linux go build ./internal/usage/...` 通过;15 条变异全部因测试断言失败而被杀死(用下文脚本区分了编译失败)。没有在规划时执行的:Task 1.3 Step 0 的上线日核实、Task 1.9 Step 3 的真机副本探针。副本已删除。

### 下游批次依赖的锚点(本批实现必须逐字保留)

Batch 2、3、4 按下面的原文做精确替换。本批写代码时这些行一个字都不要改(包括变量名与字段名),否则下游的替换会落空。

| 文件 | 本批原文 | 谁来改、改成什么 |
|---|---|---|
| `internal/usage/runtime/reprice.go`(`RepriceStored`) | `catalog, err := adapter.runtime.CurrentCatalog(ctx)` | Batch 2 已改为 `sources, err := adapter.currentSources(ctx)`(当前原文,后续各批不改) |
| 同上 | `selector, err := repriceSelector(ctx, repo, catalog, scope)` | Batch 2 已改为 `selector, err := repriceSelector(ctx, repo, sources.Catalog, scope)`(当前原文,后续各批不改) |
| 同上(`repricePage` 结构体字段) | `catalog  pricing.Catalog` | Batch 2 已改为 `sources  pricing.Sources`(当前原文) |
| 同上 | `applied, err := applyRepricePage(ctx, repo, repricePage{catalog: catalog, aliases: aliases, attempts: page})` | Batch 2 已把字面量改为 `repricePage{sources: sources, aliases: aliases, attempts: page}`(当前原文) |
| 同上(`applyRepricePage`) | `snapshot, found, err := priceAttempt(page.catalog, page.aliases, &attempt)` | Batch 2 已改为 `snapshot, found, err := priceAttempt(page.sources, page.aliases, &attempt)`(当前原文,Batch 3 Task 3.7 Step 0 按它 grep) |
| 同上(`repriceSelector`) | `selector := usage.RepriceSelector{Unpriced: true}`、`selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)`、`models, err := repo.ListPricedSnapshotModels(ctx)`、`selector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)` | Batch 3 已只把第一行换成 `selector := repriceSelectorFor(scope)`(当前原文,`repriceSelectorFor` 在 `reprice_scope.go`),其余三行逐字保留。`!scope.Corrections` 分支返回的就是这个 `selector` 变量;Corrections 分支照旧补 `SnapshotIDs` 与 `SnapshotModels`。后续各批不改,也不整段替换 |
| 同上(`applyRepricePage`) | `if !attempt.CostCovered \|\| attempt.CostMicroUSD == nil {` | Batch 3 已改为 `if !repriceKeeps(page.attempts[index], attempt) {`(当前原文,后续各批不改) |
| 同上(`RepriceStore` 接口) | `ListPricedSnapshotModels(ctx context.Context) ([]usage.SnapshotModel, error)` | 各批不改。新写的测试替身若实现 `RepriceStore`,必须实现这个方法 |
| `internal/usage/runtime/reprice_corrections.go` | `func supersededAliasModels(...)`、`func judgeableSnapshot(...)`(只判定冻结它的表版本严格早于当前表的快照) | 各批不改。Batch 3 的夹具因此要用两个不同的精选表版本(`curatedVersionBefore` < `curatedVersionAfter`) |
| `internal/usage/runtime/reprice_test.go` | `func stubSelects(selector usage.RepriceSelector, attempt usage.NetworkAttempt) bool {` 及其中的 `if slices.Contains(selector.SnapshotModels, ...` 分支 | Batch 3 已在 `return` 里补上 `slices.Contains(selector.Sources, attempt.CostSource)`,`SnapshotModels` 分支保留(当前原文,后续各批不改) |
| `internal/usage/runtime/reprice_corrections_test.go` | `snapshot, found, err := priceAttempt(staleSolCatalog(), nil, &attempt)` | Batch 2 已把实参改为 `pricing.Sources{Catalog: staleSolCatalog()}` |
| `internal/usage/runtime/haiku_prompt_length_test.go` | `if _, _, err := priceAttempt(testCatalog(t), nil, &attempt); err != nil {` | Batch 2 已把实参改为 `pricing.Sources{Catalog: testCatalog(t)}`(`codex_coverage_test.go` 同样已改) |
| `internal/usage/pricing/alias.go` | `func aliasTarget(aliases map[string]string, model string) (string, bool)`、`func withoutSupersededAliases(...)` | 只在本批声明。Batch 2 没有重复声明 `aliasTarget`(已核对);Batch 2 的 `BuildPricingSettingsViewFromSources` 在 `IsZero` 检查之后先写 `catalog := sources.Catalog`,紧接着一行必须是 `input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)`(Task 1.4 Step 5 的变异命令按这行文本定位) |
| `internal/usage/store/reprice.go` | `const defaultRepriceListLimit = 1000` | Batch 3 沿用,不重复声明 |
| 同上(`repriceCondition`) | `func repriceCondition(selector usage.RepriceSelector) (string, []any) {`、`parts := make([]string, 0, 3)` | Batch 3 已在 `Unpriced` 分支之后加 `Sources` 分支(`a.cost_source IN (...)`),容量已是 `parts := make([]string, 0, 4)`(当前原文);`SnapshotIDs` 与 `SnapshotModels` 两个分支保留,没有 `repriceCandidateStatement`。后续各批不改 |
| 同上(`ListRepriceCandidates`) | `cursor, err := store.repriceCursorAfter(ctx, afterID)`、`query, args := repriceCandidateQuery(condition, args, cursor, limit)` | 各批不改:候选按 (请求时间, 请求 ID, attempt ID) 分页,游标仍是上一页最后一条的 attempt ID。退回 `WHERE a.id>? ... ORDER BY a.id` 会让逐页增量建桶变成「页数 × 全量」 |
| `internal/usage/store/reprice_paging.go` | `repriceCandidateFrom`(`CROSS JOIN`)、`repriceCandidateOrder`、`func (store *Store) repriceCursorAfter(...)`、`func repriceCandidateQuery(...)` | 各批不改。新的选行条件只能加进 `repriceCondition` |
| `internal/usage/store/reprice_snapshot_models.go` | `func (store *Store) ListPricedSnapshotModels(...)`、`func snapshotModelCondition(...)` | 各批不改 |
| `internal/usage/reprice.go` | `` SnapshotModels []SnapshotModel `json:"snapshotModels,omitempty"` ``、`type SnapshotModel struct` | Batch 3 已在 `SnapshotModels` 字段之后加 `` Sources []string `json:"sources,omitempty"` ``(当前原文);后续各批不删、不改名 |
| `internal/usage/store/buckets.go` | `rebuildRegisteredBucketCachesTx`(不改) | 本批测试辅助 `rebuildAllBucketsForTest` 要用它;Batch 3 已保留此函数,只补了守护测试(`reprice_buckets_test.go`) |
| `internal/app/usage_agent.go` | `usageruntime.RepriceScope{Corrections: true}` | Batch 3 已改为两行 `count, err := hook.pricing.RepriceStored(ctx, hook.store,` / `usageruntime.RepriceScope{Corrections: true, Community: true})`(Batch 3 合入时的原文);Batch 4 Task 4.11 已用 `pricingMaintenanceHook`(`usage_pricing_maintenance.go`)整体替换 `repriceHook`,`usage_agent.go` 里不再有这两行与 `repriceHook`,启动范围见下文 Batch 4 表的 `startupRepriceScope` |

### Batch 2 新增、后续批次依赖的锚点(Batch 2 已合入,实现后续批次时逐字保留)

下表是 Batch 2 实际合入的代码里、Batch 3–5 按原文定位或直接调用的名字。2026-10-09 已在 `git archive` 副本里按 Batch 3、Batch 4 的原文逐字落地核对过(见各批开头的「核实情况」)。

| 文件 | 当前原文 | 谁依赖、怎么用 |
|---|---|---|
| `internal/usage/pricing/resolve.go` | `CostSourceNone`(取值 `""`)、`CostSourceCatalog`(`"catalog"`)、`CostSourceCommunity`(`"litellm"`)、`CommunityRulePrefix = "litellm+"`、`type Sources struct`(`Catalog Catalog`、`Community *CommunityTable`)、`func ResolveWithSources(sources Sources, input ResolveInput) (Resolution, bool)`、`func EstimateResolved(sources Sources, resolution Resolution, attempt Attempt) Result` | Batch 3:`freezeAttemptPrice` 按定价结果写 `CostSourceCatalog` / `CostSourceCommunity`,近似统计与选行认 `CostSourceCommunity`;迁移 015 不回填,015 之前定价的行来源为空(`CostSourceNone`);Batch 4 Task 4.8。`cost_source` 列存的就是这三个取值,不改名、不改值 |
| `internal/usage/pricing/types.go` | `` Source            CostSource `json:"source,omitempty"` ``(`Result` 的末字段) | Batch 3 Task 3.3:`freezeAttemptPrice` 只在 `Coverage` 为真时写 `string(result.Source)` |
| `internal/usage/pricing/community.go` | `CommunityTableURL`、`CommunityVersionPrefix`、`MinCommunityEntries = 50`、`MaxCommunityTableBytes = 16 << 20`、`communityShrinkDivisor = 2`、`func ParseCommunityTable(raw []byte) (CommunityTable, CommunityReport, error)`、`func ValidateCommunityReport(report CommunityReport, previousUsable int) error`、`CommunityTable{Version, SourceURL, SHA256}`、`func (table *CommunityTable) Lookup(provider, model string) (Entry, bool)`、`func (table *CommunityTable) Len() int` | Batch 3 Task 3.7 夹具;Batch 4 Task 4.3–4.6、4.8;Batch 5 Task 5.1 核对 `CommunityTableURL`。`CommunityTable` 的 `entries` / `snapshotIDs` 是内部索引(快照 ID 在建索引时就算好),后续批次只经 `Lookup` / `Len` / `ResolveWithSources` 访问,不直接读这两个 map |
| `internal/usage/pricing/community_current.go` | `func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error) {`(桩:ctx 未结束时返回 `nil, nil`) | Batch 4 Task 4.6 已删除本文件,由 `community_runtime.go` 取代,契约不变 |
| `internal/usage/pricing/community_current_test.go` | `func TestUpdaterCurrentCommunityIsAbsentUntilFetcherLands(t *testing.T) {` | 各批不改。Batch 4 删桩后它照样要通过:没配拉取器时返回 `nil, nil`,取消的 ctx 返回 `context.Canceled` |
| `internal/usage/pricing/alias.go` | `func BuildPricingSettingsViewFromSources(sources Sources, input SettingsProjectionInput) (PricingSettingsView, error) {`、字面量里的 `UnknownQueue:   unresolvedModels(sources, input),`、`func unresolvedModels(sources Sources, input SettingsProjectionInput) []UnknownModel {` 及循环里的 `if !found {` / `unknown = append(unknown, model)` | Batch 4 Task 4.8 按函数名与这几行定位插行 |
| `internal/usage/runtime/pricing.go` | `CatalogRuntime` 接口里的 `CurrentCommunity(context.Context) (*pricing.CommunityTable, error)`、`func (adapter *Pricing) currentSources(ctx context.Context) (pricing.Sources, error) {`、`Project` 里的 `sources, err := adapter.currentSources(ctx)` 与 `input.UnknownModels = append([]pricing.UnknownModel(nil), input.UnknownModels...)` | Batch 4 Task 4.9 已在接口的 `CurrentCommunity` 之后加 `CommunityStatus(context.Context) (pricing.CommunityStatus, error)`,并在 `Project` 这两处之后插行。`CatalogRuntime` 的实现只有 `*pricing.Updater` 与两个测试替身 `catalogRuntimeStub`(`pricing_test.go`)、`sourcesRuntimeStub`(Batch 3),三处都已补 `CommunityStatus`;接口再加方法时三处一起补 |
| `internal/usage/runtime/priced_ingest_batch.go` | `func priceAttempt(` 的形参 `sources pricing.Sources,` / `aliases map[string]string,` / `attempt *usage.NetworkAttempt,`;`freezeAttemptPrice` 里的 `if !result.Coverage {` / `attempt.CostUnknownReason = result.Rule` | Batch 3 Task 3.3 替换 `freezeAttemptPrice` 末尾这三行;Batch 3 Task 3.7 的测试直接调 `priceAttempt(sources, nil, &attempt)` |
| `internal/usage/runtime/pricing_test.go` | `catalogRuntimeStub` 的字段 `community *pricing.CommunityTable` | Batch 4 Task 4.9 已在它之后加 `communityStatus pricing.CommunityStatus` |
| `internal/usage/runtime/pricing_community_test.go` | `func communityTableForTest(t *testing.T) *pricing.CommunityTable {`、`func communityPricing(t *testing.T) *Pricing {` | 名字已占用。Batch 3 的夹具另起名(`communityFixtureTable`、`sourcesRuntimeStub` 等),新增 runtime 测试辅助先 grep 防重名 |
| `internal/usage/pricing/settings_sources_test.go`、`community_validate_test.go` | `TestSettingsUnknownQueueExcludesCommunityPricedModels`、`TestValidateCommunityReportEnforcesFloorAndShrink` | Batch 4 Task 4.8 Step 6、Task 4.5 Step 4 按名字要求它们继续通过 |

**与 Batch 3 写回规则的兼容**:Batch 3 的 `repriceKeeps` 规则是「新结果已定价,且金额、口径、来源、快照 ID 任一变了才写回」;合并前又补了一条:社区价行(`cost_source='litellm'`)只比金额、口径、来源,快照 ID 变了不算(df3fc3b)。本批 Task 1.8 的 `TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval` 期望 `count == 2`:两条都是精选价行,08-21 之前那条金额不变,但快照 ID 从旧版换成新版,仍按四项判定、仍写回。所以两批的测试预期一致,Batch 3 不需要改这条测试。

### Batch 3 新增、后续批次依赖的锚点(Batch 3 已合入,实现后续批次时逐字保留)

下表是 Batch 3 实际合入的代码(feat/pricing-b3 的 478be61,加上合并前补的 df3fc3b、ab55b3d、d6fca7f、eda2240)里、Batch 4–5 按原文定位或直接依赖的名字。Batch 3 的代码与本计划 Task 3.1–3.8 的代码块逐字一致(新建文件整份一致,改动行全部出自计划原文;合并前补的四个提交已同步进 Task 3.1、3.2、3.7、3.8)。2026-10-09 已在 `git archive` 副本里按 Batch 4 Task 4.1–4.11 与 Batch 5 Task 5.8 的原文逐字落地核对过(见两批开头的「核实情况」,基于 478be61);合并前补的四个提交只改了 `reprice_scope.go`、`migration_cost_source.go`、`015_cost_source.sql`、`sqlite.go`(d6fca7f 加的后台补建索引已由 eda2240 删掉,`startBackgroundMaintenance` 回到 Batch 3 之前的样子)、`facts.go` 里 `CostSource` 的注释与几个测试文件,Batch 4–5 的原文没有按原文定位或修改这些文件(按文件名 grep 核对过)。受影响的只有 Batch 4 Task 4.9 的 `CommunityPricedModels`:原文按 `WHERE cost_source=?` 统计,`cost_source` 没有索引就要扫 `network_attempts` 全表,已改为经快照索引定位,测试夹具与变异命令随之改写(见该 Task 开头的说明)。

| 文件 | 当前原文 | 谁依赖、怎么用 |
|---|---|---|
| `internal/usage/store/migrations/015_cost_source.sql`、`migration_cost_source.go` | `network_attempts.cost_source` 列(`TEXT NOT NULL DEFAULT ''`,取值只有 `CostSourceNone` / `CostSourceCatalog` / `CostSourceCommunity`)。015 不回填:空来源 = 未定价,或 015 之前按精选表定的价,区分看 `cost_covered`。015 的 SQL 只有 `DROP TABLE IF EXISTS cost_source_backfill_done`(该标记表已不存在,不要引用) | Batch 4 Task 4.9 的 `CommunityPricedModels` 经社区价快照定位后再判 `cost_covered=1 AND cost_source=?`,其测试让调用引用 `litellm:` 前缀的快照后再 `UPDATE network_attempts SET cost_source=?, cost_covered=?`;Batch 5 Task 5.8 探针 SQL 按 `cost_source='litellm'` 计数(探针只读副本,可以扫全表)。后续批次只能按 `cost_source='litellm'` 认社区价;不能用 `cost_source=''` 数未定价,也不能用 `cost_source='catalog'` 数精选价(真机 43 万条 015 之前定价的行来源为空)。迁移号 015 已占用,后续新迁移从 016 起 |
| `network_attempts` 上没有以 `cost_source` 开头的索引(eda2240 去掉;`migration_cost_source_test.go` 断言它不存在) | `pricing_snapshots.version` 的唯一索引 `sqlite_autoindex_pricing_snapshots_2`、`network_attempts_pricing_snapshot_idx ON network_attempts(pricing_snapshot_id)`(001 就有);社区价快照的 version 是 `pricing.CommunityVersionPrefix` + `<sha12>:<hash>` | Batch 4 Task 4.9 的 `CommunityPricedModels` 经这两个索引定位社区价行,不得按 `cost_source` 扫全表(该 Task 有 EXPLAIN QUERY PLAN 断言)。后续批次不在迁移里给 `network_attempts` 建索引,也不在开库后的后台建:后台的 `CREATE INDEX` 在真机上占写锁 6~8 s,超过 busy_timeout,会让不走 `usageMutationMu` 的写入者报 `database is locked` |
| `internal/usage/facts.go` | `` CostSource string `json:"costSource,omitempty"` ``(`NetworkAttempt`) | Batch 4 Task 4.9;不改名、不改 JSON 名 |
| `internal/usage/runtime/priced_ingest_batch.go` | `freezeAttemptPrice` 末尾的 `attempt.CostSource = ""` 与 `attempt.CostSource = string(result.Source)` | 各批不改:只有已定价的结果才记来源 |
| `internal/usage/query.go` | `` ApproximateAttempts     int64 `json:"approximateAttempts"` ``、`` ApproximateCostMicroUSD int64 `json:"approximateCostMicroUsd"` ``(`PriceCoverage`,不带 omitempty) | Batch 5 Task 5.1 Step 1 第 1 条 grep 与生成绑定的守护测试(Wails 对带 omitempty 的字段不设默认值);Task 5.8 探针读 `ApproximateAttempts` |
| `internal/usage/store/attempt_metrics.go` | `` const approximateAttemptCondition = `a.cost_covered=1 AND a.cost_source='` + `` 与下一行 `` string(pricing.CostSourceCommunity) + `'` ``、`func attemptMetricsSQL(scope string) string`、`requestMetricsColumns`、`addApproximateCoverage` | Batch 5 Task 5.1 Step 1 第 2 条 grep(`grep -n 'approximateAttemptCondition = ' -A1 ... \| grep -c CostSourceCommunity` 预期 `1`):常量的第二行必须仍写 `CostSourceCommunity`,不要合成一行或改成字面量 `'litellm'`。整库与增量建桶共用 `attemptMetricsSQL`,不另拼一份 |
| `internal/usage/store/bucket_cache_version.go` | `const cachedBucketMetricsVersion = 4`、`const knownCostFieldMetricsVersion = 3` | 后续批次不改桶指标格式;要改就升版本并兼容读旧行 |
| `internal/usage/reprice.go` | `` Sources []string `json:"sources,omitempty"` ``(`RepriceSelector`) | 选行条件只在 `store/reprice.go` 的 `repriceCondition` 里拼 |
| `internal/usage/runtime/reprice.go` | `type RepriceScope struct` 的 `Corrections bool` / `Community bool` | Batch 4 Task 4.11 的 `startupRepriceScope`、`communityRepriceScope`、`catalogRepriceScope`;Batch 5 Task 5.8 探针 `RepriceScope{Corrections: true, Community: true}` |
| `internal/usage/runtime/reprice_scope.go` | `func repriceSelectorFor(scope RepriceScope) usage.RepriceSelector`、`func repriceKeeps(original, repriced usage.NetworkAttempt) bool`、`func sameFrozenPrice(...)` | 各批不改。写回规则:算不出价不写;金额、口径、来源、快照都没变不写;社区价行只比金额、口径、来源,快照变了不算(Batch 3 合并前补,df3fc3b,见 `reprice_community_stable_test.go`) |
| `internal/usage/runtime/reprice_sources_fixture_test.go` | `type sourcesRuntimeStub struct`(`catalog`、`community` 两个字段)及其 `CurrentCatalog` / `CurrentCommunity` / `Check` 方法;`communityOutputRatio`、`curatedVersionBefore`、`curatedVersionAfter`、`openRepriceStore`、`curatedFixtureCatalog`、`ingestPricedFixture`、`communitySeed`、`seedCommunityPricedAttempt`、`storedAttempt`、`scheduledPriceChangeCatalog`、`communityFixtureTable`;`reprice_community_stable_test.go` 的 `communityPairTable` | Batch 4 Task 4.9 已在 `func (stub *sourcesRuntimeStub) CurrentCommunity(context.Context) (*pricing.CommunityTable, error) {` 那个方法之后加 `CommunityStatus`。这些名字在 runtime 测试包里已占用,新增辅助先 grep 防重名 |
| `internal/usage/store/cost_source_fixture_test.go`、`migration_cost_source_test.go`、`reprice_buckets_test.go`、`reprice_selector_test.go` | `costSourceFact`、`costSourceFacts`、`seedCostSourceFacts`、`openPathForTest`、`downgradeToPreCostSource`、`assertCostSource`、`sentinelBucketOffset`、`exactSnapshotModel` | 名字已占用(store 测试包) |
| `internal/usage/store/cost_source_probe_test.go` | `func costSourceProbeUnderLiveData(path string) bool`(按整段、不区分大小写认 `.vibeone`) | Batch 5 Task 5.8 的副本守护照同一规则写:macOS 默认的 APFS 上 `.VibeOne` 就是 live 目录,`EvalSymlinks` 不会把大小写规范化 |

### Batch 4 新增、后续批次依赖的锚点(Batch 4 已合入,实现后续批次时逐字保留)

下表是 Batch 4 实际合入的代码(feat/pricing-b4,到 b5888b2 为止,含合并前补的 19984a5、21d5dc9)里、Batch 5 按原文 grep、从源码读取或直接调用的名字。2026-10-09 已在 b5888b2 的 `git archive` 副本里按 Batch 5 Task 5.1–5.8 的原文逐字落地核对过(见 Batch 5 开头的「核实情况」)。改动下表任何一行,先改 Batch 5 里依赖它的测试与文案。

| 文件 | 当前原文 | 谁依赖、怎么用 |
|---|---|---|
| `internal/usage/pricing.go` | `PricingSettingsView` 的 `` CommunityTable  CommunityTableStatus  `json:"communityTable"` ``、`` CommunityModels []CommunityModelUsage `json:"communityModels"` ``、`` PriceMismatches []PriceMismatch       `json:"priceMismatches"` ``;`CommunityTableStatus{SHA256, FetchedAt *time.Time, Entries, AutoUpdate}`(`` `json:"fetchedAt,omitempty"` ``,只用内置副本时缺省);`CommunityModelUsage{Provider, Model, Count}`;`PriceMismatch{Provider, Model, CatalogRates, CommunityRates PriceRates}`;`CommunityPriceUpdateResult{CheckedAt, Updated, Version(omitempty), Entries}`;`UnknownModel` 的 `` Count    int64  `json:"count"` ``(不带 omitempty)与 `` Reason   string `json:"reason,omitempty"` `` | Batch 5 Task 5.1 Step 1 第 4、5 条 grep 与生成绑定的守护测试;Task 5.4–5.6 的前端按这些 JSON 名读取。不改 JSON 名,`count` 不加 omitempty(Wails 对带 omitempty 的字段不设默认值) |
| `internal/usage/types.go`、`settings_update.go` | `` CommunityPriceAutoUpdate bool                `json:"communityPriceAutoUpdate"` ``(`Settings`);`SettingsUpdate` 的 `*bool` 同名字段,`strictJSONObject(...)` 的白名单含 `"communityPriceAutoUpdate"` | Task 5.1 第 3 条 grep;Task 5.5 写回载荷总是带这个字段(缺省按 true),严格解码拒掉白名单外的字段会让整个请求失败 |
| `internal/usage/pricing/settings_community.go` | `UnknownReasonNoPublicPrice = "no_public_price"`、`UnknownReasonOther = "other"` | Task 5.4 测试用 `` \b<名字>\s*=\s*"([^"]+)" `` 从非测试 Go 源码取值:保持「名字 = 字符串字面量」的写法,不改成 `iota` 或拼接 |
| `internal/usage/pricing/community_refresh.go` | `communityRefreshInterval = 24 * time.Hour`、`communityRetryInterval = time.Hour` | Task 5.4 测试按 `communityRefreshInterval\s*=\s*24 \* time\.Hour` 匹配;`frontend/tests/netProxy.test.mjs`(Batch 4)另按 `communityRetryInterval\s*=\s*time\.Hour` 匹配 |
| `internal/usage/pricing/community_fetch.go` | `communityUserAgent = "Go-http-client/1.1"`;`NewCommunityFetcher` 里对 `netproxy.NewHTTPClient(` 的调用;`func NewCommunityFetcher(config CommunityFetcherConfig) (*CommunityFetcher, error)`(零值配置即生产默认:写死地址、netproxy 客户端) | Task 5.4 测试从 `internal/usage/pricing` 的非测试源码匹配这三处;Task 5.8 探针用 `pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})` |
| `internal/usage/pricing/community_fetcher_current.go`、`update.go`、`community_runtime.go` | `CommunityStatus{Version, SHA256, Entries, FetchedAt, Bundled}`;`UpdateConfig` 的 `Community *CommunityFetcher`;`func (updater *Updater) CommunityStatus(ctx context.Context) (CommunityStatus, error)` | Task 5.8 探针:全新临时 HOME 下 `status.Bundled` 必须为真(用随应用附带的副本),日志打印 `Version` / `Entries` |
| `internal/app/usage_pricing_maintenance.go` | `startupRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}`、`catalogRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}`、`const pricingCheckInterval = time.Hour` | Task 5.1 第 11 条 grep 要求 `internal/app` 非测试代码里 `RepriceScope{Corrections: true, Community: true}` 至少两处;`netProxy.test.mjs` 匹配 `pricingCheckInterval`。`repriceHook` 已不存在 |
| `internal/usage/service/community.go` | `ErrCommunityPricesUnreachable = errors.New("无法连接社区价格表")`、`ErrCommunityPricesRejected    = errors.New("社区价格表未通过校验，已保留上次的副本")`、`ErrCommunityPricesBusy        = errors.New("社区价格表正在更新")`;`service.go` 的 `publicError` 经 `communityPricePublicError` 原样放行这三句 | Task 5.1 第 10 条 grep 与 `usageSettingsSection.test.mjs` 只在 `internal/usage/**` 的非测试 Go 文件里找带引号的这三句:哨兵留在 `internal/usage` 之下,文案逐字不改 |
| `internal/bridge/usage_community.go` | `func (service *UsageService) UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error) {` | Task 5.1 第 6 条 grep 按整行签名匹配;Step 2 生成绑定后 `usageservice.js` 导出同名函数 |
| `frontend/src/services/usageApi.js` | `updateCommunityPrices: () => invoke("UpdateUsageCommunityPrices"),` | Task 5.1 第 7 条 grep;Task 5.5 的 store 调用 `api.updateCommunityPrices()` |
| `frontend/tests/usageApi.test.mjs`、`usageBinding.test.mjs` | 各含一处 `"UpdateUsageCommunityPrices"`;`usageApi.test.mjs` 第 49 行标题「UsageService 的 19 个方法…」;`usageBinding.test.mjs` 第 5-27 行方法清单、第 29 行标题「…只暴露 21 个服务方法」 | Task 5.1 第 8 条 grep;Task 5.1 只在 `usageBinding.test.mjs` 末尾追加,不动方法清单 |
| `frontend/tests/netProxy.test.mjs` | `const COMMUNITY_FETCH_FREQUENCY = "每天最多一次，失败后每小时最多重试一次";`(第 159 行) | Task 5.4 测试按 `` /const COMMUNITY_FETCH_FREQUENCY = "([^"]+)";/ `` 读取这句,要求设置页说明原样包含:保持单行、双引号写法 |
| `frontend/src/i18n/generated/catalog.json` | Batch 4 新增的联网清单与代理说明文案里,没有一条与 Task 5.7 译文表的 36 个源串相同;「已定价 {0} / {1} 次调用」与旧的价格表说明仍在 | Task 5.7 的 `diff.mjs` 按「新增恰好 36 条、移除恰好这两条」判定(已在副本里实跑:`added 36, removed 2`)。在 Batch 5 之前新增文案时,不要复用这 36 个源串 |

### 共用:变异检验脚本(Task 1.1 之前建一次)

- [ ] 创建 `/tmp/vibeone-mutate.sh`(仓库外的临时脚本,不提交):

```bash
#!/usr/bin/env bash
# 用法: /tmp/vibeone-mutate.sh <相对仓库根的源文件> '<sed 表达式>' <包路径> '<-run 正则>'
# 退出码 0 = 变异被杀死(测试断言失败);1 = 变异存活;2 = sed 没改到任何内容;3 = 变异后编译失败(变异写错了,不算杀死)。
set -uo pipefail
root=$(git rev-parse --show-toplevel)
src="$root/$1"
work=$(mktemp -d)
sed "$2" "$src" > "$work/mutant.go"
if cmp -s "$src" "$work/mutant.go"; then echo "变异没有改动任何内容: $2" >&2; exit 2; fi
printf '{"Replace":{"%s":"%s"}}\n' "$src" "$work/mutant.go" > "$work/overlay.json"
cd "$root"
if go test -overlay "$work/overlay.json" -count=1 -run "$4" "$3" > "$work/out.txt" 2>&1; then
  echo "变异存活: 测试没有变红: $2" >&2; exit 1
fi
if ! grep -q -- '--- FAIL' "$work/out.txt"; then
  echo "变异后编译失败,不算杀死: $2" >&2; grep -v 'ld: warning' "$work/out.txt" | head -5 >&2; exit 3
fi
echo "变异被杀死(测试按预期变红): $2"
```

- [ ] `chmod +x /tmp/vibeone-mutate.sh`

---

### Task 1.1: 查价前归一化模型名前缀

**Files**
- Create: `internal/usage/pricing/model_id.go`
- Create: `internal/usage/pricing/model_id_test.go`
- Modify: `internal/usage/pricing/catalog.go:123-126`(`matchesLookupRoute`)
- Modify: `internal/usage/pricing/alias.go:111`(`ResolveModel` 的别名查找)

**Interfaces**
- Produces: `func NormalizeModelID(model string) string`;`func (catalog Catalog) KnowsModel(provider, model string) bool`
- Produces(包内,唯一声明处):`func aliasTarget(aliases map[string]string, model string) (string, bool)`,放在 `alias.go`。Batch 2 重写 `ResolveModel` 时直接调用它,不另行声明
- Consumes: `matchesModel(entry Entry, model string) bool`(catalog.go,已有)

- [ ] **Step 1:写失败测试** `internal/usage/pricing/model_id_test.go`

```go
package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestNormalizeModelIDStripsOneKnownRoutePrefix(t *testing.T) {
	cases := map[string]string{
		"chatgpt/gpt-5.6-sol":        "gpt-5.6-sol",
		" openai/gpt-5.6-sol ":       "gpt-5.6-sol",
		"anthropic/claude-opus-4-8":  "claude-opus-4-8",
		"openai/chatgpt/gpt-5.6-sol": "chatgpt/gpt-5.6-sol",
		"ChatGPT/gpt-5.6-sol":        "ChatGPT/gpt-5.6-sol",
		"azure/gpt-5.6-sol":          "azure/gpt-5.6-sol",
		"gpt-5.6-sol":                "gpt-5.6-sol",
		"":                           "",
	}
	for input, want := range cases {
		if got := pricing.NormalizeModelID(input); got != want {
			t.Fatalf("NormalizeModelID(%q) = %q, want %q", input, got, want)
		}
	}
}

// Codex 有时把模型记成 chatgpt/gpt-5.6-sol(真机 43 次 model_unpriced);库里原名不变,只有查找键去前缀。
func TestLookupNormalizesRoutePrefixes(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", At: catalogDate,
		Usage: known(1_000, 0, 0, 0, 0, 0, 0),
	})
	if !result.Coverage || result.CanonicalModel != "gpt-5.6-sol" {
		t.Fatalf("prefixed model was not priced: %#v", result)
	}
}

func TestResolveModelMatchesAliasWithRoutePrefix(t *testing.T) {
	catalog := loadCatalog(t)
	resolve := func(aliases map[string]string) string {
		entry, found := pricing.ResolveModel(catalog, pricing.ResolveInput{
			Provider: "openai", BillingSurface: "api", Model: "chatgpt/my-sol", At: catalogDate, Aliases: aliases,
		})
		if !found {
			t.Fatalf("alias for prefixed model not resolved with %v", aliases)
		}
		return entry.CanonicalModel
	}
	if got := resolve(map[string]string{"my-sol": "gpt-5.6-sol"}); got != "gpt-5.6-sol" {
		t.Fatalf("normalized alias key resolved to %q", got)
	}
	// 用户照库里看到的带前缀原名配的别名优先。
	exact := map[string]string{"chatgpt/my-sol": "gpt-5.6-terra", "my-sol": "gpt-5.6-sol"}
	if got := resolve(exact); got != "gpt-5.6-terra" {
		t.Fatalf("exact alias key resolved to %q", got)
	}
}

func TestUnknownQueueDropsPrefixedOfficialModels(t *testing.T) {
	view, err := pricing.BuildPricingSettingsView(loadCatalog(t), pricing.SettingsProjectionInput{
		At: catalogDate, UnknownModels: []pricing.UnknownModel{
			{Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", Count: 43},
		},
	})
	if err != nil || len(view.UnknownQueue) != 0 {
		t.Fatalf("prefixed official model stayed unknown: %#v, %v", view.UnknownQueue, err)
	}
}

// KnowsModel 只看 provider 与模型名(含别名、归一化),不看时间与计费路由:
// 社区价兜底要的是「精选表收没收过这个模型」,而不是「此刻有没有价」。
func TestKnowsModelIgnoresTimeButNotProvider(t *testing.T) {
	catalog := loadCatalog(t)
	checks := []struct {
		provider, model string
		want            bool
	}{
		{"openai", "gpt-5.6-sol", true},
		{"openai", "chatgpt/gpt-5.6-sol", true},
		{"openai", "gpt-5.6-sol-2026-08-05", true},
		{"anthropic", "gpt-5.6-sol", false},
		{"openai", "gpt-5.3-codex-spark", false},
	}
	for _, check := range checks {
		if got := catalog.KnowsModel(check.provider, check.model); got != check.want {
			t.Fatalf("KnowsModel(%s, %s) = %v, want %v", check.provider, check.model, got, check.want)
		}
	}
	future := pricing.Catalog{Version: "synthetic", Entries: []pricing.Entry{entryWithEffectiveTo(t)}}
	if !future.KnowsModel("anthropic", "claude-opus-5") {
		t.Fatal("bounded entry must still count as known")
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/pricing/ -count=1 -run 'TestNormalizeModelID|TestLookupNormalizesRoutePrefixes|TestResolveModelMatchesAliasWithRoutePrefix|TestUnknownQueueDropsPrefixedOfficialModels|TestKnowsModel'`

预期:编译失败,报 `undefined: pricing.NormalizeModelID` 与 `catalog.KnowsModel undefined`。

- [ ] **Step 3:最小实现** `internal/usage/pricing/model_id.go`

```go
package pricing

import "strings"

// modelIDRoutePrefixes 是客户端或上游在模型名前加的路由前缀(如 Codex 记下的 chatgpt/gpt-5.6-sol)。
// 只影响查价的查找键,库里存的原始模型名不变。区分大小写,只去掉一层。
var modelIDRoutePrefixes = []string{"chatgpt/", "openai/", "anthropic/"}

// NormalizeModelID 返回查价用的模型名:去掉首尾空白与一层已知路由前缀。
// 精选表、用户别名与社区价三路查找共用这一个函数,同一次调用在各处落到同一个键上。
func NormalizeModelID(model string) string {
	trimmed := strings.TrimSpace(model)
	for _, prefix := range modelIDRoutePrefixes {
		if rest, found := strings.CutPrefix(trimmed, prefix); found {
			return strings.TrimSpace(rest)
		}
	}
	return trimmed
}

// KnowsModel 判断精选表在任何路由、任何时段是否收录过该模型名(含别名,按归一化比较)。
// 社区价兜底只在这里为 false 时才启用:精选表认识但调用时刻落在价格空档,不能拿别处的价来填。
func (catalog Catalog) KnowsModel(provider, model string) bool {
	normalized := NormalizeModelID(model)
	for _, entry := range catalog.Entries {
		if entry.Provider == provider && matchesModel(entry, normalized) {
			return true
		}
	}
	return false
}
```

修改 `internal/usage/pricing/catalog.go:123-126`:

```go
func matchesLookupRoute(entry Entry, input LookupInput) bool {
	return entry.Provider == input.Provider && entry.BillingSurface == input.BillingSurface &&
		matchesRoute(entry, input.Region, input.Tier) && matchesModel(entry, NormalizeModelID(input.Model))
}
```

修改 `internal/usage/pricing/alias.go:111`(`ResolveModel` 里第二处 `found :=` 赋值):把 `target, found := input.Aliases[input.Model]` 换成 `target, found := aliasTarget(input.Aliases, input.Model)`。然后在 `ResolveModel` 之后追加:

```go
// aliasTarget 先按原名查用户别名,再按归一化后的模型名查:用户可能照库里看到的
// 带前缀原名配别名,也可能只配了去前缀的名字。
func aliasTarget(aliases map[string]string, model string) (string, bool) {
	if target, found := aliases[model]; found {
		return target, true
	}
	target, found := aliases[NormalizeModelID(model)]
	return target, found
}
```

- [ ] **Step 4:运行,确认通过**

`go test ./internal/usage/pricing/ -count=1`,预期 `ok`。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/catalog.go 's/matchesModel(entry, NormalizeModelID(input.Model))/matchesModel(entry, input.Model)/' ./internal/usage/pricing/ 'TestLookupNormalizesRoutePrefixes|TestUnknownQueueDropsPrefixedOfficialModels'
/tmp/vibeone-mutate.sh internal/usage/pricing/alias.go 's/aliases\[NormalizeModelID(model)\]/aliases[model]/' ./internal/usage/pricing/ 'TestResolveModelMatchesAliasWithRoutePrefix'
```

两条都应输出「变异被杀死」。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/model_id.go internal/usage/pricing/model_id_test.go internal/usage/pricing/catalog.go internal/usage/pricing/alias.go
git commit -m "feat(pricing): 查价前去掉 chatgpt/、openai/、anthropic/ 前缀"
```

---

### Task 1.2: 判定冻结快照的精选条目是否仍原样适用

**Files**
- Create: `internal/usage/pricing/snapshot_applies.go`
- Create: `internal/usage/pricing/snapshot_applies_test.go`

**Interfaces**
- Produces: `func SnapshotEntryStillApplies(catalog Catalog, snapshotEntry Entry) bool`
- Consumes: `matchesRoute`、`ratePointers`、`parseNanoRate`、`parseNanoToolRate`、`parseMultiplier`(包内已有)

- [ ] **Step 1:写失败测试** `internal/usage/pricing/snapshot_applies_test.go`

```go
package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

var (
	appliesLaunch = time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	appliesPromo  = time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
)

func appliesFixture(from time.Time, to *time.Time, input, output string) pricing.Entry {
	read, write := "0.5", "6.25"
	return pricing.Entry{
		Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt-5.6-sol", Family: "gpt-5.6", EffectiveFrom: from, EffectiveTo: to,
		Currency: "USD", Unit: "USD/MTok", ToolUnit: "USD/call",
		Rates: pricing.Rates{Input: &input, CacheRead: &read, CacheWrite: &write, Output: &output},
		LongContext: &pricing.LongContextRule{Scope: "request", ThresholdTokens: 272_000,
			InputMultiplier: "2", OutputMultiplier: "1.5", Status: "active"},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt-5.6-sol",
	}
}

func appliesUntil(value time.Time) *time.Time {
	return &value
}

func TestSnapshotEntryStillAppliesOnlyWhenRatesAndIntervalSurvive(t *testing.T) {
	stale := appliesFixture(appliesLaunch, nil, "5", "30")
	rewritten := appliesFixture(appliesLaunch, nil, "5.000", "30.0")
	defaultRoute := appliesFixture(appliesLaunch, nil, "5", "30")
	defaultRoute.Region, defaultRoute.Tier = "", ""
	longContext := appliesFixture(appliesLaunch, nil, "5", "30")
	longContext.LongContext.OutputMultiplier = "2"
	otherProvider := appliesFixture(appliesLaunch, nil, "5", "30")
	otherProvider.Provider = "anthropic"
	cases := []struct {
		name     string
		entries  []pricing.Entry
		snapshot pricing.Entry
		want     bool
	}{
		{"同一条目", []pricing.Entry{stale}, stale, true},
		{"费率写法不同但数值相同", []pricing.Entry{rewritten}, stale, true},
		{"缺省区域层级与 global/default 等价", []pricing.Entry{defaultRoute}, stale, true},
		{"新版起点更早仍覆盖", []pricing.Entry{appliesFixture(appliesLaunch.AddDate(0, -1, 0), nil, "5", "30")}, stale, true},
		{"有终点的快照被开放条目覆盖", []pricing.Entry{stale}, appliesFixture(appliesLaunch, appliesUntil(appliesPromo), "5", "30"), true},
		{"同一时段费率被修正", []pricing.Entry{appliesFixture(appliesLaunch, nil, "4", "20")}, stale, false},
		{"区间被拆成原价与促销两段", []pricing.Entry{
			appliesFixture(appliesLaunch, appliesUntil(appliesPromo), "5", "30"),
			appliesFixture(appliesPromo, nil, "4", "20"),
		}, stale, false},
		{"长上下文倍率被修正", []pricing.Entry{longContext}, stale, false},
		{"模型从表里删掉", nil, stale, false},
		{"provider 不同", []pricing.Entry{otherProvider}, stale, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := pricing.Catalog{Version: "2026-10-09", Entries: test.entries}
			if got := pricing.SnapshotEntryStillApplies(catalog, test.snapshot); got != test.want {
				t.Fatalf("SnapshotEntryStillApplies = %v, want %v", got, test.want)
			}
		})
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/pricing/ -count=1 -run TestSnapshotEntryStillApplies`

预期:编译失败,报 `undefined: pricing.SnapshotEntryStillApplies`。

- [ ] **Step 3:最小实现** `internal/usage/pricing/snapshot_applies.go`

```go
package pricing

// SnapshotEntryStillApplies 判断冻结在快照里的精选条目,在当前精选表里是否仍原样适用。
// 要求:有一条条目与它计费路由、规范模型名相同,费率与长上下文规则数值相同,
// 并且生效区间覆盖快照条目的整个区间。
// 不适用,说明当前表对那段时间做了价格修正(或改了生效区间),引用它的已定价调用需要重算。
func SnapshotEntryStillApplies(catalog Catalog, snapshotEntry Entry) bool {
	for _, entry := range catalog.Entries {
		if sameBillingRoute(entry, snapshotEntry) && sameRates(entry.Rates, snapshotEntry.Rates) &&
			sameLongContext(entry.LongContext, snapshotEntry.LongContext) && coversInterval(entry, snapshotEntry) {
			return true
		}
	}
	return false
}

func sameBillingRoute(entry, snapshot Entry) bool {
	return entry.Provider == snapshot.Provider && entry.BillingSurface == snapshot.BillingSurface &&
		matchesRoute(entry, snapshot.Region, snapshot.Tier) && entry.CanonicalModel == snapshot.CanonicalModel
}

// coversInterval:快照条目的 [EffectiveFrom, EffectiveTo) 整段落在 entry 的生效区间内。
func coversInterval(entry, snapshot Entry) bool {
	if snapshot.EffectiveFrom.Before(entry.EffectiveFrom) {
		return false
	}
	if entry.EffectiveTo == nil {
		return true
	}
	return snapshot.EffectiveTo != nil && !snapshot.EffectiveTo.After(*entry.EffectiveTo)
}

// sameRates 按 nano-USD 数值比较,"5" 与 "5.0" 视为同价。解析不了的一律视为不同:
// 拿不准就重算,而重算结果算不出价时保留原价。
func sameRates(left, right Rates) bool {
	leftTokens, rightTokens := ratePointers(left), ratePointers(right)
	for index := range leftTokens {
		if !sameRate(leftTokens[index], rightTokens[index], parseNanoRate) {
			return false
		}
	}
	return sameRate(left.Tool, right.Tool, parseNanoToolRate)
}

func sameRate(left, right *string, parse func(string) (int64, error)) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	leftValue, leftErr := parse(*left)
	rightValue, rightErr := parse(*right)
	return leftErr == nil && rightErr == nil && leftValue == rightValue
}

func sameLongContext(left, right *LongContextRule) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Scope == right.Scope && left.ThresholdTokens == right.ThresholdTokens &&
		left.Status == right.Status && sameMultiplier(left.InputMultiplier, right.InputMultiplier) &&
		sameMultiplier(left.OutputMultiplier, right.OutputMultiplier)
}

func sameMultiplier(left, right string) bool {
	leftValue, leftErr := parseMultiplier(left)
	rightValue, rightErr := parseMultiplier(right)
	return leftErr == nil && rightErr == nil && leftValue.Cmp(rightValue) == 0
}
```

- [ ] **Step 4:运行,确认通过**

`go test ./internal/usage/pricing/ -count=1 -run TestSnapshotEntryStillApplies`,预期 `ok`。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/snapshot_applies.go 's/return snapshot.EffectiveTo != nil && !snapshot.EffectiveTo.After(\*entry.EffectiveTo)/return true/' ./internal/usage/pricing/ TestSnapshotEntryStillApplies
/tmp/vibeone-mutate.sh internal/usage/pricing/snapshot_applies.go 's/leftValue == rightValue/leftValue >= 0 \&\& rightValue >= 0/' ./internal/usage/pricing/ TestSnapshotEntryStillApplies
```

两条都应被杀死。第二条让「两个费率都能解析」就算同价(变异保留了全部局部变量,避免变成编译失败)。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/snapshot_applies.go internal/usage/pricing/snapshot_applies_test.go
git commit -m "feat(pricing): 判定冻结快照的精选条目是否仍原样适用"
```

---

### Task 1.3: 精选表升级到 2026-10-09

**Files**
- Rename: `internal/usage/pricing/catalog/2026-08-17.json` 改名为 `internal/usage/pricing/catalog/2026-10-09.json`(发布工作流 `release-usage-catalog.yml:45-54` 要求目录里只有一个 json)
- Modify: `internal/usage/pricing/catalog.go:9`(`go:embed`)
- Modify: `internal/usage/pricing/catalog_test.go:149`、`internal/usage/pricing/update_test.go:62`(版本钉子)
- Create: `internal/usage/pricing/catalog_late_models_test.go`

**Interfaces**
- Consumes: `loadCatalog`、`assertRequiredRates`、`assertOfficialProvenance`、`mustRate`、`known`、`assertExactCost`、`costExpectation`(pricing_test 包已有);`Catalog.KnowsModel`(Task 1.1)

- [ ] **Step 0:核实每个新条目的上线日(effectiveFrom)与 gpt-5.6-sol 促销起始日**

对下表 8 行逐行做,结果记成「模型 / 日期 / 出处 URL」三列,Step 5 的提交说明要用:

| 模型 | 候选日期 | 先查的一手出处 |
|---|---|---|
| claude-fable-5-1 | 2026-09-01 | `https://www.anthropic.com/news` |
| claude-opus-5-5 | 2026-09-22 | `https://www.anthropic.com/news` |
| claude-sonnet-5-5 | 2026-09-28 | `https://www.anthropic.com/news` |
| claude-haiku-5-5 | 2026-10-07 | `https://www.anthropic.com/news` |
| gpt-6-astra | 2026-09-03 | `https://developers.openai.com/api/docs/changelog` |
| gpt-6-sol | 2026-09-22 | `https://developers.openai.com/api/docs/changelog` |
| gpt-6.1-sol | 2026-09-29 | `https://developers.openai.com/api/docs/changelog` |
| gpt-5.6-sol 促销 | 2026-08-21 | `https://developers.openai.com/api/docs/changelog` |

1. **首选官方公告日**:用 WebFetch 打开上表「一手出处」。Anthropic 在新闻列表里找到该模型的发布文章,再打开文章本身,取文章标注的发布日期;OpenAI 在 changelog 里找到宣布该模型可用(或宣布 Sol 降价)的条目,取条目日期。也可以用 `https://openai.com/news/` 上的发布文章,取文章日期。
2. **没有公告时,取官方定价页首次列出它的日期**:用 WebFetch 打开 Wayback Machine 的 CDX 接口,列出定价页在 2026-08-01 到 2026-10-09 之间内容不同的快照:
   - Anthropic:`https://web.archive.org/cdx/search/cdx?url=platform.claude.com/docs/en/about-claude/pricing&from=20260801&to=20261009&output=json&filter=statuscode:200&collapse=digest`
   - OpenAI:`https://web.archive.org/cdx/search/cdx?url=developers.openai.com/api/docs/models/<模型名>&from=20260801&to=20261009&output=json&filter=statuscode:200&collapse=digest`
   按时间戳从早到晚逐个打开 `https://web.archive.org/web/<时间戳>/<原 URL>`,第一个列出该模型(或列出 Sol 促销价)的快照,取它时间戳的 UTC 日期。出处记这个快照 URL。
3. **不接受的依据**:用户用量数据里最早出现该模型的日期(那是「我们最早看到」,不是「官方上线」);第三方报道;弃用页「Not sooner than」减一年。这些只能用来交叉核对,不能当出处。
4. **核实结果与候选日期不同时**:同时改两处,一是 Step 3 JSON 里该条目的 `effectiveFrom`(gpt-5.6-sol 促销则同时改原价段的 `effectiveTo` 与促销段的 `effectiveFrom`),二是 Step 1 测试 `TestEmbeddedCatalogPinsLateModelLaunchDates`(促销则是 `TestGPT56SolPromotionStartsOnAugust21` 的 `promo`,连同函数名里的日期)对应那一行。日期一律取 UTC 零点。
5. **两条途径都查不到**:停下来,把查过的 URL 列给用户,请用户决定日期。不要自行估计。

- [ ] **Step 1:写失败测试**

先把 `catalog_test.go:149` 的 `"2026-08-17"` 改成 `"2026-10-09"`,`update_test.go:62` 的 `result.CatalogVersion != "2026-08-17"` 改成 `result.CatalogVersion != "2026-10-09"`。然后创建 `internal/usage/pricing/catalog_late_models_test.go`:

```go
package pricing_test

import (
	"math"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

// lateCatalogDate 是 2026-10-09 版精选表核对官方页的日期,新条目此时都已生效。
var lateCatalogDate = time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)

// rateRatioTolerance 只容浮点误差;费率写错一位小数会差出数量级。
const rateRatioTolerance = 1e-9

type lateModelRates struct {
	provider, model                              string
	input, read, write, write5m, write1h, output string
}

// 2026-10-09 补入与修正的条目逐项钉住官方价:Anthropic 取 platform.claude.com 的 pricing 页,
// OpenAI 取 developers.openai.com 的模型页(均为 2026-10-09 核对)。
// gpt-5.3-codex-spark、codex-auto-review 没有公开 API 价,刻意不收。
func TestEmbeddedCatalogPinsLateModelOfficialRates(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []lateModelRates{
		{"anthropic", "claude-opus-5-5", "4", "0.2", "", "5", "8", "20"},
		{"anthropic", "claude-sonnet-5-5", "2", "0.1", "", "2.5", "4", "10"},
		{"anthropic", "claude-fable-5-1", "10", "0.25", "", "12.5", "20", "50"},
		{"anthropic", "claude-haiku-5-5", "0.1", "0.01", "", "0.125", "0.2", "0.5"},
		{"openai", "gpt-6-sol", "2", "0.2", "2.5", "", "", "10"},
		{"openai", "gpt-6.1-sol", "2", "0.1", "2.5", "", "", "10"},
		{"openai", "gpt-6-astra", "10", "1", "12.5", "", "", "50"},
		// 促销价,官方写明「至少持续到 2026-11-21」;到期后按官方新价另开一段。
		{"openai", "gpt-5.6-sol", "4", "0.4", "5", "", "", "20"},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		assertRequiredRates(t, want.model, entry,
			[]string{want.input, want.read, want.write, want.write5m, want.write1h, want.output})
		assertOfficialProvenance(t, want.provider, want.model, entry)
	}
	for _, model := range []string{"gpt-5.3-codex-spark", "codex-auto-review"} {
		if catalog.KnowsModel("openai", model) {
			t.Fatalf("%s 没有公开 API 价,不应进精选表", model)
		}
	}
}

// 上线日取官方公告日;没有公告时取官方定价页首次列出该模型的日期(Wayback Machine 快照)。
// 每个日期的出处 URL 记在引入它的提交说明里。早于上线日的调用走 extrapolated_earliest。
func TestEmbeddedCatalogPinsLateModelLaunchDates(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		from            time.Time
	}{
		{"anthropic", "claude-fable-5-1", lateDay(time.September, 1)},
		{"anthropic", "claude-opus-5-5", lateDay(time.September, 22)},
		{"anthropic", "claude-sonnet-5-5", lateDay(time.September, 28)},
		{"anthropic", "claude-haiku-5-5", lateDay(time.October, 7)},
		{"openai", "gpt-6-astra", lateDay(time.September, 3)},
		{"openai", "gpt-6-sol", lateDay(time.September, 22)},
		{"openai", "gpt-6.1-sol", lateDay(time.September, 29)},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		if !entry.EffectiveFrom.Equal(want.from) || entry.EffectiveTo != nil {
			t.Fatalf("%s effective = %s..%v, want %s..", want.model, entry.EffectiveFrom, entry.EffectiveTo, want.from)
		}
	}
}

func TestEmbeddedCatalogPinsLateModelLongContextRules(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		threshold       int64
		input, output   string
	}{
		// Haiku 5.5 按单次请求的提示长度分档,>100k 全部 ×5;4.6 之后的其余 Anthropic 模型全窗口同价。
		{"anthropic", "claude-haiku-5-5", 100_000, "5", "5"},
		{"openai", "gpt-6-sol", 272_000, "2", "1.5"},
		{"openai", "gpt-6.1-sol", 272_000, "2", "1.5"},
		{"openai", "gpt-6-astra", 272_000, "2", "1.5"},
		{"openai", "gpt-5.6-sol", 272_000, "2", "1.5"},
	} {
		rule := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate).LongContext
		if rule == nil || rule.Scope != "request" || rule.ThresholdTokens != want.threshold ||
			rule.InputMultiplier != want.input || rule.OutputMultiplier != want.output || rule.Status != "active" {
			t.Fatalf("%s long context = %#v", want.model, rule)
		}
	}
	for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-fable-5-1"} {
		if rule := lateLookup(t, catalog, "anthropic", model, lateCatalogDate).LongContext; rule != nil {
			t.Fatalf("%s must price the full window flat, got %#v", model, rule)
		}
	}
}

// 缓存倍率逐模型钉住官方脚注:Opus/Sonnet 5.5 缓存读 0.05×,Fable 5.1 0.025×,GPT-6.1 Sol 0.05×,其余 0.1×;
// Anthropic 5m/1h 写入为 1.25×/2×,OpenAI 缓存写为 1.25×。
func TestLateModelCacheMultipliersMatchOfficialFootnotes(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		read            float64
	}{
		{"anthropic", "claude-opus-5-5", 0.05}, {"anthropic", "claude-sonnet-5-5", 0.05},
		{"anthropic", "claude-fable-5-1", 0.025}, {"anthropic", "claude-haiku-5-5", 0.1},
		{"openai", "gpt-6-sol", 0.1}, {"openai", "gpt-6.1-sol", 0.05},
		{"openai", "gpt-6-astra", 0.1}, {"openai", "gpt-5.6-sol", 0.1},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		input := mustRate(t, want.model, entry.Rates.Input)
		assertRateRatio(t, want.model+" cacheRead", mustRate(t, want.model, entry.Rates.CacheRead)/input, want.read)
		if want.provider == "openai" {
			assertRateRatio(t, want.model+" cacheWrite", mustRate(t, want.model, entry.Rates.CacheWrite)/input, 1.25)
			continue
		}
		assertRateRatio(t, want.model+" cacheWrite5m", mustRate(t, want.model, entry.Rates.CacheWrite5m)/input, 1.25)
		assertRateRatio(t, want.model+" cacheWrite1h", mustRate(t, want.model, entry.Rates.CacheWrite1h)/input, 2)
	}
}

// GPT-5.6 Sol 促销价自 2026-08-21 起(OpenAI API changelog 的 Aug 21 条目),此前是 $5/$30 原价。
// 拆成两段而不是改写原条目:08-05 到 08-21 之间的调用当时确实按原价计费。
func TestGPT56SolPromotionStartsOnAugust21(t *testing.T) {
	catalog := loadCatalog(t)
	promo := lateDay(time.August, 21)
	list := lateLookup(t, catalog, "openai", "gpt-5.6-sol", promo.Add(-time.Nanosecond))
	assertRequiredRates(t, "gpt-5.6-sol list", list, []string{"5", "0.5", "6.25", "", "", "30"})
	sale := lateLookup(t, catalog, "openai", "gpt-5.6-sol-2026-08-05", promo)
	assertRequiredRates(t, "gpt-5.6-sol promo", sale, []string{"4", "0.4", "5", "", "", "20"})
	if list.EffectiveTo == nil || !list.EffectiveTo.Equal(promo) || !sale.EffectiveFrom.Equal(promo) {
		t.Fatalf("promotion boundary = %v / %s", list.EffectiveTo, sale.EffectiveFrom)
	}
}

// Haiku 5.5 的 100k 档按整次请求计:恰好 100,000 仍是低档,多一个 token 就全部 ×5。
func TestHaiku55PricesWholeRequestAboveHundredThousandPromptTokens(t *testing.T) {
	catalog := loadCatalog(t)
	tokens := known(1_000, 1_000, 0, 1_000, 1_000, 1_000, 0)
	for _, test := range []struct {
		prompt int64
		rule   string
		cost   costExpectation
	}{
		// 1000×(0.1+0.01+0.125+0.2+0.5) = 935 µUSD;高档 ×5 = 4,675 µUSD。
		{100_000, "base", costExpectation{microUSD: 935, nanoUSD: 935_000}},
		{100_001, "request_input_gt_100000", costExpectation{microUSD: 4_675, nanoUSD: 4_675_000}},
	} {
		prompt := test.prompt
		result := pricing.Estimate(catalog, pricing.Attempt{
			Provider: "anthropic", BillingSurface: "api", Model: "claude-haiku-5-5", At: lateCatalogDate,
			Usage: tokens, Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
		})
		assertExactCost(t, result, test.cost)
		if result.Rule != test.rule {
			t.Fatalf("prompt %d rule = %q, want %q", test.prompt, result.Rule, test.rule)
		}
	}
}

// GPT-6 系 >272K 输入:输入与缓存 ×2、输出 ×1.5,作用于整次请求。
func TestGPT61SolLongContextDoublesInputAndCacheRates(t *testing.T) {
	prompt := int64(272_001)
	result := pricing.Estimate(loadCatalog(t), pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-6.1-sol", At: lateCatalogDate,
		Usage:   known(1_000, 1_000, 1_000, 0, 0, 1_000, 0),
		Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
	})
	// 1000×2×2 + 1000×0.1×2 + 1000×2.5×2 + 1000×10×1.5 = 24,200 µUSD
	assertExactCost(t, result, costExpectation{microUSD: 24_200, nanoUSD: 24_200_000})
	if result.Rule != "request_input_gt_272000" {
		t.Fatalf("rule = %q", result.Rule)
	}
}

// 带前缀的 chatgpt/gpt-5.6-sol 归一化后按促销价计。
func TestPrefixedSolPricesAtPromotion(t *testing.T) {
	prompt := int64(1_000)
	result := pricing.Estimate(loadCatalog(t), pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", At: lateCatalogDate,
		Usage: known(1_000, 0, 0, 0, 0, 0, 0), Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
	})
	assertExactCost(t, result, costExpectation{microUSD: 4_000, nanoUSD: 4_000_000})
}

func lateLookup(t *testing.T, catalog pricing.Catalog, provider, model string, at time.Time) pricing.Entry {
	t.Helper()
	entry, ok := catalog.Lookup(pricing.LookupInput{Provider: provider, BillingSurface: "api", Model: model, At: at})
	if !ok {
		t.Fatalf("missing %s/%s at %s", provider, model, at.Format(time.DateOnly))
	}
	return entry
}

func lateDay(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC)
}

func assertRateRatio(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > rateRatioTolerance {
		t.Fatalf("%s ratio = %v, want %v", label, got, want)
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/pricing/ -count=1`

预期:FAIL。`loadCatalog` 报 `catalog version = "2026-08-17"`,`TestUpdaterVerifiesDigestsSignatureAndAtomicallyInstalls` 报 installed result 不符。

- [ ] **Step 3:改数据与 embed**

`git mv internal/usage/pricing/catalog/2026-08-17.json internal/usage/pricing/catalog/2026-10-09.json`

`catalog.go:9` 改为 `//go:embed catalog/2026-10-09.json`。

在 `catalog/2026-10-09.json` 里依次改三处:

(a) 第 2 行改为 `  "version": "2026-10-09",`

(b) 把现有的 `gpt-5.6-sol` 那一行(第 11 行,以 `{"provider":"openai","billingSurface":"api","model":"gpt-5.6-sol"` 开头;第 10 行是 `claude-haiku-4-5`,不要动)整行替换成下面两行:

```json
    {"provider":"openai","billingSurface":"api","model":"gpt-5.6-sol","aliases":["gpt-5.6-sol-2026-08-05"],"family":"gpt-5.6","effectiveFrom":"2026-08-05T00:00:00Z","effectiveTo":"2026-08-21T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"5","cacheRead":"0.5","cacheWrite5m":null,"cacheWrite1h":null,"output":"30","cacheWrite":"6.25","tool":null},"longContext":{"scope":"request","thresholdTokens":272000,"inputMultiplier":"2","outputMultiplier":"1.5","status":"active"},"sourceURL":"https://developers.openai.com/api/docs/models/gpt-5.6-sol","region":"global","tier":"default"},
    {"provider":"openai","billingSurface":"api","model":"gpt-5.6-sol","aliases":["gpt-5.6-sol-2026-08-05"],"family":"gpt-5.6","effectiveFrom":"2026-08-21T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"4","cacheRead":"0.4","cacheWrite5m":null,"cacheWrite1h":null,"output":"20","cacheWrite":"5","tool":null},"longContext":{"scope":"request","thresholdTokens":272000,"inputMultiplier":"2","outputMultiplier":"1.5","status":"active"},"sourceURL":"https://developers.openai.com/api/docs/models/gpt-5.6-sol","sourceURLs":["https://developers.openai.com/api/docs/changelog","https://developers.openai.com/api/docs/models/gpt-5.6-sol"],"region":"global","tier":"default"},
```

(c) 给最后一条 `gpt-5` 行(原文件第 25 行,做完 (b) 后是第 26 行,以 `{"provider":"openai","billingSurface":"api","model":"gpt-5","aliases":["gpt-5-2025-08-07"]` 开头)末尾补一个逗号,再在它和 `  ]` 之间插入下面 7 行(最后一行不带逗号):

```json
    {"provider":"anthropic","billingSurface":"api","model":"claude-fable-5-1","aliases":[],"family":"claude-fable-5","effectiveFrom":"2026-09-01T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"10","cacheRead":"0.25","cacheWrite5m":"12.5","cacheWrite1h":"20","output":"50","cacheWrite":null,"tool":null},"sourceURL":"https://platform.claude.com/docs/en/about-claude/pricing","sourceURLs":["https://platform.claude.com/docs/en/about-claude/pricing","https://platform.claude.com/docs/en/build-with-claude/prompt-caching"],"region":"global","tier":"default"},
    {"provider":"anthropic","billingSurface":"api","model":"claude-opus-5-5","aliases":[],"family":"claude-opus-5","effectiveFrom":"2026-09-22T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"4","cacheRead":"0.2","cacheWrite5m":"5","cacheWrite1h":"8","output":"20","cacheWrite":null,"tool":null},"sourceURL":"https://platform.claude.com/docs/en/about-claude/pricing","sourceURLs":["https://platform.claude.com/docs/en/about-claude/pricing","https://platform.claude.com/docs/en/build-with-claude/prompt-caching"],"region":"global","tier":"default"},
    {"provider":"anthropic","billingSurface":"api","model":"claude-sonnet-5-5","aliases":[],"family":"claude-sonnet-5","effectiveFrom":"2026-09-28T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"2","cacheRead":"0.1","cacheWrite5m":"2.5","cacheWrite1h":"4","output":"10","cacheWrite":null,"tool":null},"sourceURL":"https://platform.claude.com/docs/en/about-claude/pricing","sourceURLs":["https://platform.claude.com/docs/en/about-claude/pricing","https://platform.claude.com/docs/en/build-with-claude/prompt-caching"],"region":"global","tier":"default"},
    {"provider":"anthropic","billingSurface":"api","model":"claude-haiku-5-5","aliases":[],"family":"claude-haiku-5","effectiveFrom":"2026-10-07T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"0.1","cacheRead":"0.01","cacheWrite5m":"0.125","cacheWrite1h":"0.2","output":"0.5","cacheWrite":null,"tool":null},"longContext":{"scope":"request","thresholdTokens":100000,"inputMultiplier":"5","outputMultiplier":"5","status":"active"},"sourceURL":"https://platform.claude.com/docs/en/about-claude/pricing","sourceURLs":["https://platform.claude.com/docs/en/about-claude/pricing","https://platform.claude.com/docs/en/build-with-claude/prompt-caching"],"region":"global","tier":"default"},
    {"provider":"openai","billingSurface":"api","model":"gpt-6-astra","aliases":[],"family":"gpt-6","effectiveFrom":"2026-09-03T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"10","cacheRead":"1","cacheWrite5m":null,"cacheWrite1h":null,"output":"50","cacheWrite":"12.5","tool":null},"longContext":{"scope":"request","thresholdTokens":272000,"inputMultiplier":"2","outputMultiplier":"1.5","status":"active"},"sourceURL":"https://developers.openai.com/api/docs/models/gpt-6-astra","sourceURLs":["https://developers.openai.com/api/docs/changelog","https://developers.openai.com/api/docs/models/gpt-6-astra"],"region":"global","tier":"default"},
    {"provider":"openai","billingSurface":"api","model":"gpt-6-sol","aliases":[],"family":"gpt-6","effectiveFrom":"2026-09-22T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"2","cacheRead":"0.2","cacheWrite5m":null,"cacheWrite1h":null,"output":"10","cacheWrite":"2.5","tool":null},"longContext":{"scope":"request","thresholdTokens":272000,"inputMultiplier":"2","outputMultiplier":"1.5","status":"active"},"sourceURL":"https://developers.openai.com/api/docs/models/gpt-6-sol","sourceURLs":["https://developers.openai.com/api/docs/changelog","https://developers.openai.com/api/docs/models/gpt-6-sol"],"region":"global","tier":"default"},
    {"provider":"openai","billingSurface":"api","model":"gpt-6.1-sol","aliases":[],"family":"gpt-6.1","effectiveFrom":"2026-09-29T00:00:00Z","currency":"USD","unit":"USD/MTok","toolUnit":"USD/call","rates":{"input":"2","cacheRead":"0.1","cacheWrite5m":null,"cacheWrite1h":null,"output":"10","cacheWrite":"2.5","tool":null},"longContext":{"scope":"request","thresholdTokens":272000,"inputMultiplier":"2","outputMultiplier":"1.5","status":"active"},"sourceURL":"https://developers.openai.com/api/docs/models/gpt-6.1-sol","sourceURLs":["https://developers.openai.com/api/docs/changelog","https://developers.openai.com/api/docs/models/gpt-6.1-sol"],"region":"global","tier":"default"}
```

改完先确认 JSON 合法:`python3 -I -m json.tool internal/usage/pricing/catalog/2026-10-09.json > /dev/null`。

- [ ] **Step 4:运行,确认通过**

`go test ./internal/usage/pricing/ ./internal/usage/runtime/ -count=1`,预期两个包都 `ok`。

既有的 `catalogDate`(2026-08-09)用例仍落在 gpt-5.6-sol 原价段,`TestGPT56RequestThresholdPricesWholeRequest` 等金额不变。

- [ ] **Step 5:提交**

提交说明写进 `/tmp/vibeone-catalog-commit.txt`:第一行是标题,空一行,再写「上线日出处:」,其后 8 行逐个列出 Step 0 核实的结果,每行三段用空格分开:模型名(促销那行写 `gpt-5.6-sol-promo`)、`YYYY-MM-DD`、出处的完整 URL(公告文章或 Wayback 快照的地址,不是新闻列表页)。8 行必须齐全,不能有「待补」。文件骨架:

```text
feat(pricing): 精选表升级到 2026-10-09,补齐新模型并修正 gpt-5.6-sol 促销价

上线日出处:
```

然后提交:

```bash
git add internal/usage/pricing/catalog internal/usage/pricing/catalog.go internal/usage/pricing/catalog_test.go internal/usage/pricing/update_test.go internal/usage/pricing/catalog_late_models_test.go
git commit -F /tmp/vibeone-catalog-commit.txt
rm /tmp/vibeone-catalog-commit.txt
```

---

### Task 1.4: 新收录的官方模型名吞掉同名用户别名,设置页不再报错

**为什么必须在本批做**:`BuildPricingSettingsView` 遇到别名键等于官方 ID 会返回 `AliasCompatibilityError`。它的调用方 `service.applyPricing` 在 `GetSettings`、`UpdateSettings`、`persistOTel` 三条路径上都会走到。用户此前多半给 `claude-opus-5-5` 配过别名(真机 88,403 次未定价),Task 1.3 一上线,整个用量设置页、改设置、切 OTel 都会失败。

改后的规则:这类别名在投影里直接去掉,官方条目照常优先;下一次写设置时,被去掉的别名随投影一起从存储里消失。

**Files**
- Modify: `internal/usage/pricing/alias.go:83-98`(`BuildPricingSettingsView`),并新增 `withoutSupersededAliases`
- Modify: `internal/usage/pricing/alias_test.go`:替换 `TestAliasKeysCannotShadowOfficialIdentifiers`(第 47-58 行)与 `TestAliasKeysReserveFutureOfficialIdentifiers`(第 60-76 行)

**Interfaces**
- Produces(包内,唯一声明处):`func withoutSupersededAliases(catalog Catalog, at time.Time, aliases map[string]string) map[string]string`。Batch 2 的 `BuildPricingSettingsViewFromSources` 必须保留对它的调用(见开头锚点表)
- Consumes: `buildAliasCatalogIndex(catalog Catalog, at time.Time) aliasCatalogIndex`(已有);`NormalizeModelID`(Task 1.1);`lateCatalogDate`(Task 1.3 测试文件)

- [ ] **Step 1:写失败测试**

把 `alias_test.go` 里的两个旧测试整体替换为:

```go
// 别名键与官方模型名(含归一化后的带前缀写法)相同时,官方条目永远优先、别名不起作用。
// 投影里去掉它,而不是让整个设置页报错。精选表新收录某个模型后,用户此前为它配的别名就是这种情形。
func TestAliasKeysNamingOfficialIdentifiersAreDropped(t *testing.T) {
	catalog := loadCatalog(t)
	for _, alias := range []string{"claude-opus-4-8", "claude-opus-4-8-20260617", "anthropic/claude-opus-4-8"} {
		aliases := map[string]string{alias: "claude-opus-5", "my-opus": "claude-opus-4-8"}
		view, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{At: catalogDate, Aliases: aliases})
		if err != nil {
			t.Fatalf("alias %q broke the settings projection: %v", alias, err)
		}
		if len(view.Aliases) != 1 || view.Aliases[0].Alias != "my-opus" || len(aliases) != 2 {
			t.Fatalf("alias %q survived the projection or caller map mutated: %#v / %v", alias, view.Aliases, aliases)
		}
		entry, found := pricing.ResolveModel(catalog, pricing.ResolveInput{Provider: "anthropic",
			BillingSurface: "api", Model: alias, At: catalogDate, Aliases: aliases})
		if !found || entry.CanonicalModel != "claude-opus-4-8" {
			t.Fatalf("official identifier %q was shadowed: %#v", alias, entry)
		}
	}
}

func TestAliasKeysNamingFutureOfficialIdentifiersAreDropped(t *testing.T) {
	catalog := loadCatalog(t)
	future := catalog.Entries[0]
	future.CanonicalModel = "future-model"
	future.Aliases = []string{"future-model-latest"}
	future.EffectiveFrom = catalogDate.AddDate(1, 0, 0)
	future.EffectiveTo = nil
	catalog.Entries = append(catalog.Entries, future)
	for _, alias := range []string{future.CanonicalModel, future.Aliases[0]} {
		view, err := pricing.BuildPricingSettingsView(catalog, pricing.SettingsProjectionInput{
			At: catalogDate, Aliases: map[string]string{alias: "claude-opus-4-8"},
		})
		if err != nil || len(view.Aliases) != 0 {
			t.Fatalf("future official identifier %q: aliases=%#v err=%v", alias, view.Aliases, err)
		}
	}
}

// 回归:升级到 2026-10-09 版后,用户为 claude-opus-5-5 配过的别名不得让设置页报错。
func TestAliasForNewlyCatalogedModelDoesNotBreakSettings(t *testing.T) {
	view, err := pricing.BuildPricingSettingsView(loadCatalog(t), pricing.SettingsProjectionInput{
		At: lateCatalogDate, Aliases: map[string]string{"claude-opus-5-5": "claude-opus-5"},
	})
	if err != nil || len(view.Aliases) != 0 {
		t.Fatalf("superseded alias = %#v, %v", view.Aliases, err)
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/pricing/ -count=1 -run 'TestAliasKeysNaming|TestAliasForNewlyCatalogedModel'`

预期:FAIL,报 `broke the settings projection: catalog update is incompatible with aliases`。

- [ ] **Step 3:最小实现**

`alias.go` 的 `BuildPricingSettingsView` 改为:

```go
// BuildPricingSettingsView projects catalog state without changing providers.
func BuildPricingSettingsView(catalog Catalog, input SettingsProjectionInput) (PricingSettingsView, error) {
	if input.At.IsZero() {
		return PricingSettingsView{}, fmt.Errorf("pricing projection time is required")
	}
	input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)
	if err := ValidateAliasesAgainstCatalog(catalog, input.At, input.Aliases); err != nil {
		return PricingSettingsView{}, err
	}
	view := PricingSettingsView{
		CatalogVersion: catalog.Version,
		EffectiveAt:    input.At.UTC(),
		OfficialModels: currentModelOptions(catalog, input.At),
		Aliases:        sortedAliasMappings(input.Aliases),
		UnknownQueue:   unresolvedModels(catalog, input),
	}
	return view, nil
}

// withoutSupersededAliases 去掉键已是官方模型名(按查价归一化后比较)的用户别名,返回新 map。
// 查价时官方条目总是优先,这类别名不起作用;拿它去校验只会让设置页整体报错。
func withoutSupersededAliases(catalog Catalog, at time.Time, aliases map[string]string) map[string]string {
	official := buildAliasCatalogIndex(catalog, at).officialIDs
	kept := make(map[string]string, len(aliases))
	for alias, target := range aliases {
		if _, superseded := official[NormalizeModelID(alias)]; !superseded {
			kept[alias] = target
		}
	}
	return kept
}
```

`ValidateAliasesAgainstCatalog` 本身不改。精选表更新通道(`validateInstallableCatalog`)原先仍拿原始别名校验,会拒绝键已是新表官方模型名的别名,而设置页已看不到这条别名;整批审查后的修复(07e3450)让它先 `withoutSupersededAliases` 再校验,与设置页同一规则。

- [ ] **Step 4:运行,确认通过**

`go test ./internal/usage/pricing/ ./internal/usage/service/ ./internal/usage/runtime/ -count=1`,预期全部 `ok`。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/alias.go 's/input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)/_ = withoutSupersededAliases/' ./internal/usage/pricing/ 'TestAliasKeysNaming|TestAliasForNewlyCatalogedModel'
```

应被杀死。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/alias.go internal/usage/pricing/alias_test.go
git commit -m "fix(pricing): 新收录的官方模型名吞掉同名用户别名,不再让设置页报错"
```

---

### Task 1.5: 钉住 Haiku 5.5 提示长度计入缓存读写

**核对结论**:`internal/usage/runtime/pricing.go:139-163` 的 `requestInputTotal` 把 `InputNonCached + InputCacheRead +`(通用缓存写,或 5m 加 1h)`+ InputCacheWriteUnknown` 全部加在一起,与官方「counts all of its input tokens, including cache reads and cache writes」一致,不改实现。本 Task 只补测试,并用变异检验证明这个测试确实守着这个口径。

**Files**
- Create: `internal/usage/runtime/haiku_prompt_length_test.go`

**Interfaces**
- Consumes: `priceAttempt(catalog pricing.Catalog, aliases map[string]string, attempt *usage.NetworkAttempt) (usage.PricingSnapshot, bool, error)`;`testCatalog(t)`(runtime 测试已有)

- [ ] **Step 1:写测试**

```go
package runtime

import (
	"testing"
	"time"

	"cursor/internal/usage"
)

// Haiku 5.5 按「整次请求的提示长度」分档,官方口径计入缓存读与缓存写
// (platform.claude.com pricing 页「Long context pricing」节,2026-10-09 核对)。
// 未缓存输入只有 4 万,加上缓存读写超过 10 万,必须按高档计价。
func TestHaikuPromptLengthCountsCacheTokens(t *testing.T) {
	at := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	tokens := usage.TokenUsage{
		InputNonCached: usage.Int64(40_000), InputCacheRead: usage.Int64(50_000),
		InputCacheWrite5m: usage.Int64(15_000), InputCacheWrite1h: usage.Int64(0),
		OutputNonReasoning: usage.Int64(1_000),
	}
	if err := usage.ValidateTokenUsage(tokens); err != nil {
		t.Fatalf("fixture is not a valid ingest shape: %v", err)
	}
	attempt := usage.NetworkAttempt{ID: "haiku", Provider: "anthropic", BillingSurface: "api",
		Model: "claude-haiku-5-5", StartedAt: at, EndedAt: at, TokenUsage: tokens}
	if _, _, err := priceAttempt(testCatalog(t), nil, &attempt); err != nil {
		t.Fatal(err)
	}
	// 40k×0.5 + 50k×0.05 + 15k×0.625 + 1k×2.5 = 34,375 µUSD
	if !attempt.CostCovered || attempt.CostMicroUSD == nil || *attempt.CostMicroUSD != 34_375 {
		t.Fatalf("haiku long prompt = %#v", attempt)
	}
	if attempt.CostFormula != "request_input_gt_100000" {
		t.Fatalf("rule = %q", attempt.CostFormula)
	}
}
```

- [ ] **Step 2:运行**

`go test ./internal/usage/runtime/ -count=1 -run TestHaikuPromptLengthCountsCacheTokens`,预期 `ok`。这是对现有口径的核对,Task 1.3 落地后应当直接通过。

- [ ] **Step 3:变异检验(证明测试守住了口径)**

```bash
/tmp/vibeone-mutate.sh internal/usage/runtime/pricing.go 's/values := \[\]\*int64{tokens.InputNonCached, tokens.InputCacheRead}/values := []*int64{tokens.InputNonCached}/' ./internal/usage/runtime/ TestHaikuPromptLengthCountsCacheTokens
```

应被杀死。去掉缓存读之后总量为 55k,只能按低档计价。

- [ ] **Step 4:提交**

```bash
git add internal/usage/runtime/haiku_prompt_length_test.go
git commit -m "test(usage): 钉住 Haiku 5.5 提示长度计入缓存读写"
```

---

### Task 1.6: 已安装价格表不再无条件遮住更新的内置表,CurrentCatalog 按文件指纹缓存

**为什么放在一起**:两件事改的是同一个函数。`CurrentCatalog` 每批摄入、每次查询、每页补价都会调用;改成「比较版本、坏了回退」之后,如果仍每次重读重解析,成本照旧(spec §4.2)。

**Files**
- Modify: `internal/usage/pricing/catalog_current.go`(整文件替换)
- Modify: `internal/usage/pricing/catalog_storage.go`:`catalogStorage` 接口加 `open`,两个实现的 `Read` 改为经 `open` 读取
- Modify: `internal/usage/pricing/update.go`:`Updater` 结构体加两个字段;`Check` 在安装后作废缓存
- Modify: `internal/usage/pricing/catalog_current_test.go`(整文件替换)

**Interfaces**
- Produces: `func (updater *Updater) CurrentCatalog(ctx context.Context) (Catalog, error)`。签名不变,语义改为:取已安装表与内置表中版本较新者;版本相同取内置表;已安装表读不出、超出上限或解析失败时回退内置表并记一次 app.log,不再返回错误(ctx 取消与内置表解析失败仍返回错误)。每次返回独立副本
- Produces(包内):`type installedCatalogWarning struct`、`func (warning *installedCatalogWarning) report(err error) bool`;`type currentCatalogKey struct`、`type currentCatalogCache struct` 及其 `lookup`/`store`/`invalidate`;`func cloneCatalog(catalog Catalog) Catalog`;`catalogStorage.open() (*os.File, bool, error)`
- Consumes: `LoadEmbedded`、`ParseCatalog`、`readLimitedFile`、`cloneEntry`、`maxCatalogBytes`(包内已有);测试用 `writeInstalledCatalog`(`update_version_test.go:54`,已有,不要重复声明)、`mustEmbeddedCatalog`、`mustCatalogJSON`、`signedFixture`、`updateFixtureServer`、`testUpdater`、`testUpdaterInput`(`update_fixture_test.go`)、`testCatalogDate`(`update_test.go:22`)

**缓存设计**:指纹是 (内置表版本, 已安装文件是否存在, 大小, 修改时间纳秒)。已安装表先打开再 `fstat`(`*os.File.Stat`,走句柄,不按路径重查),指纹与缓存一致就关闭文件、直接返回缓存的副本,不读内容、不解析;不一致才读、解析、比较版本,结果连同指纹写回缓存。坏掉的已安装表也按它的指纹缓存「回退内置表」这个结论,同一份坏文件不会每批重读。`Check` 装完新表后显式作废缓存(代数加一),不依赖文件指纹恰好变化;作废期间正在读旧文件的调用不会把旧结果写回缓存。

- [ ] **Step 1:写失败测试**,`catalog_current_test.go` 整文件替换为:

```go
package pricing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCurrentCatalogFallsBackToEmbeddedWhenNoInstallExists(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	catalog, err := updater.CurrentCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := LoadEmbedded()
	if err != nil || catalog.Version != embedded.Version {
		t.Fatalf("current=%q embedded=%q err=%v", catalog.Version, embedded.Version, err)
	}
}

// 已安装表不比版本就遮住内置表,随应用版本发布的新精选表永远不会生效。
// 版本号是 YYYY-MM-DD,按字符串比较即按日期比较,取较新者。
func TestCurrentCatalogPrefersNewerEmbeddedOverOlderInstall(t *testing.T) {
	embedded := mustEmbeddedCatalog(t)
	older := mustEmbeddedCatalog(t)
	older.Version = "2026-08-17"
	path := writeInstalledCatalog(t, mustCatalogJSON(t, older))
	catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
	if err != nil || catalog.Version != embedded.Version {
		t.Fatalf("current = %q, %v; want embedded %q", catalog.Version, err, embedded.Version)
	}
}

func TestCurrentCatalogUsesNewerInstalledCatalog(t *testing.T) {
	newer := mustEmbeddedCatalog(t)
	newer.Version = "2099-01-01"
	path := writeInstalledCatalog(t, mustCatalogJSON(t, newer))
	catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
	if err != nil || catalog.Version != "2099-01-01" {
		t.Fatalf("current = %q, %v; want installed 2099-01-01", catalog.Version, err)
	}
}

// 已安装表坏掉(字段非法、超出上限)时回退内置表,不让全部定价失败。
func TestCurrentCatalogFallsBackWhenInstalledCatalogIsCorrupt(t *testing.T) {
	embedded := mustEmbeddedCatalog(t)
	for name, payload := range map[string][]byte{
		"大小写变体字段": []byte(`{"Version":"2099-01-01","entries":[]}`),
		"超出大小上限":  make([]byte, maxCatalogBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			path := writeInstalledCatalog(t, payload)
			catalog, err := currentCatalogUpdater(t, path).CurrentCatalog(context.Background())
			if err != nil || catalog.Version != embedded.Version {
				t.Fatalf("current = %q, %v; want embedded %q", catalog.Version, err, embedded.Version)
			}
		})
	}
}

func TestCurrentCatalogHonorsContext(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := updater.CurrentCatalog(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
}

// CurrentCatalog 每批摄入、每次查询都会调用;同一原因只记一次 app.log,原因变了再记。
func TestInstalledCatalogWarningLogsEachCauseOnce(t *testing.T) {
	var warning installedCatalogWarning
	first, second := errors.New("parse a"), errors.New("parse b")
	if !warning.report(first) || warning.report(first) || !warning.report(second) {
		t.Fatal("warning must log once per distinct cause")
	}
}

// 指纹(大小、修改时间)不变时第二次调用不读文件:把内容换成同样长度的非法字节并把修改时间拨回原值,
// 只要读了文件就会解析失败、回退内置表。修改时间一变就必须重读。
func TestCurrentCatalogCachesUntilInstalledFileChanges(t *testing.T) {
	newer := mustEmbeddedCatalog(t)
	newer.Version = "2099-01-01"
	payload := mustCatalogJSON(t, newer)
	path := writeInstalledCatalog(t, payload)
	updater := currentCatalogUpdater(t, path)
	ctx := context.Background()
	if first, err := updater.CurrentCatalog(ctx); err != nil || first.Version != "2099-01-01" {
		t.Fatalf("first = %q, %v", first.Version, err)
	}
	installed := statCatalogFixture(t, path)
	if err := os.WriteFile(path, bytes.Repeat([]byte(" "), len(payload)), 0o600); err != nil {
		t.Fatal(err)
	}
	setCatalogModTime(t, path, installed.ModTime())
	if second, err := updater.CurrentCatalog(ctx); err != nil || second.Version != "2099-01-01" {
		t.Fatalf("second call re-read an unchanged fingerprint: %q, %v", second.Version, err)
	}
	setCatalogModTime(t, path, installed.ModTime().Add(time.Second))
	embedded := mustEmbeddedCatalog(t)
	if third, err := updater.CurrentCatalog(ctx); err != nil || third.Version != embedded.Version {
		t.Fatalf("changed mtime was not re-read: %q, %v", third.Version, err)
	}
}

// 缓存命中也要返回独立副本:调用方改了命中时拿到的返回值,不能污染下一次调用。
// 第一次调用填缓存,第二次命中,改第二次的返回值,第三次必须不受影响。
func TestCurrentCatalogReturnsIndependentCopies(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	ctx := context.Background()
	if _, err := updater.CurrentCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	hit, err := updater.CurrentCatalog(ctx)
	if err != nil || len(hit.Entries) == 0 || hit.Entries[0].Rates.Input == nil {
		t.Fatalf("hit = %#v, %v", hit.Entries, err)
	}
	original := *hit.Entries[0].Rates.Input
	*hit.Entries[0].Rates.Input = "999"
	hit.Entries[0].CanonicalModel = "poisoned"
	next, err := updater.CurrentCatalog(ctx)
	if err != nil || *next.Entries[0].Rates.Input != original || next.Entries[0].CanonicalModel == "poisoned" {
		t.Fatalf("cached catalog was mutated through a returned copy: %#v, %v", next.Entries[0], err)
	}
}

// 「检查价格表」装上新表后立即生效:安装路径显式作废缓存,不依赖文件指纹恰好变化。
// 新旧两份字节数相同,装完把修改时间拨回去,只有显式作废能让下一次调用读到新表。
func TestCheckInstallInvalidatesCurrentCatalogCache(t *testing.T) {
	older, newer := mustEmbeddedCatalog(t), mustEmbeddedCatalog(t)
	older.Version, newer.Version = "2099-01-02", "2099-01-03"
	oldPayload, newPayload := mustCatalogJSON(t, older), mustCatalogJSON(t, newer)
	if len(oldPayload) != len(newPayload) {
		t.Fatalf("fixture sizes differ: %d vs %d", len(oldPayload), len(newPayload))
	}
	path := writeInstalledCatalog(t, oldPayload)
	server, _ := updateFixtureServer(t, signedFixture(newPayload))
	defer server.Close()
	updater := testUpdater(t, testUpdaterInput{server: server, path: path})
	ctx := context.Background()
	if catalog, err := updater.CurrentCatalog(ctx); err != nil || catalog.Version != "2099-01-02" {
		t.Fatalf("before check = %q, %v", catalog.Version, err)
	}
	before := statCatalogFixture(t, path)
	if result, err := updater.Check(ctx, CheckInput{At: testCatalogDate}); err != nil || !result.Updated {
		t.Fatalf("check = %#v, %v", result, err)
	}
	setCatalogModTime(t, path, before.ModTime())
	if catalog, err := updater.CurrentCatalog(ctx); err != nil || catalog.Version != "2099-01-03" {
		t.Fatalf("after check = %q, %v", catalog.Version, err)
	}
}

func statCatalogFixture(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func setCatalogModTime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func currentCatalogUpdater(t *testing.T, path string) *Updater {
	t.Helper()
	updater, err := newUpdater(UpdateConfig{
		ManifestURL: "http://127.0.0.1/manifest", CatalogPath: path,
		AllowTestHTTP: true, allowTestFilesystem: true,
	}, embeddedTrustedKeys())
	if err != nil {
		t.Fatal(err)
	}
	return updater
}
```

旧文件里的 `TestCurrentCatalogStrictlyParsesInstalledCatalog` 与 `TestCurrentCatalogHonorsContextAndHardSizeLimit` 断言「坏表报错」,与新语义相反,随整文件替换删除;它们守的严格解析与大小上限由 `TestCurrentCatalogFallsBackWhenInstalledCatalogIsCorrupt` 接着守(坏表必须被拒,只是结局从报错变成回退)。`writeInstalledCatalog` 已在 `update_version_test.go:54` 声明,本文件直接用。

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/pricing/ -count=1 -run 'TestCurrentCatalog|TestInstalledCatalogWarning|TestCheckInstallInvalidates'`

预期:编译失败,报 `undefined: installedCatalogWarning`。

- [ ] **Step 3:最小实现**

`internal/usage/pricing/catalog_storage.go`:import 不变(已有 `os`)。`catalogStorage` 接口改为:

```go
type catalogStorage interface {
	Read(limit int64) ([]byte, bool, error)
	Install(ctx context.Context, candidate catalogCandidate) (bool, error)
	// open 打开已安装表供 fstat 与读取;不存在时返回 (nil, false, nil)。调用方负责关闭。
	open() (*os.File, bool, error)
}
```

把 `func (secureCatalogStorage) Read(limit int64) ([]byte, bool, error) {...}` 整个函数替换为下面两个函数:

```go
func (secureCatalogStorage) open() (*os.File, bool, error) {
	file, err := appdata.SecureOpenFile(secureCatalogRelative, os.O_RDONLY, appdata.UsageFileMode())
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("securely open installed price catalog: %w", err)
	}
	return file, true, nil
}

func (storage secureCatalogStorage) Read(limit int64) ([]byte, bool, error) {
	file, exists, err := storage.open()
	if err != nil || !exists {
		return nil, exists, err
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}
```

把 `func (storage plainCatalogStorage) Read(limit int64) ([]byte, bool, error) {...}` 整个函数替换为:

```go
func (storage plainCatalogStorage) open() (*os.File, bool, error) {
	file, err := os.Open(storage.path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open installed price catalog: %w", err)
	}
	return file, true, nil
}

func (storage plainCatalogStorage) Read(limit int64) ([]byte, bool, error) {
	file, exists, err := storage.open()
	if err != nil || !exists {
		return nil, exists, err
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}
```

`update.go` 的 `Updater` 结构体末尾、`storage        catalogStorage` 之后加两行:

```go
	installedWarning installedCatalogWarning // 已安装表不可用时只记一次 app.log
	catalogCache     currentCatalogCache     // CurrentCatalog 按文件指纹缓存,Check 安装后作废
```

新字段名比原有字段长,加完运行 `gofmt -w internal/usage/pricing/update.go`,让 gofmt 重新对齐整个结构体(只改空白)。

`update.go` 的 `Check` 里,在这一行之后:

```go
	install, err := updater.storage.Install(checkContext, catalogCandidate{payload: update.payload, catalog: update.catalog})
```

插入(放在 `if err != nil {` 之前):

```go
	// 装没装成都作废:安装失败也可能已经替换了文件。
	updater.catalogCache.invalidate()
```

`catalog_current.go` 整文件替换为:

```go
package pricing

import (
	"context"
	"fmt"
	"os"
	"sync"

	"cursor/internal/logger"
)

// parsedEmbeddedCatalog 只解析一次内置表。结果在包内共享,对外一律经 cloneCatalog 返回副本。
var parsedEmbeddedCatalog = sync.OnceValues(LoadEmbedded)

// installedCatalogWarning 记住上一次写进 app.log 的已安装表问题。CurrentCatalog 每批摄入、
// 每次查询都会调用,同一原因只记一次,换了原因再记。
type installedCatalogWarning struct {
	mu   sync.Mutex
	last string
}

func (warning *installedCatalogWarning) report(err error) bool {
	message := err.Error()
	warning.mu.Lock()
	defer warning.mu.Unlock()
	if message == warning.last {
		return false
	}
	warning.last = message
	logger.Errorf("已安装的用量价格表不可用,改用应用内置价格表: %v", err)
	return true
}

// currentCatalogKey 是 CurrentCatalog 缓存的指纹:内置表版本,加上已安装文件是否存在、大小与修改时间。
type currentCatalogKey struct {
	embeddedVersion string
	installed       bool
	size            int64
	modTimeNanos    int64
}

// currentCatalogCache 记住上一次选出的价格表。指纹不变就不重读、不重解析;安装新表时作废(代数加一)。
type currentCatalogCache struct {
	mu         sync.Mutex
	generation uint64
	valid      bool
	key        currentCatalogKey
	catalog    Catalog
}

// lookup 命中时返回副本;同时返回当前代数,供 store 判断期间有没有被作废。
func (cache *currentCatalogCache) lookup(key currentCatalogKey) (Catalog, uint64, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.valid || cache.key != key {
		return Catalog{}, cache.generation, false
	}
	return cloneCatalog(cache.catalog), cache.generation, true
}

// store 只在 lookup 之后没有被作废时写入:读到一半被作废的旧内容不能再进缓存。
func (cache *currentCatalogCache) store(key currentCatalogKey, catalog Catalog, generation uint64) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if generation != cache.generation {
		return
	}
	cache.valid, cache.key, cache.catalog = true, key, cloneCatalog(catalog)
}

func (cache *currentCatalogCache) invalidate() {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.generation++
	cache.valid, cache.catalog = false, Catalog{}
}

// CurrentCatalog 在已安装表与应用内置表之间取版本较新者(版本号是 YYYY-MM-DD,按字符串比较即按日期比较)。
// 版本相同取内置表。已安装表读不出、超出上限或解析失败时回退内置表并记 app.log,不让全部定价失败。
// 按 (内置表版本, 已安装文件大小, 修改时间) 缓存,指纹不变不重读;每次返回独立副本。
func (updater *Updater) CurrentCatalog(ctx context.Context) (Catalog, error) {
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	embedded, err := parsedEmbeddedCatalog()
	if err != nil {
		return Catalog{}, fmt.Errorf("parse embedded price catalog: %w", err)
	}
	file, key := updater.openInstalledCatalog(embedded.Version)
	cached, generation, hit := updater.catalogCache.lookup(key)
	if hit {
		closeInstalledCatalog(file)
		return cached, nil
	}
	chosen := embedded
	if installed, ok := updater.readInstalledCatalog(file); ok && installed.Version > embedded.Version {
		chosen = installed
	}
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	updater.catalogCache.store(key, chosen, generation)
	return cloneCatalog(chosen), nil
}

// openInstalledCatalog 打开已安装表并用句柄 fstat 取指纹;没有可用文件时 file 为 nil,
// 指纹的 installed 为 false。
func (updater *Updater) openInstalledCatalog(embeddedVersion string) (*os.File, currentCatalogKey) {
	key := currentCatalogKey{embeddedVersion: embeddedVersion}
	file, exists, err := updater.storage.open()
	if err != nil {
		updater.installedWarning.report(err)
		return nil, key
	}
	if !exists {
		return nil, key
	}
	info, err := file.Stat()
	if err != nil {
		closeInstalledCatalog(file)
		updater.installedWarning.report(fmt.Errorf("stat installed price catalog: %w", err))
		return nil, key
	}
	key.installed, key.size, key.modTimeNanos = true, info.Size(), info.ModTime().UnixNano()
	return file, key
}

// readInstalledCatalog 读完即关闭 file;file 为 nil 表示没有可用的已安装表。
func (updater *Updater) readInstalledCatalog(file *os.File) (Catalog, bool) {
	if file == nil {
		return Catalog{}, false
	}
	payload, err := readLimitedFile(file, maxCatalogBytes)
	if err != nil {
		updater.installedWarning.report(err)
		return Catalog{}, false
	}
	catalog, err := ParseCatalog(payload)
	if err != nil {
		updater.installedWarning.report(fmt.Errorf("parse installed price catalog: %w", err))
		return Catalog{}, false
	}
	return catalog, true
}

func closeInstalledCatalog(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}

// cloneCatalog 深拷贝条目,调用方改返回值不会影响缓存。
func cloneCatalog(catalog Catalog) Catalog {
	entries := make([]Entry, len(catalog.Entries))
	for index, entry := range catalog.Entries {
		entries[index] = cloneEntry(entry)
	}
	return Catalog{Version: catalog.Version, Entries: entries}
}
```

`readLimitedFile` 自带 defer 关闭文件,所以 `readInstalledCatalog` 不再单独关闭。`LoadEmbedded` 本身不改:测试会就地改它的返回值(如 `catalog.Entries = append(...)`),共享一份会互相污染,所以只在本文件里用 `sync.OnceValues` 包一层、对外只给副本。

- [ ] **Step 4:运行,确认通过**

```bash
go vet ./internal/usage/pricing/
go test ./internal/usage/pricing/ -count=1 -race
go test ./internal/usage/runtime/ ./internal/usage/service/ -count=1
```

预期全部 `ok`;`go vet` 不报 copylocks(`Updater` 一直按指针传递)。`internal/usage/pricing` 已有 `testhome.Main`,logger 落在临时 HOME 下。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/catalog_current.go 's/ok && installed.Version > embedded.Version {/ok {/' ./internal/usage/pricing/ TestCurrentCatalogPrefersNewerEmbeddedOverOlderInstall
/tmp/vibeone-mutate.sh internal/usage/pricing/catalog_current.go 's/^	if hit {$/	if false \&\& hit {/' ./internal/usage/pricing/ TestCurrentCatalogCachesUntilInstalledFileChanges
/tmp/vibeone-mutate.sh internal/usage/pricing/catalog_current.go 's/key.installed, key.size, key.modTimeNanos = true, info.Size(), info.ModTime().UnixNano()/key.installed, key.size = true, info.Size()/' ./internal/usage/pricing/ TestCurrentCatalogCachesUntilInstalledFileChanges
/tmp/vibeone-mutate.sh internal/usage/pricing/catalog_current.go 's/return cloneCatalog(cache.catalog), cache.generation, true/return cache.catalog, cache.generation, true/' ./internal/usage/pricing/ TestCurrentCatalogReturnsIndependentCopies
/tmp/vibeone-mutate.sh internal/usage/pricing/update.go '/updater.catalogCache.invalidate()/d' ./internal/usage/pricing/ TestCheckInstallInvalidatesCurrentCatalogCache
```

五条都应输出「变异被杀死」。第二条里的 `^	if hit {$` 匹配的是行首一个制表符(gofmt 缩进),输入时用真正的 Tab;脚本若输出「变异没有改动任何内容」,就是这里的空白不对。第一条的 `&&` 在匹配一侧是普通字符,不转义;第二条的 `\&\&` 在替换一侧,必须转义,否则 sed 会把它换成整段匹配文本。第四条变异让缓存命中时与调用方共享同一份条目:`TestCurrentCatalogReturnsIndependentCopies` 改了第二次(命中)的返回值后,第三次调用读到 `"999"`。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/catalog_current.go internal/usage/pricing/catalog_current_test.go internal/usage/pricing/catalog_storage.go internal/usage/pricing/update.go
git commit -m "fix(pricing): 已安装价格表不再遮住更新的内置表,并按文件指纹缓存"
```

---

### Task 1.7: 按选择器列出补价候选,补价改为增量重建桶缓存

**Files**
- Create: `internal/usage/reprice.go`
- Modify: `internal/usage/store/reprice.go`(整文件替换;删掉 `ListUnpricedAttempts`,它的调用方只有 runtime 补价与 store 测试)
- Modify: `internal/usage/store/reprice_test.go:30,50`(两处 `ListUnpricedAttempts` 调用)
- Create: `internal/usage/store/reprice_candidates_test.go`

**Interfaces**
- Produces: `type usage.RepriceSelector struct { Unpriced bool; SnapshotIDs []string }`
- Produces: `func (store *Store) ListRepriceCandidates(ctx context.Context, selector usage.RepriceSelector, afterID string, limit int) ([]usage.NetworkAttempt, error)`
- Produces: `func (store *Store) ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error)`
- Changes: `ApplyRepricedAttempts` 签名不变,桶缓存从整库重建改为 `planBucketCacheChangesTx` 加 `rebuildAffectedBucketCachesTx`
- Consumes: `attemptColumns`、`scanAttemptFrom`、`placeholders`、`stringArgs`、`uniqueStrings`、`timeFromMicros`、`ingestPricingSnapshots`、`updateAttemptPrices`、`planBucketCacheChangesTx`、`rebuildAffectedBucketCachesTx`、`rebuildRegisteredBucketCachesTx`、`usageMutationMu`、`openTestStore`、`mergeEvidenceBatch`(均已有)

- [ ] **Step 1:写失败测试**

`internal/usage/store/reprice_test.go` 第 30 行与第 50 行,把 `db.ListUnpricedAttempts(context.Background(), "", 10)` 都换成 `db.ListRepriceCandidates(context.Background(), usage.RepriceSelector{Unpriced: true}, "", 10)`。

创建 `internal/usage/store/reprice_candidates_test.go`:

```go
package store

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

const repriceFixtureSnapshot = "sha256:00000000000000000000000000000000000000000000000000000000000000a1"

var bucketDumpColumns = []string{"timezone", "aggregation_version", "bucket_start_utc", "source_tool", "model",
	"project", "device_id", "terminal_id", "capture_level", "provenance_sources_json", "metrics_json"}

func TestListRepriceCandidatesHonorsSelector(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	ingestRepriceFixture(t, db, at.Add(3*time.Hour), "b")
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	both := usage.RepriceSelector{Unpriced: true, SnapshotIDs: []string{repriceFixtureSnapshot}}
	cases := []struct {
		name     string
		selector usage.RepriceSelector
		afterID  string
		want     []string
	}{
		{"空选择器不取任何行", usage.RepriceSelector{}, "", nil},
		{"只取未定价行", usage.RepriceSelector{Unpriced: true}, "", []string{"attempt-b"}},
		{"只取引用指定快照的行", usage.RepriceSelector{SnapshotIDs: []string{repriceFixtureSnapshot}}, "", []string{"attempt-a"}},
		{"两者取并集并按 id 排序", both, "", []string{"attempt-a", "attempt-b"}},
		{"游标之后继续", both, "attempt-a", []string{"attempt-b"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			page, err := db.ListRepriceCandidates(context.Background(), test.selector, test.afterID, 10)
			if err != nil {
				t.Fatal(err)
			}
			if got := repriceCandidateIDs(page); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("candidates = %v, want %v", got, test.want)
			}
		})
	}
}

func TestListReferencedPricingSnapshotsOnlyReturnsCoveredReferences(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	if _, err := db.db.Exec(`INSERT INTO pricing_snapshots (id,version,effective_at,catalog_json,source_url,created_at)
		VALUES ('sha256:unreferenced','unreferenced',0,'{}','',0)`); err != nil {
		t.Fatal(err)
	}
	snapshots, err := db.ListReferencedPricingSnapshots(context.Background())
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != repriceFixtureSnapshot {
		t.Fatalf("referenced snapshots = %#v, %v", snapshots, err)
	}
	if !strings.Contains(snapshots[0].CatalogJSON, `"catalogVersion":"2026-08-17"`) {
		t.Fatalf("catalog JSON not preserved: %q", snapshots[0].CatalogJSON)
	}
}

// 补价改为逐页提交后,每页整库重建桶缓存会把成本放大成「页数 × 全量」,所以只重建受影响的桶。
// 增量结果必须与整库重建逐行一致,并且确实反映了新价。
func TestRepriceIncrementalBucketsMatchFullRebuild(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	ingestRepriceFixture(t, db, at, "a")
	ingestRepriceFixture(t, db, at.Add(3*time.Hour), "b")
	filter := usage.DashboardFilter{FromUTC: at.Add(-4 * time.Hour), ToUTC: at.Add(4 * time.Hour), Timezone: "UTC"}
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	before := dumpUsageBuckets(t, db)
	priceFixtureAttempt(t, db, "attempt-a", repriceFixtureSnapshot)
	incremental := dumpUsageBuckets(t, db)
	if reflect.DeepEqual(before, incremental) {
		t.Fatal("reprice did not reach the bucket cache")
	}
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !reflect.DeepEqual(incremental, full) {
		t.Fatalf("增量桶重建与整库重建不一致:\nincremental=%v\nfull=%v", incremental, full)
	}
}

func ingestRepriceFixture(t *testing.T, db *Store, at time.Time, suffix string) {
	t.Helper()
	batch := mergeEvidenceBatch(at)
	session, request, attempt := "session-"+suffix, "request-"+suffix, "attempt-"+suffix
	// 会话起点挪出请求所在桶,与 TestRepriceRoundTripUpdatesAttemptAndBuckets 的理由相同。
	batch.Sessions[0].ID, batch.Sessions[0].NativeID = session, session
	batch.Sessions[0].StartedAt, batch.Sessions[0].EndedAt = at.Add(-2*time.Hour), at.Add(-2*time.Hour)
	batch.Requests[0].ID, batch.Requests[0].NativeID, batch.Requests[0].SessionID = request, request, session
	batch.Attempts[0].ID, batch.Attempts[0].RequestID = attempt, request
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func priceFixtureAttempt(t *testing.T, db *Store, attemptID, snapshotID string) {
	t.Helper()
	ctx := context.Background()
	page, err := db.ListRepriceCandidates(ctx, usage.RepriceSelector{Unpriced: true}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range page {
		if attempt.ID != attemptID {
			continue
		}
		attempt.CostMicroUSD, attempt.CostCovered = usage.Int64(1_500_000), true
		attempt.CostFormula, attempt.CostUnknownReason, attempt.PricingSnapshotID = "base", "", snapshotID
		snapshot := usage.PricingSnapshot{ID: snapshotID, Version: "reprice-fixture:" + snapshotID,
			EffectiveAt: attempt.StartedAt, CreatedAt: attempt.StartedAt,
			CatalogJSON: `{"catalogVersion":"2026-08-17","entry":{}}`}
		count, err := db.ApplyRepricedAttempts(ctx, []usage.NetworkAttempt{attempt}, []usage.PricingSnapshot{snapshot})
		if err != nil || count != 1 {
			t.Fatalf("apply repriced = %d, %v", count, err)
		}
		return
	}
	t.Fatalf("attempt %s is not unpriced", attemptID)
}

func repriceCandidateIDs(attempts []usage.NetworkAttempt) []string {
	var ids []string
	for _, attempt := range attempts {
		ids = append(ids, attempt.ID)
	}
	return ids
}

func dumpUsageBuckets(t *testing.T, db *Store) []string {
	t.Helper()
	columns := strings.Join(bucketDumpColumns, ",")
	rows, err := db.db.Query("SELECT " + columns + " FROM usage_buckets ORDER BY " + columns)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		values := make([]string, len(bucketDumpColumns))
		targets := make([]any, len(values))
		for index := range values {
			targets[index] = &values[index]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		result = append(result, strings.Join(values, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func rebuildAllBucketsForTest(t *testing.T, db *Store) {
	t.Helper()
	ctx := context.Background()
	if err := usageMutationMu.LockContext(ctx); err != nil {
		t.Fatal(err)
	}
	defer usageMutationMu.Unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := db.rebuildRegisteredBucketCachesTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/store/ -count=1 -run 'TestListRepriceCandidates|TestListReferencedPricingSnapshots|TestRepriceIncrementalBuckets|TestRepriceRoundTrip'`

预期:编译失败,报 `undefined: usage.RepriceSelector`、`db.ListRepriceCandidates undefined`。

- [ ] **Step 3:最小实现**

创建 `internal/usage/reprice.go`:

```go
package usage

// RepriceSelector 选出需要重新定价的 attempts,各条件之间取并集;全部为空时不选任何行。
type RepriceSelector struct {
	// Unpriced 选中还没有精确费用的行(cost_covered=0 且 cost_micro_usd 为空)。
	Unpriced bool `json:"unpriced"`
	// SnapshotIDs 选中冻结价引用这些定价快照的行,用于精选价被修正后的重算。
	SnapshotIDs []string `json:"snapshotIds,omitempty"`
}
```

`internal/usage/store/reprice.go` 整文件替换为:

```go
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"cursor/internal/usage"
)

// defaultRepriceListLimit 是调用方没给页大小时的默认值。
const defaultRepriceListLimit = 1000

const unpricedAttemptCondition = "(a.cost_covered=0 AND a.cost_micro_usd IS NULL)"

// 只列出至少被一条已定价 attempt 引用的快照;走 network_attempts_pricing_snapshot_idx。
const referencedPricingSnapshotsQuery = `SELECT p.id,p.version,p.effective_at,p.catalog_json,p.source_url,p.created_at
	FROM pricing_snapshots p WHERE EXISTS (SELECT 1 FROM network_attempts a
	WHERE a.pricing_snapshot_id=p.id AND a.cost_covered=1) ORDER BY p.id`

// ListRepriceCandidates 按 id 游标分页取回选择器命中的 attempts,作为重定价输入。
// 摄入冻结价策略(ingest_merge)决定了历史补价必须走独立通道:定价引擎或目录升级后,
// 存量行只能由这条路自愈。选择器为空时不取任何行。
func (store *Store) ListRepriceCandidates(ctx context.Context, selector usage.RepriceSelector,
	afterID string, limit int) ([]usage.NetworkAttempt, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	condition, args := repriceCondition(selector)
	if condition == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultRepriceListLimit
	}
	query := "SELECT " + attemptColumns + " FROM network_attempts a WHERE a.id>? AND (" +
		condition + ") ORDER BY a.id LIMIT ?"
	args = append(append([]any{afterID}, args...), limit)
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list reprice candidates: %w", err)
	}
	defer rows.Close()
	attempts := make([]usage.NetworkAttempt, 0, limit)
	for rows.Next() {
		attempt, err := scanAttemptFrom(rows, nil)
		if err != nil {
			return nil, fmt.Errorf("scan reprice candidate: %w", err)
		}
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
}

func repriceCondition(selector usage.RepriceSelector) (string, []any) {
	parts := make([]string, 0, 2)
	var args []any
	if selector.Unpriced {
		parts = append(parts, unpricedAttemptCondition)
	}
	if ids := uniqueStrings(selector.SnapshotIDs); len(ids) > 0 {
		parts = append(parts, "a.pricing_snapshot_id IN ("+placeholders(len(ids))+")")
		args = append(args, stringArgs(ids)...)
	}
	return strings.Join(parts, " OR "), args
}

// ListReferencedPricingSnapshots 列出被已定价 attempts 引用的定价快照,供精选价修正判定。
func (store *Store) ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	rows, err := store.db.QueryContext(ctx, referencedPricingSnapshotsQuery)
	if err != nil {
		return nil, fmt.Errorf("list referenced pricing snapshots: %w", err)
	}
	defer rows.Close()
	snapshots := make([]usage.PricingSnapshot, 0)
	for rows.Next() {
		var snapshot usage.PricingSnapshot
		var effectiveAt, createdAt int64
		if err := rows.Scan(&snapshot.ID, &snapshot.Version, &effectiveAt, &snapshot.CatalogJSON,
			&snapshot.SourceURL, &createdAt); err != nil {
			return nil, fmt.Errorf("scan pricing snapshot: %w", err)
		}
		snapshot.EffectiveAt, snapshot.CreatedAt = timeFromMicros(effectiveAt), timeFromMicros(createdAt)
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, rows.Err()
}

// ApplyRepricedAttempts 在一个事务内写回冻结价、落定价快照,并只重建受影响的桶缓存。
// 桶里的 cost 是重建时刻的快照拷贝,不重建就会「价变了桶没变」;补价逐页提交,
// 若每页都整库重建,成本会放大成「页数 × 全量」。attempts 只应包含真的定出价的行。
func (store *Store) ApplyRepricedAttempts(ctx context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error) {
	if store == nil || store.db == nil {
		return 0, fmt.Errorf("usage store is closed")
	}
	if len(attempts) == 0 {
		return 0, nil
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return 0, err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	plan, err := store.planBucketCacheChangesTx(ctx, tx, usage.IngestBatch{Attempts: attempts})
	if err != nil {
		return 0, err
	}
	if err := ingestPricingSnapshots(ctx, tx, snapshots); err != nil {
		return 0, err
	}
	updated, err := updateAttemptPrices(ctx, tx, attempts)
	if err != nil {
		return 0, err
	}
	if updated > 0 {
		if err := store.rebuildAffectedBucketCachesTx(ctx, tx, plan); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

func updateAttemptPrices(ctx context.Context, tx *sql.Tx, attempts []usage.NetworkAttempt) (int, error) {
	const query = `UPDATE network_attempts SET cost_micro_usd=?, cost_covered=?,
		cost_formula=?, cost_unknown_reason=?, pricing_snapshot_id=? WHERE id=?`
	updated := 0
	for _, attempt := range attempts {
		result, err := tx.ExecContext(ctx, query, nullableInt(attempt.CostMicroUSD),
			boolInt(attempt.CostCovered), attempt.CostFormula, attempt.CostUnknownReason,
			nullableText(attempt.PricingSnapshotID), attempt.ID)
		if err != nil {
			return updated, fmt.Errorf("reprice attempt %s: %w", attempt.ID, err)
		}
		if affected, err := result.RowsAffected(); err == nil {
			updated += int(affected)
		}
	}
	return updated, nil
}
```

- [ ] **Step 4:运行,确认通过**

`go test ./internal/usage/store/ -count=1`,预期 `ok`。runtime 包这时编译不过(仍在调用 `ListUnpricedAttempts`),由 Task 1.8 修复,所以本 Task 不单独提交。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/store/reprice.go 's/plan, err := store.planBucketCacheChangesTx(ctx, tx, usage.IngestBatch{Attempts: attempts})/plan, err := bucketCacheChangePlan{}, error(nil)/' ./internal/usage/store/ 'TestRepriceIncrementalBucketsMatchFullRebuild|TestRepriceRoundTripUpdatesAttemptAndBuckets'
/tmp/vibeone-mutate.sh internal/usage/store/reprice.go 's/if selector.Unpriced {/if true {/' ./internal/usage/store/ TestListRepriceCandidatesHonorsSelector
```

两条都应被杀死。

- [ ] **Step 6:暂不提交**,与 Task 1.8 一起提交,保证每个提交都能编译。

---

### Task 1.8: 启动补价逐页提交,并重算精选价被修正的已定价调用

**Files**
- Modify: `internal/usage/runtime/reprice.go`(整文件替换)
- Create: `internal/usage/runtime/reprice_corrections.go`
- Modify: `internal/usage/runtime/reprice_test.go`(整文件替换)
- Create: `internal/usage/runtime/reprice_corrections_test.go`
- Modify: `internal/app/usage_agent.go:169-192`(`repriceHook` 的注释与调用)

**Interfaces**
- Produces: `type RepriceScope struct { Corrections bool }`
- Produces: `type RepriceStore interface { ListRepriceCandidates(...); ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error); ApplyRepricedAttempts(...) }`
- Produces: `func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`
- Produces(包内):`func correctedSnapshotIDs(catalog pricing.Catalog, snapshots []usage.PricingSnapshot) []string`;`func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog, scope RepriceScope) (usage.RepriceSelector, error)`;`func applyRepricePage(ctx context.Context, repo RepriceStore, page repricePage) (int, error)`;`type repricePage struct`;`const repriceListPageSize = 2000`。这些名字与其中被下游改写的行见开头「下游批次依赖的锚点」
- Consumes: `pricing.SnapshotEntryStillApplies`(Task 1.2);`priceAttempt`、`publicSnapshotDocument`、`sortedPricingSnapshots`(priced_ingest_batch.go);`catalogRuntimeStub`(pricing_test.go)

- [ ] **Step 1:写失败测试**

`internal/usage/runtime/reprice_test.go` 整文件替换为:

```go
package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type repriceStoreStub struct {
	attempts   []usage.NetworkAttempt
	referenced []usage.PricingSnapshot
	selectors  []usage.RepriceSelector
	applied    []usage.NetworkAttempt
	snapshots  []usage.PricingSnapshot
	applyCalls int
}

func (stub *repriceStoreStub) ListRepriceCandidates(_ context.Context, selector usage.RepriceSelector,
	afterID string, limit int) ([]usage.NetworkAttempt, error) {
	if afterID == "" {
		stub.selectors = append(stub.selectors, selector)
	}
	page := make([]usage.NetworkAttempt, 0, limit)
	for _, attempt := range stub.attempts {
		if attempt.ID > afterID && stubSelects(selector, attempt) {
			page = append(page, attempt)
		}
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

func stubSelects(selector usage.RepriceSelector, attempt usage.NetworkAttempt) bool {
	unpriced := !attempt.CostCovered && attempt.CostMicroUSD == nil
	return selector.Unpriced && unpriced || slices.Contains(selector.SnapshotIDs, attempt.PricingSnapshotID)
}

func (stub *repriceStoreStub) ListReferencedPricingSnapshots(context.Context) ([]usage.PricingSnapshot, error) {
	return stub.referenced, nil
}

func (stub *repriceStoreStub) ApplyRepricedAttempts(_ context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error) {
	stub.applyCalls++
	stub.applied = append(stub.applied, attempts...)
	stub.snapshots = append(stub.snapshots, snapshots...)
	return len(attempts), nil
}

// 真机事故形态:历史 anthropic attempts 因 OutputReasoning/未分类缓存写为 nil
// 被判 canonical_usage_unknown。引擎修复后,启动补价必须能把它们追成精确价;
// 仍算不出价的(目录没有的模型)保持原状不写回。
func TestRepriceStoredBackfillsClaudeShapedHistory(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	claudeShaped := fableAttempt("attempt-1", at)
	claudeShaped.CostUnknownReason = "canonical_usage_unknown"
	unknownModel := fableAttempt("attempt-2", at)
	unknownModel.Model = "claude-mystery"
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{claudeShaped, unknownModel}}

	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(store.applied) != 1 || store.applied[0].ID != "attempt-1" {
		t.Fatalf("repriced = %d, applied = %#v", count, store.applied)
	}
	repriced := store.applied[0]
	// 10 + 5 = 15 USD
	if repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 15_000_000 || !repriced.CostCovered {
		t.Fatalf("repriced cost = %#v", repriced)
	}
	if repriced.CostUnknownReason != "" || repriced.PricingSnapshotID == "" {
		t.Fatalf("repriced provenance = %#v", repriced)
	}
	if len(store.snapshots) != 1 || !strings.HasPrefix(store.snapshots[0].ID, "sha256:") {
		t.Fatalf("snapshots = %#v", store.snapshots)
	}
}

// 一页都定不出价时不应发起任何写入。
func TestRepriceStoredSkipsApplyWhenNothingPrices(t *testing.T) {
	adapter := mustRepricePricing(t, pricing.Catalog{Version: "empty"})
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{{
		ID: "attempt-1", Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at,
	}}}
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != 0 || store.applied != nil {
		t.Fatalf("empty catalog reprice = %d/%v applied=%#v", count, err, store.applied)
	}
}

// 早于目录起始日的历史调用按最早已知价外推后,ResolveModel(建快照)与 Estimate
// (写 pricing_snapshot_id)必须落在同一条目上。两边不一致会写出指向空快照的
// 外键(network_attempts.pricing_snapshot_id REFERENCES pricing_snapshots(id))。
func TestRepriceStoredExtrapolatesBeforeCatalogStartWithMatchingSnapshot(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)))
	attempt := fableAttempt("attempt-1", time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	attempt.CostUnknownReason = "model_unpriced"
	store := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}

	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != 1 {
		t.Fatalf("reprice = %d/%v", count, err)
	}
	repriced := store.applied[0]
	// 与生效期内同一条目同价:10 + 5 = 15 USD。
	if !repriced.CostCovered || repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 15_000_000 {
		t.Fatalf("extrapolated cost = %#v", repriced)
	}
	if repriced.CostFormula != "extrapolated_earliest+base" || repriced.CostUnknownReason != "" {
		t.Fatalf("extrapolation not disclosed: %#v", repriced)
	}
	if len(store.snapshots) != 1 || store.snapshots[0].ID != repriced.PricingSnapshotID {
		t.Fatalf("snapshot %#v does not back attempt %q", store.snapshots, repriced.PricingSnapshotID)
	}
}

// 补价逐页提交:跨页时每页各写一次,不把全部结果攒到内存里最后一次写。
func TestRepriceStoredAppliesEachPageSeparately(t *testing.T) {
	adapter := mustRepricePricing(t, fableCatalogFrom(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	store := &repriceStoreStub{}
	for index := 0; index <= repriceListPageSize; index++ {
		store.attempts = append(store.attempts, fableAttempt(fmt.Sprintf("attempt-%05d", index), at))
	}
	count, err := adapter.RepriceStored(context.Background(), store, RepriceScope{})
	if err != nil || count != repriceListPageSize+1 || store.applyCalls != 2 {
		t.Fatalf("reprice = %d/%v, apply calls = %d", count, err, store.applyCalls)
	}
}

func mustRepricePricing(t *testing.T, catalog pricing.Catalog) *Pricing {
	t.Helper()
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func fableAttempt(id string, at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{
		ID: id, Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite5m: usage.Int64(0), InputCacheWrite1h: usage.Int64(0),
			OutputNonReasoning: usage.Int64(100_000),
		},
	}
}

func fableCatalogFrom(effectiveFrom time.Time) pricing.Catalog {
	read, write5m, write1h, input, output := "1", "12.5", "20", "10", "50"
	return pricing.Catalog{Version: "reprice-v1", Entries: []pricing.Entry{{
		Provider: "anthropic", BillingSurface: "api", CanonicalModel: "claude-fable-5",
		EffectiveFrom: effectiveFrom, Currency: "USD",
		Unit: "USD/MTok", Rates: pricing.Rates{Input: &input, CacheRead: &read,
			CacheWrite5m: &write5m, CacheWrite1h: &write1h, Output: &output},
		SourceURL: "https://platform.claude.com/docs/en/about-claude/pricing",
	}}}
}
```

创建 `internal/usage/runtime/reprice_corrections_test.go`:

```go
package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

var (
	correctionLaunch = time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	correctionPromo  = time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
)

// 真机:旧精选表把 gpt-5.6-sol 记成 $5/$30 且不设终点,而官方自 2026-08-21 起已是 $4/$20。
// 新版把条目拆成两段后,08-21 之后按旧价冻结的调用必须重算;
// 08-21 之前的调用金额不变,只把快照换成新版。
func TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval(t *testing.T) {
	before := correctionSolAttempt("attempt-before", correctionPromo.Add(-24*time.Hour))
	after := correctionSolAttempt("attempt-after", correctionPromo.Add(24*time.Hour))
	store := frozenUnderStaleCatalog(t, before, after)
	stale := store.attempts[0].PricingSnapshotID
	count, err := mustRepricePricing(t, correctedSolCatalog()).RepriceStored(
		context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 2 {
		t.Fatalf("reprice = %d, %v", count, err)
	}
	costs := map[string]int64{}
	for _, attempt := range store.applied {
		if attempt.PricingSnapshotID == stale || !attempt.CostCovered || attempt.CostMicroUSD == nil {
			t.Fatalf("corrected attempt kept stale provenance: %#v", attempt)
		}
		costs[attempt.ID] = *attempt.CostMicroUSD
	}
	if costs["attempt-before"] != 5_000_000 || costs["attempt-after"] != 4_000_000 {
		t.Fatalf("corrected costs = %v", costs)
	}
	if len(store.snapshots) != 2 {
		t.Fatalf("new snapshots = %#v", store.snapshots)
	}
}

// 版本号变了但费率与区间原样:不选中任何已定价行,历史不动。
func TestRepriceStoredLeavesStillValidCatalogPricesAlone(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	bumped := staleSolCatalog()
	bumped.Version = "2026-10-09"
	count, err := mustRepricePricing(t, bumped).RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || store.applied != nil || len(store.selectors[0].SnapshotIDs) != 0 {
		t.Fatalf("still-valid prices were repriced: %d/%v selectors=%#v", count, err, store.selectors)
	}
}

// 不开 Corrections 时只补未定价行,精选价算过的行一律不动。
func TestRepriceStoredWithoutCorrectionsKeepsCoveredRows(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	count, err := mustRepricePricing(t, correctedSolCatalog()).RepriceStored(context.Background(), store, RepriceScope{})
	selector := store.selectors[0]
	if err != nil || count != 0 || store.applied != nil || !selector.Unpriced || len(selector.SnapshotIDs) != 0 {
		t.Fatalf("covered rows touched without corrections: %d/%v selector=%#v", count, err, selector)
	}
}

// 新表里算不出价(模型被删)时保留原价:拿不准就不覆盖,下次启动仍会被选中重试。
func TestRepriceStoredKeepsOldPriceWhenCorrectionCannotPrice(t *testing.T) {
	store := frozenUnderStaleCatalog(t, correctionSolAttempt("attempt-1", correctionPromo.Add(24*time.Hour)))
	empty := pricing.Catalog{Version: "2026-10-09"}
	count, err := mustRepricePricing(t, empty).RepriceStored(context.Background(), store, RepriceScope{Corrections: true})
	if err != nil || count != 0 || store.applied != nil {
		t.Fatalf("unpriceable correction overwrote the old price: %d/%v %#v", count, err, store.applied)
	}
	if len(store.selectors[0].SnapshotIDs) != 1 {
		t.Fatalf("removed model must still be selected: %#v", store.selectors)
	}
}

// 只判定精选表(YYYY-MM-DD 版本)冻结的快照;其它来源与解析不了的快照不在精选价修正的范围里。
func TestCorrectedSnapshotIDsOnlyJudgesCuratedSnapshots(t *testing.T) {
	entry := correctionSolEntry(correctionLaunch, nil, "5", "30")
	community, err := json.Marshal(publicSnapshotDocument{CatalogVersion: "litellm:0123456789ab", Entry: entry})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []usage.PricingSnapshot{
		{ID: "sha256:community", CatalogJSON: string(community)},
		{ID: "sha256:garbled", CatalogJSON: `{"catalogVersion":`},
	}
	if ids := correctedSnapshotIDs(pricing.Catalog{Version: "2026-10-09"}, snapshots); len(ids) != 0 {
		t.Fatalf("non-curated snapshots were judged: %v", ids)
	}
}

func frozenUnderStaleCatalog(t *testing.T, attempts ...usage.NetworkAttempt) *repriceStoreStub {
	t.Helper()
	store := &repriceStoreStub{}
	snapshots := map[string]usage.PricingSnapshot{}
	for _, attempt := range attempts {
		snapshot, found, err := priceAttempt(staleSolCatalog(), nil, &attempt)
		if err != nil || !found || !attempt.CostCovered {
			t.Fatalf("freeze %s: found=%v err=%v attempt=%#v", attempt.ID, found, err, attempt)
		}
		store.attempts = append(store.attempts, attempt)
		snapshots[snapshot.ID] = snapshot
	}
	store.referenced = sortedPricingSnapshots(snapshots)
	return store
}

func staleSolCatalog() pricing.Catalog {
	return pricing.Catalog{Version: "2026-08-17", Entries: []pricing.Entry{
		correctionSolEntry(correctionLaunch, nil, "5", "30"),
	}}
}

func correctedSolCatalog() pricing.Catalog {
	promo := correctionPromo
	return pricing.Catalog{Version: "2026-10-09", Entries: []pricing.Entry{
		correctionSolEntry(correctionLaunch, &promo, "5", "30"),
		correctionSolEntry(correctionPromo, nil, "4", "20"),
	}}
}

func correctionSolEntry(from time.Time, to *time.Time, input, output string) pricing.Entry {
	read, write := "0.5", "6.25"
	return pricing.Entry{
		Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt-5.6-sol", Family: "gpt-5.6", EffectiveFrom: from, EffectiveTo: to,
		Currency: "USD", Unit: "USD/MTok", ToolUnit: "USD/call",
		Rates:     pricing.Rates{Input: &input, CacheRead: &read, CacheWrite: &write, Output: &output},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt-5.6-sol",
	}
}

func correctionSolAttempt(id string, at time.Time) usage.NetworkAttempt {
	return usage.NetworkAttempt{
		ID: id, Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol",
		StartedAt: at, EndedAt: at, TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(1_000_000), InputCacheRead: usage.Int64(0),
			InputCacheWrite: usage.Int64(0), OutputNonReasoning: usage.Int64(0), OutputReasoning: usage.Int64(0),
		},
	}
}
```

- [ ] **Step 2:运行,确认失败**

`go test ./internal/usage/runtime/ -count=1 -run 'TestRepriceStored|TestCorrectedSnapshotIDs'`

预期:编译失败,报 `undefined: RepriceScope`、`undefined: correctedSnapshotIDs`,以及 `too many arguments in call to adapter.RepriceStored`。

- [ ] **Step 3:最小实现**

`internal/usage/runtime/reprice.go` 整文件替换为:

```go
package runtime

import (
	"context"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const repriceListPageSize = 2000

// RepriceStore 是历史补价需要的最小持久化边界。
type RepriceStore interface {
	ListRepriceCandidates(ctx context.Context, selector usage.RepriceSelector, afterID string, limit int) ([]usage.NetworkAttempt, error)
	ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error)
	ApplyRepricedAttempts(ctx context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error)
}

// RepriceScope 决定本轮补价范围;未定价的行总在范围内。
type RepriceScope struct {
	// Corrections 同时重算「冻结时引用的精选条目已被当前精选表修正」的已定价行。
	Corrections bool
}

type repricePage struct {
	catalog  pricing.Catalog
	aliases  map[string]string
	attempts []usage.NetworkAttempt
}

// RepriceStored 用当前目录重算历史 attempts,逐页提交。
// 摄入冻结价策略让引擎和目录升级只影响新数据,存量行靠这条启动自愈路径追平。它与摄入侧
// 使用完全相同的 priceAttempt 逻辑,口径一致。新结果算不出精确价的行保持原状:
// 未定价的仍未定价,已定价的保留原价。
func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error) {
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
	if err != nil {
		return 0, err
	}
	selector, err := repriceSelector(ctx, repo, catalog, scope)
	if err != nil {
		return 0, err
	}
	aliases := adapter.currentAliases()
	total := 0
	for afterID := ""; ; {
		page, err := repo.ListRepriceCandidates(ctx, selector, afterID, repriceListPageSize)
		if err != nil {
			return total, err
		}
		applied, err := applyRepricePage(ctx, repo, repricePage{catalog: catalog, aliases: aliases, attempts: page})
		total += applied
		if err != nil || len(page) < repriceListPageSize {
			return total, err
		}
		afterID = page[len(page)-1].ID
	}
}

func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,
	scope RepriceScope) (usage.RepriceSelector, error) {
	selector := usage.RepriceSelector{Unpriced: true}
	if !scope.Corrections {
		return selector, nil
	}
	snapshots, err := repo.ListReferencedPricingSnapshots(ctx)
	if err != nil {
		return usage.RepriceSelector{}, err
	}
	selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)
	return selector, nil
}

func applyRepricePage(ctx context.Context, repo RepriceStore, page repricePage) (int, error) {
	var updated []usage.NetworkAttempt
	snapshots := map[string]usage.PricingSnapshot{}
	for index := range page.attempts {
		attempt := page.attempts[index]
		snapshot, found, err := priceAttempt(page.catalog, page.aliases, &attempt)
		if err != nil {
			return 0, err
		}
		// 新结果算不出精确价就不写:未定价行保持原状,已定价行保留原价(拿不准不覆盖)。
		if !attempt.CostCovered || attempt.CostMicroUSD == nil {
			continue
		}
		updated = append(updated, attempt)
		if found {
			snapshots[snapshot.ID] = snapshot
		}
	}
	if len(updated) == 0 {
		return 0, nil
	}
	return repo.ApplyRepricedAttempts(ctx, updated, sortedPricingSnapshots(snapshots))
}

var _ RepriceStore = (*store.Store)(nil)
```

创建 `internal/usage/runtime/reprice_corrections.go`:

```go
package runtime

import (
	"encoding/json"
	"sort"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// curatedCatalogVersionLayout 是精选表版本号格式;其它来源(如社区价表)冻结的快照不走精选价修正。
const curatedCatalogVersionLayout = "2006-01-02"

// correctedSnapshotIDs 找出冻结条目在当前精选表里已不再原样适用的快照。
// 判定按快照整体做,范围是逐行判定的超集:被选中、但调用时刻费率其实没变的行,重算后金额不变,
// 只是快照换成新版,下次启动就不会再被选中。
func correctedSnapshotIDs(catalog pricing.Catalog, snapshots []usage.PricingSnapshot) []string {
	ids := make([]string, 0)
	for _, snapshot := range snapshots {
		document, curated := decodeCuratedSnapshot(snapshot.CatalogJSON)
		if curated && !pricing.SnapshotEntryStillApplies(catalog, document.Entry) {
			ids = append(ids, snapshot.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// decodeCuratedSnapshot 解析不了的快照一律不判:拿不准就不重算已定价的行。
func decodeCuratedSnapshot(payload string) (publicSnapshotDocument, bool) {
	var document publicSnapshotDocument
	if err := json.Unmarshal([]byte(payload), &document); err != nil {
		return publicSnapshotDocument{}, false
	}
	if _, err := time.Parse(curatedCatalogVersionLayout, document.CatalogVersion); err != nil {
		return publicSnapshotDocument{}, false
	}
	return document, true
}
```

`internal/app/usage_agent.go:169-192`,把注释与 goroutine 里的调用改为:

```go
// repriceHook 在 agent 启动后后台补价:历史上未定价的 attempts,以及冻结时引用的
// 精选条目已被当前精选表修正的已定价 attempts。摄入冻结价策略让引擎和目录升级只作用于
// 新数据,存量行靠这条启动自愈路径追平;没有可补的行时只花一次分页只读扫描。
type repriceHook struct {
	pricing *usageruntime.Pricing
	store   *store.Store
	cancel  context.CancelFunc
}

func (hook *repriceHook) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	hook.cancel = cancel
	go func() {
		count, err := hook.pricing.RepriceStored(ctx, hook.store, usageruntime.RepriceScope{Corrections: true})
		if err != nil && ctx.Err() == nil {
			logger.Errorf("历史用量补价失败: %v", err)
			return
		}
		if count > 0 {
			logger.Infof("历史用量补价完成 repriced=%d", count)
		}
	}()
	return nil
}
```

`Shutdown` 不变。spec §4.4 由 Batch 4 用 `pricingMaintenanceHook` 整体替换,Batch 1 只改调用参数。

- [ ] **Step 4:运行,确认通过**

`go build ./... && go test ./internal/usage/... ./internal/app/ -count=1`,预期全部 `ok`。

- [ ] **Step 5:变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/runtime/reprice.go 's/if !attempt.CostCovered || attempt.CostMicroUSD == nil {/if false {/' ./internal/usage/runtime/ TestRepriceStoredKeepsOldPriceWhenCorrectionCannotPrice
/tmp/vibeone-mutate.sh internal/usage/runtime/reprice.go 's/selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)/selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots[:0])/' ./internal/usage/runtime/ TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval
```

两条都应被杀死。

- [ ] **Step 6:提交(含 Task 1.7)**

```bash
git add internal/usage/reprice.go internal/usage/store/reprice.go internal/usage/store/reprice_test.go internal/usage/store/reprice_candidates_test.go internal/usage/runtime/reprice.go internal/usage/runtime/reprice_corrections.go internal/usage/runtime/reprice_test.go internal/usage/runtime/reprice_corrections_test.go internal/app/usage_agent.go
git commit -m "feat(usage): 补价逐页提交并增量重建桶缓存,重算精选价被修正的调用"
```

---

### Task 1.9: 真机用量库副本的补价探针(env-gated,默认跳过)

**定位**:本批的阶段性核对,只回答一件事:用 2026-10-09 版精选表补价之后,哪些模型仍未定价。费用总额、已定价条数、近似条数在最近 24 小时与全部历史上的前后对比,由 Batch 5 的 Task 5.8(`VIBEONE_PROBE_PRICING_DB`)做,本探针不重复。两个探针用不同的环境变量,互不触发。

**Files**
- Create: `internal/usage/runtime/reprice_probe_test.go`

**Interfaces**
- Consumes: `store.Open(ctx, path)`、`(*store.Store).AwaitStartupMaintenance()`、`(*store.Store).Close()`、`pricing.NewUpdater`、`appdata.UsagePriceCatalogPath()`、`NewPricing`、`RepriceStored`、`ListRepriceCandidates`、`repriceListPageSize`

- [ ] **Step 1:写探针**

```go
package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// repriceProbeEnv 指向一个临时目录,里面是按 live 库探测协议拷出的 usage.db、usage.db-wal、usage.db-shm。
// 绝不能指向 ~/.vibeone 下的 live 库:外部连接会让正在运行的应用 SIGBUS。
const repriceProbeEnv = "VIBEONE_PROBE_REPRICE_DB"

// 默认跳过;只能用 -run '^TestProbeRepriceRealCopy$' 单独运行。
// 测试 HOME 是 testhome 的临时目录,价格表因此取内置的 2026-10-09 版,与新装用户一致。
func TestProbeRepriceRealCopy(t *testing.T) {
	dir := os.Getenv(repriceProbeEnv)
	if dir == "" {
		t.Skip("设置 " + repriceProbeEnv + "=<usage.db 副本所在目录> 才运行")
	}
	ctx := context.Background()
	path := repriceProbeCopyPath(t, dir)
	// 目录里没有 usage.db 时 store.Open 会新建空库,探针会在空库上假通过。
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s=%s 里没有 usage.db 副本: %v", repriceProbeEnv, dir, err)
	}
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	before := repriceProbeUnpriced(t, db)
	updater, err := pricing.NewUpdater(pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath()})
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := NewPricing(updater)
	if err != nil {
		t.Fatal(err)
	}
	count, err := adapter.RepriceStored(ctx, db, RepriceScope{Corrections: true})
	if err != nil {
		t.Fatal(err)
	}
	after := repriceProbeUnpriced(t, db)
	t.Logf("repriced=%d\nunpriced before=%v\nunpriced after=%v", count, before, after)
	for _, failure := range repriceProbeFailures(after) {
		t.Error(failure)
	}
}

// repriceProbeCopyPath 只接受副本目录:路径(含解析符号链接后的真实路径)里任何一段是 .vibeone 就拒绝。
func repriceProbeCopyPath(t *testing.T, dir string) string {
	t.Helper()
	absolute, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{absolute, resolved} {
		if repriceProbeUnderLiveData(candidate) {
			t.Fatalf("%s=%s 指向 .vibeone 下的 live 数据,只能指向拷出来的副本目录", repriceProbeEnv, dir)
		}
	}
	return filepath.Join(resolved, "usage.db")
}

// repriceProbeUnderLiveData 判断路径里是否有一段是 live 数据目录 .vibeone。
// 不区分大小写:macOS 默认的 APFS 上 .VIBEONE、.VibeOne 就是 live 目录,EvalSymlinks 也不会把大小写规范化。
func repriceProbeUnderLiveData(path string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(segment string) bool {
		return strings.EqualFold(segment, ".vibeone")
	})
}

// repriceProbeOwnVendorModels 是补价后必须全部定出价的「厂商/模型」,只认模型所属厂商自己的调用。
// 经本机中继转到其他厂商模型的调用(如 provider=anthropic 的 chatgpt/gpt-5.6-sol)按 spec §2 非目标不定价,
// 只在日志里出现,不断言。
var repriceProbeOwnVendorModels = []string{
	"anthropic/claude-opus-5-5", "anthropic/claude-sonnet-5-5", "anthropic/claude-fable-5-1",
	"openai/gpt-6-astra", "openai/gpt-6-sol", "openai/gpt-6.1-sol", "openai/chatgpt/gpt-5.6-sol",
}

// repriceProbeKey 按「provider/原始模型名」计数:同一模型名下,厂商自己的调用与跨厂商调用分开统计。
func repriceProbeKey(attempt usage.NetworkAttempt) string {
	return attempt.Provider + "/" + attempt.Model
}

// repriceProbeFailures 列出补价后仍有未定价调用的「厂商/模型」。
func repriceProbeFailures(after map[string]int) []string {
	var failures []string
	for _, key := range repriceProbeOwnVendorModels {
		if after[key] != 0 {
			failures = append(failures, fmt.Sprintf("%s 仍有 %d 次未定价", key, after[key]))
		}
	}
	return failures
}

func repriceProbeUnpriced(t *testing.T, db *store.Store) map[string]int {
	t.Helper()
	counts := map[string]int{}
	selector := usage.RepriceSelector{Unpriced: true}
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), selector, afterID, repriceListPageSize)
		if err != nil {
			t.Fatal(err)
		}
		for _, attempt := range page {
			counts[repriceProbeKey(attempt)]++
		}
		if len(page) < repriceListPageSize {
			return counts
		}
		afterID = page[len(page)-1].ID
	}
}

// macOS 默认的 APFS 不区分大小写,.VIBEONE、.VibeOne 指向的就是 live 目录,
// EvalSymlinks 又不会把大小写规范化,所以守卫必须按不区分大小写比对路径段。
func TestRepriceProbeGuardMatchesLiveDataCaseInsensitively(t *testing.T) {
	for _, path := range []string{
		"/Users/u/.vibeone/data/usage",
		"/Users/u/.VIBEONE/data/usage",
		"/Users/u/.VibeOne/data/usage",
		"/Users/u/.vibeone",
	} {
		if !repriceProbeUnderLiveData(path) {
			t.Errorf("%s 在 live 数据目录下,应被拒绝", path)
		}
	}
	for _, path := range []string{
		"/tmp/probe-copy",
		"/Users/u/vibeone/data/usage",
		"/Users/u/.vibeone-copy/usage",
		"/Users/u/backup.vibeone/usage",
	} {
		if repriceProbeUnderLiveData(path) {
			t.Errorf("%s 不在 live 数据目录下,不应被拒绝", path)
		}
	}
}

// 真机副本上 provider=anthropic 的 chatgpt/gpt-5.6-sol 是 Claude Code 经本机中继转到 OpenAI 模型的调用,
// 按 spec §2 非目标保持未定价,不能让探针失败;openai 自己的同名调用仍未定价才是回归。
func TestRepriceProbeAssertsOnlyOwnVendorCalls(t *testing.T) {
	after := map[string]int{}
	for _, attempt := range []usage.NetworkAttempt{
		{Provider: "anthropic", Model: "chatgpt/gpt-5.6-sol"},
		{Provider: "openai", Model: "codex-auto-review"},
	} {
		after[repriceProbeKey(attempt)]++
	}
	if failures := repriceProbeFailures(after); len(failures) != 0 {
		t.Fatalf("cross-vendor calls must not fail the probe: %v", failures)
	}
	after[repriceProbeKey(usage.NetworkAttempt{Provider: "openai", Model: "chatgpt/gpt-5.6-sol"})]++
	want := []string{"openai/chatgpt/gpt-5.6-sol 仍有 1 次未定价"}
	if failures := repriceProbeFailures(after); !slices.Equal(failures, want) {
		t.Fatalf("failures = %v, want %v", failures, want)
	}
}
```

- [ ] **Step 2:默认路径确认跳过,守卫确认生效**

```bash
go test ./internal/usage/runtime/ -count=1 -run '^(TestProbeRepriceRealCopy|TestRepriceProbeGuardMatchesLiveDataCaseInsensitively|TestRepriceProbeAssertsOnlyOwnVendorCalls)$' -v
mkdir -p /tmp/vibeone-guard-check/.vibeone
for dir in .vibeone .VIBEONE; do
  VIBEONE_PROBE_REPRICE_DB=/tmp/vibeone-guard-check/$dir go test ./internal/usage/runtime/ -count=1 -run '^TestProbeRepriceRealCopy$' -v
done
find /tmp/vibeone-guard-check -name 'usage.db*'
rm -rf /tmp/vibeone-guard-check
/tmp/vibeone-mutate.sh internal/usage/runtime/reprice_probe_test.go 's/return strings.EqualFold(segment, ".vibeone")/return segment == ".vibeone"/' ./internal/usage/runtime/ '^TestRepriceProbeGuardMatchesLiveDataCaseInsensitively$'
/tmp/vibeone-mutate.sh internal/usage/runtime/reprice_probe_test.go 's|return attempt.Provider + "/" + attempt.Model|return attempt.Model|' ./internal/usage/runtime/ '^TestRepriceProbeAssertsOnlyOwnVendorCalls$'
```

预期:第一条 `TestProbeRepriceRealCopy` 输出 `--- SKIP`、`TestRepriceProbeGuardMatchesLiveDataCaseInsensitively` 与 `TestRepriceProbeAssertsOnlyOwnVendorCalls` 输出 `--- PASS`;循环里 `.vibeone` 与 `.VIBEONE` 两次都是 `--- FAIL`,信息含「指向 .vibeone 下的 live 数据」;`find` 没有任何输出(没有建出 usage.db)。`.VIBEONE` 这一次是为 macOS 默认的 APFS 准备的:它不区分大小写,`.VIBEONE` 就是 live 目录,`EvalSymlinks` 也不会把大小写规范化,守卫按大小写敏感比对就会放行并连上 live 库(在区分大小写的文件系统上 `.VIBEONE` 不存在,会先在 `EvalSymlinks` 报 no such file,同样是 `--- FAIL`)。两条变异命令都输出「变异被杀死」;第二条证明探针按「provider/模型」计数,跨厂商调用不会与厂商自己的调用混在一起。

- [ ] **Step 3:真机副本运行(须先征得用户同意拷贝用量库)**

只拷不连:`cp` 是纯读,不会挂载 `-shm`;探针只打开副本。为了得到一致的副本,先退出 VibeOne 再拷;不退出也安全,只是副本可能落后几秒。

```bash
probe=$(mktemp -d)
src="$HOME/.vibeone/data/usage"
cp "$src/usage.db" "$probe/"
for suffix in -wal -shm; do
  if [ -f "$src/usage.db$suffix" ]; then cp "$src/usage.db$suffix" "$probe/"; fi
done
VIBEONE_PROBE_REPRICE_DB="$probe" go test ./internal/usage/runtime/ -count=1 -timeout 30m -run '^TestProbeRepriceRealCopy$' -v
rm -rf "$probe"
```

`$HOME/.vibeone/data/usage` 来自 `appdata.UsageDataRootPath()`(`internal/appdata/paths.go:90`,`RootDir()/data/usage`)。预期:`PASS`。日志里的计数键是「provider/原始模型名」,`unpriced after` 不再含 `anthropic/claude-opus-5-5`、`anthropic/claude-fable-5-1`、`anthropic/claude-sonnet-5-5`、`openai/gpt-6-astra`、`openai/gpt-6-sol`、`openai/gpt-6.1-sol`、`openai/chatgpt/gpt-5.6-sol`(探针只对这七个「厂商/模型」断言)。仍会剩下两类,都不算失败:
- 没有公开 API 价的模型,如 `gpt-5.3-codex-spark`、`codex-auto-review`,以及 `cursorhub-main` 这类不在任何价格表里的名字(社区价兜底在 Batch 2 之后才有);
- 跨厂商调用:attempt 的 provider 与模型所属厂商不一致,例如 `anthropic/chatgpt/gpt-5.6-sol`(Claude Code 经本机中继转到 OpenAI 模型)。spec §2 非目标明确不给这类调用定价,它们保持 `model_unpriced`,探针只在日志里打印、不断言。2026-10-09 编排方在真机副本上跑出 repriced=188557,剩下的正是这两类,其中 `anthropic/chatgpt/gpt-5.6-sol` 43 次(`billing_surface=api`,2026-08-01 前后)。

把整段 `t.Logf` 输出贴进 PR 描述。

- [ ] **Step 4:提交**

```bash
git add internal/usage/runtime/reprice_probe_test.go
git commit -m "test(usage): 增加真机用量库副本的补价探针"
```

---

### Task 1.10: 回写项目 spec

**Files**
- Modify: `docs/spec/common-mistakes.md`:在「## 诊断信息」之前插入新节

- [ ] **Step 1:写入**

```markdown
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
```

- [ ] **Step 2:提交**

```bash
git add docs/spec/common-mistakes.md
git commit -m "docs(spec): 记录价格表遮挡与缓存、别名被官方名吞掉、精选价修正的判定"
```

---

### Batch 1 verification

```bash
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/usage/pricing/
cd frontend && npm run build && npm test && cd ..
git diff --check
gofmt -l internal/usage/ internal/app/   # 必须无输出
python3 -I -m json.tool internal/usage/pricing/catalog/2026-10-09.json > /dev/null
ls internal/usage/pricing/catalog/*.json | wc -l   # 必须是 1(release-usage-catalog.yml 的要求)
grep -rn "ListUnpricedAttempts" internal/ ; test $? -eq 1   # 旧接口已无调用方
go test ./internal/usage/... -count=1 -race -run 'TestRepriceStored|TestListRepriceCandidates|TestListReferencedPricingSnapshots|TestRepriceIncrementalBuckets|TestCurrentCatalog|TestCheckInstallInvalidates'
```

`GOOS=windows go build ./internal/usage/pricing/` 是因为 Task 1.6 改了 `catalog_storage.go`,它在 Windows 上走 `appdata.SecureOpenFile` 的另一套实现。

以上全部通过后,把 Task 1.1、1.2、1.4、1.5、1.6、1.7、1.8 的变异命令各重跑一遍,每条都必须输出「变异被杀死」(共 15 条)。最后经用户同意,跑一次 Task 1.9 的真机副本探针,并把输出贴进 PR 描述。

### Open items for this batch

1. **上线日以 Task 1.3 Step 0 的核实结果为准**:规划时的候选日期里,OpenAI 四条(08-21 促销、09-03、09-22、09-29)已在 changelog 原文看到;Anthropic 四条只有第三方报道与弃用页规律,必须按 Step 0 找到官方公告或 Wayback 快照。两条途径都查不到时停下问用户,不自行估计,也不用用户数据里的最早出现日期。日期偏晚的代价是更早的调用被标成 `extrapolated_earliest`(近似),金额不变;偏早则会把上线前的调用当成精确价。
2. **gpt-5.6-sol 促销起点精确到哪一刻**:changelog 只给日期,X 公告显示当地 19:34。本批取 `2026-08-21T00:00:00Z`,最多让不到一天的调用提前按促销价计。要精确到小时,需要 OpenAI 给出时刻。
3. **契约变化(Task 1.4,已决定)**:以前「别名键等于官方 ID 就报错」,现在改为「投影里去掉该别名,官方条目优先」,读写路径一致。理由:`applyPricing` 同时挂在 `GetSettings`、`UpdateSettings`、`persistOTel` 上,只在读路径丢弃的话,存着旧别名(如 `gpt-6-sol` → `gpt-5.5`)的用户升级后改扫描间隔、开关 OTel 都会报错。界面的 `setModelAlias` 只接受未知队列里的模型作别名键,未知队列本就不含官方 ID,所以写路径的改动对界面用户不可见。PR 描述里写明这一条。
4. **已知限制(Task 1.8)**:修正判定按快照整体做,不逐行。如果新表只是在既有条目前面补了一段更早的价格,而旧条目原样不动,那些按最早价外推(`extrapolated_earliest`)算出的旧行不会被重算。另外,模型从精选表删掉后,引用旧快照的行每次启动都会被选中并重算,但不会写入(保留原价)。
5. **范围外的观察**:第三方报道 Claude Opus 5 于 2026-07-24 发布,而现有条目 `claude-opus-5` 的 `effectiveFrom` 是 2026-08-05。本批不改;要修须按 Task 1.3 Step 0 的同一流程核实,再在同一版本文件里把起点提前,`SnapshotEntryStillApplies` 判定仍成立,不会触发重算。
6. **会话中途装上新精选表后的重算**:本批只在启动时带 `Corrections: true` 补价。手动「检查价格表」装上更新的精选表(`UpdateResult.Updated`)后立即在后台跑 `RepriceStored(ctx, repo, RepriceScope{Corrections: true, Community: true})`,由 Batch 4 的定价维护属主负责。本批的 `Check` 已在安装后作废 `CurrentCatalog` 缓存,所以那次重算拿到的一定是新表。
7. **`ListRepriceCandidates` 的参数个数**:契约是 4 个位置参数(ctx, selector, afterID, limit),不计 ctx 为 3,未超过「位置参数 ≤ 3」的上限;各批一致,不改成参数结构体。


---

## Batch 2: 社区价表解析、校验、字段映射与统一查找入口

**范围**:spec §4.2,包括解析、过滤、字段映射、精度、查找顺序、结果标记、内存索引和快照版本。另外把 runtime 的 `priceAttempt` / `projectCatalogAttempt` / 未定价队列 / 历史补价切换到 `ResolveWithSources` + `EstimateResolved`。生产环境的 `CurrentCommunity` 本批先返回 `nil, nil`,计价结果与切换前逐字节一致;Batch 4 接入下载和内置副本后才真正生效。

**前置条件(Batch 1 已合入)**,本批直接依赖下面这些 Batch 1 的名字,Task 2.1 Step 0 逐个确认:

- `pricing.NormalizeModelID`、`Catalog.KnowsModel`(`model_id.go`);`matchesLookupRoute` 已按 `NormalizeModelID` 比较模型名(`catalog.go`)。
- `aliasTarget(aliases map[string]string, model string) (string, bool)` 在 `alias.go`(Batch 1 Task 1.1)。**本批不再声明它**,只调用。
- `withoutSupersededAliases(catalog Catalog, at time.Time, aliases map[string]string) map[string]string` 在 `alias.go`(Batch 1 Task 1.4)。本批的 `BuildPricingSettingsViewFromSources` 第一步就调用它。
- `func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`,以及同文件的 `type repricePage struct { catalog pricing.Catalog; aliases ...; attempts ... }`、`repriceSelector(ctx, repo, catalog, scope)`、`applyRepricePage(ctx, repo, page)`(`internal/usage/runtime/reprice.go`,Batch 1 Task 1.8)。
- Batch 1 新增的两个 runtime 测试用 `pricing.Catalog` 调 `priceAttempt`:`internal/usage/runtime/haiku_prompt_length_test.go`(Task 1.5)、`internal/usage/runtime/reprice_corrections_test.go`(Task 1.8)。本批改签名时一起改。
- 变异检验脚本 `/tmp/vibeone-mutate.sh`(Batch 1「共用:变异检验脚本」)。用法:`/tmp/vibeone-mutate.sh <源文件> '<sed 表达式>' <包> '<-run 正则>'`,输出「变异被杀死」即测试按预期变红。

**本批新增/修改文件总览**

| 文件 | 动作 |
|---|---|
| `internal/usage/pricing/testdata/litellm-fixture.json` | 新建(LiteLLM 原版格式夹具) |
| `internal/usage/pricing/community.go` | 新建(常量、`CommunityTable`、`ParseCommunityTable`、`Lookup`、`Len`、`ValidateCommunityReport`) |
| `internal/usage/pricing/community_entry.go` | 新建(范围过滤、单条映射) |
| `internal/usage/pricing/community_number.go` | 新建(精确数值解析、nano 精度、十进制输出) |
| `internal/usage/pricing/community_long_context.go` | 新建(272k 规则、1h 推导) |
| `internal/usage/pricing/resolve.go` | 新建(`CostSource`、`Sources`、`Resolution`、`ResolveWithSources`、`EstimateResolved`、`setProvenance`) |
| `internal/usage/pricing/community_current.go` | 新建(`(*Updater).CurrentCommunity` 桩,本批返回 nil;Batch 4 Task 4.6 删除本文件并把方法移到 `community_runtime.go`) |
| `internal/usage/pricing/types.go` | `Result` 加 `Source` |
| `internal/usage/pricing/cost.go` | `Estimate` 改成薄包装;删除旧 `setProvenance(result *Result, catalog Catalog, entry Entry)` |
| `internal/usage/pricing/approximation.go` | `estimateAssumptions` 加 `communityPrice` |
| `internal/usage/pricing/snapshot.go` | `(Catalog).snapshotID` 换成 `snapshotIDFor(version, entry)` |
| `internal/usage/pricing/alias.go` | 按函数名改 `ResolveModel`、`BuildPricingSettingsView`、`unresolvedModels`;新增 `BuildPricingSettingsViewFromSources`;`aliasTarget`、`withoutSupersededAliases` 不动 |
| `internal/usage/runtime/pricing.go` | `CatalogRuntime` 加 `CurrentCommunity`;projector、`Project`、`ProjectAttempt`、`PrepareCurrent`、`projectCatalogAttempt` 改走 `pricing.Sources` |
| `internal/usage/runtime/priced_ingest_batch.go` | `priceIngestBatch`、`priceAttempt` 改走 `pricing.Sources` |
| `internal/usage/runtime/reprice.go` | 对 Batch 1 的版本做 4 处精确替换(见 Task 2.6 Step 9) |
| `internal/usage/runtime/pricing_test.go` | `catalogRuntimeStub` 加 `community` 字段与 `CurrentCommunity` |
| `internal/usage/runtime/codex_coverage_test.go`、`haiku_prompt_length_test.go`、`reprice_corrections_test.go` | 调用点把 `pricing.Catalog` 包成 `pricing.Sources{Catalog: ...}` |
| 新测试 | `community_parse_test.go`、`community_mapping_test.go`、`community_validate_test.go`、`resolve_test.go`、`estimate_resolved_test.go`、`settings_sources_test.go`、`community_current_test.go`、`runtime/pricing_community_test.go` |

---

### Task 2.1: 社区价表类型、解析、范围过滤与基础字段映射

**Files**
- Create: `internal/usage/pricing/testdata/litellm-fixture.json`
- Create: `internal/usage/pricing/community.go`
- Create: `internal/usage/pricing/community_entry.go`
- Create: `internal/usage/pricing/community_number.go`
- Test: `internal/usage/pricing/community_parse_test.go`

**Interfaces**
- Consumes: `NormalizeModelID(model string) string`(Batch 1)、`roundedRatInt64(*big.Rat) (int64, bool)`(cost.go)、`cloneEntry(Entry) Entry`(catalog.go)
- Produces:
  - `const CommunityTableURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"`
  - `const CommunityVersionPrefix = "litellm:"`
  - `const MinCommunityEntries = 50`
  - `const MaxCommunityTableBytes = 16 << 20`(契约扩展;Batch 4 的下载上限、存储读取上限一律复用它,不另设常量)
  - `type CommunityTable struct { Version, SourceURL, SHA256 string; entries map[communityKey]Entry }`
  - `type CommunityReport struct { Usable, Dropped int }`
  - `func ParseCommunityTable(raw []byte) (CommunityTable, CommunityReport, error)`
  - `func (table *CommunityTable) Lookup(provider, model string) (Entry, bool)`
  - `func (table *CommunityTable) Len() int`

- [ ] **Step 0:确认 Batch 1 已合入**

```bash
cd "$(git rev-parse --show-toplevel)"   # 本批 worktree 的根目录,不要切到主仓库
grep -n "func NormalizeModelID\|func (catalog Catalog) KnowsModel\|func aliasTarget\|func withoutSupersededAliases" internal/usage/pricing/*.go
grep -n "type repricePage struct\|func repriceSelector\|func applyRepricePage\|func (adapter \*Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope)" internal/usage/runtime/reprice.go
ls internal/usage/runtime/haiku_prompt_length_test.go internal/usage/runtime/reprice_corrections_test.go
test -x /tmp/vibeone-mutate.sh && echo "变异脚本就绪"
```
预期:第一条 4 行命中(`model_id.go` 两行、`alias.go` 两行);第二条 4 行命中;`ls` 两个文件都在;最后输出「变异脚本就绪」。任何一条不满足就停下,先合 Batch 1。

- [ ] **Step 1:写夹具 `internal/usage/pricing/testdata/litellm-fixture.json`**

夹具内容分三组:
- 可用 11 条:`claude-opus-5-5`、`claude-fable-5-1`、`claude-sonnet-4-5`、`claude-haiku-flat`、`gpt-6-sol`、`gpt-unclean`、`gpt-half-tier`、`gpt-cache-mismatch`、`gpt-rounding`、`gpt-curated`、`gpt-gap`
- 在范围内但非法、要丢弃的 6 条:`gpt-negative`、`gpt-string-cost`、`gpt-missing-output`、`gpt-null-input`、`gpt-huge-exponent`、`gpt-bad-cache`
- 范围外、不计数的 5 条:`sample_spec`、`openai/gpt-prefixed`、`text-embedding-3-small`、`gemini-2.5-pro`、`gpt-image-1`

```json
{
  "sample_spec": {
    "code_interpreter_cost_per_session": 0.0,
    "input_cost_per_token": 0.0,
    "litellm_provider": "one of https://docs.litellm.ai/docs/providers",
    "max_input_tokens": "max input tokens, if the provider specifies it. if not default to max_tokens",
    "max_output_tokens": "max output tokens, if the provider specifies it. if not default to max_tokens",
    "max_tokens": "LEGACY parameter. set to max_output_tokens if provider specifies it. IF not set to max_input_tokens, if provider specifies it.",
    "mode": "one of: chat, embedding, completion, image_generation, audio_transcription, audio_speech, image_generation, moderation, rerank, search",
    "output_cost_per_token": 0.0,
    "supports_function_calling": true
  },
  "claude-opus-5-5": {
    "cache_creation_input_token_cost": 5e-06,
    "cache_creation_input_token_cost_above_1hr": 8e-06,
    "cache_read_input_token_cost": 2e-07,
    "input_cost_per_token": 4e-06,
    "litellm_provider": "anthropic",
    "max_input_tokens": 1000000,
    "max_output_tokens": 128000,
    "mode": "chat",
    "output_cost_per_token": 2e-05,
    "provider_specific_entry": {"us": 1.1, "fast": 6.0},
    "supports_prompt_caching": true
  },
  "claude-fable-5-1": {
    "cache_creation_input_token_cost": 1.25e-05,
    "cache_read_input_token_cost": 2.5e-07,
    "input_cost_per_token": 1e-05,
    "litellm_provider": "anthropic",
    "mode": "chat",
    "output_cost_per_token": 5e-05
  },
  "claude-sonnet-4-5": {
    "cache_creation_input_token_cost": 3.75e-06,
    "cache_creation_input_token_cost_above_1hr": 6e-06,
    "cache_creation_input_token_cost_above_200k_tokens": 7.5e-06,
    "cache_read_input_token_cost": 3e-07,
    "cache_read_input_token_cost_above_200k_tokens": 6e-07,
    "input_cost_per_token": 3e-06,
    "input_cost_per_token_above_200k_tokens": 6e-06,
    "litellm_provider": "anthropic",
    "mode": "chat",
    "output_cost_per_token": 1.5e-05,
    "output_cost_per_token_above_200k_tokens": 2.25e-05
  },
  "claude-haiku-flat": {
    "input_cost_per_token": 1e-06,
    "input_cost_per_token_above_200k_tokens": 1e-06,
    "litellm_provider": "anthropic",
    "mode": "chat",
    "output_cost_per_token": 5e-06,
    "output_cost_per_token_above_200k_tokens": 5e-06
  },
  "gpt-6-sol": {
    "cache_creation_input_token_cost": 2.5e-06,
    "cache_read_input_token_cost": 2e-07,
    "cache_read_input_token_cost_above_272k_tokens": 4e-07,
    "cache_read_input_token_cost_priority": 4e-07,
    "input_cost_per_token": 2e-06,
    "input_cost_per_token_above_272k_tokens": 4e-06,
    "input_cost_per_token_batches": 1e-06,
    "input_cost_per_token_flex": 1e-06,
    "input_cost_per_token_priority": 4e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05,
    "output_cost_per_token_above_272k_tokens": 1.5e-05,
    "output_cost_per_token_priority": 2e-05
  },
  "gpt-unclean": {
    "input_cost_per_token": 2e-06,
    "input_cost_per_token_above_272k_tokens": 4.0000001e-06,
    "litellm_provider": "openai",
    "mode": "responses",
    "output_cost_per_token": 1e-05,
    "output_cost_per_token_above_272k_tokens": 1.5e-05
  },
  "gpt-half-tier": {
    "input_cost_per_token": 2e-06,
    "input_cost_per_token_above_272k_tokens": 4e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-cache-mismatch": {
    "cache_read_input_token_cost": 2e-07,
    "cache_read_input_token_cost_above_272k_tokens": 3e-07,
    "input_cost_per_token": 2e-06,
    "input_cost_per_token_above_272k_tokens": 4e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05,
    "output_cost_per_token_above_272k_tokens": 1.5e-05
  },
  "gpt-rounding": {
    "cache_read_input_token_cost": 5e-10,
    "input_cost_per_token": 2.0005e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1.2344e-06
  },
  "gpt-curated": {
    "input_cost_per_token": 9e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 9e-06
  },
  "gpt-gap": {
    "input_cost_per_token": 9e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 9e-06
  },
  "gpt-negative": {
    "input_cost_per_token": -1e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-string-cost": {
    "input_cost_per_token": "NaN",
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-missing-output": {
    "input_cost_per_token": 1e-06,
    "litellm_provider": "openai",
    "mode": "chat"
  },
  "gpt-null-input": {
    "input_cost_per_token": null,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-huge-exponent": {
    "input_cost_per_token": 1e400,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-bad-cache": {
    "cache_read_input_token_cost": -5e-07,
    "input_cost_per_token": 1e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "openai/gpt-prefixed": {
    "input_cost_per_token": 1e-06,
    "litellm_provider": "openai",
    "mode": "chat",
    "output_cost_per_token": 2e-06
  },
  "text-embedding-3-small": {
    "input_cost_per_token": 2e-08,
    "litellm_provider": "openai",
    "mode": "embedding",
    "output_cost_per_token": 0.0
  },
  "gemini-2.5-pro": {
    "input_cost_per_token": 1.25e-06,
    "litellm_provider": "gemini",
    "mode": "chat",
    "output_cost_per_token": 1e-05
  },
  "gpt-image-1": {
    "input_cost_per_token": 5e-06,
    "litellm_provider": "openai",
    "mode": "image_generation",
    "output_cost_per_token": 4e-05
  }
}
```

- [ ] **Step 2:写会失败的测试 `internal/usage/pricing/community_parse_test.go`**

```go
package pricing_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

const (
	fixtureUsableEntries  = 11
	fixtureDroppedEntries = 6
)

func loadCommunityFixture(t *testing.T) (pricing.CommunityTable, pricing.CommunityReport) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "litellm-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil {
		t.Fatalf("parse community fixture: %v", err)
	}
	return table, report
}

func communityEntry(t *testing.T, table pricing.CommunityTable, provider, model string) pricing.Entry {
	t.Helper()
	entry, found := table.Lookup(provider, model)
	if !found {
		t.Fatalf("community entry %s/%s missing", provider, model)
	}
	return entry
}

// 单条非法只丢该条;范围外(前缀 key、非 chat/responses、非 Anthropic/OpenAI、sample_spec)不计数。
func TestParseCommunityTableCountsScopeAndDrops(t *testing.T) {
	table, report := loadCommunityFixture(t)
	if report.Usable != fixtureUsableEntries || report.Dropped != fixtureDroppedEntries ||
		table.Len() != fixtureUsableEntries {
		t.Fatalf("report=%+v len=%d", report, table.Len())
	}
	invalid := []string{"gpt-negative", "gpt-string-cost", "gpt-missing-output",
		"gpt-null-input", "gpt-huge-exponent", "gpt-bad-cache"}
	for _, model := range invalid {
		if _, found := table.Lookup("openai", model); found {
			t.Errorf("invalid entry %q was kept", model)
		}
	}
	outOfScope := []struct{ provider, model string }{
		{"openai", "sample_spec"}, {"openai", "openai/gpt-prefixed"}, {"openai", "gpt-prefixed"},
		{"openai", "text-embedding-3-small"}, {"gemini", "gemini-2.5-pro"}, {"openai", "gpt-image-1"},
	}
	for _, item := range outOfScope {
		if _, found := table.Lookup(item.provider, item.model); found {
			t.Errorf("out-of-scope entry %s/%s was kept", item.provider, item.model)
		}
	}
}

func TestParseCommunityTableMapsBaseRatesAndMetadata(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	opus := communityEntry(t, table, "anthropic", "claude-opus-5-5")
	if rate(opus.Rates.Input) != "4" || rate(opus.Rates.Output) != "20" || rate(opus.Rates.CacheRead) != "0.2" ||
		rate(opus.Rates.CacheWrite5m) != "5" || opus.Rates.CacheWrite != nil || opus.Rates.Tool != nil {
		t.Fatalf("anthropic rates = %#v", opus.Rates)
	}
	sol := communityEntry(t, table, "openai", "gpt-6-sol")
	if rate(sol.Rates.Input) != "2" || rate(sol.Rates.Output) != "10" || rate(sol.Rates.CacheRead) != "0.2" ||
		rate(sol.Rates.CacheWrite) != "2.5" || sol.Rates.CacheWrite5m != nil || sol.Rates.CacheWrite1h != nil {
		t.Fatalf("openai rates = %#v", sol.Rates)
	}
	epoch := time.Unix(0, 0).UTC()
	if sol.BillingSurface != "api" || sol.Region != "global" || sol.Tier != "default" ||
		sol.Currency != "USD" || sol.Unit != "USD/MTok" || sol.ToolUnit != "USD/call" ||
		sol.SourceURL != pricing.CommunityTableURL || !sol.EffectiveFrom.Equal(epoch) ||
		sol.EffectiveFrom.Location() != time.UTC || sol.EffectiveTo != nil || sol.CanonicalModel != "gpt-6-sol" {
		t.Fatalf("community entry metadata = %#v", sol)
	}
}

// 精度:四舍五入到 nano-USD/token,即 USD/MTok 三位小数,.5 向上。
func TestParseCommunityTableRoundsToNanoPrecision(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	entry := communityEntry(t, table, "openai", "gpt-rounding")
	if rate(entry.Rates.Input) != "2.001" || rate(entry.Rates.Output) != "1.234" ||
		rate(entry.Rates.CacheRead) != "0.001" {
		t.Fatalf("rounded rates = %s/%s/%s", rate(entry.Rates.Input), rate(entry.Rates.Output),
			rate(entry.Rates.CacheRead))
	}
}

func TestCommunityLookupNormalizesPrefixAndRequiresProvider(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	for _, model := range []string{"gpt-6-sol", "chatgpt/gpt-6-sol", "openai/gpt-6-sol", " gpt-6-sol "} {
		if _, found := table.Lookup("openai", model); !found {
			t.Errorf("lookup %q missed", model)
		}
	}
	if _, found := table.Lookup("anthropic", "gpt-6-sol"); found {
		t.Fatal("provider mismatch matched")
	}
	var absent *pricing.CommunityTable
	if _, found := absent.Lookup("openai", "gpt-6-sol"); found || absent.Len() != 0 {
		t.Fatal("nil table must be empty")
	}
}

func TestParseCommunityTableSkipsSampleSpecEvenWhenShapedLikeChat(t *testing.T) {
	raw := []byte(`{
		"sample_spec": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
		"gpt-real": {"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06}
	}`)
	table, report, err := pricing.ParseCommunityTable(raw)
	if err != nil || report.Usable != 1 || report.Dropped != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if _, found := table.Lookup("openai", "sample_spec"); found {
		t.Fatal("sample_spec was indexed")
	}
}

func TestParseCommunityTableRejectsMalformedDocuments(t *testing.T) {
	cases := map[string][]byte{
		"数组":     []byte(`[]`),
		"null":   []byte(`null`),
		"字符串":    []byte(`"text"`),
		"截断":     []byte(`{`),
		"尾随数据":   []byte(`{"a":1} {}`),
		"超过体积上限": bytes.Repeat([]byte(" "), pricing.MaxCommunityTableBytes+1),
	}
	for name, raw := range cases {
		if _, _, err := pricing.ParseCommunityTable(raw); err == nil {
			t.Errorf("%s: malformed table was accepted", name)
		}
	}
}

func TestCommunityTableVersionDerivesFromContentHash(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "litellm-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	table, _, err := pricing.ParseCommunityTable(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if table.SHA256 != digest || table.Version != pricing.CommunityVersionPrefix+digest[:12] ||
		table.SourceURL != pricing.CommunityTableURL {
		t.Fatalf("table identity = %q/%q/%q", table.Version, table.SHA256, table.SourceURL)
	}
}
```

- [ ] **Step 3:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run 'TestParseCommunityTable|TestCommunityLookup|TestCommunityTableVersion' -count=1
```
预期 FAIL(编译错误):`undefined: pricing.ParseCommunityTable`、`undefined: pricing.CommunityTableURL`。

- [ ] **Step 4:最小实现 `internal/usage/pricing/community.go`**

```go
package pricing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// CommunityTableURL 是社区价表唯一的下载地址,也是社区价快照的 sourceURL。
	CommunityTableURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	// CommunityVersionPrefix 让社区价快照的版本号与精选表的 YYYY-MM-DD 互不冲突。
	CommunityVersionPrefix = "litellm:"
	// MinCommunityEntries 是过滤后可用条目的下限,低于它说明拿到的不是完整原表。
	MinCommunityEntries = 50
	// MaxCommunityTableBytes 是解析前的体积上限,下载与存储读取都复用它。
	MaxCommunityTableBytes = 16 << 20

	communityVersionDigestChars = 12
)

type communityKey struct {
	provider string
	model    string
}

// CommunityTable 是解析后常驻内存的 LiteLLM 社区价表,按 provider + 归一化模型名索引。
type CommunityTable struct {
	Version   string
	SourceURL string
	SHA256    string
	entries   map[communityKey]Entry
}

// CommunityReport 只统计在范围内(Anthropic / OpenAI 的 chat、responses)的条目去向。
type CommunityReport struct {
	Usable  int
	Dropped int
}

// ParseCommunityTable 解析 LiteLLM 原版价格表;单条非法只丢该条,整表结构非法才报错。
func ParseCommunityTable(raw []byte) (CommunityTable, CommunityReport, error) {
	if len(raw) > MaxCommunityTableBytes {
		return CommunityTable{}, CommunityReport{},
			fmt.Errorf("community price table exceeds %d bytes", MaxCommunityTableBytes)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return CommunityTable{}, CommunityReport{}, fmt.Errorf("decode community price table: %w", err)
	}
	if document == nil {
		return CommunityTable{}, CommunityReport{}, errors.New("community price table must be a JSON object")
	}
	table := newCommunityTable(raw)
	var report CommunityReport
	for model, value := range document {
		entry, verdict := parseCommunityEntry(model, value)
		switch verdict {
		case communityUsable:
			table.add(entry)
			report.Usable++
		case communityDropped:
			report.Dropped++
		}
	}
	return table, report, nil
}

func newCommunityTable(raw []byte) CommunityTable {
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return CommunityTable{
		Version:   CommunityVersionPrefix + digest[:communityVersionDigestChars],
		SourceURL: CommunityTableURL, SHA256: digest,
		entries: make(map[communityKey]Entry),
	}
}

func (table *CommunityTable) add(entry Entry) {
	table.entries[communityKey{provider: entry.Provider, model: entry.CanonicalModel}] = entry
}

// Lookup 按 provider + 归一化模型名精确匹配;nil 表视为空表。
func (table *CommunityTable) Lookup(provider, model string) (Entry, bool) {
	if table == nil {
		return Entry{}, false
	}
	entry, found := table.entries[communityKey{provider: provider, model: NormalizeModelID(model)}]
	if !found {
		return Entry{}, false
	}
	return cloneEntry(entry), true
}

// Len 返回可用条目数;nil 表为 0。
func (table *CommunityTable) Len() int {
	if table == nil {
		return 0
	}
	return len(table.entries)
}
```

- [ ] **Step 5:最小实现 `internal/usage/pricing/community_entry.go`**

```go
package pricing

import (
	"encoding/json"
	"math/big"
	"strings"
	"time"
)

const (
	communitySampleSpecKey  = "sample_spec"
	communityBillingSurface = "api"
	communityRegion         = "global"
	communityTier           = "default"
	communityCurrency       = "USD"
	communityUnit           = "USD/MTok"
	communityToolUnit       = "USD/call"
	providerAnthropic       = "anthropic"
	providerOpenAI          = "openai"

	fieldProvider       = "litellm_provider"
	fieldMode           = "mode"
	fieldInputCost      = "input_cost_per_token"
	fieldOutputCost     = "output_cost_per_token"
	fieldCacheReadCost  = "cache_read_input_token_cost"
	fieldCacheWriteCost = "cache_creation_input_token_cost"
	fieldCacheWrite1h   = "cache_creation_input_token_cost_above_1hr"
	above272kSuffix     = "_above_272k_tokens"
)

type communityVerdict int

const (
	communityOutOfScope communityVerdict = iota
	communityDropped
	communityUsable
)

var (
	communityProviders = map[string]bool{providerAnthropic: true, providerOpenAI: true}
	communityModes     = map[string]bool{"chat": true, "responses": true}
	// communityCostFields 是映射会读到的全部价格字段;任一出现但非法,整条丢弃。
	communityCostFields = []string{
		fieldInputCost, fieldOutputCost, fieldCacheReadCost, fieldCacheWriteCost, fieldCacheWrite1h,
		fieldInputCost + above272kSuffix, fieldOutputCost + above272kSuffix, fieldCacheReadCost + above272kSuffix,
	}
)

// perTokenRates 是原表的「美元/token」原值,换算前保持精确有理数。
type perTokenRates struct {
	input, output, cacheRead, cacheWrite, cacheWrite5m, cacheWrite1h *big.Rat
}

// parseCommunityEntry 判定一条原表记录:范围外(不计数)、范围内但非法(丢弃)、可用。
func parseCommunityEntry(model string, value json.RawMessage) (Entry, communityVerdict) {
	if !communityModelKey(model) {
		return Entry{}, communityOutOfScope
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(value, &fields); err != nil || fields == nil {
		return Entry{}, communityOutOfScope
	}
	provider := stringField(fields, fieldProvider)
	if !communityProviders[provider] || !communityModes[stringField(fields, fieldMode)] {
		return Entry{}, communityOutOfScope
	}
	entry, ok := mapCommunityEntry(provider, model, fields)
	if !ok {
		return Entry{}, communityDropped
	}
	return entry, communityUsable
}

// communityModelKey 只收不带前缀的原生模型名:带 / 的 key 是其他渠道的路由写法。
func communityModelKey(model string) bool {
	return model != "" && model != communitySampleSpecKey &&
		!strings.Contains(model, "/") && NormalizeModelID(model) == model
}

func stringField(fields map[string]json.RawMessage, name string) string {
	var value string
	if err := json.Unmarshal(fields[name], &value); err != nil {
		return ""
	}
	return value
}

func mapCommunityEntry(provider, model string, fields map[string]json.RawMessage) (Entry, bool) {
	if hasInvalidCost(fields) || costRate(fields, fieldInputCost) == nil || costRate(fields, fieldOutputCost) == nil {
		return Entry{}, false
	}
	rates, ok := communityRates(provider, fields)
	if !ok {
		return Entry{}, false
	}
	return Entry{
		Provider: provider, BillingSurface: communityBillingSurface, Region: communityRegion,
		Tier: communityTier, CanonicalModel: model, Family: model,
		EffectiveFrom: time.Unix(0, 0).UTC(), Currency: communityCurrency, Unit: communityUnit,
		ToolUnit: communityToolUnit, Rates: rates, SourceURL: CommunityTableURL,
	}, true
}

// communityRates 按 spec §4.2 的映射表取值:Anthropic 的缓存写是 5m 档,OpenAI 是通用缓存写。
func communityRates(provider string, fields map[string]json.RawMessage) (Rates, bool) {
	values := perTokenRates{
		input: costRate(fields, fieldInputCost), output: costRate(fields, fieldOutputCost),
		cacheRead: costRate(fields, fieldCacheReadCost),
	}
	write := costRate(fields, fieldCacheWriteCost)
	if provider == providerAnthropic {
		values.cacheWrite5m = write
	} else {
		values.cacheWrite = write
	}
	return values.rates()
}

func (values perTokenRates) rates() (Rates, bool) {
	var rates Rates
	slots := []struct {
		value  *big.Rat
		target **string
	}{
		{values.input, &rates.Input}, {values.output, &rates.Output}, {values.cacheRead, &rates.CacheRead},
		{values.cacheWrite, &rates.CacheWrite}, {values.cacheWrite5m, &rates.CacheWrite5m},
		{values.cacheWrite1h, &rates.CacheWrite1h},
	}
	for _, slot := range slots {
		if slot.value == nil {
			continue
		}
		text, ok := mtokRate(slot.value)
		if !ok {
			return Rates{}, false
		}
		*slot.target = &text
	}
	return rates, true
}
```

- [ ] **Step 6:最小实现 `internal/usage/pricing/community_number.go`**

```go
package pricing

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

const (
	// 原表的价格是「美元/token」的 JSON 数字;字面量过长或指数过大一律视为非法,
	// 免得 big.Rat 为 1e999999999 这类值分配巨量内存。
	maxCostLiteralBytes = 40
	maxCostExponent     = 30
	nanoUSDPerUSD       = 1_000_000_000
	nanoPerMTokUSD      = 1_000 // 1 USD/MTok = 1000 nano-USD/token
	rateDecimalPlaces   = 3
)

var jsonNull = []byte("null")

// costField 读取一个价格字段:缺失或 null 返回 (nil, true),出现但非法返回 (nil, false)。
func costField(fields map[string]json.RawMessage, name string) (*big.Rat, bool) {
	raw, found := fields[name]
	trimmed := bytes.TrimSpace(raw)
	if !found || bytes.Equal(trimmed, jsonNull) {
		return nil, true
	}
	return parseCostLiteral(string(trimmed))
}

func costRate(fields map[string]json.RawMessage, name string) *big.Rat {
	rate, _ := costField(fields, name)
	return rate
}

func hasInvalidCost(fields map[string]json.RawMessage) bool {
	for _, name := range communityCostFields {
		if _, ok := costField(fields, name); !ok {
			return true
		}
	}
	return false
}

// parseCostLiteral 按十进制字面量精确解析,不经 float64,避免 .5 边界被二进制误差带偏。
func parseCostLiteral(text string) (*big.Rat, bool) {
	if text == "" || len(text) > maxCostLiteralBytes || !numberStart(text[0]) || !exponentInRange(text) {
		return nil, false
	}
	value, ok := new(big.Rat).SetString(text)
	if !ok || value.Sign() < 0 {
		return nil, false
	}
	return value, true
}

func numberStart(first byte) bool {
	return first == '-' || (first >= '0' && first <= '9')
}

func exponentInRange(text string) bool {
	index := strings.IndexAny(text, "eE")
	if index < 0 {
		return true
	}
	exponent, err := strconv.Atoi(text[index+1:])
	return err == nil && exponent >= -maxCostExponent && exponent <= maxCostExponent
}

// mtokRate 把「美元/token」四舍五入到引擎精度(nano-USD/token),再写成 USD/MTok 字符串。
func mtokRate(perToken *big.Rat) (string, bool) {
	nano, ok := roundedRatInt64(new(big.Rat).Mul(perToken, big.NewRat(nanoUSDPerUSD, 1)))
	if !ok {
		return "", false
	}
	return decimalText(big.NewRat(nano, nanoPerMTokUSD), rateDecimalPlaces), true
}

// decimalText 输出最短的十进制写法(去掉末尾 0),与精选表的 "6.25"、"2" 同一形态。
func decimalText(value *big.Rat, places int) string {
	text := value.FloatString(places)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}
```

- [ ] **Step 7:运行,确认通过**

```bash
go test ./internal/usage/pricing/ -run 'TestParseCommunityTable|TestCommunityLookup|TestCommunityTableVersion' -count=1 -v
```
预期:7 个测试全部 PASS。

- [ ] **Step 8:变异检验(负数校验规则)**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/community_number.go 's/if !ok || value.Sign() < 0 {/if !ok {/' ./internal/usage/pricing/ 'TestParseCommunityTableCountsScopeAndDrops'
```
预期输出「变异被杀死」;测试输出里报 `report={Usable:13 Dropped:4}`(gpt-negative 与 gpt-bad-cache 都被保留)或 `invalid entry "gpt-negative" was kept`。

- [ ] **Step 9:提交**

```bash
git add internal/usage/pricing/community.go internal/usage/pricing/community_entry.go \
  internal/usage/pricing/community_number.go internal/usage/pricing/community_parse_test.go \
  internal/usage/pricing/testdata/litellm-fixture.json
git commit -m "feat(pricing): 解析 LiteLLM 社区价表并按范围过滤"
```

---

### Task 2.2: Anthropic 1h 缓存写推导与 OpenAI 272k 长上下文规则

**Files**
- Create: `internal/usage/pricing/community_long_context.go`
- Modify: `internal/usage/pricing/community_entry.go`(`communityRates` 的 anthropic 分支、`mapCommunityEntry` 的返回值)
- Test: `internal/usage/pricing/community_mapping_test.go`

**Interfaces**
- Consumes: `costRate`、`decimalText`、`above272kSuffix`、`field*` 常量(Task 2.1)
- Produces(全部 unexported):`communityLongContext(provider string, fields map[string]json.RawMessage) *LongContextRule`、`anthropicOneHourWrite(fields map[string]json.RawMessage, input *big.Rat) *big.Rat`

- [ ] **Step 1:写会失败的测试 `internal/usage/pricing/community_mapping_test.go`**

```go
package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestCommunityAnthropicOneHourWriteUsesTableOrOfficialDouble(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	opus := communityEntry(t, table, "anthropic", "claude-opus-5-5")
	if rate(opus.Rates.CacheWrite1h) != "8" {
		t.Fatalf("explicit 1h write = %q", rate(opus.Rates.CacheWrite1h))
	}
	// 原表缺 above_1hr:按官方规则取 2× input。
	fable := communityEntry(t, table, "anthropic", "claude-fable-5-1")
	if rate(fable.Rates.CacheWrite1h) != "20" || rate(fable.Rates.CacheWrite5m) != "12.5" ||
		rate(fable.Rates.CacheRead) != "0.25" || fable.LongContext != nil {
		t.Fatalf("derived fable rates = %#v", fable.Rates)
	}
}

// Anthropic 的 200k 档不论扁平与否都不进规则,按基础价计并由结果标「近似」。
func TestCommunityAnthropicIgnores200kTier(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	for _, model := range []string{"claude-sonnet-4-5", "claude-haiku-flat"} {
		entry := communityEntry(t, table, "anthropic", model)
		if entry.LongContext != nil {
			t.Errorf("%s got long-context rule %#v", model, entry.LongContext)
		}
	}
	sonnet := communityEntry(t, table, "anthropic", "claude-sonnet-4-5")
	if rate(sonnet.Rates.Input) != "3" || rate(sonnet.Rates.Output) != "15" || rate(sonnet.Rates.CacheWrite1h) != "6" {
		t.Fatalf("sonnet base rates = %#v", sonnet.Rates)
	}
}

func TestCommunityOpenAI272kRuleNeedsCleanConsistentRatios(t *testing.T) {
	table, _ := loadCommunityFixture(t)
	sol := communityEntry(t, table, "openai", "gpt-6-sol")
	want := pricing.LongContextRule{Scope: "request", ThresholdTokens: 272000,
		InputMultiplier: "2", OutputMultiplier: "1.5", Status: "active"}
	if sol.LongContext == nil || *sol.LongContext != want {
		t.Fatalf("gpt-6-sol rule = %#v", sol.LongContext)
	}
	// 比值不干净、只给了一档、缓存高档倍率与输入不一致:条目保留,规则不带。
	for _, model := range []string{"gpt-unclean", "gpt-half-tier", "gpt-cache-mismatch"} {
		entry := communityEntry(t, table, "openai", model)
		if entry.LongContext != nil || rate(entry.Rates.Input) != "2" {
			t.Errorf("%s rule=%#v input=%q", model, entry.LongContext, rate(entry.Rates.Input))
		}
	}
}
```

- [ ] **Step 2:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run 'TestCommunityAnthropic|TestCommunityOpenAI272k' -count=1
```
预期 FAIL:`explicit 1h write = ""` 和 `gpt-6-sol rule = (*pricing.LongContextRule)(nil)`。

- [ ] **Step 3:实现 `internal/usage/pricing/community_long_context.go`**

```go
package pricing

import (
	"encoding/json"
	"math/big"
)

const (
	openAILongContextThreshold      = 272_000
	longContextScopeRequest         = "request"
	longContextStatusActive         = "active"
	multiplierDecimalPlaces         = 2
	multiplierScale                 = 100
	anthropicOneHourWriteMultiplier = 2
)

// communityLongContext 只给 OpenAI 条目换算 272k 高档;Anthropic 的 200k 档一律不用
// (4.6 起官方已取消该溢价,旧模型的高档按基础价算,结果本来就标「近似」)。
func communityLongContext(provider string, fields map[string]json.RawMessage) *LongContextRule {
	if provider != providerOpenAI {
		return nil
	}
	input, ok := tierRatio(fields, fieldInputCost)
	if !ok {
		return nil
	}
	output, ok := tierRatio(fields, fieldOutputCost)
	if !ok || !cacheTierConsistent(fields, input) {
		return nil
	}
	return &LongContextRule{
		Scope: longContextScopeRequest, ThresholdTokens: openAILongContextThreshold,
		InputMultiplier:  decimalText(input, multiplierDecimalPlaces),
		OutputMultiplier: decimalText(output, multiplierDecimalPlaces),
		Status:           longContextStatusActive,
	}
}

// tierRatio 返回 272k 高档与基础价之比;任一缺失、基础价为 0 或比值不干净都不成立。
func tierRatio(fields map[string]json.RawMessage, base string) (*big.Rat, bool) {
	baseRate, highRate := costRate(fields, base), costRate(fields, base+above272kSuffix)
	if baseRate == nil || highRate == nil || baseRate.Sign() == 0 {
		return nil, false
	}
	ratio := new(big.Rat).Quo(highRate, baseRate)
	return ratio, cleanMultiplier(ratio)
}

// cleanMultiplier:官方倍率都是 2、1.5 这类不小于 1、至多两位小数的值;
// 抄写误差造成的 2.00000005 不可信,宁可不带长上下文规则。
func cleanMultiplier(ratio *big.Rat) bool {
	if ratio.Cmp(big.NewRat(1, 1)) < 0 {
		return false
	}
	return new(big.Rat).Mul(ratio, big.NewRat(multiplierScale, 1)).IsInt()
}

// cacheTierConsistent:引擎对缓存读套用输入倍率,社区表给的缓存高档必须与之相同。
func cacheTierConsistent(fields map[string]json.RawMessage, input *big.Rat) bool {
	if costRate(fields, fieldCacheReadCost+above272kSuffix) == nil {
		return true
	}
	ratio, ok := tierRatio(fields, fieldCacheReadCost)
	return ok && ratio.Cmp(input) == 0
}

// anthropicOneHourWrite:原表缺 1h 缓存写价时按官方规则取输入价的 2 倍。
func anthropicOneHourWrite(fields map[string]json.RawMessage, input *big.Rat) *big.Rat {
	if rate := costRate(fields, fieldCacheWrite1h); rate != nil {
		return rate
	}
	return new(big.Rat).Mul(input, big.NewRat(anthropicOneHourWriteMultiplier, 1))
}
```

- [ ] **Step 4:接线 `community_entry.go`**

在 `communityRates` 的 anthropic 分支里,把
```go
	if provider == providerAnthropic {
		values.cacheWrite5m = write
	} else {
```
改为
```go
	if provider == providerAnthropic {
		values.cacheWrite5m = write
		values.cacheWrite1h = anthropicOneHourWrite(fields, values.input)
	} else {
```
在 `mapCommunityEntry` 的返回值里,把
```go
		ToolUnit: communityToolUnit, Rates: rates, SourceURL: CommunityTableURL,
	}, true
```
改为
```go
		ToolUnit: communityToolUnit, Rates: rates, SourceURL: CommunityTableURL,
		LongContext: communityLongContext(provider, fields),
	}, true
```

- [ ] **Step 5:运行,确认通过**

```bash
go test ./internal/usage/pricing/ -run 'TestCommunity|TestParseCommunityTable' -count=1
```
预期 PASS。

- [ ] **Step 6:变异检验(干净比值、1h 推导)**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/community_long_context.go 's/return new(big.Rat).Mul(ratio, big.NewRat(multiplierScale, 1)).IsInt()/return true/' ./internal/usage/pricing/ 'TestCommunityOpenAI272kRuleNeedsCleanConsistentRatios'
/tmp/vibeone-mutate.sh internal/usage/pricing/community_long_context.go 's/return new(big.Rat).Mul(input, big.NewRat(anthropicOneHourWriteMultiplier, 1))/return nil/' ./internal/usage/pricing/ 'TestCommunityAnthropicOneHourWriteUsesTableOrOfficialDouble'
```
预期两条都输出「变异被杀死」。第一条报 `gpt-unclean rule=&pricing.LongContextRule{...}`,第二条报 `derived fable rates = ...`。

- [ ] **Step 7:提交**

```bash
git add internal/usage/pricing/community_long_context.go internal/usage/pricing/community_entry.go \
  internal/usage/pricing/community_mapping_test.go
git commit -m "feat(pricing): 社区价映射 1h 缓存写与 272k 长上下文规则"
```

---

### Task 2.3: 整表校验(条目下限与骤减)

**Files**
- Modify: `internal/usage/pricing/community.go`(常量块加 `communityShrinkDivisor`,文件末尾加 `ValidateCommunityReport`)
- Test: `internal/usage/pricing/community_validate_test.go`

**Interfaces**
- Produces:`func ValidateCommunityReport(report CommunityReport, previousUsable int) error`(契约扩展)。这是全仓唯一的整表校验:Batch 4 的下载校验与内置副本校验都调用它,不另写 `validateCommunityCandidate` 之类的副本,也不重新声明 `communityShrinkDivisor`。

- [ ] **Step 1:写会失败的测试 `internal/usage/pricing/community_validate_test.go`**

```go
package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestValidateCommunityReportEnforcesFloorAndShrink(t *testing.T) {
	cases := []struct {
		name     string
		usable   int
		previous int
		wantErr  bool
	}{
		{"首次拉取刚好达到下限", pricing.MinCommunityEntries, 0, false},
		{"首次拉取低于下限", pricing.MinCommunityEntries - 1, 0, true},
		{"恰好剩一半仍可接受", 60, 120, false},
		{"不足上次一半视为骤减", 59, 120, true},
		{"条目增长", 130, 120, false},
	}
	for _, test := range cases {
		err := pricing.ValidateCommunityReport(pricing.CommunityReport{Usable: test.usable}, test.previous)
		if (err != nil) != test.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", test.name, err, test.wantErr)
		}
	}
}
```

- [ ] **Step 2:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run TestValidateCommunityReport -count=1
```
预期 FAIL(编译错误):`undefined: pricing.ValidateCommunityReport`。

- [ ] **Step 3:实现**

在 `community.go` 常量块的 `communityVersionDigestChars = 12` 下方加两行:
```go
	// communityShrinkDivisor:新表可用条目不得少于上次好副本的 1/2。
	communityShrinkDivisor = 2
```
文件末尾追加:
```go
// ValidateCommunityReport 判断一张新解析的社区表能否替换现有副本;previousUsable 为 0 表示没有旧副本。
func ValidateCommunityReport(report CommunityReport, previousUsable int) error {
	if report.Usable < MinCommunityEntries {
		return fmt.Errorf("community price table has %d usable entries, need at least %d",
			report.Usable, MinCommunityEntries)
	}
	if report.Usable*communityShrinkDivisor < previousUsable {
		return fmt.Errorf("community price table shrank from %d to %d usable entries",
			previousUsable, report.Usable)
	}
	return nil
}
```

- [ ] **Step 4:运行,确认通过**

```bash
go test ./internal/usage/pricing/ -run TestValidateCommunityReport -count=1
```
预期 PASS。

- [ ] **Step 5:变异检验(两条校验规则各做一次)**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/community.go 's/if report.Usable < MinCommunityEntries {/if report.Usable < 0 {/' ./internal/usage/pricing/ TestValidateCommunityReport
/tmp/vibeone-mutate.sh internal/usage/pricing/community.go 's/if report.Usable\*communityShrinkDivisor < previousUsable {/if report.Usable < 0 {/' ./internal/usage/pricing/ TestValidateCommunityReport
```
预期两条都输出「变异被杀死」,分别报「首次拉取低于下限」和「不足上次一半视为骤减」。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/community.go internal/usage/pricing/community_validate_test.go
git commit -m "feat(pricing): 社区价表整表校验条目下限与骤减"
```

---

### Task 2.4: 统一查找入口 `ResolveWithSources` 与 `EstimateResolved`

**Files**
- Create: `internal/usage/pricing/resolve.go`
- Modify: `internal/usage/pricing/types.go`(`Result` 加 `Source`)
- Modify: `internal/usage/pricing/cost.go`(`Estimate` 改成薄包装;删除旧的 `setProvenance`)
- Modify: `internal/usage/pricing/approximation.go`(`estimateAssumptions` 加 `communityPrice`)
- Modify: `internal/usage/pricing/snapshot.go`(`(Catalog).snapshotID` → `snapshotIDFor`)
- Modify: `internal/usage/pricing/alias.go`(只改 `ResolveModel` 一个函数;`aliasTarget` 不动)
- Modify: `internal/usage/pricing/community.go`(加快照 ID 缓存)
- Test: `internal/usage/pricing/resolve_test.go`、`internal/usage/pricing/estimate_resolved_test.go`

**Interfaces**
- Consumes: `Catalog.KnowsModel`、`NormalizeModelID`、`aliasTarget(aliases map[string]string, model string) (string, bool)`(全部来自 Batch 1;`aliasTarget` 在 `alias.go`,本批不重新声明);`Catalog.LookupEffective`、`Match`、`matchesRoute`(catalog.go);`CommunityTable`(Task 2.1)
- Produces(与共享契约一致):
  - `type CostSource string`;`CostSourceNone = ""`、`CostSourceCatalog = "catalog"`、`CostSourceCommunity = "litellm"`;`const CommunityRulePrefix = "litellm+"`
  - `type Sources struct { Catalog Catalog; Community *CommunityTable }`
  - `type Resolution struct { Entry Entry; Source CostSource; Version string; Extrapolated bool; snapshotID string }`
  - `func ResolveWithSources(sources Sources, input ResolveInput) (Resolution, bool)`
  - `func EstimateResolved(sources Sources, resolution Resolution, attempt Attempt) Result`
  - `Result.Source CostSource \`json:"source,omitempty"\``
  - 包内函数 `snapshotIDFor(version string, entry Entry) string`,替换原来的 `(Catalog).snapshotID`;包内函数 `setProvenance(result *Result, resolution Resolution)`(移到 resolve.go,签名变了)

- [ ] **Step 1:写会失败的测试 `internal/usage/pricing/resolve_test.go`**

```go
package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

const curatedResolveVersion = "2026-10-09"

var resolveAt = time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)

// curatedForResolve:gpt-curated 从 6/1 起生效;gpt-gap 在 3/1..6/1 之间是价格空档。
// 社区夹具里同名的 gpt-curated / gpt-gap 标价 9,一旦被拿去兜底就能被看出来。
func curatedForResolve() pricing.Catalog {
	one, two, four := "1", "2", "4"
	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mar := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	jun := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	entry := func(model string, from time.Time, output *string) pricing.Entry {
		return pricing.Entry{Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
			CanonicalModel: model, Family: model, EffectiveFrom: from, Currency: "USD",
			Unit: "USD/MTok", ToolUnit: "USD/call", Rates: pricing.Rates{Input: &one, Output: output},
			SourceURL: "https://developers.openai.com/api/docs/models/" + model}
	}
	curated := entry("gpt-curated", jun, &four)
	curated.Aliases = []string{"gpt-curated-2026-06-01"}
	gapEarly := entry("gpt-gap", jan, &two)
	gapEarly.EffectiveTo = &mar
	return pricing.Catalog{Version: curatedResolveVersion,
		Entries: []pricing.Entry{curated, gapEarly, entry("gpt-gap", jun, &two)}}
}

func communitySources(t *testing.T) pricing.Sources {
	t.Helper()
	table, _ := loadCommunityFixture(t)
	return pricing.Sources{Catalog: curatedForResolve(), Community: &table}
}

type resolveCase struct {
	name             string
	provider, model  string
	surface          string
	at               time.Time
	aliases          map[string]string
	noCommunity      bool
	wantFound        bool
	wantSource       pricing.CostSource
	wantModel        string
	wantExtrapolated bool
}

func TestResolveWithSourcesLookupOrder(t *testing.T) {
	april := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	may := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	cases := []resolveCase{
		{name: "精选认识的模型永远用精选价", provider: "openai", model: "gpt-curated",
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "早于精选起始日按精选外推", provider: "openai", model: "gpt-curated", at: may,
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated", wantExtrapolated: true},
		{name: "价格空档不拿社区价兜底", provider: "openai", model: "gpt-gap", at: april},
		{name: "别名指向精选", provider: "openai", model: "my-alias", aliases: map[string]string{"my-alias": "gpt-curated"},
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "已配别名但目标在空档也不兜底", provider: "openai", model: "gpt-6-sol", at: april,
			aliases: map[string]string{"gpt-6-sol": "gpt-gap"}},
		{name: "精选不认识时用社区价", provider: "openai", model: "gpt-6-sol",
			wantFound: true, wantSource: pricing.CostSourceCommunity, wantModel: "gpt-6-sol"},
		{name: "社区查找走前缀归一化", provider: "openai", model: "chatgpt/gpt-6-sol",
			wantFound: true, wantSource: pricing.CostSourceCommunity, wantModel: "gpt-6-sol"},
		{name: "精选查找走前缀归一化", provider: "openai", model: "openai/gpt-curated",
			wantFound: true, wantSource: pricing.CostSourceCatalog, wantModel: "gpt-curated"},
		{name: "provider 不匹配不兜底", provider: "anthropic", model: "gpt-6-sol"},
		{name: "计费面不匹配不兜底", provider: "openai", model: "gpt-6-sol", surface: "subscription"},
		{name: "没有社区表时与原来一致", provider: "openai", model: "gpt-6-sol", noCommunity: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) { assertResolution(t, communitySources(t), test) })
	}
}

func assertResolution(t *testing.T, sources pricing.Sources, test resolveCase) {
	t.Helper()
	if test.noCommunity {
		sources.Community = nil
	}
	input := pricing.ResolveInput{Provider: test.provider, BillingSurface: "api", Model: test.model,
		At: resolveAt, Aliases: test.aliases}
	if test.surface != "" {
		input.BillingSurface = test.surface
	}
	if !test.at.IsZero() {
		input.At = test.at
	}
	resolution, found := pricing.ResolveWithSources(sources, input)
	if found != test.wantFound {
		t.Fatalf("found=%v want %v (resolution=%#v)", found, test.wantFound, resolution)
	}
	if !found {
		return
	}
	wantVersion := curatedResolveVersion
	if test.wantSource == pricing.CostSourceCommunity {
		wantVersion = sources.Community.Version
	}
	if resolution.Source != test.wantSource || resolution.Entry.CanonicalModel != test.wantModel ||
		resolution.Extrapolated != test.wantExtrapolated || resolution.Version != wantVersion {
		t.Fatalf("resolution = %#v", resolution)
	}
}
```

- [ ] **Step 2:写会失败的测试 `internal/usage/pricing/estimate_resolved_test.go`**

```go
package pricing_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"cursor/internal/usage/pricing"
)

type communityEstimateCase struct {
	name, provider, model string
	usage                 pricing.TokenBreakdown
	requestInput          int64
	wantRule              string
	wantMicro             int64
}

func TestEstimateResolvedMarksCommunityPrices(t *testing.T) {
	sources := communitySources(t)
	cases := []communityEstimateCase{
		{"超阈值走倍率", "openai", "gpt-6-sol", known(1_000_000, 0, 0, 0, 0, 0, 0), 1_000_000,
			"litellm+request_input_gt_272000", 4_000_000},
		{"阈值内基础档", "openai", "gpt-6-sol", known(1_000_000, 0, 0, 0, 0, 0, 0), 100,
			"litellm+base", 2_000_000},
		{"Anthropic 1h 缓存写", "anthropic", "claude-opus-5-5", known(1_000_000, 0, 0, 0, 1_000_000, 0, 0), 100,
			"litellm+base", 12_000_000},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := estimateWithSources(t, sources, test)
			if !result.Coverage || result.CostMicroUSD == nil || *result.CostMicroUSD != test.wantMicro ||
				result.Rule != test.wantRule || result.Confidence != pricing.ConfidenceApproximate ||
				result.Source != pricing.CostSourceCommunity || result.CatalogVersion != sources.Community.Version ||
				result.SourceURL != pricing.CommunityTableURL {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func estimateWithSources(t *testing.T, sources pricing.Sources, test communityEstimateCase) pricing.Result {
	t.Helper()
	resolution, found := pricing.ResolveWithSources(sources, pricing.ResolveInput{
		Provider: test.provider, BillingSurface: "api", Model: test.model, At: resolveAt,
	})
	if !found {
		t.Fatalf("%s/%s unresolved", test.provider, test.model)
	}
	requestInput := test.requestInput
	return pricing.EstimateResolved(sources, resolution, pricing.Attempt{
		Provider: test.provider, BillingSurface: "api", Model: test.model, At: resolveAt, Usage: test.usage,
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestInput},
	})
}

func TestEstimateResolvedKeepsCuratedExactAndUnpricedShape(t *testing.T) {
	sources := communitySources(t)
	curated := estimateWithSources(t, sources, communityEstimateCase{provider: "openai", model: "gpt-curated",
		usage: known(1_000_000, 0, 0, 0, 0, 0, 0)})
	if curated.Rule != "base" || curated.Confidence != pricing.ConfidenceExact ||
		curated.Source != pricing.CostSourceCatalog || curated.CatalogVersion != curatedResolveVersion ||
		curated.CostMicroUSD == nil || *curated.CostMicroUSD != 1_000_000 {
		t.Fatalf("curated result = %#v", curated)
	}
	unpriced := pricing.EstimateResolved(sources, pricing.Resolution{}, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", At: resolveAt,
	})
	if unpriced.Rule != "model_unpriced" || unpriced.Source != pricing.CostSourceNone || unpriced.Coverage ||
		unpriced.Confidence != pricing.ConfidenceUnknown || unpriced.CatalogVersion != curatedResolveVersion {
		t.Fatalf("unpriced result = %#v", unpriced)
	}
}

// 拒算路径保留原始原因,不加 litellm+ 前缀(与外推前缀同一口径),来源仍标社区。
func TestEstimateResolvedCommunityRejectionKeepsReason(t *testing.T) {
	sources := communitySources(t)
	result := estimateWithSources(t, sources, communityEstimateCase{provider: "anthropic",
		model: "claude-opus-5-5", usage: pricing.TokenBreakdown{InputNonCached: tokens(10)}})
	if result.Rule != "canonical_usage_unknown" || result.Coverage ||
		result.Source != pricing.CostSourceCommunity || result.Confidence != pricing.ConfidenceUnknown {
		t.Fatalf("rejection = %#v", result)
	}
}

// 快照外键守护:冻结进 attempt 的 PricingSnapshotID 必须等于 runtime 按
// {catalogVersion: resolution.Version, entry: resolution.Entry} 写出的快照 ID。
func TestEstimateResolvedSnapshotIDMatchesPublicSnapshotDocument(t *testing.T) {
	sources := communitySources(t)
	for _, model := range []string{"gpt-6-sol", "gpt-curated"} {
		input := pricing.ResolveInput{Provider: "openai", BillingSurface: "api", Model: model, At: resolveAt}
		resolution, found := pricing.ResolveWithSources(sources, input)
		if !found {
			t.Fatalf("%s unresolved", model)
		}
		result := pricing.EstimateResolved(sources, resolution, pricing.Attempt{Provider: "openai",
			BillingSurface: "api", Model: model, At: resolveAt, Usage: known(1, 0, 0, 0, 0, 0, 0)})
		payload, err := json.Marshal(struct {
			CatalogVersion string        `json:"catalogVersion"`
			Entry          pricing.Entry `json:"entry"`
		}{resolution.Version, resolution.Entry})
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
		if result.PricingSnapshotID != want || result.CanonicalModel != resolution.Entry.CanonicalModel {
			t.Fatalf("%s snapshot=%q want %q", model, result.PricingSnapshotID, want)
		}
	}
}
```

- [ ] **Step 3:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run 'TestResolveWithSources|TestEstimateResolved' -count=1
```
预期 FAIL(编译错误):`undefined: pricing.ResolveWithSources`、`undefined: pricing.CostSourceCatalog`、`result.Source undefined`。

- [ ] **Step 4:`types.go` 加字段**

在 `Result` 结构体里,`SourceURL         string     \`json:"sourceUrl,omitempty"\`` 这一行之后加一行(gofmt 会重排对齐):
```go
	Source            CostSource `json:"source,omitempty"`
```

- [ ] **Step 5:`snapshot.go` 改成按版本计算**

把整个 `func (catalog Catalog) snapshotID(entry Entry) string { ... }`(文件里唯一的函数)替换为:
```go
// snapshotIDFor 按「版本 + 规范化条目」算快照 ID;社区价的版本是 litellm:<sha 前 12 位>。
// runtime 的 buildPricingSnapshot 用同一份文档重算并校验,两边必须逐字节一致。
func snapshotIDFor(version string, entry Entry) string {
	normalized := cloneEntry(entry)
	normalized.Region = normalizedRegion(normalized.Region)
	normalized.Tier = normalizedTier(normalized.Tier)
	normalized.EffectiveFrom = normalized.EffectiveFrom.UTC()
	if normalized.EffectiveTo != nil {
		value := normalized.EffectiveTo.UTC()
		normalized.EffectiveTo = &value
	}
	sort.Strings(normalized.Aliases)
	sort.Strings(normalized.SourceURLs)
	payload, err := json.Marshal(snapshotDocument{CatalogVersion: version, Entry: normalized})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("sha256:%x", sum)
}
```
旧方法唯一的调用方是 cost.go 的旧 `setProvenance`,Step 8 会删掉它。Batch 1 没有调用 `.snapshotID(`。

- [ ] **Step 6:`community.go` 加快照 ID 缓存**

`CommunityTable` 结构体在 `entries   map[communityKey]Entry` 下面加一行(gofmt 会把四个字段重新对齐成 `entries     map[communityKey]Entry`,改完跑一次 `gofmt -w internal/usage/pricing/community.go`):
```go
	snapshotIDs map[communityKey]string
```
`newCommunityTable` 的返回值改为:
```go
	return CommunityTable{
		Version:   CommunityVersionPrefix + digest[:communityVersionDigestChars],
		SourceURL: CommunityTableURL, SHA256: digest,
		entries: make(map[communityKey]Entry), snapshotIDs: make(map[communityKey]string),
	}
```
`add` 和 `Lookup` 两个函数整体替换为:
```go
// add 在建索引时就算好快照 ID:社区表常驻内存,逐次摄入不再重复序列化与哈希。
func (table *CommunityTable) add(entry Entry) {
	key := communityKey{provider: entry.Provider, model: entry.CanonicalModel}
	table.entries[key] = entry
	table.snapshotIDs[key] = snapshotIDFor(table.Version, entry)
}

// Lookup 按 provider + 归一化模型名精确匹配;nil 表视为空表。
func (table *CommunityTable) Lookup(provider, model string) (Entry, bool) {
	entry, _, found := table.lookup(provider, model)
	return entry, found
}

func (table *CommunityTable) lookup(provider, model string) (Entry, string, bool) {
	if table == nil {
		return Entry{}, "", false
	}
	key := communityKey{provider: provider, model: NormalizeModelID(model)}
	entry, found := table.entries[key]
	if !found {
		return Entry{}, "", false
	}
	return cloneEntry(entry), table.snapshotIDs[key], true
}
```

- [ ] **Step 7:新建 `internal/usage/pricing/resolve.go`**

`aliasTarget` 已由 Batch 1 放在 `alias.go`,**这里不要再声明它**,只调用。

```go
package pricing

// CostSource 标记一次定价用的价格表,原样落进 attempt 的 cost_source。
type CostSource string

const (
	CostSourceNone      CostSource = ""
	CostSourceCatalog   CostSource = "catalog"
	CostSourceCommunity CostSource = "litellm"
	// CommunityRulePrefix 加在社区价结果的 Rule 前,排错时一眼看出这是近似价。
	CommunityRulePrefix = "litellm+"

	ruleModelUnpriced = "model_unpriced"
)

// Sources 是一次定价可用的全部价格表;Community 为 nil 时只按精选表计价。
type Sources struct {
	Catalog   Catalog
	Community *CommunityTable
}

// Resolution 是唯一查找入口的结果。摄入、补价、current 投影、未定价队列都走它,
// 冻结进 attempt 的快照 ID 与写入的快照因此指向同一条目。
type Resolution struct {
	Entry        Entry
	Source       CostSource
	Version      string
	Extrapolated bool
	snapshotID   string
}

// ResolveWithSources 依次查:精选表(精确 / 外推)→ 用户别名 → 社区表。
// 社区表只给精选表完全不认识的模型兜底;精选表认识但落在价格空档时宁可不定价。
func ResolveWithSources(sources Sources, input ResolveInput) (Resolution, bool) {
	if match, found := resolveCurated(sources.Catalog, input); found {
		return Resolution{Entry: match.Entry, Source: CostSourceCatalog,
			Version: sources.Catalog.Version, Extrapolated: match.Extrapolated}, true
	}
	if !communityEligible(sources, input) {
		return Resolution{}, false
	}
	entry, snapshotID, found := sources.Community.lookup(input.Provider, input.Model)
	if !found || entry.BillingSurface != input.BillingSurface || !matchesRoute(entry, input.Region, input.Tier) {
		return Resolution{}, false
	}
	return Resolution{Entry: entry, Source: CostSourceCommunity,
		Version: sources.Community.Version, snapshotID: snapshotID}, true
}

// communityEligible:精选表认识该模型名(含价格空档),或用户已为它配了别名时,不拿社区价顶替。
func communityEligible(sources Sources, input ResolveInput) bool {
	if sources.Community == nil || sources.Catalog.KnowsModel(input.Provider, input.Model) {
		return false
	}
	_, aliased := aliasTarget(input.Aliases, input.Model)
	return !aliased
}

// resolveCurated 与 Batch 1 的 ResolveModel 逐行等价:LookupEffective 内部已按
// NormalizeModelID 比较模型名(matchesLookupRoute),这里不再重复归一化。
func resolveCurated(catalog Catalog, input ResolveInput) (Match, bool) {
	lookup := LookupInput{Provider: input.Provider, BillingSurface: input.BillingSurface,
		Model: input.Model, Region: input.Region, Tier: input.Tier, At: input.At}
	if match, found := catalog.LookupEffective(lookup); found {
		return match, true
	}
	target, found := aliasTarget(input.Aliases, input.Model)
	if !found {
		return Match{}, false
	}
	lookup.Model = target
	return catalog.LookupEffective(lookup)
}

// EstimateResolved 按已解析的条目计价;精选与社区两路共用同一套计算。
func EstimateResolved(sources Sources, resolution Resolution, attempt Attempt) Result {
	if resolution.Source == CostSourceNone {
		return Result{CatalogVersion: sources.Catalog.Version, Confidence: ConfidenceUnknown, Rule: ruleModelUnpriced}
	}
	result := Result{Confidence: ConfidenceUnknown}
	setProvenance(&result, resolution)
	entry := resolution.Entry
	attempt = canonicalizeUsageShape(entry, attempt)
	if rule := rejectionRule(entry, attempt); rule != "" {
		result.Rule = rule
		return result
	}
	factors, rule, known := multipliers(entry, attempt.Context)
	result.Rule = rule
	if !known {
		return result
	}
	priced := priceKnownAttempt(pricedAttempt{result: result, entry: entry, attempt: attempt, factors: factors})
	return estimateAssumptions{
		extrapolatedPrice:  resolution.Extrapolated,
		assumedBaseContext: rule == ruleLongContextAssumedBase,
		communityPrice:     resolution.Source == CostSourceCommunity,
	}.apply(priced)
}

// rejectionRule 返回拒算原因;空串表示可以继续计价。判定顺序与改造前的 Estimate 一致
// (hasOfficialRate 只看条目,放在 canonicalizeUsageShape 之后结果不变)。
func rejectionRule(entry Entry, attempt Attempt) string {
	switch {
	case !hasOfficialRate(entry.Rates):
		return "rate_unavailable"
	case !validUsage(attempt):
		return "invalid_token_usage"
	case !validLongContextDimensions(attempt.Context):
		return "invalid_long_context_dimension"
	case !requiredUsageKnown(entry, attempt):
		return "canonical_usage_unknown"
	case !toolUsagePriced(entry.Rates.Tool, attempt.ToolCalls):
		return "rate_unavailable"
	}
	return ""
}

func setProvenance(result *Result, resolution Resolution) {
	entry := resolution.Entry
	result.CatalogVersion = resolution.Version
	result.Source = resolution.Source
	result.PricingSnapshotID = resolution.snapshotID
	if result.PricingSnapshotID == "" {
		result.PricingSnapshotID = snapshotIDFor(resolution.Version, entry)
	}
	result.CanonicalModel = entry.CanonicalModel
	result.Family = entry.Family
	result.SourceURL = entry.SourceURL
	result.Rule = "base"
}
```

确认 `aliasTarget` 只有一份:
```bash
grep -n "func aliasTarget" internal/usage/pricing/*.go
```
预期只有一行,位于 `internal/usage/pricing/alias.go`。

- [ ] **Step 8:`cost.go` 的 Estimate 改成薄包装,并删掉旧 `setProvenance`**

把从 `// Estimate computes one attempt without mutating the catalog or older results.` 开始、到 `}.apply(priced)` 之后那个 `}` 为止的整个 `Estimate` 函数替换为:
```go
// Estimate computes one attempt without mutating the catalog or older results.
// 只查精选表、不看别名;与 ResolveModel 共用 ResolveWithSources,保证落在同一条目上。
func Estimate(catalog Catalog, attempt Attempt) Result {
	sources := Sources{Catalog: catalog}
	resolution, _ := ResolveWithSources(sources, ResolveInput{
		Provider: attempt.Provider, BillingSurface: attempt.BillingSurface, Region: attempt.Region,
		Tier: attempt.Tier, Model: attempt.Model, At: attempt.At,
	})
	return EstimateResolved(sources, resolution, attempt)
}
```
再把下面这个函数整段删除(新的 `setProvenance(result *Result, resolution Resolution)` 已在 resolve.go,不删会报 redeclared):
```go
func setProvenance(result *Result, catalog Catalog, entry Entry) {
	result.PricingSnapshotID = catalog.snapshotID(entry)
	result.CanonicalModel = entry.CanonicalModel
	result.Family = entry.Family
	result.SourceURL = entry.SourceURL
	result.Rule = "base"
}
```
确认:
```bash
grep -rn "snapshotID(\|snapshotIDFor(\|func setProvenance" internal/usage/pricing/ --include='*.go'
```
预期正好 4 行:`snapshot.go` 的 `func snapshotIDFor(`、`community.go` 的 `snapshotIDFor(table.Version, entry)`、`resolve.go` 的 `func setProvenance(result *Result, resolution Resolution)` 与 `snapshotIDFor(resolution.Version, entry)`;没有任何 `snapshotID(` 命中(旧方法已删)。

(cost.go 原来就有 356 行,超过 300 行的上限;本步净减约 40 行。剩下的超限是存量问题,本批不顺手拆分。)

- [ ] **Step 9:`approximation.go` 加社区价标记**

把从 `// estimateAssumptions 记录本次定价里` 开始到文件末尾的内容(结构体、`apply`、`any`)替换为:
```go
// estimateAssumptions 记录本次定价里「目录没直说、由我们兜底」的让步。
type estimateAssumptions struct {
	extrapolatedPrice  bool // 调用早于目录最早条目,按最早已知价外推
	assumedBaseContext bool // 长上下文维度未知,按未超阈值处理
	communityPrice     bool // 精选表不认识该模型,按 LiteLLM 社区价估算
}

// apply 只在真的算出金额(或区间)时生效:给 Rule 加可检索前缀并降级置信度。
// 拒算路径保留原本的 rejection reason——加前缀只会干扰排错。
func (assumptions estimateAssumptions) apply(result Result) Result {
	if !assumptions.any() || result.CostNanoUSD == nil && result.CostRange == nil {
		return result
	}
	if assumptions.extrapolatedPrice {
		// assumedBaseContext 已经由 multipliers 写进 Rule 本体,这里只补前缀。
		result.Rule = ruleExtrapolatedEarliest + ruleAssumptionSeparator + result.Rule
	}
	if assumptions.communityPrice {
		result.Rule = CommunityRulePrefix + result.Rule
	}
	if result.Confidence == ConfidenceExact {
		// ConfidenceLower 之类更具体的档已说明了不确定性来源,不覆盖。
		result.Confidence = ConfidenceApproximate
	}
	return result
}

func (assumptions estimateAssumptions) any() bool {
	return assumptions.extrapolatedPrice || assumptions.assumedBaseContext || assumptions.communityPrice
}
```

- [ ] **Step 10:`alias.go` 的 ResolveModel 改成薄包装**

按函数名定位。把 Batch 1 合入后的 `ResolveModel`(从 `// ResolveModel checks official IDs/aliases first, then user alias targets.` 这行注释开始,到函数体结束的 `return match.Entry, found` 与其后的 `}`)整体替换为下面这段。紧随其后的 `aliasTarget`(Batch 1 Task 1.1)原样保留:
```go
// ResolveModel 只查精选表(官方 ID / 别名 / 用户别名)。必须与 Estimate 共用
// ResolveWithSources:早于目录起始日时两边要落在同一条目上,否则冻结进 attempt 的
// pricing_snapshot_id 会指向一条没被写入的快照,外键拒绝插入。
func ResolveModel(catalog Catalog, input ResolveInput) (Entry, bool) {
	resolution, found := ResolveWithSources(Sources{Catalog: catalog}, input)
	return resolution.Entry, found
}
```

- [ ] **Step 11:运行,确认通过,并跑整包回归**

```bash
go test ./internal/usage/pricing/ -run 'TestResolveWithSources|TestEstimateResolved' -count=1 -v
go test ./internal/usage/pricing/ -count=1
```
预期两条都 PASS。已有的 `TestResolveModelAndEstimateAgreeOnExtrapolatedEntry`、`TestEstimateApproximationContract`、`TestResolveModelAliasKeepsProviderAndRouteIdentity`,以及 Batch 1 的 `TestResolveModelMatchesAliasWithRoutePrefix`、`TestLookupNormalizesRoutePrefixes`、`TestKnowsModelIgnoresTimeButNotProvider`,都不改一行仍然 PASS,说明精选路径没有行为变化。`internal/usage/runtime` 此时仍用旧签名调用 `pricing.ResolveModel` / `pricing.Estimate`,签名没变,所以也能编译。

- [ ] **Step 12:变异检验(精选优先、价格空档不兜底)**

```bash
# 变异一:精选命中后仍让社区表参与 → 「精选认识的模型永远用精选价」「早于精选起始日按精选外推」应红
/tmp/vibeone-mutate.sh internal/usage/pricing/resolve.go 's/if match, found := resolveCurated(sources.Catalog, input); found {/if match, found := resolveCurated(sources.Catalog, input); found \&\& sources.Community == nil {/' ./internal/usage/pricing/ 'TestResolveWithSourcesLookupOrder'
# 变异二:去掉 KnowsModel 判断 → 「价格空档不拿社区价兜底」应红
/tmp/vibeone-mutate.sh internal/usage/pricing/resolve.go 's/if sources.Community == nil || sources.Catalog.KnowsModel(input.Provider, input.Model) {/if sources.Community == nil {/' ./internal/usage/pricing/ 'TestResolveWithSourcesLookupOrder'
```
预期两条都输出「变异被杀死」,失败的子测试名与注释一致。

- [ ] **Step 13:提交**

```bash
git add internal/usage/pricing/resolve.go internal/usage/pricing/types.go internal/usage/pricing/cost.go \
  internal/usage/pricing/approximation.go internal/usage/pricing/snapshot.go internal/usage/pricing/alias.go \
  internal/usage/pricing/community.go internal/usage/pricing/resolve_test.go \
  internal/usage/pricing/estimate_resolved_test.go
git commit -m "feat(pricing): 精选与社区价共用统一查找入口"
```

---

### Task 2.5: 设置页未定价队列共用查找入口

**Files**
- Modify: `internal/usage/pricing/alias.go`(按函数名改 `BuildPricingSettingsView`、`unresolvedModels`;新增 `BuildPricingSettingsViewFromSources`;`withoutSupersededAliases` 原样保留)
- Test: `internal/usage/pricing/settings_sources_test.go`

**Interfaces**
- Consumes: `withoutSupersededAliases(catalog Catalog, at time.Time, aliases map[string]string) map[string]string`(Batch 1 Task 1.4)
- Produces:`func BuildPricingSettingsViewFromSources(sources Sources, input SettingsProjectionInput) (PricingSettingsView, error)`(契约扩展);`BuildPricingSettingsView(catalog, input)` 保留为 `Sources{Catalog: catalog}` 的包装;`unresolvedModels(sources Sources, input SettingsProjectionInput) []UnknownModel`
- 下游锚点:Batch 4 Task 4.8 在 `BuildPricingSettingsViewFromSources` 的 `view := PricingSettingsView{...}` 字面量里加社区字段(取 `input.CommunityStatus` 与 `sources.Community`),在 `unresolvedModels(sources, input)` 的 `if !found {` 分支里加原因码。本批保持这两处的写法,方便它照抄。

- [ ] **Step 1:写会失败的测试 `internal/usage/pricing/settings_sources_test.go`**

```go
package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

func TestSettingsUnknownQueueExcludesCommunityPricedModels(t *testing.T) {
	sources := communitySources(t)
	input := pricing.SettingsProjectionInput{At: resolveAt, UnknownModels: []pricing.UnknownModel{
		{Provider: "openai", BillingSurface: "api", Model: "gpt-6-sol", Count: 40},
		{Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", Count: 7},
	}}
	view, err := pricing.BuildPricingSettingsViewFromSources(sources, input)
	if err != nil {
		t.Fatal(err)
	}
	if view.CatalogVersion != curatedResolveVersion || len(view.UnknownQueue) != 1 ||
		view.UnknownQueue[0].Model != "gpt-5.3-codex-spark" || view.UnknownQueue[0].Count != 7 {
		t.Fatalf("unknown queue = %#v", view.UnknownQueue)
	}
	catalogOnly, err := pricing.BuildPricingSettingsView(sources.Catalog, input)
	if err != nil || len(catalogOnly.UnknownQueue) != 2 {
		t.Fatalf("catalog-only queue = %#v err=%v", catalogOnly.UnknownQueue, err)
	}
}

// Batch 1 的规则不能因换入口丢失:键已是官方模型名(按归一化比较)的别名先去掉,再校验与投影。
func TestSettingsFromSourcesDropsSupersededAliasesFirst(t *testing.T) {
	view, err := pricing.BuildPricingSettingsViewFromSources(communitySources(t), pricing.SettingsProjectionInput{
		At: resolveAt, Aliases: map[string]string{"openai/gpt-curated": "gpt-gap", "my-sol": "gpt-curated"},
	})
	if err != nil || len(view.Aliases) != 1 || view.Aliases[0].Alias != "my-sol" {
		t.Fatalf("aliases=%#v err=%v", view.Aliases, err)
	}
}
```

- [ ] **Step 2:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run 'TestSettingsUnknownQueueExcludesCommunityPricedModels|TestSettingsFromSourcesDropsSupersededAliasesFirst' -count=1
```
预期 FAIL(编译错误):`undefined: pricing.BuildPricingSettingsViewFromSources`。

- [ ] **Step 3:实现**

按函数名定位。把 Batch 1 合入后的 `BuildPricingSettingsView`(从 `// BuildPricingSettingsView projects catalog state without changing providers.` 开始,到 `return view, nil` 之后的 `}` 为止)整体替换为下面两个函数。紧随其后的 `withoutSupersededAliases` 原样保留。`input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)` 这一行一个字符都不改,Batch 1 Task 1.4 Step 5 的变异命令仍按这行文本定位:
```go
// BuildPricingSettingsView projects catalog state without changing providers.
func BuildPricingSettingsView(catalog Catalog, input SettingsProjectionInput) (PricingSettingsView, error) {
	return BuildPricingSettingsViewFromSources(Sources{Catalog: catalog}, input)
}

// BuildPricingSettingsViewFromSources 与 BuildPricingSettingsView 相同,但未定价队列
// 与摄入共用 ResolveWithSources:社区价能算出的模型不再出现在队列里。
func BuildPricingSettingsViewFromSources(sources Sources, input SettingsProjectionInput) (PricingSettingsView, error) {
	if input.At.IsZero() {
		return PricingSettingsView{}, fmt.Errorf("pricing projection time is required")
	}
	catalog := sources.Catalog
	input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)
	if err := ValidateAliasesAgainstCatalog(catalog, input.At, input.Aliases); err != nil {
		return PricingSettingsView{}, err
	}
	view := PricingSettingsView{
		CatalogVersion: catalog.Version,
		EffectiveAt:    input.At.UTC(),
		OfficialModels: currentModelOptions(catalog, input.At),
		Aliases:        sortedAliasMappings(input.Aliases),
		UnknownQueue:   unresolvedModels(sources, input),
	}
	return view, nil
}
```
把 `func unresolvedModels(catalog Catalog, input SettingsProjectionInput) []UnknownModel { ... }` 整个函数替换为:
```go
func unresolvedModels(sources Sources, input SettingsProjectionInput) []UnknownModel {
	unknown := make([]UnknownModel, 0, len(input.UnknownModels))
	for _, model := range input.UnknownModels {
		_, found := ResolveWithSources(sources, ResolveInput{
			Provider: model.Provider, BillingSurface: model.BillingSurface,
			Region: model.Region, Tier: model.Tier, Model: model.Model,
			At: input.At, Aliases: input.Aliases,
		})
		if !found {
			unknown = append(unknown, model)
		}
	}
	sort.Slice(unknown, func(i, j int) bool { return unknownKey(unknown[i]) < unknownKey(unknown[j]) })
	return unknown
}
```

- [ ] **Step 4:运行,确认通过**

```bash
go test ./internal/usage/pricing/ -count=1
```
预期 PASS,包括 `TestBuildPricingSettingsViewProjectsCatalogAliasesAndUnknownQueue`,以及 Batch 1 的 `TestAliasKeysNamingOfficialIdentifiersAreDropped`、`TestAliasKeysNamingFutureOfficialIdentifiersAreDropped`、`TestAliasForNewlyCatalogedModelDoesNotBreakSettings`、`TestUnknownQueueDropsPrefixedOfficialModels`。

- [ ] **Step 5:变异检验(别名剔除必须在新入口里生效)**

```bash
/tmp/vibeone-mutate.sh internal/usage/pricing/alias.go 's/input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)/_ = withoutSupersededAliases/' ./internal/usage/pricing/ 'TestSettingsFromSourcesDropsSupersededAliasesFirst|TestAliasKeysNaming|TestAliasForNewlyCatalogedModel'
```
预期输出「变异被杀死」:`TestSettingsFromSourcesDropsSupersededAliasesFirst` 报 `aliases=[...my-sol... openai/gpt-curated...] err=<nil>`;Batch 1 的三个测试(`TestAliasKeysNamingOfficialIdentifiersAreDropped`、`TestAliasKeysNamingFutureOfficialIdentifiersAreDropped`、`TestAliasForNewlyCatalogedModelDoesNotBreakSettings`)都报 `catalog update is incompatible with aliases`,第一个另带 `broke the settings projection`。

- [ ] **Step 6:提交**

```bash
git add internal/usage/pricing/alias.go internal/usage/pricing/settings_sources_test.go
git commit -m "feat(pricing): 未定价队列排除社区价已覆盖的模型"
```

---

### Task 2.6: runtime 切换到统一入口,`CurrentCommunity` 先返回 nil

**Files**
- Create: `internal/usage/pricing/community_current.go`
- Test: `internal/usage/pricing/community_current_test.go`(package pricing,复用 `currentCatalogUpdater`)
- Modify: `internal/usage/runtime/pricing.go`(`CatalogRuntime`、`currentPricingProjector`、`Project` 到 `projectCatalogAttempt`)
- Modify: `internal/usage/runtime/priced_ingest_batch.go`(`priceIngestBatch`、`priceAttempt`)
- Modify: `internal/usage/runtime/reprice.go`(Batch 1 的版本,4 处精确替换)
- Modify: `internal/usage/runtime/pricing_test.go`(`catalogRuntimeStub`)
- Modify: `internal/usage/runtime/codex_coverage_test.go:32`(现有测试)
- Modify: `internal/usage/runtime/haiku_prompt_length_test.go`(Batch 1 Task 1.5)
- Modify: `internal/usage/runtime/reprice_corrections_test.go`(Batch 1 Task 1.8,`frozenUnderStaleCatalog`)
- Test: `internal/usage/runtime/pricing_community_test.go`

**Interfaces**
- Produces:
  - `func (updater *pricing.Updater) CurrentCommunity(ctx context.Context) (*pricing.CommunityTable, error)`(本批:ctx 结束时返回 ctx.Err(),否则 `nil, nil`)
  - `CatalogRuntime` 接口新增 `CurrentCommunity(context.Context) (*pricing.CommunityTable, error)`
  - `func (adapter *Pricing) currentSources(ctx context.Context) (pricing.Sources, error)`
  - `func pricingResolveInput(input pricing.Attempt, aliases map[string]string) pricing.ResolveInput`
  - `func priceAttempt(sources pricing.Sources, aliases map[string]string, attempt *usage.NetworkAttempt) (usage.PricingSnapshot, bool, error)`
  - `func projectCatalogAttempt(ctx context.Context, sources pricing.Sources, aliases map[string]string, attempt usage.NetworkAttempt) (*int64, bool, error)`
  - `repricePage` 的字段 `catalog pricing.Catalog` 改为 `sources pricing.Sources`
- Consumes: `pricing.ResolveWithSources`、`pricing.EstimateResolved`、`pricing.BuildPricingSettingsViewFromSources`;Batch 1 的 `RepriceStored(ctx, repo RepriceStore, scope RepriceScope)`、`repriceSelector`、`applyRepricePage`、`repriceStoreStub`(reprice_test.go)
- 下游锚点:Batch 3 Task 3.7 改 `repriceSelector` / `applyRepricePage` 时,以 Step 9 末尾列出的「改后代码」为准;Batch 4 Task 4.9 在 `Project` 的 `sources, err := adapter.currentSources(ctx)` 错误分支之后插入 `CommunityStatus`,社区表直接用 `sources.Community`,不再单独调 `CurrentCommunity`。

- [ ] **Step 1:写会失败的测试 `internal/usage/pricing/community_current_test.go`**

```go
package pricing

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// 下载与内置副本在 Batch 4 接入;在那之前生产路径不得凭空出现社区价。
// Batch 4 删掉桩之后,没有配置拉取器的 Updater 仍返回 nil,本测试继续成立。
func TestUpdaterCurrentCommunityIsAbsentUntilFetcherLands(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	table, err := updater.CurrentCommunity(context.Background())
	if err != nil || table != nil {
		t.Fatalf("community=%v err=%v", table, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := updater.CurrentCommunity(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx err = %v", err)
	}
}
```

- [ ] **Step 2:写会失败的测试 `internal/usage/runtime/pricing_community_test.go`**

```go
package runtime

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const communityRuntimeTable = `{
	"community-model": {"litellm_provider": "openai", "mode": "chat",
		"input_cost_per_token": 3e-06, "output_cost_per_token": 1.2e-05},
	"official-model": {"litellm_provider": "openai", "mode": "chat",
		"input_cost_per_token": 9e-06, "output_cost_per_token": 9e-06}
}`

func communityTableForTest(t *testing.T) *pricing.CommunityTable {
	t.Helper()
	table, report, err := pricing.ParseCommunityTable([]byte(communityRuntimeTable))
	if err != nil || report.Usable != 2 {
		t.Fatalf("community fixture report=%+v err=%v", report, err)
	}
	return &table
}

func communityPricing(t *testing.T) *Pricing {
	t.Helper()
	adapter, err := NewPricing(&catalogRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityTableForTest(t)})
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

// 真实 store 入库:社区价快照必须通过 usage 的快照校验与外键,冻结价按 $3/MTok。
func TestPricedIngestFreezesCommunityPriceWithStoredSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	ingest, err := NewPricedIngest(db, communityPricing(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(ctx, pricedIngestBatch("community-model")); err != nil {
		t.Fatal(err)
	}
	detail, err := db.GetRequest(ctx, "request-priced", nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt := detail.Attempts[0]
	if !attempt.CostCovered || attempt.CostMicroUSD == nil || *attempt.CostMicroUSD != 3_000_000 ||
		attempt.CostFormula != pricing.CommunityRulePrefix+"base" || attempt.PricingSnapshotID == "" {
		t.Fatalf("community attempt = %#v", attempt)
	}
}

func TestPricedIngestPrefersCuratedAndVersionsCommunitySnapshots(t *testing.T) {
	cases := []struct{ model, formula, version string }{
		{"official-model", "base", `"catalogVersion":"catalog-v1"`},
		{"community-model", "litellm+base", `"catalogVersion":"litellm:`},
	}
	for _, test := range cases {
		sink := &pricedIngestSink{}
		ingest, err := NewPricedIngest(sink, communityPricing(t))
		if err != nil {
			t.Fatal(err)
		}
		if err := ingest.Ingest(context.Background(), pricedIngestBatch(test.model)); err != nil {
			t.Fatal(err)
		}
		attempt := sink.batch.Attempts[0]
		if attempt.CostFormula != test.formula || len(sink.batch.PricingSnapshots) != 1 ||
			!strings.Contains(sink.batch.PricingSnapshots[0].CatalogJSON, test.version) {
			t.Fatalf("%s: attempt=%#v snapshots=%#v", test.model, attempt, sink.batch.PricingSnapshots)
		}
	}
}

func TestCurrentProjectionAndUnknownQueueUseCommunityPrice(t *testing.T) {
	ctx := context.Background()
	adapter := communityPricing(t)
	attempt := pricedIngestBatch("community-model").Attempts[0]
	cost, covered, err := adapter.ProjectAttempt(ctx, attempt)
	if err != nil || !covered || cost == nil || *cost != 3_000_000 {
		t.Fatalf("ProjectAttempt cost=%v covered=%v err=%v", cost, covered, err)
	}
	prepared, err := adapter.PrepareCurrent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cost, covered, err := prepared.ProjectAttempt(ctx, attempt); err != nil || !covered || *cost != 3_000_000 {
		t.Fatalf("prepared cost=%v covered=%v err=%v", cost, covered, err)
	}
	view, err := adapter.Project(ctx, pricing.SettingsProjectionInput{
		At: time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), UnknownModels: []pricing.UnknownModel{
			{Provider: "openai", BillingSurface: "api", Model: "community-model", Count: 3},
			{Provider: "openai", BillingSurface: "api", Model: "mystery-model", Count: 1},
		}})
	if err != nil || len(view.UnknownQueue) != 1 || view.UnknownQueue[0].Model != "mystery-model" {
		t.Fatalf("unknown queue = %#v err=%v", view.UnknownQueue, err)
	}
}

// 补价与摄入同一入口:未定价的历史行在社区表就绪后按社区价补上,快照版本是 litellm:<sha>。
// 守护 reprice.go 的 repricePage 真的带着社区表,而不是只剩精选表。
func TestRepriceStoredPricesUnpricedRowsFromCommunityTable(t *testing.T) {
	attempt := pricedIngestBatch("community-model").Attempts[0]
	attempt.CostUnknownReason = "model_unpriced"
	repo := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}
	count, err := communityPricing(t).RepriceStored(context.Background(), repo, RepriceScope{})
	if err != nil || count != 1 || len(repo.applied) != 1 {
		t.Fatalf("reprice = %d, %v, applied=%#v", count, err, repo.applied)
	}
	repriced := repo.applied[0]
	if repriced.CostMicroUSD == nil || *repriced.CostMicroUSD != 3_000_000 ||
		repriced.CostFormula != pricing.CommunityRulePrefix+"base" || len(repo.snapshots) != 1 ||
		repo.snapshots[0].ID != repriced.PricingSnapshotID ||
		!strings.Contains(repo.snapshots[0].CatalogJSON, `"catalogVersion":"litellm:`) {
		t.Fatalf("repriced=%#v snapshots=%#v", repriced, repo.snapshots)
	}
}
```

- [ ] **Step 3:运行,确认失败**

```bash
go test ./internal/usage/pricing/ -run TestUpdaterCurrentCommunity -count=1
go test ./internal/usage/runtime/ -run 'Community' -count=1
```
预期第一条 FAIL:`updater.CurrentCommunity undefined`。第二条 FAIL(编译错误):`unknown field community in struct literal of type catalogRuntimeStub`。

- [ ] **Step 4:实现 `internal/usage/pricing/community_current.go`**

```go
package pricing

import "context"

// CurrentCommunity 返回当前可用的社区价表。下载与内置副本由后续批次接入,在那之前
// 一律返回 nil:只按精选表计价,结果与接入前完全一致。只在 ctx 结束时返回错误。
func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}
```
(Batch 4 Task 4.6 删除本文件,把真正的实现放进 `community_runtime.go`。)

- [ ] **Step 5:runtime stub(`pricing_test.go`)**

把 `type catalogRuntimeStub struct { ... }` 与紧随其后的 `func (runtime *catalogRuntimeStub) CurrentCatalog(...)` 两段替换为:
```go
type catalogRuntimeStub struct {
	catalog   pricing.Catalog
	community *pricing.CommunityTable
	loadErr   error
	checkErr  error
	checked   pricing.CheckInput
	loads     int
	onLoad    func()
}

func (runtime *catalogRuntimeStub) CurrentCatalog(context.Context) (pricing.Catalog, error) {
	runtime.loads++
	if runtime.onLoad != nil {
		runtime.onLoad()
	}
	return runtime.catalog, runtime.loadErr
}

func (runtime *catalogRuntimeStub) CurrentCommunity(ctx context.Context) (*pricing.CommunityTable, error) {
	return runtime.community, ctx.Err()
}
```
`Check` 方法不动。`TestPricingCurrentPreparationRejectsCancellationDuringCatalogLoad` 依赖 `onLoad` 取消 ctx 后整体报 `context.Canceled`:现在由 `CurrentCommunity` 返回 `ctx.Err()` 报出,`loads` 仍是 1。

- [ ] **Step 6:`runtime/pricing.go` 接口与 projector**

把从 `// CatalogRuntime owns the current authenticated catalog and its manual updater.` 到 `type currentPricingProjector struct { ... }` 结束(当前 15-31 行)替换为:
```go
// CatalogRuntime owns the current authenticated catalog and its manual updater.
type CatalogRuntime interface {
	CurrentCatalog(context.Context) (pricing.Catalog, error)
	// CurrentCommunity 返回社区价表,nil 表示只按精选表计价。只在 ctx 结束时
	// 返回错误;读取失败由实现自行降级(回退内置副本并记 app.log)。
	CurrentCommunity(context.Context) (*pricing.CommunityTable, error)
	Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error)
}

// Pricing adapts the catalog package to service and store pricing boundaries.
type Pricing struct {
	runtime CatalogRuntime
	mu      sync.RWMutex
	aliases map[string]string
}

type currentPricingProjector struct {
	sources pricing.Sources
	aliases map[string]string
}
```

- [ ] **Step 7:`runtime/pricing.go` 的 Project / ProjectAttempt / PrepareCurrent / projectCatalogAttempt**

把从 `func (adapter *Pricing) Project(` 开始、到 `func projectCatalogAttempt(...)` 函数结束(`return cloneInt64(result.CostMicroUSD), result.Coverage, nil` 之后的 `}`,当前 40-120 行)替换为下面这段。`ProjectRoot` 与 `Check` 在这段里原样保留;`pricingAttempt` 及其后的函数不动:
```go
func (adapter *Pricing) Project(ctx context.Context, input pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
	if err := contextError(ctx); err != nil {
		return pricing.PricingSettingsView{}, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return pricing.PricingSettingsView{}, err
	}
	input.Aliases = copyAliases(input.Aliases)
	input.UnknownModels = append([]pricing.UnknownModel(nil), input.UnknownModels...)
	view, err := pricing.BuildPricingSettingsViewFromSources(sources, input)
	if err != nil {
		return pricing.PricingSettingsView{}, err
	}
	return view, nil
}

func (adapter *Pricing) ProjectRoot(ctx context.Context, input pricing.SettingsProjectionInput) (usage.PricingSettingsView, error) {
	view, err := adapter.Project(ctx, input)
	if err != nil {
		return usage.PricingSettingsView{}, err
	}
	return pricing.ToUsagePricingSettingsView(view), nil
}

func (adapter *Pricing) Check(ctx context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	if err := contextError(ctx); err != nil {
		return pricing.UpdateResult{}, err
	}
	input.Aliases = copyAliases(input.Aliases)
	return adapter.runtime.Check(ctx, input)
}

func (adapter *Pricing) ProjectAttempt(ctx context.Context, attempt usage.NetworkAttempt) (*int64, bool, error) {
	if err := contextError(ctx); err != nil {
		return nil, false, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return nil, false, err
	}
	return projectCatalogAttempt(ctx, sources, adapter.currentAliases(), attempt)
}

// PrepareCurrent compiles one immutable projector for a single current-price query.
func (adapter *Pricing) PrepareCurrent(ctx context.Context) (store.PriceProjector, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return nil, err
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	return &currentPricingProjector{sources: sources, aliases: adapter.currentAliases()}, nil
}

func (projector *currentPricingProjector) ProjectAttempt(ctx context.Context,
	attempt usage.NetworkAttempt) (*int64, bool, error) {
	return projectCatalogAttempt(ctx, projector.sources, projector.aliases, attempt)
}

// currentSources 一次取齐精选表与社区表;社区表为 nil 时只按精选表计价。
func (adapter *Pricing) currentSources(ctx context.Context) (pricing.Sources, error) {
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
	if err != nil {
		return pricing.Sources{}, err
	}
	community, err := adapter.runtime.CurrentCommunity(ctx)
	if err != nil {
		return pricing.Sources{}, err
	}
	return pricing.Sources{Catalog: catalog, Community: community}, nil
}

func projectCatalogAttempt(ctx context.Context, sources pricing.Sources, aliases map[string]string,
	attempt usage.NetworkAttempt) (*int64, bool, error) {
	if err := contextError(ctx); err != nil {
		return nil, false, err
	}
	input := pricingAttempt(attempt)
	resolution, found := pricing.ResolveWithSources(sources, pricingResolveInput(input, aliases))
	if !found {
		return nil, false, nil
	}
	result := pricing.EstimateResolved(sources, resolution, input)
	return cloneInt64(result.CostMicroUSD), result.Coverage, nil
}

func pricingResolveInput(input pricing.Attempt, aliases map[string]string) pricing.ResolveInput {
	return pricing.ResolveInput{
		Provider: input.Provider, BillingSurface: input.BillingSurface, Region: input.Region,
		Tier: input.Tier, Model: input.Model, At: input.At, Aliases: aliases,
	}
}
```

- [ ] **Step 8:`priced_ingest_batch.go`**

`priceIngestBatch` 里,把
```go
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
```
改为
```go
	sources, err := adapter.currentSources(ctx)
```
把循环里的
```go
		snapshot, found, err := priceAttempt(catalog, aliases, &batch.Attempts[index])
```
改为
```go
		snapshot, found, err := priceAttempt(sources, aliases, &batch.Attempts[index])
```
把整个 `func priceAttempt(...)` 函数(从 `func priceAttempt(` 到 `return snapshot, err == nil, err` 之后的 `}`)替换为:
```go
func priceAttempt(
	sources pricing.Sources,
	aliases map[string]string,
	attempt *usage.NetworkAttempt,
) (usage.PricingSnapshot, bool, error) {
	input := pricingAttempt(*attempt)
	resolution, found := pricing.ResolveWithSources(sources, pricingResolveInput(input, aliases))
	result := pricing.EstimateResolved(sources, resolution, input)
	freezeAttemptPrice(attempt, result)
	if !found || result.PricingSnapshotID == "" {
		return usage.PricingSnapshot{}, false, nil
	}
	// 快照版本必须取 resolution.Version:社区价是 litellm:<sha>,与精选表版本不同。
	snapshot, err := buildPricingSnapshot(resolution.Version, resolution.Entry, result.PricingSnapshotID)
	return snapshot, err == nil, err
}
```
`freezeAttemptPrice` 不动(它往上挪了 4 行;Batch 3 Task 3.3 按函数名改它)。

- [ ] **Step 9:`reprice.go`(Batch 1 Task 1.8 的版本),4 处精确替换**

只改下面 4 处,其余不动。`repriceSelector` 的参数仍叫 `catalog pricing.Catalog`,`correctedSnapshotIDs(catalog, snapshots)` 不变(精选价修正只看精选表),所以 Batch 1 Task 1.8 Step 5 的第二条变异命令仍能定位。`reprice_corrections.go` 不改。

1. `RepriceStored` 第一行:
   ```go
	catalog, err := adapter.runtime.CurrentCatalog(ctx)
   ```
   改为
   ```go
	sources, err := adapter.currentSources(ctx)
   ```
2. `RepriceStored` 里的选择器:
   ```go
	selector, err := repriceSelector(ctx, repo, catalog, scope)
   ```
   改为
   ```go
	selector, err := repriceSelector(ctx, repo, sources.Catalog, scope)
   ```
3. `repricePage` 结构体与 `RepriceStored` 里的字面量:
   ```go
   type repricePage struct {
	catalog  pricing.Catalog
	aliases  map[string]string
	attempts []usage.NetworkAttempt
   }
   ```
   改为
   ```go
   type repricePage struct {
	sources  pricing.Sources
	aliases  map[string]string
	attempts []usage.NetworkAttempt
   }
   ```
   并把
   ```go
		applied, err := applyRepricePage(ctx, repo, repricePage{catalog: catalog, aliases: aliases, attempts: page})
   ```
   改为
   ```go
		applied, err := applyRepricePage(ctx, repo, repricePage{sources: sources, aliases: aliases, attempts: page})
   ```
4. `applyRepricePage` 循环里:
   ```go
		snapshot, found, err := priceAttempt(page.catalog, page.aliases, &attempt)
   ```
   改为
   ```go
		snapshot, found, err := priceAttempt(page.sources, page.aliases, &attempt)
   ```

确认:
```bash
grep -n "page.catalog\|catalog: catalog\|runtime.CurrentCatalog" internal/usage/runtime/reprice.go
grep -n "catalog" internal/usage/runtime/reprice.go
```
第一条预期无输出。第二条预期只命中 `repriceSelector` 里的三行:签名行 `func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,`、`selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)`、`selector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)`(后一行来自 Batch 1 整批审查后的修复 189c2c1;注释里出现的「目录」不含 `catalog` 字样)。

改后 `RepriceStored`、`repricePage`、`applyRepricePage` 的相关部分如下,Batch 3 Task 3.7 以此为准:
```go
type repricePage struct {
	sources  pricing.Sources
	aliases  map[string]string
	attempts []usage.NetworkAttempt
}

func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error) {
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return 0, err
	}
	selector, err := repriceSelector(ctx, repo, sources.Catalog, scope)
	if err != nil {
		return 0, err
	}
	aliases := adapter.currentAliases()
	total := 0
	for afterID := ""; ; {
		page, err := repo.ListRepriceCandidates(ctx, selector, afterID, repriceListPageSize)
		if err != nil {
			return total, err
		}
		applied, err := applyRepricePage(ctx, repo, repricePage{sources: sources, aliases: aliases, attempts: page})
		total += applied
		if err != nil || len(page) < repriceListPageSize {
			return total, err
		}
		afterID = page[len(page)-1].ID
	}
}

// applyRepricePage 循环体内:
		snapshot, found, err := priceAttempt(page.sources, page.aliases, &attempt)
```

- [ ] **Step 10:改其余调用点(现有测试与 Batch 1 的测试)**

签名改了以后,下面三处还在传 `pricing.Catalog`,逐个包成 `pricing.Sources{Catalog: ...}`:

1. `internal/usage/runtime/codex_coverage_test.go:32`:
   ```go
		cost, covered, err := projectCatalogAttempt(context.Background(), catalog, nil, attempt)
   ```
   改为
   ```go
		cost, covered, err := projectCatalogAttempt(context.Background(), pricing.Sources{Catalog: catalog}, nil, attempt)
   ```
   import 块里在 `"cursor/internal/usage"` 下面加一行 `"cursor/internal/usage/pricing"`。
2. `internal/usage/runtime/haiku_prompt_length_test.go`(Batch 1 Task 1.5):
   ```go
	if _, _, err := priceAttempt(testCatalog(t), nil, &attempt); err != nil {
   ```
   改为
   ```go
	if _, _, err := priceAttempt(pricing.Sources{Catalog: testCatalog(t)}, nil, &attempt); err != nil {
   ```
   import 块里在 `"cursor/internal/usage"` 下面加一行 `"cursor/internal/usage/pricing"`。
3. `internal/usage/runtime/reprice_corrections_test.go`(Batch 1 Task 1.8)的 `frozenUnderStaleCatalog` 里:
   ```go
		snapshot, found, err := priceAttempt(staleSolCatalog(), nil, &attempt)
   ```
   改为
   ```go
		snapshot, found, err := priceAttempt(pricing.Sources{Catalog: staleSolCatalog()}, nil, &attempt)
   ```
   该文件已经 import 了 `cursor/internal/usage/pricing`。

确认没有遗漏:
```bash
grep -rn "priceAttempt(\|projectCatalogAttempt(" internal/ --include='*.go'
```
预期每一处调用的第一个(`projectCatalogAttempt` 为第二个)实参都是 `sources`、`page.sources`、`projector.sources` 或 `pricing.Sources{Catalog: ...}`,没有裸的 Catalog。

- [ ] **Step 11:运行,确认通过**

```bash
go build ./...
go test ./internal/usage/pricing/ ./internal/usage/runtime/ -count=1
go test ./internal/usage/runtime/ -count=1 -run 'TestRepriceStored|TestCorrectedSnapshotIDs|TestHaikuPromptLengthCountsCacheTokens|TestCodexShapedAttemptPricesExactlyAgainstTheRealCatalog|TestPricingCurrentPreparation|Community' -v
```
预期全部 PASS。`internal/app` 用 `*pricing.Updater` 构造 `NewPricing`,`go build ./...` 通过就说明 `var _ CatalogRuntime = (*pricing.Updater)(nil)` 仍然成立。Batch 1 的补价测试(`TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval` 等)不改一行仍然 PASS,说明精选价修正口径没有被换入口改变。

- [ ] **Step 12:变异检验(快照版本 → 外键守护;补价必须带社区表)**

```bash
/tmp/vibeone-mutate.sh internal/usage/runtime/priced_ingest_batch.go 's/buildPricingSnapshot(resolution.Version, /buildPricingSnapshot(sources.Catalog.Version, /' ./internal/usage/runtime/ 'TestPricedIngestFreezesCommunityPriceWithStoredSnapshot|TestPricedIngestPrefersCuratedAndVersionsCommunitySnapshots'
/tmp/vibeone-mutate.sh internal/usage/runtime/reprice.go 's/priceAttempt(page.sources, /priceAttempt(pricing.Sources{Catalog: page.sources.Catalog}, /' ./internal/usage/runtime/ 'TestRepriceStoredPricesUnpricedRowsFromCommunityTable'
```
预期两条都输出「变异被杀死」。第一条报 `pricing snapshot identity mismatch`;第二条报 `reprice = 0, <nil>, applied=[]`。

- [ ] **Step 13:提交**

```bash
git add internal/usage/pricing/community_current.go internal/usage/pricing/community_current_test.go \
  internal/usage/runtime/pricing.go internal/usage/runtime/priced_ingest_batch.go \
  internal/usage/runtime/reprice.go internal/usage/runtime/pricing_test.go \
  internal/usage/runtime/codex_coverage_test.go internal/usage/runtime/haiku_prompt_length_test.go \
  internal/usage/runtime/reprice_corrections_test.go internal/usage/runtime/pricing_community_test.go
git commit -m "feat(usage): 摄入、补价与投影切换到统一查找入口"
```

---

### Batch 2 verification

```bash
cd "$(git rev-parse --show-toplevel)"   # 本批 worktree 的根目录,不要切到主仓库
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
go test -race -count=3 ./internal/usage/pricing/ ./internal/usage/runtime/
(cd frontend && npm run build && npm test)
git diff --check
# 名字唯一性:aliasTarget、setProvenance、ValidateCommunityReport 各只有一份
grep -rn "func aliasTarget\|func setProvenance\|func ValidateCommunityReport\|communityShrinkDivisor =" internal/usage/pricing/ --include='*.go'
# 变异检验:Task 2.1 Step 8、2.2 Step 6、2.3 Step 5、2.4 Step 12、2.5 Step 5、2.6 Step 12,逐条确认「变异被杀死」
# 行数自查(新文件 ≤ 300 行)
wc -l internal/usage/pricing/community*.go internal/usage/pricing/resolve.go internal/usage/pricing/alias.go
```
预期:名字唯一性那条正好 4 行,分别在 `alias.go`、`resolve.go`、`community.go`(两行);`wc -l` 列出的文件都不超过 300 行。本批没有动前端,跑前端那两条只是为了基线完整。

### Open items for this batch

1. **实现当天核对 LiteLLM 字段名与 mode 取值**:夹具按 spec §4.2 的字段名写成。2026-10-09 下载分析时已确认 BerriAI main 上有 `claude-opus-5-5` 与 `gpt-6-sol`、`*_above_272k_tokens` 与 `cache_creation_input_token_cost_above_1hr` 两种拼写,以及 mode 取值 `chat`。实现当天再跑一次下面的核对(上游表每天都在变),重点确认 `*_above_272k_tokens`、`cache_creation_input_token_cost_above_1hr` 的拼写,以及 `responses` 确实是 mode 取值之一。用一个专用的空目录下载,不在仓库里留文件:
   ```bash
   D=$(mktemp -d) && curl -sSL -o "$D/prices.json" https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json
   jq -r '[.[] | objects | keys[]] | unique[] | select(test("above_|cache_creation|cache_read"))' "$D/prices.json"
   jq -r '[.[] | objects | .mode] | unique' "$D/prices.json"
   jq '[to_entries[] | select((.key|contains("/")|not) and .key!="sample_spec" and ((.value|type)=="object") and (.value.litellm_provider=="openai" or .value.litellm_provider=="anthropic") and (.value.mode=="chat" or .value.mode=="responses"))] | length' "$D/prices.json"
   jq '{a:."claude-opus-5-5", b:."gpt-6-sol"}' "$D/prices.json"
   rm -rf "$D"
   ```
   预期:第三条输出 ≥ `MinCommunityEntries`(50);第四条里 gpt-6-sol 的 272k 比值为 2 / 1.5,而且缓存读高档与输入倍率一致,否则它拿不到长上下文规则。字段名有出入时,改 `community_entry.go` 里的 `field*` 常量和夹具,两处同步。
2. **比 spec 严的一处(已决定,记入 PR 描述)**:spec 只要求 input / output 有限非负;本批对映射会读的全部价格字段(含缓存读写、272k 高档)都做同样检查,任一出现但非法就丢弃整条(夹具 `gpt-bad-cache`)。理由:非法缓存价若被当作缺失,会把该分量按 0 计,低估费用。
3. **`Result.Source` 写入 `cost_source` 的口径(已由 Batch 3 定)**:社区条目上的拒算结果(如 `canonical_usage_unknown`)也带 `Source="litellm"`,Rule 不带前缀;Batch 3 Task 3.3 的 `freezeAttemptPrice` 只在 `Coverage=true` 时写 `cost_source`。
4. **`pricingMode=current` 的近似披露**:本批起 current 投影也会算出社区价(经 `ResolveWithSources`),但 `PriceProjector` 不带来源,近似计数只在 snapshot 模式成立;前端从不发送 `pricingMode=current`,这一点由 Batch 5 写进文档,本批不改 `PriceProjector`。


---

## Batch 3: cost_source 列、重算范围、增量桶重建守护与近似统计

**前置**:Batch 1、Batch 2 已合入本分支。本批用到下面这些名字,均以两批计划里的代码为准。

- **Batch 1**
  - `internal/usage/reprice.go`:`usage.RepriceSelector{Unpriced, SnapshotIDs, SnapshotModels}`、`usage.SnapshotModel{SnapshotID, Model}`
  - `internal/usage/store/reprice.go`:`ListRepriceCandidates`、`repriceCondition`、`unpricedAttemptCondition`、`defaultRepriceListLimit`、`ListReferencedPricingSnapshots`、`ApplyRepricedAttempts`、`updateAttemptPrices`。其中 `ApplyRepricedAttempts` 已改为 `planBucketCacheChangesTx` + `rebuildAffectedBucketCachesTx` 的增量建桶。
  - `internal/usage/store/reprice_paging.go`:`repriceCursor`、`repriceCursorAfter`、`repriceCandidateQuery`。`ListRepriceCandidates` 先用 `repriceCondition` 拼条件,再按 (请求时间, 请求 ID, attempt ID) 分页(`logical_requests CROSS JOIN network_attempts`),游标仍是上一页最后一条的 attempt ID。
  - `internal/usage/store/reprice_snapshot_models.go`:`ListPricedSnapshotModels`、`snapshotModelCondition`
  - `internal/usage/runtime/reprice.go`:`RepriceScope{Corrections}`、`RepriceStore`(含 `ListPricedSnapshotModels`)、`func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`、`repriceSelector`(Corrections 分支同时设 `SnapshotIDs` 与 `SnapshotModels`)、`applyRepricePage`、`repricePage`
  - `internal/usage/runtime/reprice_corrections.go`:`correctedSnapshotIDs`、`supersededAliasModels`、`judgeableSnapshot`(只判定冻结它的精选表版本严格早于当前表的快照)
  - 测试辅助:`repriceStoreStub` / `stubSelects`(`runtime/reprice_test.go`);`frozenUnder`(`runtime/reprice_corrections_version_test.go`);`catalogWithoutOpus55` / `opusAttempt`(`runtime/reprice_alias_supersede_test.go`);`repriceCandidateIDs` / `dumpUsageBuckets` / `rebuildAllBucketsForTest`(`store/reprice_candidates_test.go`);`explainQueryPlan`(`store/reprice_paging_test.go`)
- **Batch 2**
  - pricing 包:`CostSource*`、`CommunityRulePrefix`、`Result.Source`、`Sources`、`CommunityTable`、`ParseCommunityTable`
  - runtime 包:`CatalogRuntime.CurrentCommunity`、`(*Pricing).currentSources`、`priceAttempt(sources pricing.Sources, aliases map[string]string, attempt *usage.NetworkAttempt)`
  - Task 2.6 已把 `runtime/reprice.go` 改成 `sources, err := adapter.currentSources(ctx)`、`repriceSelector(ctx, repo, sources.Catalog, scope)`、`repricePage{sources: sources, aliases: aliases, attempts: page}`、`priceAttempt(page.sources, page.aliases, &attempt)`。

**核实情况**:
- Task 3.1–3.4 的 store 代码,上一版草稿已在 `/tmp` 仓库副本里核实过:补上 Batch 1/2 的最小桩后,`go test ./internal/usage/ ./internal/usage/store/ ./internal/usage/runtime/ ./internal/usage/pricing/ ./internal/usage/integration/ ./internal/usage/service/` 全部通过,对应的变异都确认会让测试变红。
- Task 3.5–3.7 按 Batch 1、Batch 2 计划里的代码逐字重写,引用的原文都贴在步骤里。所以这几个 Task 的第 0 步先用 `grep` 确认锚点原文存在,任何一条对不上就停下,回头核对两批实际合入的代码,不要临场发挥。
- Batch 1 整批审查后又合入四个修复(07e3450、c2eafa1、189c2c1、645d4be),Task 3.5、3.7 已按修复后的代码改写。2026-10-09 在 `git archive` 导出的副本里核实过:补上 `pricing.CostSource*`、`NetworkAttempt.CostSource` 与 `cost_source` 列的最小桩后,Task 3.5 的 `repriceCondition` 改动与三条选行测试、Task 3.7 的 `reprice_scope.go`、`repriceSelector` / `applyRepricePage` / `stubSelects` 改动与 `reprice_scope_test.go` 全部编译通过,`go test ./internal/usage/ ./internal/usage/store/ ./internal/usage/runtime/` 通过;Task 3.5 第 5 步与 Task 3.7 第 5 步 (a)–(f) 的变异,用其中不依赖 Batch 2 的测试跑,全部被杀死。依赖 Batch 2 的 `reprice_sources*_test.go`、`TestApplyRepricedAttemptsWritesCostSource` 与写 `cost_source` 的 `updateAttemptPrices` 没有在副本里跑。
- **Batch 2 合入后(2026-10-09,feat/pricing-b2 的 2e2fab3)再核一遍**:在 `git archive` 导出的副本里,不加任何桩,按 Task 3.1–3.8 的原文逐字落地(代码块原样写入、「把…换成…」按原文做精确替换,每处原文都恰好命中一次)。`gofmt -l internal/` 只报 Task 3.4 删 `const attemptMetricsSQL` 后多出的空行(已在该步写明);`go vet ./internal/usage/... ./internal/app/`、`go build ./...`、`go test ./internal/usage/... ./internal/app/` 通过(副本里 `internal/usage/collector/claude` 的两条夹具测试在未改动的基线上同样失败,与本批无关,在 worktree 里通过);Task 3.5 Step 0 与 Task 3.7 Step 0 的 grep 依次命中 2、7、3、2 与 8、2、1、3 行;Task 3.1、3.2、3.4、3.5、3.6、3.7 的全部变异都按预期报错变红,依赖 Batch 2 的 `reprice_sources*_test.go`、`TestApplyRepricedAttemptsWritesCostSource` 也已跑通;Task 3.8 默认 `--- SKIP`;`GOOS=linux` / `GOOS=windows` 跨编译通过。与上一版相比只改了行号与说明,代码块一字未动。
- **Batch 3 合并前补(2026-10-09,df3fc3b、ab55b3d、d6fca7f)**:社区价行写回不看快照 ID;迁移 015 不回填;`network_attempts_cost_source_idx` 改由开库后的后台维护补建。三个提交已同步进 Task 3.1(当时含 Step 3b,已在 eda2240 之后删掉,见下一条)、Task 3.7(含 Step 1b)、Task 3.8 的代码块,代码块是从 d6fca7f 的文件 `cat` 出来逐字粘贴的。在 d6fca7f 上核对过:Task 3.1 Step 5 的六条变异命令原样执行全部输出「变异被杀死」;Task 3.7 Step 5 的 (a)–(i) 原样执行,失败信息与各条写明的一致,同样的九条改用 `/tmp/vibeone-mutate.sh` 执行也全部被杀死;Task 3.8 Step 2 原样执行,结果与预期一致。另在 aec2c7a(Batch 3 之前)的 `git archive` 副本里按 Task 3.1 的 Step 1、2、3、3b 逐步落地,每一步的失败信息与写明的一致,落地后的 `sqlite.go` 与 d6fca7f 逐字相同。没有在真机副本上重跑 Task 3.8 Step 3,文中的真机数字取自三个提交的说明与编排方实测。
- **去掉 `cost_source` 索引(2026-10-09,eda2240)**:后台补建索引在真机上占写锁 6~8 s,超过 busy_timeout,会让不走 `usageMutationMu` 的写入者报 `database is locked`(原 Open items 7)。eda2240 删掉 `cost_source_index.go`、`cost_source_index_test.go` 与 `startBackgroundMaintenance` 里的补建调用,迁移测试改为断言不存在以 `cost_source` 开头的索引,`facts.go` 的 `CostSource` 注释同步改(原 Open items 9)。Task 3.1 的测试与迁移代码块、Task 3.2 的注释已换成 eda2240 的文件原文(逐字比对一致),Step 3b 删除。在 eda2240 上核对过:Task 3.1 Step 5 的四条变异命令原样执行全部输出「变异被杀死」,`-v` 下的失败信息与各条写明的一致;在 aec2c7a(Batch 3 之前)的 `git archive` 副本里按 Step 1、3 落地,Step 2 的失败信息与写明的一致,Step 4 通过,落地后的 `sqlite.go` 与 eda2240 逐字相同。上一条里「Task 3.1 Step 5 的六条变异」只对 d6fca7f 成立。

**全批约定**:
- 所有命令都在本批 worktree 的根目录(`cd "$(git rev-parse --show-toplevel)"`)下执行,不要切到主仓库。
- 变异检验统一把副本和 overlay JSON 放在 `/tmp/vibeone-b3-mut`,用完 `rm -rf /tmp/vibeone-b3-mut`。

---

### Task 3.1: 迁移 015——`cost_source` 列(不回填,不建索引)

**Files**
- Create: `internal/usage/store/migrations/015_cost_source.sql`
- Create: `internal/usage/store/migration_cost_source.go`
- Modify: `internal/usage/store/sqlite.go` 的 `migrate` 循环(合入后第 180-196 行:每执行完一个迁移文件,接着跑紧随它的 Go 步骤)
- Test: `internal/usage/store/migration_cost_source_test.go`

**Interfaces**
- Consumes: 无。015 不回填,不再引用 `pricing.CostSourceCatalog`。
- Produces:
  - 列 `network_attempts.cost_source TEXT NOT NULL DEFAULT ''`。015 之前定的价保持空来源,所以空来源 = 未定价,或 015 之前按精选表定的价;区分看 `cost_covered`。
  - 不建以 `cost_source` 开头的索引。按来源统计(Batch 4 Task 4.9 的「按社区价估算的模型」)经 `pricing_snapshot_id` 的现有索引定位,见下文「Batch 3 合并前的三次修正」。
  - store 内部的 `var migrationFollowUps map[string]func(context.Context, *sql.Tx) error`

**Batch 3 合并前的三次修正**(真机副本:54 万 attempt,其中 43 万已定价):
- ab55b3d 去掉回填。初版(632d239)在迁移里把已定价行一次性标为 `catalog`,由标记表 `cost_source_backfill_done` 钉成一次性。回填要改写全部已定价行,让 `store.Open` 从约 9 s 涨到 32~58 s,首个查询必超时。读侧只认 `cost_source='litellm'`(近似统计、按来源选行、Batch 4 的社区价模型清单),空来源与 `catalog` 对所有查询等价,所以干脆不回填。015 的 SQL 改成 `DROP TABLE IF EXISTS cost_source_backfill_done`,清掉早期开发版建过的标记表(不存在时是空操作)。旧行被精选价修正或别名改官方价选中重算时(按快照 ID 选,不看来源),随写回从空来源改成 `catalog`,只改这一次。
- d6fca7f 把 `network_attempts_cost_source_idx ON network_attempts(cost_source, id)` 从迁移挪到开库后的后台维护。迁移里建索引让升级后首次开库多阻塞 6~7 s;挪走后 Open 回到 8.9~10.1 s,后台建索引 6~8 s。
- eda2240 彻底去掉这个索引。后台的 `CREATE INDEX` 是一个自动提交的写事务,建索引的 6~8 s 里一直占着 SQLite 的写锁,比 busy_timeout(`sqliteBusyTimeoutMS = 5000`)长;持 `usageMutationMu` 只挡得住同样拿这把锁的写入者,`RecordCollectorOutcome`(`collector_state.go`)、`RecordScanProgress`、`RecordDiagnosticGap` 不拿它,恰在这段时间开写事务就报 `database is locked (5)`。索引本来只加速社区价模型统计一处(补价选行以 `logical_requests` 为外层,不用它,见 Task 3.5 Step 4),而这处统计可以改经快照定位:社区价行引用的快照 version 都是 `litellm:<sha12>:<hash>`(`snapshotIDFor` 的 catalogVersion 前缀 `pricing.CommunityVersionPrefix`;df3fc3b 之后社区价行保留的旧快照同样是这个前缀),先在 `pricing_snapshots.version` 的唯一索引上取前缀区间,再经 `network_attempts_pricing_snapshot_idx` 取行(Batch 4 Task 4.9)。所以迁移只加列,不建索引,也不留后台补建。`cost_source_index.go`、`cost_source_index_test.go` 与 `startBackgroundMaintenance` 里的补建调用一并删掉,`sqlite.go` 的后台维护回到 Batch 3 之前的样子。

- [ ] **Step 1: 先写会失败的测试** `internal/usage/store/migration_cost_source_test.go`

```go
package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 迁移文件每次开库都重放:ADD COLUMN 若不判存在,第二次开库就报 duplicate column。
func TestCostSourceMigrationIsIdempotentAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "usage.db")
	for round := range 3 {
		db, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("open round %d: %v", round, err)
		}
		db.AwaitStartupMaintenance()
		assertColumns(t, db.db, "network_attempts", "cost_source")
		// 不给 cost_source 建全表索引:真机 54 万行上建索引要多阻塞 6~7 秒。
		if hasIndexPrefix(t, db.db, "network_attempts", []string{"cost_source"}) {
			t.Fatalf("round %d: migration built a full-table cost_source index", round)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// 旧库升级不回填:迁移前已定价的行保持空来源,只有社区价行才写 litellm。
// 回填要改写全部已定价行并逐行触发搜索文档触发器,真机 54 万行的库上让 Open 多阻塞 20~50 秒,
// 首个查询必超时;而读侧只认 cost_source='litellm',空来源与 catalog 对所有查询等价。
func TestCostSourceMigrationLeavesExistingRowsUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "usage.db")
	db := openPathForTest(t, path)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"priced", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 30})
	requests, attempts = appendLatencyFact(requests, attempts, latencyFact{"unpriced", start.Add(6 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 0})
	attempts[1].CostMicroUSD, attempts[1].CostCovered = nil, false
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})
	downgradeToPreCostSource(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openPathForTest(t, path)
	assertCostSource(t, db, "attempt-priced", "")
	assertCostSource(t, db, "attempt-unpriced", "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func openPathForTest(t *testing.T, path string) *Store {
	t.Helper()
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	return db
}

// downgradeToPreCostSource 把库还原成 015 之前的形态:没有 cost_source 列与索引。
func downgradeToPreCostSource(t *testing.T, db *Store) {
	t.Helper()
	for _, statement := range []string{
		`DROP INDEX IF EXISTS network_attempts_cost_source_idx`,
		`ALTER TABLE network_attempts DROP COLUMN cost_source`,
		// 早期开发版建过一次性回填标记表;删掉它,旧库形态才不会碰巧让回填被跳过。
		`DROP TABLE IF EXISTS cost_source_backfill_done`,
	} {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func assertCostSource(t *testing.T, db *Store, attemptID, want string) {
	t.Helper()
	var got string
	if err := db.db.QueryRow(`SELECT cost_source FROM network_attempts WHERE id=?`, attemptID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s cost_source = %q, want %q", attemptID, got, want)
	}
}
```

`downgradeToPreCostSource` 的第一句 `DROP INDEX IF EXISTS network_attempts_cost_source_idx` 是 eda2240 之后的原文:当前代码不建这个索引,这句是空操作;它只为跑过早期开发版(632d239 迁移内建、d6fca7f 后台补建)的库留着——SQLite 不允许删带索引的列,不先删索引,`DROP COLUMN` 会失败。代码里不再有别处出现这个索引名。

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run '^TestCostSourceMigration' ./internal/usage/store/
```
预期 FAIL。幂等用例报 `network_attempts missing column cost_source`(每轮一行),不回填用例报 `ALTER TABLE network_attempts DROP COLUMN cost_source: SQL logic error: no such column: "cost_source" (1)`。

- [ ] **Step 3: 最小实现**

`internal/usage/store/migrations/015_cost_source.sql`:

```sql
-- network_attempts.cost_source 记录冻结价来自哪里:catalog(精选表)/ litellm(社区价)/
-- 空(未定价,或 015 之前定的价)。SQLite 的 ADD COLUMN 没有 IF NOT EXISTS,而迁移文件每次
-- 开库都重放,所以加列放在 Go 侧(migration_cost_source.go),紧跟本文件在同一事务里执行。
-- 不建 cost_source 索引:按社区价统计经 pricing_snapshot_id 的现有索引定位(社区价快照的
-- version 以 litellm: 开头)。
-- 不回填旧行:读侧只认 cost_source='litellm',空来源与 catalog 对所有查询等价;回填要改写
-- 全部已定价行,真机 54 万行的库上让首次开库多阻塞 20~50 秒。
-- 早期开发版建过的一次性回填标记表一并清掉(不存在时是空操作)。
DROP TABLE IF EXISTS cost_source_backfill_done;
```

`internal/usage/store/migration_cost_source.go`:

```go
package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrationFollowUps 是纯 SQL 写不成幂等的迁移步骤:紧跟同名迁移文件、在同一事务里
// 执行,之后的迁移文件照常可以引用这里补上的列。
var migrationFollowUps = map[string]func(context.Context, *sql.Tx) error{
	"migrations/015_cost_source.sql": migrateCostSource,
}

// migrateCostSource 只补 cost_source 列(SQLite 的 ADD COLUMN 是 O(1) 的元数据改动)。
// 不回填旧行:迁移前定的价都来自精选表,而读侧只认 cost_source='litellm',空来源与 catalog
// 对所有查询等价;回填会改写全部已定价行,让首次开库阻塞数十秒(真机 54 万行实测)。
// 也不给 cost_source 建索引:全表建索引同样要多阻塞 6~7 秒,挪到后台又会在建索引期间
// 挡住不走 usageMutationMu 的写入者;按社区价统计经 pricing_snapshot_id 的现有索引定位。
func migrateCostSource(ctx context.Context, tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('network_attempts')
		WHERE name='cost_source')`).Scan(&present); err != nil {
		return fmt.Errorf("inspect network_attempts columns: %w", err)
	}
	if present {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE network_attempts ADD COLUMN cost_source TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("migrate network_attempts.cost_source: %w", err)
	}
	return nil
}
```

在 `internal/usage/store/sqlite.go` 的 `migrate` 循环里,紧接现有的 `if _, execErr := tx.ExecContext(...) { ... }` 代码块(第 189 行的 `}`)之后插入(插入后在第 190-195 行):

```go
		if followUp := migrationFollowUps[path]; followUp != nil {
			if err := followUp(ctx, tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("apply usage migration %s: %w", path, err)
			}
		}
```

`sqlite.go` 只改这一处:`startBackgroundMaintenance` 仍只跑 `store.recoverMaintenanceOnOpen(store.lifetime)`,不加任何建索引的步骤(理由见上文 eda2240)。

- [ ] **Step 4: 运行,确认通过**

```bash
gofmt -l internal/usage/store/
go test -count=1 -run '^TestCostSourceMigration|^TestOpen' ./internal/usage/store/
```
预期 `gofmt` 无输出,测试 `ok`。

- [ ] **Step 5: 变异检验**

```bash
/tmp/vibeone-mutate.sh internal/usage/store/migration_cost_source.go 's/if present {/if false {/' ./internal/usage/store/ '^TestCostSourceMigrationIsIdempotentAcrossReopen$'
/tmp/vibeone-mutate.sh internal/usage/store/migration_cost_source.go "s/DEFAULT ''\`)/DEFAULT ''; UPDATE network_attempts SET cost_source='catalog' WHERE cost_covered=1\`)/" ./internal/usage/store/ '^TestCostSourceMigrationLeavesExistingRowsUntouched$'
/tmp/vibeone-mutate.sh internal/usage/store/migration_cost_source.go "s/DEFAULT ''\`)/DEFAULT ''; CREATE INDEX IF NOT EXISTS network_attempts_cost_source_idx ON network_attempts(cost_source, id)\`)/" ./internal/usage/store/ '^TestCostSourceMigrationIsIdempotentAcrossReopen$'
/tmp/vibeone-mutate.sh internal/usage/store/migration_cost_source.go '/"migrations\/015_cost_source.sql": migrateCostSource,/d' ./internal/usage/store/ '^TestCostSourceMigrationIsIdempotentAcrossReopen$'
```
四条都预期输出「变异被杀死」。对应的失败信息(加 `-v` 重跑可见):
1. 加列不判存在:`open round 1: apply usage migration migrations/015_cost_source.sql: migrate network_attempts.cost_source: SQL logic error: duplicate column name: cost_source (1)`。
2. 迁移里加回回填:`attempt-priced cost_source = "catalog", want ""`。
3. 迁移里给 `cost_source` 建全表索引:`round 0: migration built a full-table cost_source index`。
4. 迁移文件之后不跑 Go 步骤(`migrationFollowUps` 里没有 015):`network_attempts missing column cost_source`。

- [ ] **Step 6: 提交**

```bash
git add internal/usage/store/migrations/015_cost_source.sql internal/usage/store/migration_cost_source.go \
  internal/usage/store/sqlite.go internal/usage/store/migration_cost_source_test.go
git commit -m "feat(usage): 迁移015新增cost_source列,不回填不建索引"
```

实际历史是四个提交:632d239(初版,含回填与迁移内建索引)、ab55b3d(去掉回填)、d6fca7f(索引挪到后台维护)、eda2240(去掉索引与后台补建)。照本 Task 重做时一次提交即可。

---

### Task 3.2: `NetworkAttempt.CostSource` 打通摄入、合并、读取

**Files**
- Modify: `internal/usage/facts.go:77-102`(`NetworkAttempt`)
- Modify: `internal/usage/store/query_scan.go:144-149`(`attemptColumns`)、`:155-175`(`scanAttemptFrom`)
- Modify: `internal/usage/store/values.go:12`(`placeholders37` 改为 `placeholders38`)
- Modify: `internal/usage/store/ingest_attempts.go:11-40,62`
- Modify: `internal/usage/store/ingest_merge.go:96`
- Test: `internal/usage/store/cost_source_ingest_test.go`

**Interfaces**
- Produces: `usage.NetworkAttempt.CostSource string`,json tag 为 `costSource,omitempty`。所有 `SELECT attemptColumns` 的地方都会读回它:ingest_merge、Batch 1 的 `ListRepriceCandidates`、dashboard_facts、current_pricing、query_cost。

- [ ] **Step 1: 先写会失败的测试** `internal/usage/store/cost_source_ingest_test.go`

```go
package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// cost_source 与冻结价同进同退:首次写入原样落库、查询读回;同一 attempt 再次摄入时
// 冻结价不变,来源也必须不变,否则「近似」统计会和费用对不上。
func TestIngestFreezesCostSourceWithPrice(t *testing.T) {
	db := openTestStore(t)
	start := latencyFilter().FromUTC
	requests, attempts := appendLatencyFact(nil, nil, latencyFact{"community", start.Add(5 * time.Minute),
		100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, 40})
	attempts[0].CostSource = string(pricing.CostSourceCommunity)
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})

	attempts[0].CostMicroUSD = usage.Int64(99)
	attempts[0].CostSource = string(pricing.CostSourceCatalog)
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts})

	detail, err := db.GetRequest(context.Background(), "request-community", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := detail.Attempts[0]
	if got.CostSource != string(pricing.CostSourceCommunity) || tokenValue(got.CostMicroUSD) != 40 {
		t.Fatalf("frozen attempt = source %q cost %d, want litellm/40", got.CostSource, tokenValue(got.CostMicroUSD))
	}
}
```

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run '^TestIngestFreezesCostSourceWithPrice$' ./internal/usage/store/
```
预期编译失败:`attempts[0].CostSource undefined (type usage.NetworkAttempt has no field or method CostSource)`。

- [ ] **Step 3: 最小实现**

`internal/usage/facts.go`:在第 101 行 `PricingSnapshotID string ...` 之后、结构体的 `}` 之前插入下面四行,然后跑 `gofmt -w internal/usage/facts.go`。

```go
	// CostSource 是冻结价的来源:catalog(精选表)/ litellm(社区价)/ 空(未定价,或迁移 015
	// 之前按精选表定的价;两者用 CostCovered 区分)。只有 litellm 有专门含义。
	// 与冻结价同进同退,重算范围按它筛选。
	CostSource string `json:"costSource,omitempty"`
```

上面四行是 eda2240 之后的原文(Batch 3 Open items 9 已处理)。合入时注释只写「空(未定价)」;015 不回填之后,空来源也包括 015 之前按精选表定的价,所以补了括号里的说明。

`internal/usage/store/query_scan.go`:`attemptColumns` 的末行改为

```go
	a.cost_formula,a.cost_unknown_reason,COALESCE(a.pricing_snapshot_id,''),a.cost_source`
```

`scanAttemptFrom` 里原来的 `destinations = append(destinations, &cost, &covered, &item.CostFormula, &item.CostUnknownReason, &item.PricingSnapshotID)` 换成:

```go
	destinations = append(destinations, &cost, &covered, &item.CostFormula, &item.CostUnknownReason,
		&item.PricingSnapshotID, &item.CostSource)
```

`internal/usage/store/values.go` 第 12 行(只有 `ingest_attempts.go` 用到它)换成:

```go
	placeholders38 = "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
```

`internal/usage/store/ingest_attempts.go`:插入列表的最后一行和 VALUES 改为

```go
	 cost_formula, cost_unknown_reason, pricing_snapshot_id, cost_source)
	VALUES (` + placeholders38 + `)
```

ON CONFLICT 的最后一行改为

```go
	pricing_snapshot_id=excluded.pricing_snapshot_id, cost_source=excluded.cost_source`
```

`upsertAttempt` 里原来的 `args = append(args, nullableInt(item.CostMicroUSD), ...)` 换成:

```go
	args = append(args, nullableInt(item.CostMicroUSD), boolInt(item.CostCovered), item.CostFormula,
		item.CostUnknownReason, nullableText(item.PricingSnapshotID), item.CostSource)
```

`internal/usage/store/ingest_merge.go` 第 96 行 `incoming.PricingSnapshotID = existing.PricingSnapshotID` 换成:

```go
	incoming.PricingSnapshotID, incoming.CostSource = existing.PricingSnapshotID, existing.CostSource
```

- [ ] **Step 4: 运行,确认通过**

```bash
go test -count=1 ./internal/usage/ ./internal/usage/store/
```
预期两个包都 `ok`。

- [ ] **Step 5: 变异检验:合并必须冻结来源**

```bash
mkdir -p /tmp/vibeone-b3-mut
sed 's/	incoming.PricingSnapshotID, incoming.CostSource = existing.PricingSnapshotID, existing.CostSource/	incoming.PricingSnapshotID = existing.PricingSnapshotID/' \
  internal/usage/store/ingest_merge.go > /tmp/vibeone-b3-mut/ingest_merge.go
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/store/ingest_merge.go" \
  /tmp/vibeone-b3-mut/ingest_merge.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestIngestFreezesCostSourceWithPrice$' ./internal/usage/store/
```
预期 FAIL:`frozen attempt = source "catalog" cost 40, want litellm/40`。

- [ ] **Step 6: 提交**

```bash
git add internal/usage/facts.go internal/usage/store/query_scan.go internal/usage/store/values.go \
  internal/usage/store/ingest_attempts.go internal/usage/store/ingest_merge.go \
  internal/usage/store/cost_source_ingest_test.go
git commit -m "feat(usage): 价格来源随冻结价摄入、合并与读取"
```

---

### Task 3.3: `freezeAttemptPrice` 写入价格来源

**Files**
- Modify: `internal/usage/runtime/priced_ingest_batch.go:68-77`(`freezeAttemptPrice`;Batch 2 没有改这个函数,只是 `priceAttempt` 变短,行号前移了 5 行)
- Test: `internal/usage/runtime/cost_source_freeze_test.go`

**Interfaces**
- Consumes: `pricing.Result.Source pricing.CostSource`(Batch 2)
- Produces: 摄入定价和历史补价都经 Batch 2 的 `priceAttempt` 调用 `freezeAttemptPrice`,写出的行带 `CostSource`。只有 `result.Coverage` 为真时才写来源;拒算的结果即使 `Source="litellm"` 也写空串(对应 Batch 2 open item 3 的口径决定)。

- [ ] **Step 1: 先写会失败的测试** `internal/usage/runtime/cost_source_freeze_test.go`

```go
package runtime

import (
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 冻结价时同时冻结来源;算不出价的不带来源,哪怕解析时落在了某张表上。
func TestFreezeAttemptPriceRecordsCostSource(t *testing.T) {
	cases := []struct {
		name   string
		result pricing.Result
		want   string
	}{
		{"catalog", pricing.Result{CostMicroUSD: usage.Int64(10), Coverage: true, Rule: "base",
			Source: pricing.CostSourceCatalog}, "catalog"},
		{"community", pricing.Result{CostMicroUSD: usage.Int64(10), Coverage: true, Rule: "litellm+base",
			Source: pricing.CostSourceCommunity}, "litellm"},
		{"uncovered", pricing.Result{Rule: "canonical_usage_unknown", Source: pricing.CostSourceCommunity}, ""},
	}
	for _, item := range cases {
		attempt := usage.NetworkAttempt{CostSource: "stale"}
		freezeAttemptPrice(&attempt, item.result)
		if attempt.CostSource != item.want {
			t.Fatalf("%s: cost source = %q, want %q", item.name, attempt.CostSource, item.want)
		}
	}
}
```

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run '^TestFreezeAttemptPriceRecordsCostSource$' ./internal/usage/runtime/
```
预期 FAIL:`catalog: cost source = "stale", want "catalog"`。

- [ ] **Step 3: 最小实现**

`freezeAttemptPrice` 里 `attempt.PricingSnapshotID = result.PricingSnapshotID` 后面有一段

```go
	if !result.Coverage {
		attempt.CostUnknownReason = result.Rule
	}
```

把它换成:

```go
	// 来源只跟着定出的价走:没定出价的行来源为空,重算时才会被「未定价」范围选中。
	attempt.CostSource = ""
	if result.Coverage {
		attempt.CostSource = string(result.Source)
	} else {
		attempt.CostUnknownReason = result.Rule
	}
```

- [ ] **Step 4: 运行,确认通过**

```bash
go test -count=1 ./internal/usage/runtime/
```
预期 `ok`。

- [ ] **Step 5: 提交**

```bash
git add internal/usage/runtime/priced_ingest_batch.go internal/usage/runtime/cost_source_freeze_test.go
git commit -m "feat(usage): 冻结价时同时记录价格来源"
```

---

### Task 3.4: 近似统计——PriceCoverage 新增两项、整库和增量共用一份指标 SQL、桶指标升到 v4 并兼容旧版

**Files**
- Modify: `internal/usage/query.go:40-45`(`PriceCoverage`)
- Create: `internal/usage/store/attempt_metrics.go`
- Modify: `internal/usage/store/bucket_facts.go:62-68`(`queryRequestAggregateFacts` 的查询)、`:100-110`(删掉 `const attemptMetricsSQL`)
- Modify: `internal/usage/store/bucket_range.go:127-141`(`queryRequestAggregateFactsBetween`)
- Modify: `internal/usage/store/query_scan.go:111-112`(`scanRequestProjectMetrics`)
- Modify: `internal/usage/store/bucket_sources.go:128-133`(`mergePriceCoverage`)
- Modify: `internal/usage/store/bucket_cache_version.go`(整个文件)
- Modify: `internal/usage/store/cache_query.go:157-165`(`knownCostForCachedMetrics`)
- Modify: `internal/usage/store/query_cost.go:129-150`(`summarizeProjectedCost`)
- Test: `internal/usage/store/cost_source_fixture_test.go`、`internal/usage/store/approximate_coverage_test.go`

**Interfaces**
- Produces:
  - `usage.PriceCoverage.ApproximateAttempts int64`(`json:"approximateAttempts"`)
  - `usage.PriceCoverage.ApproximateCostMicroUSD int64`(`json:"approximateCostMicroUsd"`)

  这两项会出现在 Dashboard、30 分钟桶、日桶、排行、会话和请求摘要里,只在快照价口径下才有值。
- store 内部新增:
  - `attemptMetricsSQL(scope string) string`
  - `const requestMetricsColumns`
  - `addApproximateCoverage(...)`
  - `const knownCostFieldMetricsVersion = 3`
  - `cachedBucketMetricsVersion` 改为 4
- 兼容:v3 桶行解出来近似项为 0。v3 写入时还没有社区价,0 就是事实,所以不重建缓存。
- `pricingMode=current`:近似两项恒为 0,因为 `PriceProjector` 不返回来源。前端从不发送 current(见 Batch 5),所以「其中 $Y 按社区价估算」只针对快照价口径,由 Batch 5 写明。

- [ ] **Step 1: 先写会失败的测试**

`internal/usage/store/cost_source_fixture_test.go`(本批 store 测试共用):

```go
package store

import (
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type costSourceFact struct {
	id     string
	offset time.Duration
	cost   int64
	source pricing.CostSource
}

// costSourceFacts 是重算与近似统计共用的四条调用:精选 100、社区 40 与 7(落在两个
// 30 分钟桶)、未定价一条。精选那条引用 pricingSnapshotFact,供按快照选行。
var costSourceFacts = []costSourceFact{
	{"exact", 5 * time.Minute, 100, pricing.CostSourceCatalog},
	{"approx-a", 10 * time.Minute, 40, pricing.CostSourceCommunity},
	{"approx-b", 35 * time.Minute, 7, pricing.CostSourceCommunity},
	{"unpriced", 65 * time.Minute, 0, pricing.CostSourceNone},
}

func seedCostSourceFacts(t *testing.T, db *Store) {
	t.Helper()
	start := latencyFilter().FromUTC
	var requests []usage.LogicalRequest
	var attempts []usage.NetworkAttempt
	for _, fact := range costSourceFacts {
		requests, attempts = appendLatencyFact(requests, attempts, latencyFact{fact.id, start.Add(fact.offset),
			100 * time.Millisecond, usage.CaptureLevelRequestReported, 10, fact.cost})
		last := &attempts[len(attempts)-1]
		last.CostSource = string(fact.source)
		if fact.source == pricing.CostSourceNone {
			last.CostMicroUSD, last.CostCovered = nil, false
		}
	}
	snapshot := pricingSnapshotFact()
	attempts[0].PricingSnapshotID = snapshot.ID
	ingestLatencyFacts(t, db, usage.IngestBatch{Requests: requests, Attempts: attempts,
		PricingSnapshots: []usage.PricingSnapshot{snapshot}})
}
```

`internal/usage/store/approximate_coverage_test.go`:

```go
package store

import (
	"context"
	"encoding/json"
	"testing"
)

// 近似部分从桶缓存一路带到 Dashboard:总览、30 分钟桶、排行与请求明细同一口径,
// 且近似金额已含在已知费用里(不是另一笔)。
func TestDashboardReportsApproximateCoverage(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	coverage := dashboard.PriceCoverage
	if coverage.TotalAttempts != 4 || coverage.PricedAttempts != 3 || dashboard.KnownCostMicroUSD != 147 {
		t.Fatalf("coverage = %#v known = %d", coverage, dashboard.KnownCostMicroUSD)
	}
	if coverage.ApproximateAttempts != 2 || coverage.ApproximateCostMicroUSD != 47 {
		t.Fatalf("approximate = %d/%d, want 2/47", coverage.ApproximateAttempts, coverage.ApproximateCostMicroUSD)
	}
	first := dashboard.ThirtyMinuteBuckets[0].PriceCoverage
	if first.ApproximateAttempts != 1 || first.ApproximateCostMicroUSD != 40 {
		t.Fatalf("first bucket approximate = %#v", first)
	}
	detail, err := db.GetRequest(context.Background(), "request-approx-b", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := detail.Summary.PriceCoverage; got.ApproximateAttempts != 1 || got.ApproximateCostMicroUSD != 7 {
		t.Fatalf("request detail approximate = %#v", got)
	}
}

// 升版本号不能让 v3 行的已知费用退回 v2 的读法;v3 行没有近似字段,读出来是 0。
func TestCachedMetricsV3StaysReadableAfterVersionBump(t *testing.T) {
	raw := `{"metricsVersion":3,"bucket":{"KnownCostMicroUSD":7},` +
		`"priceCoverage":{"pricedAttempts":1,"totalAttempts":1},"knownCostMicroUsd":42}`
	var metrics cachedBucketMetrics
	if err := json.Unmarshal([]byte(raw), &metrics); err != nil {
		t.Fatal(err)
	}
	if got := knownCostForCachedMetrics(metrics); got != 42 {
		t.Fatalf("v3 known cost = %d, want 42", got)
	}
	if metrics.PriceCoverage.ApproximateAttempts != 0 || metrics.PriceCoverage.ApproximateCostMicroUSD != 0 {
		t.Fatalf("v3 approximate = %#v", metrics.PriceCoverage)
	}
	legacy := cachedBucketMetrics{MetricsVersion: 2}
	legacy.Bucket.KnownCostMicroUSD = 7
	if got := knownCostForCachedMetrics(legacy); got != 7 {
		t.Fatalf("v2 known cost = %d, want 7", got)
	}
	if cachedBucketMetricsVersion <= knownCostFieldMetricsVersion {
		t.Fatalf("metrics version %d must stay above %d", cachedBucketMetricsVersion, knownCostFieldMetricsVersion)
	}
}
```

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run '^TestDashboardReportsApproximateCoverage$|^TestCachedMetricsV3StaysReadableAfterVersionBump$' ./internal/usage/store/
```
预期编译失败:`coverage.ApproximateAttempts undefined`、`undefined: knownCostFieldMetricsVersion`。

- [ ] **Step 3: 最小实现**

`internal/usage/query.go`:在 `PriceCoverage` 的 `TotalTokens` 字段后面插入:

```go
	// ApproximateAttempts / ApproximateCostMicroUSD 是已定价部分里按社区价估算的调用数与金额,
	// 已含在 PricedAttempts 与已知费用里;界面据此写「其中 $Y 按社区价估算」。
	ApproximateAttempts     int64 `json:"approximateAttempts"`
	ApproximateCostMicroUSD int64 `json:"approximateCostMicroUsd"`
```

新建 `internal/usage/store/attempt_metrics.go`:

```go
package store

import (
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// approximateAttemptCondition 认的是冻结在库里的来源:按社区价定出的价记作近似。
const approximateAttemptCondition = `a.cost_covered=1 AND a.cost_source='` +
	string(pricing.CostSourceCommunity) + `'`

// attemptMetricsSQL 按 request 汇总 attempt 的费用、覆盖率与近似部分。整库重建与按桶增量
// 重建共用这一份,scope 只决定取哪些 attempt(JOIN/WHERE),两条路径写出的桶指标才一致。
func attemptMetricsSQL(scope string) string {
	return `SELECT a.request_id,
	SUM(CASE WHEN a.cost_covered=1 AND a.cost_micro_usd IS NOT NULL THEN a.cost_micro_usd ELSE 0 END) cost,
	SUM(CASE WHEN a.cost_covered=1 THEN 1 ELSE 0 END) priced_attempts,COUNT(*) total_attempts,
	SUM(CASE WHEN a.cost_covered=1 THEN ` + attemptTokenExpression("a") + ` ELSE 0 END) priced_tokens,
	SUM(` + attemptTokenExpression("a") + `) total_tokens,
	SUM(CASE WHEN ` + approximateAttemptCondition + ` THEN 1 ELSE 0 END) approximate_attempts,
	SUM(CASE WHEN ` + approximateAttemptCondition + ` AND a.cost_micro_usd IS NOT NULL
		THEN a.cost_micro_usd ELSE 0 END) approximate_cost,
	SUM(CASE WHEN a.error<>'' OR a.http_status>=400 OR a.status='error' THEN 1 ELSE 0 END) errors
	FROM network_attempts a ` + scope + ` GROUP BY a.request_id`
}

// requestMetricsColumns 是外层 SELECT 里接 attemptMetricsSQL 的列,顺序与
// scanRequestProjectMetrics 的扫描目标一一对应。
const requestMetricsColumns = `COALESCE(s.project,''),m.cost,
	COALESCE(m.total_attempts,0)>0 AND m.total_attempts=m.priced_attempts,
	COALESCE(m.priced_attempts,0),COALESCE(m.total_attempts,0),
	COALESCE(m.priced_tokens,0),COALESCE(m.total_tokens,0),
	COALESCE(m.approximate_attempts,0),COALESCE(m.approximate_cost,0),COALESCE(m.errors,0)`

// addApproximateCoverage 在快照价口径下把社区价定出的调用计入近似部分。
func addApproximateCoverage(coverage *usage.PriceCoverage, attempt usage.NetworkAttempt, cost int64) {
	if attempt.CostSource != string(pricing.CostSourceCommunity) {
		return
	}
	coverage.ApproximateAttempts++
	coverage.ApproximateCostMicroUSD = saturatingAdd(coverage.ApproximateCostMicroUSD, cost)
}
```

`internal/usage/store/bucket_facts.go`:删掉第 100–110 行整个 `const attemptMetricsSQL = ...`,连同紧跟其后的空行(否则 `gofmt -l` 报这个文件)。`queryRequestAggregateFacts` 里的 `query :=` 换成:

```go
	query := "SELECT " + requestColumns + "," + requestMetricsColumns + `
		FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id LEFT JOIN (` +
		attemptMetricsSQL("") + `) m ON m.request_id=r.id ORDER BY r.started_at,r.id`
```

`internal/usage/store/bucket_range.go`:`queryRequestAggregateFactsBetween` 里的 `metrics :=` 和 `query :=` 两段换成下面的代码。`args` 那行不动,仍是 4 个时间参数,顺序不变。

```go
	metrics := attemptMetricsSQL(`JOIN logical_requests selected ON selected.id=a.request_id
		WHERE selected.started_at>=? AND selected.started_at<?`)
	query := "SELECT " + requestColumns + "," + requestMetricsColumns + ` FROM logical_requests r
		LEFT JOIN sessions s ON s.id=r.session_id LEFT JOIN (` + metrics + `) m ON m.request_id=r.id
		WHERE r.started_at>=? AND r.started_at<? ORDER BY r.started_at,r.id`
```

增量路径的 cost 原来是 `SUM(a.cost_micro_usd)`,现在与整库路径统一为「只加已定价的行」。产出不变:未定价行的 cost 一定是 NULL,`aggregate.addCost` 对未覆盖的 fact 也不看金额。

`internal/usage/store/query_scan.go` 的 `scanRequestProjectMetrics`:

```go
	destinations = append(destinations, &project, &cost, &covered, &coverage.PricedAttempts,
		&coverage.TotalAttempts, &coverage.PricedTokens, &coverage.TotalTokens,
		&coverage.ApproximateAttempts, &coverage.ApproximateCostMicroUSD, &errors)
```

`internal/usage/store/bucket_sources.go`:在 `mergePriceCoverage` 末尾插入:

```go
	total.ApproximateAttempts = saturatingAdd(total.ApproximateAttempts, item.ApproximateAttempts)
	total.ApproximateCostMicroUSD = saturatingAdd(total.ApproximateCostMicroUSD, item.ApproximateCostMicroUSD)
```

`internal/usage/store/bucket_cache_version.go` 整个文件替换为:

```go
package store

// cachedBucketMetricsVersion 4:PriceCoverage 带出近似(社区价)调用数与金额。
// v3 行没有这两项,读出来是 0——v3 写入时还不存在社区价,0 就是事实,不必重建。
const cachedBucketMetricsVersion = 4

// knownCostFieldMetricsVersion 是起用 cachedBucketMetrics.KnownCostMicroUSD 的版本;
// 更早的行把小计存在 aggregate.Bucket 上。升主版本号时这条分界不能跟着动。
const knownCostFieldMetricsVersion = 3
```

`internal/usage/store/cache_query.go`:`knownCostForCachedMetrics` 里的版本判断改为:

```go
	if metrics.MetricsVersion >= knownCostFieldMetricsVersion {
```

`internal/usage/store/query_cost.go`:在 `summarizeProjectedCost` 的 `result.known = saturatingAdd(result.known, *cost)` 之后插入:

```go
		if mode == usage.PricingModeSnapshot {
			addApproximateCoverage(&result.coverage, attempt, *cost)
		}
```

- [ ] **Step 4: 运行,确认通过**

```bash
go test -count=1 ./internal/usage/ ./internal/usage/store/ ./internal/usage/runtime/ ./internal/usage/integration/
```
预期全部 `ok`。

- [ ] **Step 5: 变异检验**

(a) 版本分界跟着主版本号一起变:

```bash
mkdir -p /tmp/vibeone-b3-mut
sed 's/metrics.MetricsVersion >= knownCostFieldMetricsVersion/metrics.MetricsVersion >= cachedBucketMetricsVersion/' \
  internal/usage/store/cache_query.go > /tmp/vibeone-b3-mut/cache_query.go
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/store/cache_query.go" \
  /tmp/vibeone-b3-mut/cache_query.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestCachedMetricsV3StaysReadableAfterVersionBump$' ./internal/usage/store/
```
预期 FAIL:`v3 known cost = 7, want 42`。

(b) 近似条件不看来源:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/store/attempt_metrics.go").read_text()
old = "const approximateAttemptCondition = `a.cost_covered=1 AND a.cost_source='` +\n\tstring(pricing.CostSourceCommunity) + `'`"
assert old in src
pathlib.Path("/tmp/vibeone-b3-mut/attempt_metrics.go").write_text(
    src.replace(old, "const approximateAttemptCondition = `a.cost_covered=1`"))
EOF
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/store/attempt_metrics.go" \
  /tmp/vibeone-b3-mut/attempt_metrics.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestDashboardReportsApproximateCoverage$' ./internal/usage/store/
```
预期 FAIL:`approximate = 3/147, want 2/47`。

- [ ] **Step 6: 提交**

```bash
git add internal/usage/query.go internal/usage/store/attempt_metrics.go internal/usage/store/bucket_facts.go \
  internal/usage/store/bucket_range.go internal/usage/store/query_scan.go internal/usage/store/bucket_sources.go \
  internal/usage/store/bucket_cache_version.go internal/usage/store/cache_query.go internal/usage/store/query_cost.go \
  internal/usage/store/cost_source_fixture_test.go internal/usage/store/approximate_coverage_test.go
git commit -m "feat(usage): 桶指标与价格覆盖率带出社区价近似部分"
```

---

### Task 3.5: 重算范围——`RepriceSelector.Sources`、选行条件、写回来源

**Files**
- Modify: `internal/usage/reprice.go`(Batch 1 新建的 `RepriceSelector`)
- Modify: `internal/usage/store/reprice.go`(Batch 1 的 `repriceCondition` 加一个 `Sources` 分支;`updateAttemptPrices` 写 `cost_source`)
- Test: `internal/usage/store/reprice_selector_test.go`

**Interfaces**
- Consumes:
  - Batch 1 的 `usage.RepriceSelector{Unpriced bool; SnapshotIDs []string; SnapshotModels []SnapshotModel}`
  - Batch 1 store 包里的 `defaultRepriceListLimit`、`unpricedAttemptCondition`、`repriceCondition`、`repriceCursor`、`repriceCandidateQuery`、`scanAttemptFrom`
  - 测试辅助 `repriceCandidateIDs`(Batch 1 的 `reprice_candidates_test.go`)、`explainQueryPlan`(Batch 1 的 `reprice_paging_test.go`)、`pricingSnapshotFact`(`ingest_pricing_test.go`)、本批 Task 3.4 的 `seedCostSourceFacts`
- Produces:
  - `usage.RepriceSelector.Sources []string`(`json:"sources,omitempty"`)
  - `func (store *Store) ListRepriceCandidates(...)`:签名与分页方式都不变;语义是四类取并集,选择器为空时返回 `nil, nil`
  - `repriceCondition` 新增 `Sources` 分支(`a.cost_source IN (...)`)
  - `ApplyRepricedAttempts` 写回时一并写 `cost_source`
- 不新建 `repriceCandidateStatement` 一类的第二个拼语句函数,不改 `ListRepriceCandidates`、`reprice_paging.go` 与 `snapshotModelCondition`。候选必须继续按 (请求时间, 请求 ID, attempt ID) 分页:attempt ID 是内容哈希,按 ID 分页时每页散在整个历史上,逐页提交的增量建桶会变成「页数 × 全量」(Batch 1 的 `TestRepricePagesRebuildEachBucketBoundedTimes` 钉着)。

- [ ] **Step 0: 确认 Batch 1 的锚点**

```bash
grep -n 'SnapshotIDs \[\]string `json:"snapshotIds,omitempty"`\|SnapshotModels \[\]SnapshotModel `json:"snapshotModels,omitempty"`' internal/usage/reprice.go
grep -n 'condition, args := repriceCondition(selector)\|^func repriceCondition\|parts := make(\[\]string, 0, 3)\|query, args := repriceCandidateQuery(condition, args, cursor, limit)\|const defaultRepriceListLimit\|const unpricedAttemptCondition\|nullableText(attempt.PricingSnapshotID), attempt.ID)' internal/usage/store/reprice.go
grep -n '^func repriceCandidateQuery\|^func (store \*Store) repriceCursorAfter\|repriceCandidateFrom   = ' internal/usage/store/reprice_paging.go
grep -n '^func snapshotModelCondition\|^func (store \*Store) ListPricedSnapshotModels' internal/usage/store/reprice_snapshot_models.go
```
预期依次命中 2、7、3、2 行。任何一条对不上,说明合入的代码与 Batch 1 计划不一致,停下来核对后再继续。

- [ ] **Step 1: 先写会失败的测试** `internal/usage/store/reprice_selector_test.go`

```go
package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 四类重算范围各自只选中自己的行,组合时取并集;空选择器不选任何行。
func TestListRepriceCandidatesSelectorRanges(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	community := string(pricing.CostSourceCommunity)
	cases := []struct {
		name     string
		selector usage.RepriceSelector
		want     []string
	}{
		{"empty", usage.RepriceSelector{}, nil},
		{"unpriced", usage.RepriceSelector{Unpriced: true}, []string{"attempt-unpriced"}},
		{"community", usage.RepriceSelector{Sources: []string{community}},
			[]string{"attempt-approx-a", "attempt-approx-b"}},
		{"startup", usage.RepriceSelector{Unpriced: true, Sources: []string{community}},
			[]string{"attempt-approx-a", "attempt-approx-b", "attempt-unpriced"}},
		{"corrections", usage.RepriceSelector{SnapshotIDs: []string{pricingSnapshotFact().ID}},
			[]string{"attempt-exact"}},
		{"snapshot model", usage.RepriceSelector{SnapshotModels: []usage.SnapshotModel{exactSnapshotModel()}},
			[]string{"attempt-exact"}},
	}
	for _, item := range cases {
		page, err := db.ListRepriceCandidates(context.Background(), item.selector, "", 10)
		if err != nil {
			t.Fatalf("%s: %v", item.name, err)
		}
		if got := repriceCandidateIDs(page); !slices.Equal(got, item.want) {
			t.Fatalf("%s: ids = %v, want %v", item.name, got, item.want)
		}
	}
}

// 四类范围取并集后仍按调用时间分页,游标仍是上一页最后一条的 attempt id。
// attempt-exact(+5m)排在 attempt-approx-a(+10m)之前;按 attempt id 分页它会排到第三。
func TestListRepriceCandidatesPagesAllRangesByCallTime(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	selector := usage.RepriceSelector{Unpriced: true, Sources: []string{string(pricing.CostSourceCommunity)},
		SnapshotModels: []usage.SnapshotModel{exactSnapshotModel()}}
	var seen []string
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), selector, afterID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		seen = append(seen, page[0].ID)
		afterID = page[0].ID
	}
	want := []string{"attempt-exact", "attempt-approx-a", "attempt-approx-b", "attempt-unpriced"}
	if !slices.Equal(seen, want) {
		t.Fatalf("paged ids = %v, want %v", seen, want)
	}
}

// 带上按来源选行后,仍顺着请求时间索引走、不对全部候选排序(判据同 Batch 1 的
// TestRepriceCandidateQueryWalksRequestTimeIndex)。
func TestRepriceCandidateQueryBySourceWalksRequestTimeIndex(t *testing.T) {
	db := openTestStore(t)
	condition, args := repriceCondition(usage.RepriceSelector{Unpriced: true,
		Sources: []string{string(pricing.CostSourceCommunity)}})
	cursor := repriceCursor{startedAt: 1, requestID: "request", attemptID: "attempt"}
	for _, item := range []repriceCursor{{}, cursor} {
		statement, statementArgs := repriceCandidateQuery(condition, args, item, defaultRepriceListLimit)
		plan := explainQueryPlan(t, db, statement, statementArgs)
		if !strings.Contains(plan, "logical_requests_time_id_idx") || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("reprice candidate plan sorts every candidate:\n%s", plan)
		}
	}
}

// 写回重算结果时来源跟着冻结价一起改:社区价行被精选表接管后必须变成 catalog。
func TestApplyRepricedAttemptsWritesCostSource(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	page, err := db.ListRepriceCandidates(context.Background(),
		usage.RepriceSelector{Sources: []string{string(pricing.CostSourceCommunity)}}, "", 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("candidates = %#v, %v", page, err)
	}
	repriced := page[0]
	repriced.CostMicroUSD = usage.Int64(55)
	repriced.CostSource = string(pricing.CostSourceCatalog)
	if count, err := db.ApplyRepricedAttempts(context.Background(), []usage.NetworkAttempt{repriced}, nil); err != nil || count != 1 {
		t.Fatalf("apply = %d, %v", count, err)
	}
	assertCostSource(t, db, repriced.ID, string(pricing.CostSourceCatalog))
}

// exactSnapshotModel 是 seedCostSourceFacts 里 attempt-exact 的 (快照, 原始模型名)。
func exactSnapshotModel() usage.SnapshotModel {
	return usage.SnapshotModel{SnapshotID: pricingSnapshotFact().ID, Model: "gpt-5"}
}
```

`seedCostSourceFacts` 的四条调用依次在 +5m(exact)、+10m(approx-a)、+35m(approx-b)、+65m(unpriced),模型都是 `gpt-5`,exact 引用 `pricingSnapshotFact()`。按调用时间与按 attempt ID 排序只在 exact 上不同,第二条测试靠它区分两种分页。

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run 'RepriceCandidate|^TestApplyRepricedAttemptsWritesCostSource$' ./internal/usage/store/
```
预期编译失败:`unknown field Sources in struct literal of type usage.RepriceSelector`。

- [ ] **Step 3: 最小实现**

`internal/usage/reprice.go`:在 Batch 1 的 `SnapshotModels` 字段之后加一个字段。把

```go
	SnapshotModels []SnapshotModel `json:"snapshotModels,omitempty"`
}
```

换成

```go
	SnapshotModels []SnapshotModel `json:"snapshotModels,omitempty"`
	// Sources 选中冻结价来源(cost_source)在列表里的行,如社区表更新后重算 litellm 行。
	Sources []string `json:"sources,omitempty"`
}
```

`internal/usage/store/reprice.go` 改两处。

1. `repriceCondition` 加 `Sources` 分支。把 Batch 1 的开头

```go
func repriceCondition(selector usage.RepriceSelector) (string, []any) {
	parts := make([]string, 0, 3)
	var args []any
	if selector.Unpriced {
		parts = append(parts, unpricedAttemptCondition)
	}
```

换成

```go
// repriceCondition 把重算范围拼成并集:未定价 / 指定价格来源 / 指定定价快照 / 指定 (快照, 模型名)。
// 全部为空时返回空串,ListRepriceCandidates 直接给空页。这里只拼条件,分页与排序由 repriceCandidateQuery 负责。
func repriceCondition(selector usage.RepriceSelector) (string, []any) {
	parts := make([]string, 0, 4)
	var args []any
	if selector.Unpriced {
		parts = append(parts, unpricedAttemptCondition)
	}
	if sources := uniqueStrings(selector.Sources); len(sources) > 0 {
		parts = append(parts, "a.cost_source IN ("+placeholders(len(sources))+")")
		args = append(args, stringArgs(sources)...)
	}
```

函数余下的 `SnapshotIDs`、`SnapshotModels` 两个分支与 `return strings.Join(parts, " OR "), args` 原样保留。`ListRepriceCandidates` 不动:它已经是「`repriceCondition` 为空就返回空页 → `repriceCursorAfter` 定位游标 → `repriceCandidateQuery` 按调用时间拼一页」。`uniqueStrings`、`placeholders`、`stringArgs` 和 `strings` import 都是现成的,不新增、不重复声明。

2. 在 `updateAttemptPrices` 里,Batch 1 的

```go
	const query = `UPDATE network_attempts SET cost_micro_usd=?, cost_covered=?,
		cost_formula=?, cost_unknown_reason=?, pricing_snapshot_id=? WHERE id=?`
```

换成

```go
	const query = `UPDATE network_attempts SET cost_micro_usd=?, cost_covered=?,
		cost_formula=?, cost_unknown_reason=?, pricing_snapshot_id=?, cost_source=? WHERE id=?`
```

同一函数里的

```go
			nullableText(attempt.PricingSnapshotID), attempt.ID)
```

换成

```go
			nullableText(attempt.PricingSnapshotID), attempt.CostSource, attempt.ID)
```

- [ ] **Step 4: 运行,确认通过**

```bash
go test -count=1 ./internal/usage/store/
grep -n 'repriceCandidateStatement\|ORDER BY a\.id' internal/usage/store/reprice*.go ; test $? -eq 1
```
预期:`ok`,包括 Batch 1 的 `TestListRepriceCandidatesHonorsSelector`、`TestListRepriceCandidatesSelectsSnapshotModels`、`TestListRepriceCandidatesPagesByCallTime`、`TestRepriceCandidateQueryWalksRequestTimeIndex`、`TestRepricePagesRebuildEachBucketBoundedTimes`;`grep` 无输出(没有第二个拼语句函数,也没有退回按 attempt ID 分页)。

查询计划:补价选行固定以 `logical_requests` 为外层(`CROSS JOIN`),带上 `Sources` 后仍是 `SEARCH r USING COVERING INDEX logical_requests_time_id_idx` + `SEARCH a USING INDEX network_attempts_request_time_idx (request_id=?)`,只对同一请求内的 attempt 排序(`USE TEMP B-TREE FOR LAST TERM OF ORDER BY`),不对全部候选排序(2026-10-09 在副本里核对)。所以补价选行用不到按 `cost_source` 的索引。Task 3.1 最终不给 `cost_source` 建索引(eda2240);唯一需要按来源快速统计的 Batch 4 Task 4.9「按社区价估算的模型」经快照索引定位(`pricing_snapshots.version` 的前缀区间 + `network_attempts_pricing_snapshot_idx`),不按 `cost_source` 扫全表。

- [ ] **Step 5: 变异检验:按 cost_source 筛选**

```bash
mkdir -p /tmp/vibeone-b3-mut
sed 's/"a.cost_source IN ("/"a.cost_source NOT IN ("/' internal/usage/store/reprice.go > /tmp/vibeone-b3-mut/reprice.go
! diff -q internal/usage/store/reprice.go /tmp/vibeone-b3-mut/reprice.go >/dev/null && echo "变异已生效"
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/store/reprice.go" \
  /tmp/vibeone-b3-mut/reprice.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestListRepriceCandidatesSelectorRanges$' ./internal/usage/store/
```
预期先输出 `变异已生效`,然后 FAIL:`community: ids = [attempt-exact attempt-unpriced], want [attempt-approx-a attempt-approx-b]`。

- [ ] **Step 6: 提交**

```bash
git add internal/usage/reprice.go internal/usage/store/reprice.go internal/usage/store/reprice_selector_test.go
git commit -m "feat(usage): 重算范围支持按价格来源选行"
```

---

### Task 3.6: 增量桶重建的守护测试(实现已在 Batch 1 Task 1.7)

Batch 1 已经把 `ApplyRepricedAttempts` 改成 `planBucketCacheChangesTx` + `rebuildAffectedBucketCachesTx`,本 Task 不改生产代码。`store.rebuildRegisteredBucketCachesTx` 保留,Batch 1 的测试辅助 `rebuildAllBucketsForTest` 还在用它。

Batch 1 的 `TestRepriceIncrementalBucketsMatchFullRebuild` 只覆盖精选价。本 Task 补两条守护:
- 带社区价来源的行经增量路径重建后,近似统计与整库重建逐行一致;
- 与本次重算无关的桶原样保留。

**Files**
- Test: `internal/usage/store/reprice_buckets_test.go`

**Interfaces**
- Consumes:
  - Batch 1 的 `ApplyRepricedAttempts`
  - Batch 1 测试辅助 `dumpUsageBuckets`、`rebuildAllBucketsForTest`
  - 本批的 `seedCostSourceFacts`、`RepriceSelector.Sources`

- [ ] **Step 1: 写守护测试** `internal/usage/store/reprice_buckets_test.go`

```go
package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// sentinelBucketOffset 让哨兵桶落在当天、但远离四条夹具调用所在的桶。
const sentinelBucketOffset = 10 * time.Hour

// 社区价行经补价改写后,增量重建出的桶(含近似统计)必须与整库重建逐行一致,
// 否则增量路径会留下与事实表对不上的近似金额。
func TestRepriceIncrementalBucketsCarryApproximateCoverage(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	if _, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	page, err := db.ListRepriceCandidates(ctx, usage.RepriceSelector{Unpriced: true,
		Sources: []string{string(pricing.CostSourceCommunity)}}, "", 10)
	if err != nil || len(page) != 3 {
		t.Fatalf("candidates = %d, %v", len(page), err)
	}
	page[0].CostMicroUSD, page[0].CostSource = usage.Int64(50), string(pricing.CostSourceCatalog)
	page[2].CostMicroUSD, page[2].CostCovered = usage.Int64(9), true
	page[2].CostFormula, page[2].CostUnknownReason = "litellm+base", ""
	page[2].CostSource = string(pricing.CostSourceCommunity)
	if count, err := db.ApplyRepricedAttempts(ctx, []usage.NetworkAttempt{page[0], page[2]}, nil); err != nil || count != 2 {
		t.Fatalf("apply = %d, %v", count, err)
	}
	incremental := dumpUsageBuckets(t, db)
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !slices.Equal(incremental, full) {
		t.Fatalf("incremental buckets differ from full rebuild:\nincremental=%v\nfull=%v", incremental, full)
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	coverage := dashboard.PriceCoverage
	if coverage.PricedAttempts != 4 || coverage.ApproximateAttempts != 2 || coverage.ApproximateCostMicroUSD != 16 ||
		dashboard.EstimatedCostMicroUSD == nil || *dashboard.EstimatedCostMicroUSD != 166 {
		t.Fatalf("after reprice coverage = %#v cost = %v", coverage, dashboard.EstimatedCostMicroUSD)
	}
}

// 只重建受影响的桶:与这次重算无关的桶行原样保留;退回整库重建会把它清掉。
func TestApplyRepricedAttemptsLeavesUnrelatedBuckets(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	if _, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	sentinel := latencyFilter().FromUTC.Add(sentinelBucketOffset)
	if _, err := db.db.Exec(`INSERT INTO usage_buckets (timezone,aggregation_version,bucket_start_utc,
		bucket_end_utc,source_tool,metrics_json,rebuilt_at) VALUES ('UTC',?,?,?,'sentinel','{}',0)`,
		defaultAggregationVersion, timestamp(sentinel), timestamp(sentinel.Add(30*time.Minute))); err != nil {
		t.Fatal(err)
	}
	page, err := db.ListRepriceCandidates(context.Background(),
		usage.RepriceSelector{Sources: []string{string(pricing.CostSourceCommunity)}}, "", 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("candidates = %d, %v", len(page), err)
	}
	page[0].CostMicroUSD = usage.Int64(41)
	if _, err := db.ApplyRepricedAttempts(context.Background(), page, nil); err != nil {
		t.Fatal(err)
	}
	if got := rowCountWhere(t, db, tablePredicate{table: "usage_buckets", where: "source_tool='sentinel'"}); got != 1 {
		t.Fatalf("unrelated bucket rows = %d, want 1 (reprice rebuilt the whole cache)", got)
	}
}
```

- [ ] **Step 2: 运行,确认已经通过**

```bash
go test -count=1 -run '^TestRepriceIncrementalBucketsCarryApproximateCoverage$|^TestApplyRepricedAttemptsLeavesUnrelatedBuckets$' ./internal/usage/store/
```
预期 `ok`。这两条是守护测试,Batch 1 的实现已经满足。如果 FAIL,说明 Batch 1 的增量建桶或本批 Task 3.4 的指标 SQL 有回归,按 `superpowers:systematic-debugging` 找根因,不要改测试去迁就。

- [ ] **Step 3: 变异检验,证明守护有效**

(a) 退回整库重建:

```bash
mkdir -p /tmp/vibeone-b3-mut
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/store/reprice.go").read_text()
old = "store.rebuildAffectedBucketCachesTx(ctx, tx, plan)"
assert src.count(old) == 1
new = 'func() error { _ = plan; return store.rebuildBucketCacheTx(ctx, tx, "UTC", defaultAggregationVersion) }()'
pathlib.Path("/tmp/vibeone-b3-mut/reprice.go").write_text(src.replace(old, new))
EOF
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/store/reprice.go" \
  /tmp/vibeone-b3-mut/reprice.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestApplyRepricedAttemptsLeavesUnrelatedBuckets$' ./internal/usage/store/
```
预期 FAIL:`unrelated bucket rows = 0, want 1 (reprice rebuilt the whole cache)`。

(b) 建桶计划漏掉被改的 attempt:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/store/reprice.go").read_text()
old = "usage.IngestBatch{Attempts: attempts}"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice.go").write_text(src.replace(old, "usage.IngestBatch{}"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceIncrementalBucketsCarryApproximateCoverage$' ./internal/usage/store/
```
预期 FAIL:`incremental buckets differ from full rebuild`。

- [ ] **Step 4: 提交**

```bash
git add internal/usage/store/reprice_buckets_test.go
git commit -m "test(usage): 守护补价增量建桶的近似统计与无关桶"
```

---

### Task 3.7: runtime 重算范围——`RepriceScope.Community`、写回规则、启动带上社区价行

**Files**
- Modify: `internal/usage/runtime/reprice.go`
  - `RepriceScope` 加 `Community`
  - `repriceSelector` 只改构造 `selector` 的那一行(换成 `repriceSelectorFor(scope)`),Corrections 分支逐字保留
  - 改 `applyRepricePage` 的跳过条件
- Create: `internal/usage/runtime/reprice_scope.go`
- Modify: `internal/usage/runtime/reprice_test.go`(Batch 1 的 `stubSelects` 也要认 `Sources`,保留 `SnapshotModels` 分支)
- Modify: `internal/app/usage_agent.go`(`repriceHook` 的注释与 `Start` 里的范围)
- Test: `internal/usage/runtime/reprice_scope_test.go`、`internal/usage/runtime/reprice_sources_fixture_test.go`、`internal/usage/runtime/reprice_sources_test.go`、`internal/usage/runtime/reprice_community_stable_test.go`(Batch 3 合并前补,见 Step 1b)

**Interfaces**
- Consumes:
  - Batch 1:`func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`、`repriceStoreStub`、`mustRepricePricing`、`correctedSnapshotIDs`、`supersededAliasModels`、`RepriceStore.ListPricedSnapshotModels`
  - Batch 1 的测试辅助:`frozenUnder`(`reprice_corrections_version_test.go`)、`catalogWithoutOpus55` / `opusAttempt`(`reprice_alias_supersede_test.go`)、`testCatalog`(`pricing_test.go`)
  - Batch 2:`CatalogRuntime{CurrentCatalog, CurrentCommunity, Check}`、`pricing.ParseCommunityTable`、`pricing.CommunityRulePrefix`、`priceAttempt(pricing.Sources, ...)`
  - 现有测试辅助:`pricedIngestBatch`、`pricedIngestCatalog`(`priced_ingest_test.go`)
- Produces:
  - `RepriceScope.Community bool`
  - `repriceSelectorFor(scope RepriceScope) usage.RepriceSelector`:只管未定价与社区价两类;精选价修正的两类范围(`SnapshotIDs`、`SnapshotModels`)仍由 `repriceSelector` 的 Corrections 分支设置
  - `repriceKeeps(original, repriced usage.NetworkAttempt) bool`
  - 测试替身 `sourcesRuntimeStub`。Batch 4 Task 4.9 给 `CatalogRuntime` 加 `CommunityStatus` 时,同时给这个替身补上该方法。
- 写回规则(编排方决定 3):新结果定出了价,并且金额、口径(`CostFormula`)、来源、快照 ID 四项至少一项变了,才写回。
  - **Batch 3 合并前补(df3fc3b)**:社区价行(原值 `cost_source='litellm'`)只比金额、口径、来源,不看快照 ID。社区价快照 ID 带整份原表的 sha256(版本是 `litellm:<sha256 前 12 位>`),上游几乎每天都改与本机无关的条目;若只因快照变化就写回,每天都会改写全部社区价行、重建桶、堆积 `pricing_snapshots`。精选价行(含 015 之前定价、来源为空的行)仍按四项判定。

  这样写有三个效果:
  - Batch 1 的 `TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval` 继续要求 count==2:两条都是精选价行,金额不变的那条也换到新快照上,下次启动不再被选中。
  - 社区表不变时,同一张表算出的快照 ID 相同,社区价行不会每次启动都改写一遍。
  - 社区表只改了无关条目时,快照 ID 变了、金额与口径没变,社区价行同样不写回(`TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange`)。代价是这些行留在旧快照上;下一次真正变价时随写回换到新快照。

- [ ] **Step 0: 确认 Batch 1/2 合入后的锚点**

```bash
grep -n 'Corrections bool\|^func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,\|selector := usage.RepriceSelector{Unpriced: true}\|selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)\|selector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)\|repriceSelector(ctx, repo, sources.Catalog, scope)\|snapshot, found, err := priceAttempt(page.sources, page.aliases, &attempt)\|if !attempt.CostCovered || attempt.CostMicroUSD == nil {' internal/usage/runtime/reprice.go
grep -n 'return selector.Unpriced && unpriced || slices.Contains(selector.SnapshotIDs, attempt.PricingSnapshotID)\|if slices.Contains(selector.SnapshotModels, usage.SnapshotModel{SnapshotID: attempt.PricingSnapshotID, Model: attempt.Model}) {' internal/usage/runtime/reprice_test.go
grep -n 'usageruntime.RepriceScope{Corrections: true})' internal/app/usage_agent.go
grep -n '^func frozenUnder\|^func catalogWithoutOpus55\|^func opusAttempt' internal/usage/runtime/reprice_corrections_version_test.go internal/usage/runtime/reprice_alias_supersede_test.go
```
预期依次命中 8、2、1、3 行。任何一条对不上就停下,先核对两批实际合入的代码。

- [ ] **Step 1: 先写会失败的测试**

`internal/usage/runtime/reprice_scope_test.go`:

```go
package runtime

import (
	"context"
	"slices"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestRepriceSelectorForScope(t *testing.T) {
	community := string(pricing.CostSourceCommunity)
	if startup := repriceSelectorFor(RepriceScope{Community: true}); !startup.Unpriced ||
		!slices.Equal(startup.Sources, []string{community}) {
		t.Fatalf("community selector = %#v", startup)
	}
	if plain := repriceSelectorFor(RepriceScope{Corrections: true}); !plain.Unpriced || len(plain.Sources) != 0 {
		t.Fatalf("unpriced-only selector = %#v", plain)
	}
}

// 装上新精选表后的补价(Corrections+Community)要同时带上社区价行与 Batch 1 的两类修正范围。
// 照旧写法把 repriceSelector 整段换掉,经别名定价、模型已被收录的历史行就再也选不中。
func TestRepriceSelectorKeepsCorrectionRangesWithCommunity(t *testing.T) {
	aliases := map[string]string{"claude-opus-5-5": "claude-opus-5"}
	store := frozenUnder(t, catalogWithoutOpus55(t), aliases, opusAttempt("attempt-alias", "claude-opus-5-5"))
	adapter := mustRepricePricing(t, testCatalog(t))
	adapter.PublishModelAliases(aliases)
	scope := RepriceScope{Corrections: true, Community: true}
	if _, err := adapter.RepriceStored(context.Background(), store, scope); err != nil {
		t.Fatal(err)
	}
	selector := store.selectors[0]
	want := []usage.SnapshotModel{{SnapshotID: store.attempts[0].PricingSnapshotID, Model: "claude-opus-5-5"}}
	if !selector.Unpriced || !slices.Equal(selector.Sources, []string{string(pricing.CostSourceCommunity)}) ||
		!slices.Equal(selector.SnapshotModels, want) {
		t.Fatalf("catalog upgrade selector = %#v", selector)
	}
}

func TestRepriceKeepsOnlyChangedPricedResults(t *testing.T) {
	priced := func(cost int64, formula, source string) usage.NetworkAttempt {
		return usage.NetworkAttempt{CostMicroUSD: usage.Int64(cost), CostCovered: true,
			CostFormula: formula, CostSource: source, PricingSnapshotID: "sha256:" + source + "/" + formula}
	}
	community, catalog := string(pricing.CostSourceCommunity), string(pricing.CostSourceCatalog)
	resnapshotted := priced(5, "base", catalog)
	resnapshotted.PricingSnapshotID = "sha256:next-catalog"
	republished := priced(5, "litellm+base", community)
	republished.PricingSnapshotID = "sha256:next-community-table"
	sourceOnly := priced(5, "base", community)
	sourceOnly.PricingSnapshotID = "sha256:" + catalog + "/base"
	formulaOnly := priced(5, "litellm+long_context", community)
	formulaOnly.PricingSnapshotID = republished.PricingSnapshotID
	cases := []struct {
		name               string
		original, repriced usage.NetworkAttempt
		want               bool
	}{
		{"newly priced", usage.NetworkAttempt{}, priced(5, "base", catalog), true},
		{"still unpriced", usage.NetworkAttempt{}, usage.NetworkAttempt{CostUnknownReason: "model_unpriced"}, false},
		{"community model gone", priced(5, "litellm+base", community), usage.NetworkAttempt{}, false},
		{"nothing changed", priced(5, "base", catalog), priced(5, "base", catalog), false},
		{"same price new snapshot", priced(5, "base", catalog), resnapshotted, true},
		{"price corrected", priced(5, "base", catalog), priced(4, "base", catalog), true},
		{"curated takes over", priced(5, "litellm+base", community), priced(5, "base", catalog), true},
		{"community table republished", priced(5, "litellm+base", community), republished, false},
		{"community price changed", priced(5, "litellm+base", community), priced(6, "litellm+base", community), true},
		{"source changes only", sourceOnly, priced(5, "base", catalog), true},
		{"community formula changes only", priced(5, "litellm+base", community), formulaOnly, true},
	}
	for _, item := range cases {
		if got := repriceKeeps(item.original, item.repriced); got != item.want {
			t.Fatalf("%s: keeps = %v, want %v", item.name, got, item.want)
		}
	}
}
```

`internal/usage/runtime/reprice_sources_fixture_test.go`:

```go
package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

const (
	// communityOutputRatio 只用于造社区表夹具:输出单价 = 输入单价 × 4。
	communityOutputRatio = 4
	// curatedVersionBefore / curatedVersionAfter 是精选表格式(YYYY-MM-DD)的版本号:
	// Batch 1 的 correctedSnapshotIDs 只判定这种版本冻结的快照,catalog-v1 一类会被整体跳过。
	curatedVersionBefore = "2026-08-17"
	curatedVersionAfter  = "2026-10-09"
)

// sourcesRuntimeStub 同时提供精选表与社区表;测试中途改字段即模拟表更新。
type sourcesRuntimeStub struct {
	catalog   pricing.Catalog
	community *pricing.CommunityTable
}

func (stub *sourcesRuntimeStub) CurrentCatalog(context.Context) (pricing.Catalog, error) {
	return stub.catalog, nil
}

func (stub *sourcesRuntimeStub) CurrentCommunity(context.Context) (*pricing.CommunityTable, error) {
	return stub.community, nil
}

func (stub *sourcesRuntimeStub) Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error) {
	return pricing.UpdateResult{}, nil
}

func openRepriceStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	return db
}

// curatedFixtureCatalog 是带精选表版本号的 pricedIngestCatalog(official-model,输入 inputRate USD/MTok)。
func curatedFixtureCatalog(inputRate, version string) pricing.Catalog {
	catalog := pricedIngestCatalog(inputRate)
	catalog.Version = version
	return catalog
}

// ingestPricedFixture 经摄入定价落一条 official-model 调用(request-priced)。
func ingestPricedFixture(t *testing.T, db *store.Store, runtime *sourcesRuntimeStub) *Pricing {
	t.Helper()
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(context.Background(), pricedIngestBatch("official-model")); err != nil {
		t.Fatal(err)
	}
	return adapter
}

type communitySeed struct {
	id, model string
	cost      int64
}

// seedCommunityPricedAttempt 直接落一条「按社区价冻结」的调用,绕开摄入定价。
func seedCommunityPricedAttempt(t *testing.T, db *store.Store, seed communitySeed) {
	t.Helper()
	batch := pricedIngestBatch(seed.model)
	batch.Sessions = nil
	batch.Requests[0].ID, batch.Requests[0].SessionID = "request-"+seed.id, ""
	attempt := &batch.Attempts[0]
	attempt.ID, attempt.RequestID = "attempt-"+seed.id, "request-"+seed.id
	attempt.CostMicroUSD, attempt.CostCovered = usage.Int64(seed.cost), true
	attempt.CostFormula, attempt.CostSource = "litellm+base", string(pricing.CostSourceCommunity)
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

func storedAttempt(t *testing.T, db *store.Store, id string) usage.NetworkAttempt {
	t.Helper()
	detail, err := db.GetRequest(context.Background(), "request-"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Attempts) != 1 || detail.Attempts[0].CostMicroUSD == nil {
		t.Fatalf("stored attempts for %s = %#v", id, detail.Attempts)
	}
	return detail.Attempts[0]
}

// scheduledPriceChangeCatalog 把 official-model 的单条目拆成「切换日前原价 / 之后 laterRate」两段。
func scheduledPriceChangeCatalog(cutover time.Time, laterRate string) pricing.Catalog {
	catalog := curatedFixtureCatalog("1", curatedVersionAfter)
	earlier := catalog.Entries[0]
	earlier.EffectiveTo = &cutover
	later := catalog.Entries[0]
	later.EffectiveFrom = cutover
	later.Rates.Input = &laterRate
	catalog.Entries = []pricing.Entry{earlier, later}
	return catalog
}

// communityFixtureTable 造一张只有一条 openai chat 模型的 LiteLLM 原版格式社区表(每 token 美元价)。
// ParseCommunityTable 不查条目下限(那是 ValidateCommunityReport 的事),单条即可。
func communityFixtureTable(t *testing.T, model string, inputPerToken float64) *pricing.CommunityTable {
	t.Helper()
	payload, err := json.Marshal(map[string]any{model: map[string]any{
		"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": inputPerToken,
		"output_cost_per_token": inputPerToken * communityOutputRatio,
	}})
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(payload)
	if err != nil || report.Usable != 1 {
		t.Fatalf("community fixture report=%+v err=%v", report, err)
	}
	return &table
}
```

`internal/usage/runtime/reprice_sources_test.go`:

```go
package runtime

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 经 Batch 1 的 repriceStoreStub:按来源选行必须落在 RepriceSelector.Sources 上。不开 Community
// 时社区价行不进范围;开了以后表没变的行不写回,表变价的行才写回,来源仍是社区价。
func TestRepriceStoredSelectsCommunityRowsBySource(t *testing.T) {
	ctx := context.Background()
	community := string(pricing.CostSourceCommunity)
	runtime := &sourcesRuntimeStub{catalog: pricing.Catalog{Version: curatedVersionAfter},
		community: communityFixtureTable(t, "community-model", 3e-06)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	attempt := pricedIngestBatch("community-model").Attempts[0]
	sources := pricing.Sources{Catalog: runtime.catalog, Community: runtime.community}
	if _, found, err := priceAttempt(sources, nil, &attempt); err != nil || !found || attempt.CostSource != community {
		t.Fatalf("freeze community fixture: found=%v err=%v attempt=%#v", found, err, attempt)
	}
	repo := &repriceStoreStub{attempts: []usage.NetworkAttempt{attempt}}
	if count, err := adapter.RepriceStored(ctx, repo, RepriceScope{}); err != nil || count != 0 ||
		len(repo.selectors[0].Sources) != 0 {
		t.Fatalf("plain scope = %d/%v selector=%#v", count, err, repo.selectors[0])
	}
	if count, err := adapter.RepriceStored(ctx, repo, RepriceScope{Community: true}); err != nil || count != 0 ||
		!slices.Equal(repo.selectors[1].Sources, []string{community}) {
		t.Fatalf("unchanged table rewrote %d rows (%v) selector=%#v", count, err, repo.selectors[1])
	}
	runtime.community = communityFixtureTable(t, "community-model", 5e-06)
	count, err := adapter.RepriceStored(ctx, repo, RepriceScope{Community: true})
	if err != nil || count != 1 || *repo.applied[0].CostMicroUSD != 5_000_000 || repo.applied[0].CostSource != community {
		t.Fatalf("refreshed community row = %d/%v applied=%#v", count, err, repo.applied)
	}
}

// 社区价行在启动重算里:精选表后来认识了这个模型就改按精选价;两张表都不认识了就保留旧价。
func TestRepriceStoredCommunityRowsFollowCuratedOrKeepOldPrice(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	seedCommunityPricedAttempt(t, db, communitySeed{id: "known", model: "official-model", cost: 777})
	seedCommunityPricedAttempt(t, db, communitySeed{id: "vanished", model: "vanished-model", cost: 333})
	adapter, err := NewPricing(&sourcesRuntimeStub{catalog: pricedIngestCatalog("1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true}); err != nil {
		t.Fatal(err)
	}
	known := storedAttempt(t, db, "known")
	if known.CostSource != string(pricing.CostSourceCatalog) || *known.CostMicroUSD != 1_000_000 {
		t.Fatalf("curated takeover = %q/%d", known.CostSource, *known.CostMicroUSD)
	}
	vanished := storedAttempt(t, db, "vanished")
	if vanished.CostSource != string(pricing.CostSourceCommunity) || *vanished.CostMicroUSD != 333 {
		t.Fatalf("vanished community model = %q/%d, want litellm/333", vanished.CostSource, *vanished.CostMicroUSD)
	}
}

// 社区表内容变化后,按社区价冻结的调用改按新表重算,来源与规则前缀保持社区价口径。
func TestRepriceStoredRefreshesCommunityPricedRows(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityFixtureTable(t, "community-model", 3e-06)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(ctx, pricedIngestBatch("community-model")); err != nil {
		t.Fatal(err)
	}
	first := storedAttempt(t, db, "priced")
	if first.CostSource != string(pricing.CostSourceCommunity) || *first.CostMicroUSD != 3_000_000 ||
		!strings.HasPrefix(first.CostFormula, pricing.CommunityRulePrefix) {
		t.Fatalf("community ingest = %q/%d/%q", first.CostSource, *first.CostMicroUSD, first.CostFormula)
	}
	runtime.community = communityFixtureTable(t, "community-model", 5e-06)
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true}); err != nil {
		t.Fatal(err)
	}
	after := storedAttempt(t, db, "priced")
	if after.CostSource != string(pricing.CostSourceCommunity) || *after.CostMicroUSD != 5_000_000 {
		t.Fatalf("community refresh = %q/%d, want litellm/5000000", after.CostSource, *after.CostMicroUSD)
	}
}

// 精选表正常调价:旧条目截止、新条目从切换日起生效。调用时刻适用的费率没变,金额与来源都不动;
// 升级判定会把旧快照(开区间条目)列进待查范围,这一行换到新快照上一次,之后不再被选中、不再改写。
func TestRepriceStoredKeepsAmountOnNormalCuratedPriceChange(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: curatedFixtureCatalog("1", curatedVersionBefore)}
	adapter := ingestPricedFixture(t, db, runtime)
	runtime.catalog = scheduledPriceChangeCatalog(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), "3")
	scope := RepriceScope{Corrections: true, Community: true}
	first, err := adapter.RepriceStored(ctx, db, scope)
	if err != nil || first != 1 {
		t.Fatalf("first reprice = %d, %v; want the open-ended snapshot moved once", first, err)
	}
	after := storedAttempt(t, db, "priced")
	if *after.CostMicroUSD != 1_000_000 || after.CostSource != string(pricing.CostSourceCatalog) {
		t.Fatalf("amount rewritten: %d/%q, want 1000000/catalog", *after.CostMicroUSD, after.CostSource)
	}
	if again, err := adapter.RepriceStored(ctx, db, scope); err != nil || again != 0 {
		t.Fatalf("second reprice = %d, %v; converged rows must not be rewritten on every startup", again, err)
	}
}

// 精选表对同一时段改了费率(数据修正):旧快照不再适用,调用按新费率重算,来源仍是精选价。
func TestRepriceStoredAppliesCuratedCorrection(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: curatedFixtureCatalog("1", curatedVersionBefore)}
	adapter := ingestPricedFixture(t, db, runtime)
	runtime.catalog = curatedFixtureCatalog("1.5", curatedVersionAfter)
	if _, err := adapter.RepriceStored(ctx, db, RepriceScope{Corrections: true}); err != nil {
		t.Fatal(err)
	}
	after := storedAttempt(t, db, "priced")
	if *after.CostMicroUSD != 1_500_000 || after.CostSource != string(pricing.CostSourceCatalog) {
		t.Fatalf("corrected attempt = %d/%q, want 1500000/catalog", *after.CostMicroUSD, after.CostSource)
	}
}
```

规划时已经比对过,上面这些测试名和辅助函数名与仓库现有代码、Batch 1/2/4/5 计划都不重名:`openRepriceStore`、`storedAttempt`、`curatedFixtureCatalog`、`communityFixtureTable`、`sourcesRuntimeStub`、`seedCommunityPricedAttempt`。Batch 2 自己的夹具叫 `communityTableForTest` / `communityPricing`,Batch 4 的 `communityFixture*` 在 pricing 包。

- [ ] **Step 1b(Batch 3 合并前补,df3fc3b):社区表只改无关条目时不写回**

`internal/usage/runtime/reprice_community_stable_test.go`:

```go
package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"cursor/internal/usage/pricing"
)

// 社区价快照 ID 带整份原表的 sha256,上游几乎每天都在改与本机无关的条目。
// 只改了无关条目时,按社区价冻结的行金额与口径都不变,不能为换快照而写回、重建桶。
func TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange(t *testing.T) {
	ctx := context.Background()
	db := openRepriceStore(t)
	runtime := &sourcesRuntimeStub{catalog: pricedIngestCatalog("1"),
		community: communityPairTable(t, 3e-06, 1e-06)}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.Ingest(ctx, pricedIngestBatch("community-model")); err != nil {
		t.Fatal(err)
	}
	before := storedAttempt(t, db, "priced")
	runtime.community = communityPairTable(t, 3e-06, 2e-06)
	count, err := adapter.RepriceStored(ctx, db, RepriceScope{Community: true})
	if err != nil || count != 0 {
		t.Fatalf("unrelated community change rewrote %d rows (%v)", count, err)
	}
	after := storedAttempt(t, db, "priced")
	if after.PricingSnapshotID != before.PricingSnapshotID || *after.CostMicroUSD != *before.CostMicroUSD {
		t.Fatalf("community row changed: %s/%d -> %s/%d", before.PricingSnapshotID, *before.CostMicroUSD,
			after.PricingSnapshotID, *after.CostMicroUSD)
	}
}

// communityPairTable 造一张两条 openai chat 模型的社区表:community-model 与无关的 other-model。
func communityPairTable(t *testing.T, modelInput, otherInput float64) *pricing.CommunityTable {
	t.Helper()
	entry := func(input float64) map[string]any {
		return map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": input, "output_cost_per_token": input * communityOutputRatio}
	}
	payload, err := json.Marshal(map[string]any{"community-model": entry(modelInput), "other-model": entry(otherInput)})
	if err != nil {
		t.Fatal(err)
	}
	table, report, err := pricing.ParseCommunityTable(payload)
	if err != nil || report.Usable != 2 {
		t.Fatalf("community pair report=%+v err=%v", report, err)
	}
	return &table
}
```

`communityPairTable` 从此在 runtime 测试包里占用(与 Batch 2 的 `communityTableForTest`、本批的 `communityFixtureTable` 不重名,Batch 4–5 的原文里也没有同名函数)。Step 1 的 `TestRepriceKeepsOnlyChangedPricedResults` 里最后四个用例(`community table republished`、`community price changed`、`source changes only`、`community formula changes only`)也是这次补的:社区表重新发布只换快照的不写回;社区价变价、来源变化、口径变化仍写回。

- [ ] **Step 2: 运行,确认失败**

```bash
go test -count=1 -run '^TestRepriceSelectorForScope$|^TestRepriceSelectorKeepsCorrectionRangesWithCommunity$|^TestRepriceKeepsOnlyChangedPricedResults$|^TestRepriceStored(SelectsCommunityRowsBySource|CommunityRowsFollowCuratedOrKeepOldPrice|RefreshesCommunityPricedRows|KeepsAmountOnNormalCuratedPriceChange|AppliesCuratedCorrection|KeepsCommunityRowsWhenOnlyUnrelatedEntriesChange)$' ./internal/usage/runtime/
```
预期编译失败:`unknown field Community in struct literal of type RepriceScope`、`undefined: repriceSelectorFor`、`undefined: repriceKeeps`。

- [ ] **Step 3: 最小实现**

新建 `internal/usage/runtime/reprice_scope.go`:

```go
package runtime

import (
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// repriceSelectorFor 给出与精选表升级判定无关的范围:未定价的行每次都重试;Community 再带上
// 按社区价算过的行。精选价被修正的快照与经别名定价的 (快照, 模型名) 由 repriceSelector 在
// Corrections 分支里补上,这里不碰,免得两处各拼一份范围、改一处漏一处。
func repriceSelectorFor(scope RepriceScope) usage.RepriceSelector {
	selector := usage.RepriceSelector{Unpriced: true}
	if scope.Community {
		selector.Sources = []string{string(pricing.CostSourceCommunity)}
	}
	return selector
}

// repriceKeeps 判定一条重算结果要不要写回:
//   - 仍算不出价的不写,保留原状(社区表里消失的模型保留旧价,拿不准不删);
//   - 原来没定价、现在定出价的写;
//   - 金额、口径、来源、快照都没变的不写,免得每次启动改写全部行、白白重建桶;
//   - 社区价行只看金额与口径:社区价快照 ID 带整份原表的 sha256,上游几乎每天都改
//     与本机无关的条目,只换快照就写回,等于每天改写全部社区价行、重建桶、堆积快照;
//   - 精选价行只换了快照(条目被拆段、金额不变)的写一次,换过之后不再被修正判定选中。
func repriceKeeps(original, repriced usage.NetworkAttempt) bool {
	if !repriced.CostCovered || repriced.CostMicroUSD == nil {
		return false
	}
	return !original.CostCovered || original.CostMicroUSD == nil || !sameFrozenPrice(original, repriced)
}

func sameFrozenPrice(original, repriced usage.NetworkAttempt) bool {
	if *original.CostMicroUSD != *repriced.CostMicroUSD || original.CostFormula != repriced.CostFormula ||
		original.CostSource != repriced.CostSource {
		return false
	}
	return original.CostSource == string(pricing.CostSourceCommunity) ||
		original.PricingSnapshotID == repriced.PricingSnapshotID
}
```

`internal/usage/runtime/reprice.go` 改三处。原文是 Batch 1 的代码,再叠上 Batch 2 Task 2.6 的改动。

1. `RepriceScope` 里,Batch 1 的

```go
	// Corrections 同时重算「冻结时引用的精选条目已被当前精选表修正」的已定价行,
	// 以及经用户别名定价、而当前精选表已收录为官方模型的已定价行。
	Corrections bool
}
```

换成

```go
	// Corrections 同时重算「冻结时引用的精选条目已被当前精选表修正」的已定价行,
	// 以及经用户别名定价、而当前精选表已收录为官方模型的已定价行。
	Corrections bool
	// Community 把按社区价算过的行(cost_source=litellm)纳入重算:启动时与社区表内容变化后都要带上。
	Community bool
}
```

2. `repriceSelector` 只改构造 `selector` 的那一行,不整段替换。Batch 1 的开头

```go
func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,
	scope RepriceScope) (usage.RepriceSelector, error) {
	selector := usage.RepriceSelector{Unpriced: true}
	if !scope.Corrections {
```

换成

```go
// repriceSelector 先由 repriceSelectorFor 给出未定价与社区价两类范围,Corrections 时再补上
// 精选价被修正的快照与经别名定价、模型已被收录的 (快照, 模型名)。
func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,
	scope RepriceScope) (usage.RepriceSelector, error) {
	selector := repriceSelectorFor(scope)
	if !scope.Corrections {
```

改完的完整函数如下。Corrections 分支(`SnapshotIDs` 与 `SnapshotModels` 两类修正范围)一个字都不动:`!scope.Corrections` 分支返回的就是这个 `selector`,所以构造处带上 `Sources` 就同时覆盖了两条分支。若照旧把整个函数换成「`repriceSelectorFor(scope, correctedSnapshotIDs(...))`」,就会丢掉 189c2c1 的 `SnapshotModels`,经别名定价、模型已被收录的历史行又会永远选不中:

```go
// repriceSelector 先由 repriceSelectorFor 给出未定价与社区价两类范围,Corrections 时再补上
// 精选价被修正的快照与经别名定价、模型已被收录的 (快照, 模型名)。
func repriceSelector(ctx context.Context, repo RepriceStore, catalog pricing.Catalog,
	scope RepriceScope) (usage.RepriceSelector, error) {
	selector := repriceSelectorFor(scope)
	if !scope.Corrections {
		return selector, nil
	}
	snapshots, err := repo.ListReferencedPricingSnapshots(ctx)
	if err != nil {
		return usage.RepriceSelector{}, err
	}
	selector.SnapshotIDs = correctedSnapshotIDs(catalog, snapshots)
	models, err := repo.ListPricedSnapshotModels(ctx)
	if err != nil {
		return usage.RepriceSelector{}, err
	}
	selector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)
	return selector, nil
}
```

调用处 `repriceSelector(ctx, repo, sources.Catalog, scope)`(Batch 2 改过)不动。

3. 在 `applyRepricePage` 里,Batch 1 的

```go
		// 新结果算不出精确价就不写:未定价行保持原状,已定价行保留原价(拿不准不覆盖)。
		if !attempt.CostCovered || attempt.CostMicroUSD == nil {
			continue
		}
```

换成

```go
		// 写回规则见 repriceKeeps:算不出价的不写(拿不准不覆盖),什么都没变的也不写。
		if !repriceKeeps(page.attempts[index], attempt) {
			continue
		}
```

`attempt` 是 `page.attempts[index]` 的副本,已经被 `priceAttempt(page.sources, page.aliases, &attempt)` 改过;`page.attempts[index]` 还是库里的原值。`snapshots[snapshot.ID] = snapshot` 本来就在这条判定之后,快照只随真正写回的行一起落库。

`internal/usage/runtime/reprice_test.go`(Batch 1 的测试替身)要与 store 的 `repriceCondition` 同一口径。common-mistakes 里「生产实现加了互斥,内存测试替身没加」是同一类问题:替身不跟上,生产行为就测不到。把

```go
func stubSelects(selector usage.RepriceSelector, attempt usage.NetworkAttempt) bool {
	unpriced := !attempt.CostCovered && attempt.CostMicroUSD == nil
	if slices.Contains(selector.SnapshotModels, usage.SnapshotModel{SnapshotID: attempt.PricingSnapshotID, Model: attempt.Model}) {
		return true
	}
	return selector.Unpriced && unpriced || slices.Contains(selector.SnapshotIDs, attempt.PricingSnapshotID)
}
```

换成

```go
// stubSelects 与 store 的 repriceCondition 同一口径:未定价 / 指定价格来源 / 指定快照 / 指定 (快照, 模型名) 取并集。
func stubSelects(selector usage.RepriceSelector, attempt usage.NetworkAttempt) bool {
	unpriced := !attempt.CostCovered && attempt.CostMicroUSD == nil
	if slices.Contains(selector.SnapshotModels, usage.SnapshotModel{SnapshotID: attempt.PricingSnapshotID, Model: attempt.Model}) {
		return true
	}
	return selector.Unpriced && unpriced || slices.Contains(selector.SnapshotIDs, attempt.PricingSnapshotID) ||
		slices.Contains(selector.Sources, attempt.CostSource)
}
```

`SnapshotModels` 分支要留着:Batch 1 的 `TestRepriceStoredRepricesAliasPricedCallsOnceModelIsOfficial` 与本批的 `TestRepriceSelectorKeepsCorrectionRangesWithCommunity` 都经这个替身选行。替身按 attempt ID 翻页、store 按调用时间翻页;替身只用来断言选行范围与写回,不断言跨页顺序。

`internal/app/usage_agent.go` 的 `repriceHook` 改两处。

注释第一句 `// repriceHook 在 agent 启动后后台补价:历史上未定价的 attempts,以及冻结时引用的` 换成:

```go
// repriceHook 在 agent 启动后后台补价:历史上未定价的 attempts、按社区价算过的 attempts,以及冻结时引用的
```

`Start` 里的

```go
		count, err := hook.pricing.RepriceStored(ctx, hook.store, usageruntime.RepriceScope{Corrections: true})
```

换成

```go
		count, err := hook.pricing.RepriceStored(ctx, hook.store,
			usageruntime.RepriceScope{Corrections: true, Community: true})
```

Batch 4 的 `pricingMaintenanceHook` 会整体替换 `repriceHook`,它的 `startupRepriceScope` 与这里逐字段一致。

- [ ] **Step 4: 运行,确认通过**

```bash
gofmt -l internal/usage/runtime/ internal/app/
go build ./... && go test -count=1 ./internal/usage/runtime/ ./internal/usage/store/ ./internal/app/
```
预期:`gofmt` 无输出,测试全部 `ok`。这些测试要特别留意:
- 本批新增的九条(含 Step 1b 的 `TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange`);
- Batch 1 的 `TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval`(仍是 count==2、2 个快照,写回规则里对精选价行的快照条款保证这一点);
- Batch 1 修复带来的 `TestRepriceStoredRepricesAliasPricedCallsOnceModelIsOfficial`、`TestSupersededAliasModelsSkipsSnapshotsFrozenByCurrentCatalog`、`TestRepriceStoredKeepsPricesFrozenByNewerCatalog`;
- `TestRepriceStoredWithoutCorrectionsKeepsCoveredRows`、`TestRepriceStoredLeavesStillValidCatalogPricesAlone`、`TestRepriceStoredKeepsOldPriceWhenCorrectionCannotPrice`。

- [ ] **Step 5: 变异检验**

每条变异都先确认副本真的变了,再跑测试。

(a) 社区表里消失的模型被写成未定价:

```bash
mkdir -p /tmp/vibeone-b3-mut
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "\tif !repriced.CostCovered || repriced.CostMicroUSD == nil {\n\t\treturn false\n\t}"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "\tif !repriced.CostCovered || repriced.CostMicroUSD == nil {\n\t\treturn true\n\t}"))
EOF
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/runtime/reprice_scope.go" \
  /tmp/vibeone-b3-mut/reprice_scope.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceStoredCommunityRowsFollowCuratedOrKeepOldPrice$' ./internal/usage/runtime/
```
预期 FAIL:`stored attempts for vanished = [...CostMicroUSD:(*int64)(nil)...]`。

(b) 什么都没变也写回:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "|| !sameFrozenPrice(original, repriced)"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "|| true"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceKeepsOnlyChangedPricedResults$|^TestRepriceStoredSelectsCommunityRowsBySource$' -v ./internal/usage/runtime/
```
预期两条都 FAIL:`nothing changed: keeps = true, want false`;`unchanged table rewrote 1 rows`。

(c) 写回规则对精选价行也忽略快照 ID:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "original.PricingSnapshotID == repriced.PricingSnapshotID"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "true"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceKeepsOnlyChangedPricedResults$|^TestRepriceStoredKeepsAmountOnNormalCuratedPriceChange$|^TestRepriceStoredCorrectsCatalogPricesForTheCalledInterval$' -v ./internal/usage/runtime/
```
预期三条都 FAIL:
- `same price new snapshot: keeps = false, want true`
- `first reprice = 0, <nil>; want the open-ended snapshot moved once`
- `reprice = 1, <nil>`(这条是 Batch 1 的测试)

(d) 范围里漏掉社区价行:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "\t\tselector.Sources = []string{string(pricing.CostSourceCommunity)}"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "\t\t_ = pricing.CostSourceCommunity"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceSelectorForScope$|^TestRepriceSelectorKeepsCorrectionRangesWithCommunity$|^TestRepriceStoredSelectsCommunityRowsBySource$|^TestRepriceStoredRefreshesCommunityPricedRows$' -v ./internal/usage/runtime/
```
预期四条都 FAIL:
- `community selector = ...Sources:[]string(nil)...`
- `catalog upgrade selector = ...Sources:[]string(nil)}`
- `unchanged table rewrote 0 rows (<nil>) selector=...`
- `community refresh = "litellm"/3000000, want litellm/5000000`

(e) 构造处绕过 `repriceSelectorFor`(Batch 1 原写法)。这条改的是 `reprice.go`,所以换一个 overlay:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice.go").read_text()
old = "\tselector := repriceSelectorFor(scope)\n"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice.go").write_text(src.replace(old, "\tselector := usage.RepriceSelector{Unpriced: true}\n"))
EOF
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/runtime/reprice.go" \
  /tmp/vibeone-b3-mut/reprice.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceSelectorKeepsCorrectionRangesWithCommunity$|^TestRepriceStoredSelectsCommunityRowsBySource$|^TestRepriceStoredRefreshesCommunityPricedRows$' -v ./internal/usage/runtime/
```
预期三条都 FAIL:第一条报 `catalog upgrade selector = ...Sources:[]string(nil)}`,后两条的失败信息同 (d) 的后两条。

(f) Corrections 分支丢掉经别名定价的范围(即照旧计划整段替换 `repriceSelector` 的后果),overlay 同 (e):

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice.go").read_text()
old = "\tselector.SnapshotModels = supersededAliasModels(catalog, snapshots, models)\n"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice.go").write_text(src.replace(old, "\t_ = models\n"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceSelectorKeepsCorrectionRangesWithCommunity$|^TestRepriceStoredRepricesAliasPricedCallsOnceModelIsOfficial$' -v ./internal/usage/runtime/
```
预期两条都 FAIL:`catalog upgrade selector = ...SnapshotModels:[]usage.SnapshotModel(nil)...`;`reprice = 0/<nil> applied=[]usage.NetworkAttempt(nil)`(这条是 Batch 1 修复带来的测试)。

(g)–(i) 是 Batch 3 合并前补的(df3fc3b),改回 `reprice_scope.go`,overlay 同 (a)。

(g) 社区价行也看快照 ID(df3fc3b 之前的写法):

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "return original.CostSource == string(pricing.CostSourceCommunity) ||"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "return false ||"))
EOF
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/runtime/reprice_scope.go" \
  /tmp/vibeone-b3-mut/reprice_scope.go > /tmp/vibeone-b3-mut/overlay.json
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceKeepsOnlyChangedPricedResults$|^TestRepriceStoredKeepsCommunityRowsWhenOnlyUnrelatedEntriesChange$' -v ./internal/usage/runtime/
```
预期两条都 FAIL:`community table republished: keeps = true, want false`;`unrelated community change rewrote 1 rows (<nil>)`。

(h) 社区价行豁免快照之后不再比口径:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = " || original.CostFormula != repriced.CostFormula ||"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, " ||"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceKeepsOnlyChangedPricedResults$' -v ./internal/usage/runtime/
```
预期 FAIL:`community formula changes only: keeps = false, want true`。

(i) 不再比来源:

```bash
python3 - <<'EOF'
import pathlib
src = pathlib.Path("internal/usage/runtime/reprice_scope.go").read_text()
old = "original.CostSource != repriced.CostSource {"
assert src.count(old) == 1
pathlib.Path("/tmp/vibeone-b3-mut/reprice_scope.go").write_text(src.replace(old, "false {"))
EOF
go test -count=1 -overlay /tmp/vibeone-b3-mut/overlay.json -run '^TestRepriceKeepsOnlyChangedPricedResults$' -v ./internal/usage/runtime/
```
预期 FAIL:`source changes only: keeps = false, want true`。

- [ ] **Step 6: 提交**

```bash
git add internal/usage/runtime/reprice.go internal/usage/runtime/reprice_scope.go internal/usage/runtime/reprice_test.go \
  internal/app/usage_agent.go internal/usage/runtime/reprice_scope_test.go \
  internal/usage/runtime/reprice_sources_fixture_test.go internal/usage/runtime/reprice_sources_test.go \
  internal/usage/runtime/reprice_community_stable_test.go
git commit -m "feat(usage): 重算纳入社区价行且未变化的结果不写回"
```

实际历史是两个提交:3040952(初版,社区价行也看快照 ID)与 df3fc3b(社区价行不看快照 ID,补 Step 1b 与 `TestRepriceKeepsOnlyChangedPricedResults` 的四个用例)。照本 Task 重做时一次提交即可。

---

### Task 3.8: 迁移 015 的真机副本探针(env 门控,默认跳过)

**Files**
- Create: `internal/usage/store/cost_source_probe_test.go`

**Interfaces**
- 只用于测量,不改生产代码。费用、已定价数、近似数在修复前后的整体对比,由 Batch 5 的 Task 5.8 负责。本探针只测迁移 015 在真机数据量上的开库耗时,并按来源给已定价行分类计数:legacy(空来源,015 之前定的价)、catalog、litellm。015 不回填,所以只断言没有未知来源,不断言已定价行都有来源(Batch 3 合并前改,ab55b3d)。
- 日志里的 `open+migrate took` 只量到 `Open` 返回为止。015 只加列,不回填、不建索引,开库后的后台维护里也没有 015 留下的工作(eda2240 删掉了后台补建索引),所以这个耗时就是迁移 015 带来的全部开库成本。

- [ ] **Step 1: 写探针**

```go
package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// costSourceProbeEnv 指向 usage.db 副本。按 live 库探测协议把 usage.db、-wal、-shm
// 三件套 cp 到临时目录后再指过来;外部连接直接打开 live 库会让应用 SIGBUS。
const costSourceProbeEnv = "VIBEONE_PROBE_COST_SOURCE_DB"

// 默认跳过,只能用 -run '^TestProbeCostSourceMigrationRealCopy$' 单独运行。
func TestProbeCostSourceMigrationRealCopy(t *testing.T) {
	path := os.Getenv(costSourceProbeEnv)
	if path == "" {
		t.Skip("set " + costSourceProbeEnv + "=<usage.db copy> to rehearse migration 015")
	}
	path = costSourceProbeCopyPath(t, path)
	// 副本不存在时 Open 会新建空库,探针会在空库上假通过。
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s=%s: %v", costSourceProbeEnv, path, err)
	}
	started := time.Now()
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	opened := time.Since(started)
	db.AwaitStartupMaintenance()
	var legacy, catalog, community, unknown, total int64
	row := db.db.QueryRow(`SELECT
		COALESCE(SUM(cost_covered=1 AND cost_source=''),0),
		COALESCE(SUM(cost_covered=1 AND cost_source='catalog'),0),
		COALESCE(SUM(cost_covered=1 AND cost_source='litellm'),0),
		COALESCE(SUM(cost_source NOT IN ('','catalog','litellm')),0),
		COUNT(*) FROM network_attempts`)
	if err := row.Scan(&legacy, &catalog, &community, &unknown, &total); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// 015 不回填:迁移前定的价保持空来源(legacy),之后摄入的才写 catalog / litellm。
	t.Logf("open+migrate took %s; attempts=%d priced: legacy=%d catalog=%d litellm=%d",
		opened, total, legacy, catalog, community)
	if unknown != 0 {
		t.Fatalf("%d attempts carry an unknown cost_source", unknown)
	}
}

// costSourceProbeCopyPath 解析符号链接后,拒绝任何一段是 .vibeone 的路径:
// 探针只许打开拷出来的副本,软链接绕回 live 库同样拒绝。
func costSourceProbeCopyPath(t *testing.T, path string) string {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatalf("%s=%s: %v", costSourceProbeEnv, path, err)
	}
	for _, candidate := range []string{absolute, resolved} {
		if costSourceProbeUnderLiveData(candidate) {
			t.Fatalf("%s=%s 指向 .vibeone 下的 live 数据,先把 usage.db 与 -wal/-shm 拷到临时目录", costSourceProbeEnv, path)
		}
	}
	return resolved
}

// costSourceProbeUnderLiveData 判断路径里是否有一段是 live 数据目录 .vibeone。
// 不区分大小写:macOS 默认的 APFS 上 .VIBEONE、.VibeOne 就是 live 目录,EvalSymlinks 也不会把大小写规范化。
func costSourceProbeUnderLiveData(path string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(segment string) bool {
		return strings.EqualFold(segment, ".vibeone")
	})
}

// macOS 默认的 APFS 不区分大小写,.VIBEONE、.VibeOne 指向的就是 live 目录,
// EvalSymlinks 又不会把大小写规范化,所以守卫必须按不区分大小写比对路径段。
func TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively(t *testing.T) {
	for _, path := range []string{
		"/Users/u/.vibeone/data/usage/usage.db",
		"/Users/u/.VIBEONE/data/usage/usage.db",
		"/Users/u/.VibeOne/data/usage/usage.db",
		"/Users/u/.vibeone",
	} {
		if !costSourceProbeUnderLiveData(path) {
			t.Errorf("%s 在 live 数据目录下,应被拒绝", path)
		}
	}
	for _, path := range []string{
		"/tmp/probe-copy/usage.db",
		"/Users/u/vibeone/data/usage/usage.db",
		"/Users/u/.vibeone-copy/usage.db",
		"/Users/u/backup.vibeone/usage.db",
	} {
		if costSourceProbeUnderLiveData(path) {
			t.Errorf("%s 不在 live 数据目录下,不应被拒绝", path)
		}
	}
}
```

- [ ] **Step 2: 默认路径确认跳过,守卫确认生效**

```bash
go test -count=1 -run '^(TestProbeCostSourceMigrationRealCopy|TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively)$' -v ./internal/usage/store/
mkdir -p /tmp/vibeone-b3-mut/.VibeOne /tmp/vibeone-b3-mut/copy
: > /tmp/vibeone-b3-mut/.VibeOne/usage.db
for target in .VibeOne/usage.db copy/usage.db; do
  VIBEONE_PROBE_COST_SOURCE_DB=/tmp/vibeone-b3-mut/$target go test -count=1 -run '^TestProbeCostSourceMigrationRealCopy$' -v ./internal/usage/store/
done
find /tmp/vibeone-b3-mut/copy -name 'usage.db*'
/tmp/vibeone-mutate.sh internal/usage/store/cost_source_probe_test.go 's/return strings.EqualFold(segment, ".vibeone")/return segment == ".vibeone"/' ./internal/usage/store/ '^TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively$'
/tmp/vibeone-mutate.sh internal/usage/store/cost_source_probe_test.go 's/return strings.EqualFold(segment, ".vibeone")/return strings.Contains(strings.ToLower(segment), ".vibeone")/' ./internal/usage/store/ '^TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively$'
rm -rf /tmp/vibeone-b3-mut
```

预期:第一条 `TestProbeCostSourceMigrationRealCopy` 输出 `--- SKIP`、`TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively` 输出 `--- PASS`。循环里两次都是 `--- FAIL`:`.VibeOne/usage.db` 的信息含「指向 .vibeone 下的 live 数据」——那里放的是空占位文件,守卫一旦放行,`Open` 会在空库上迁移并以 0=0 通过,所以守卫必须在 `Open` 之前、且不区分大小写(macOS 默认的 APFS 上 `.VibeOne` 就是 live 目录,`EvalSymlinks` 不会把大小写规范化);`copy/usage.db` 的信息含 `no such file or directory`(缺文件时 `EvalSymlinks` 先报错,`os.Stat` 是 `Open` 之前的第二道检查,两者都不让探针在空库上假通过)。`find` 没有任何输出(没有建出 usage.db)。两条变异命令都输出「变异被杀死」:第一条证明守卫不区分大小写,第二条证明守卫按整段比对,`.vibeone-copy`、`backup.vibeone` 这类目录不会被误拒。

- [ ] **Step 3: 在副本上跑一次**

这一步会读取用户自己的 `~/.vibeone/data/usage/` 三件套,执行前须先征得用户同意。只用 `cp`,不碰 live 库,也不用 sqlite3 CLI。源路径以 `appdata.UsageDatabasePath()` 为准(`grep -n "func UsageDatabasePath" -A3 internal/appdata/paths.go`)。

```bash
probe=$(mktemp -d)
src=~/.vibeone/data/usage
cp "$src/usage.db" "$probe"/
for suffix in -wal -shm; do
  if [ -f "$src/usage.db$suffix" ]; then cp "$src/usage.db$suffix" "$probe"/; fi
done
ls -la "$probe"
VIBEONE_PROBE_COST_SOURCE_DB="$probe/usage.db" go test -count=1 -run '^TestProbeCostSourceMigrationRealCopy$' -v -timeout 30m ./internal/usage/store/
rm -rf "$probe"
```
预期 PASS,日志形如 `open+migrate took …; attempts=… priced: legacy=… catalog=… litellm=…`。把输出原样贴进 PR。2026-10-09 在真机副本(54 万 attempt、43 万已定价)上,Open 为 8.9~10.1 s,与升级前的约 9 s 持平。015 之前定价的行都计入 legacy,`unknown` 必须是 0。Open 明显超过升级前的耗时时见 open item 2。

- [ ] **Step 4: 提交**

```bash
git add internal/usage/store/cost_source_probe_test.go
git commit -m "test(usage): 迁移015真机副本探针"
```

---

### Batch 3 verification

```bash
gofmt -l internal/ && go vet ./internal/usage/... ./internal/app/
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
cd frontend && npm run build && npm test && cd ..
git diff --check
# 本批新测试在并行负载下的稳定性(common-mistakes「调度敏感 flake」):
go test -count=20 -run 'CostSource|RepriceCandidate|ApplyRepriced|RepriceIncremental|ApproximateCoverage|CachedMetricsV3' ./internal/usage/store/
go test -count=20 -run 'Reprice|FreezeAttemptPrice' ./internal/usage/runtime/
# 选行条件只有 repriceCondition 一处,候选仍按调用时间分页;整库重建函数按决定保留(Batch 1 测试辅助在用):
grep -n 'repriceCandidateStatement\|ORDER BY a\.id' internal/usage/store/reprice*.go ; test $? -eq 1
grep -c "^func repriceCondition" internal/usage/store/reprice.go
grep -c "func (store \*Store) rebuildRegisteredBucketCachesTx" internal/usage/store/buckets.go
rm -rf /tmp/vibeone-b3-mut
```
两条 `grep -c` 都预期输出 `1`。之后走独立审查(`superpowers:requesting-code-review`)。

### Open items for this batch

1. **锚点核对**:Task 3.5 和 3.7 的改动照 Batch 1 实际合入的代码(含整批审查后的四个修复)与 Batch 2 实际合入的代码写成,Batch 2 合入后已在副本里逐字落地、编译并跑过全部测试与变异(见本批开头「核实情况」)。每个 Task 的 Step 0 先跑 grep 确认原文存在。对不上就停下,回头核对实际合入的代码,不要按语义自行改写。尤其不要把补价候选改回按 attempt ID 分页,也不要整段替换 `repriceSelector`。
2. **首次开库耗时(已处理,Batch 3 合并前)**:规划时在 41 万行合成数据上测得带回填的重开 2.29 s,真机副本(54 万 attempt、43 万已定价)上却让 `store.Open` 从约 9 s 涨到 32~58 s(回填改写全部已定价行,每行还触发 `network_attempt_error_au`:001 里没写 `UPDATE OF`,任何 UPDATE 都会触发);迁移里建索引又多 6~7 s。ab55b3d 去掉回填、d6fca7f 把索引挪到开库后的后台维护,Open 回到 8.9~10.1 s,后台建索引 6~8 s;后台建索引又会挡住不走 `usageMutationMu` 的写入者(第 7 条),eda2240 干脆不建索引(见 Task 3.1)。原先「超过 10 s 就重建触发器」的备选不再需要;补价写回仍会触发它,行数只随被选中的行走。以后任何迁移都不做随行数增长的工作(见 Global Constraints)。
3. **`pricingMode=current` 不报近似(已定)**:`PriceProjector.ProjectAttempt` 不带来源,current 口径下近似两项恒为 0。前端从不发送 current,Batch 5 写明「近似说明只适用于快照价口径」。本批不加带来源的投影接口。
4. **测试替身随接口扩展(已定)**:Batch 4 Task 4.9 给 `CatalogRuntime` 加 `CommunityStatus` 时,同时给 `sourcesRuntimeStub` 补 `func (stub *sourcesRuntimeStub) CommunityStatus(context.Context) (pricing.CommunityStatus, error) { return pricing.CommunityStatus{}, nil }`。
5. **Batch 4 的接续**:`pricingMaintenanceHook` 替换 `repriceHook` 时,用到三个重算范围:
   - 启动:`RepriceScope{Corrections: true, Community: true}`,与本批一致;
   - 社区表 sha256 变化后:`RepriceScope{Community: true}`;
   - 手动「检查价格表」装上更新的精选表后:后台串行跑 `RepriceScope{Corrections: true, Community: true}`。

   这三种范围本批都已有测试覆盖。
6. **写回规则的代价**:被修正判定选中、金额没变的精选价行会改写一次,只换快照,并引发一次增量建桶。之后不再被选中,`TestRepriceStoredKeepsAmountOnNormalCuratedPriceChange` 的第二轮断言 0 钉住了这一点。真机上这部分行数与旧精选表里被拆段的条目数成正比,一次性开销。社区价行不看快照 ID(df3fc3b),社区表只改无关条目时零写回;代价是这些行留在旧快照上,直到真正变价才换。
7. **后台建索引期间的写锁(已处理,eda2240)**:d6fca7f 的 `ensureCostSourceIndex` 在开库后的后台跑 `CREATE INDEX`,这是一个自动提交的写事务,整个建索引期间(真机 6~8 s)占着 SQLite 唯一的 WAL 写锁,比 DSN 里的 busy_timeout(`sqliteBusyTimeoutMS = 5000`)长。持 `usageMutationMu` 只挡得住同样拿这把锁的写入者;`RecordCollectorOutcome`(`collector_state.go`)、`RecordScanProgress`、`RecordDiagnosticGap` 不拿它,恰在这段时间开写事务就会在 5 s 后报 `database is locked (5)`。eda2240 删掉索引与后台补建,社区价模型统计改经快照索引定位(Task 4.9),这处启动窗口里的长写事务不复存在。教训留给本批收尾回写 common-mistakes:任何长于 busy_timeout 的后台写事务都会让不拿 `usageMutationMu` 的写入者失败,挪到后台不等于没有代价;整库建桶缓存的长 IMMEDIATE 事务仍有同类问题,不在本批处理。
8. **取消测试只覆盖入口检查(已失效,eda2240)**:针对的是 `TestCostSourceIndexBuildStopsOnCancel` 只走到入口 ctx 检查、单处把 `LockContext(ctx)` 或 `ExecContext(ctx, …)` 换成 `context.Background()` 不会变红。eda2240 把被测的 `ensureCostSourceIndex` 连同这条测试一起删掉,不再需要补强。
9. **`CostSource` 注释(已处理,eda2240)**:`internal/usage/facts.go` 的注释原先只写「空(未定价)」,015 不回填后,空来源也包括 015 之前按精选表定的价。eda2240 改为「空(未定价,或迁移 015 之前按精选表定的价;两者用 CostCovered 区分)。只有 litellm 有专门含义。」,Task 3.2 Step 3 的原文已同步。Batch 4 Task 4.8/4.9 与 Batch 5 Task 5.1/5.8 的原文只用 `cost_source='litellm'` 或 `cost_covered`,已核对过不受影响;后续新写的统计不能拿 `cost_source=''` 数未定价、拿 `cost_source='catalog'` 数精选价。


---

## Batch 4: 每日拉取、本地存放、内置副本、生命周期 hook、设置开关与联网披露

> **前置条件**：第 1–3 批已合入 `feat/usage-pricing-litellm`。本批直接使用下面这些名字（都已在对应批次的计划里定义）：
> - 第 1 批：`usage.RepriceSelector`、`(*store.Store).ListRepriceCandidates`、`(*store.Store).ApplyRepricedAttempts(ctx, attempts, snapshots) (int, error)`、`usageruntime.RepriceStore`、`func (adapter *Pricing) RepriceStored(ctx context.Context, repo RepriceStore, scope RepriceScope) (int, error)`、`Catalog.KnowsModel`、`withoutSupersededAliases`（`alias.go`），以及安装新精选表后会失效的 `CurrentCatalog` 内存缓存。
> - 第 2 批：`community.go` 里的 `CommunityTableURL`、`CommunityVersionPrefix`、`MinCommunityEntries`、`MaxCommunityTableBytes`、`communityShrinkDivisor`、`ValidateCommunityReport(report CommunityReport, previousUsable int) error`、`CommunityTable{Version, SourceURL, SHA256}`（`SHA256` 是原始字节的小写 hex）、`ParseCommunityTable`、`(*CommunityTable).Lookup|Len`；`Sources`、`ResolveWithSources`、`CostSourceCatalog`、`CostSourceCommunity`、`CommunityRulePrefix`；`BuildPricingSettingsViewFromSources`（函数体先写 `catalog := sources.Catalog`，紧接着一句是 `input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)`）、`unresolvedModels(sources Sources, input SettingsProjectionInput)`；runtime 的 `(*Pricing).currentSources`、`CatalogRuntime.CurrentCommunity`、`catalogRuntimeStub.community`；第 2 批的桩文件 `internal/usage/pricing/community_current.go`（本批 Task 4.6 删除）。
> - 第 3 批：`network_attempts.cost_source` 列（迁移 015 不回填：空来源 = 未定价或 015 之前的精选价，只按 `'litellm'` 认社区价；不建 `cost_source` 索引，按来源统计经 `pricing_snapshot_id` 的现有索引定位，见 Task 4.9）、`usage.NetworkAttempt.CostSource`、`usageruntime.RepriceScope{Corrections, Community bool}`、runtime 测试替身 `sourcesRuntimeStub`（`internal/usage/runtime/reprice_sources_fixture_test.go`）、`repriceHook.Start` 里的启动范围 `RepriceScope{Corrections: true, Community: true}`。
>
> **全局约束**：函数 ≤50 行、文件 ≤300 行（`usage_agent.go` 和 `bridge/usage.go` 本来就超限，本批只让前者变短、后者只加一行）。新函数除 ctx 外最多 3 个位置参数。中文注释保持简洁，不写魔法数字。
> 测试包都挂 `testhome.Main`，读写 usage 根下文件的测试一律走 secure 分支（`t.Setenv("HOME", t.TempDir())` + `appdata.EnsureUsageSubdir("tmp")`）。并发测试用栈握手，不用 sleep。
> 提交格式 `type(scope): 中文摘要`，作者 jiji262，不加 Co-Authored-By，也不加任何 AI 署名。
> 不运行应用，不碰 `~/.vibeone`、`~/.claude`、`~/.codex`。
> 按原文插入结构体字段、常量或单行方法后先跑 `gofmt -w <改过的文件>` 再测：原文只给出要加的那一行，对齐交给 gofmt。所有命令都在本批 worktree 的根目录（`cd "$(git rev-parse --show-toplevel)"`）下执行。
>
> **核实情况（2026-10-09，Batch 2 合入后）**：在 `git archive` 导出的副本里先逐字落地 Batch 3，再按本批原文逐字落地 Task 4.1–4.11 的全部 Go 改动（Task 4.4 的上游原表用 Batch 2 夹具加 70 条合成条目代替，不联网；Task 4.10 只落地 Go 部分，没有生成绑定、没有改前端；Task 4.12 是文案与前端，没有落地）。每处「改成 / 之后加」的原文都恰好命中一次；`gofmt -w` 后 `go vet`、`go build ./...`、`go test ./...` 通过（副本里 `internal/usage/collector/claude` 的两条夹具测试在未改动的基线上同样失败，与本批无关）；Task 4.3、4.5、4.8、4.9、4.11 的变异全部按预期变红；`go test -race ./internal/app -run 'PricingMaintenance|CatalogCheckReprice|CommunityUpdateError' -count=20` 通过；linux / windows 跨编译通过。核对中改了两处代码块的 gofmt 对齐（Task 4.3 的 `CommunityTableURL:` 一行、Task 4.11 测试里的 `repriced:` 一行）、Task 4.11 的 `usage_agent.go` 行号（Batch 3 让 `repriceHook` 多了一行）和 Task 4.8 对 `BuildPricingSettingsViewFromSources` 的描述。
>
> **核实情况（2026-10-09，Batch 3 合入后）**：Batch 3 合入的代码与本计划 Task 3.1–3.8 的代码块逐字一致。在 feat/pricing-b3（478be61）的 `git archive` 副本里，不加任何桩，按本批原文逐字落地 Task 4.1–4.11 的全部 Go 改动（Task 4.4 的上游原表用 `claude-opus-5-5`、`gpt-6-sol` 两条加 70 条合成的 openai chat 条目代替，不联网，`go run ./scripts/litellm-subset` 输出 `kept=72`；Task 4.10 改了 Go 与 `usageApi.js`、两个前端测试文件，没有生成绑定、没有跑前端；Task 4.12 只核对了它引用的原文都在）。每处「改成 / 之后加」的原文都恰好命中一次；`gofmt -w` 后 `go vet ./internal/usage/... ./internal/app/ ./internal/bridge/ ./scripts/...`、`go build ./...`、`go test ./...` 通过（副本里 `internal/usage/collector/claude` 的两条测试在未改动的副本上同样失败、在 worktree 里通过，与本批无关）；Task 4.3、4.5、4.8、4.9、4.11 的变异命令原样执行，`grep -c` 依次输出 `1`；`1`、`1`、`0`；`1`、`4`；`1`；`0`、`0`、`0`，`go test` 全部按各步写明的信息变红；`go test -race ./internal/app -run 'PricingMaintenance|CatalogCheckReprice|CommunityUpdateError' -count=20` 通过；本批 verification 里的 linux / windows 跨编译通过。代码块一字未改，只把 Task 4.11 对 `usage_agent.go` 行号的说明改成 Batch 3 合入后的实际行号。落地顺序上注意一点：Task 4.4 Step 7 第 1 步的 `go run ./scripts/litellm-subset` 要在写 `community_bundled.go`（以及 Task 4.5 的文件）之前跑，否则 `pricing` 包因 `go:embed` 找不到副本或缺 `bundledCommunityTable` 而编译不过；照本计划的顺序执行就是这样。
>
> **核实情况（2026-10-09，Batch 3 的 eda2240 之后，只涉及 Task 4.9 的 store 部分）**：eda2240 去掉了 `cost_source` 索引，Task 4.9 的 `CommunityPricedModels` 改为经快照索引定位，Step 1 的 store 测试、Step 3 的 `store/read_api.go` 代码块与 Step 5 的变异命令随之重写（见该 Task 开头的说明）；上一段里 Task 4.9 的 `grep -c` 输出 `1` 指的是旧的 perl 变异，已不适用。在 eda2240 的 `git archive` 副本里，只补 Task 4.8 `settings_community.go` 里的 `CommunityModelUsage` 类型（store 部分唯一的依赖），再从本计划逐字取出 Task 4.9 的 `community_models_test.go` 与 `read_api.go` 代码块落地：Step 2 报 `db.CommunityPricedModels undefined`、`undefined: communityPricedModelsSQL`、`undefined: communityPricedModelsArgs`；落地实现后 `gofmt -l` 无输出，`go vet ./internal/usage/store/ ./internal/usage/pricing/` 通过，`go test ./internal/usage/store ./internal/usage/pricing` 通过，两条新测试 `-count=20` 通过，`GOOS=linux go build ./internal/usage/...` 与 `GOOS=windows go build ./internal/usage/store/` 通过；Step 5 的四条变异原样执行全部输出「变异被杀死」，失败信息与各条写明的一致；把查询整段退回原文的 `WHERE cost_source=?` 也被计划断言杀死（`SCAN network_attempts`）。Task 4.9 的 runtime、service 部分没有改动，这次没有重新落地，以上一段的核对为准。副本已删除。
>
> **核实情况（2026-10-09，Batch 3 合并前修正之后，基于 ed7a562）**：478be61 之后合入的 df3fc3b、ab55b3d、d6fca7f、eda2240 只改了 `facts.go`、`reprice_scope.go`、`migration_cost_source.go`、`015_cost_source.sql` 与几个测试文件，本批原文没有按原文定位或修改这些文件。仍在 ed7a562 的 `git archive` 副本里，不加任何桩，按本批原文逐字落地 Task 4.1–4.12 的全部改动（Task 4.4 的上游原表照旧用 `claude-opus-5-5`、`gpt-6-sol` 加 70 条合成条目代替，不联网，`kept=72 bytes=10934`；Task 4.10 生成了绑定并改了前端；Task 4.12 按本计划的五条完整译文改了三个 locale 并 `npm run build`）。除下面几处，每处「改成 / 之后加」的原文都恰好命中一次：Task 4.7 `DefaultSettings` 里的 `BackfillDays:` 一行是 gofmt 对齐后的写法（已在该步写明）；`types.go` 的 `UnmarshalJSON` 实际在第 98–138 行、`runtime/settings.go` 的 `cloneRuntimeSettings` 在第 95–103 行、`usage_agent_adapters.go` 要改的两段在第 53–60 行与第 111–128 行、`NetworkList.vue` 的价格表检查注释在第 11–12 行，四处行号已改正，代码块一字未改。`gofmt -l` 无输出，`go vet ./internal/usage/... ./internal/app/ ./internal/bridge/ ./scripts/...`、`go build ./...` 通过；`go test ./...` 只有 `internal/usage/collector/claude` 两条测试失败（在未改动的副本上同样失败，与本批无关），另有 `internal/updater` 的 `TestDarwinCommittedUpdateSurvivesFailingUsageInstall` 在全量并行时偶发失败、单独重跑整包通过（本批不碰该包）；Task 4.3、4.5、4.8、4.9、4.11 的变异命令原样执行，`grep -c` 依次输出 `1`；`1`、`1`、`0`；`1`、`4`；（4.9 用脚本，四条都输出「变异被杀死」）；`0`、`0`、`0`，`go test` 的失败信息与各步写明的一致；`go test -race ./internal/app -run 'PricingMaintenance|CatalogCheckReprice|CommunityUpdateError' -count=20` 与本批 verification 的 `-race -count=5` 通过；linux / windows 跨编译通过；`wails3 generate bindings` 后前端 `npm run build`、`npm test`（477 条）通过，三个 locale 与 catalog 的 id 集合核对输出三行 `true`；Task 4.12 新增文案的五个 id 与要移除的两个 id 按 `sha256(源串).slice(0, 16)` 重算一致。副本已删除。

---

### Task 4.1: appdata 新增社区价格表的三个路径

**Files**
- Create: `internal/appdata/usage_community_price_paths.go`
- Create: `internal/appdata/usage_community_price_paths_test.go`
- Modify: `internal/appdata/usage_paths_test.go:61-66`（`TestAllUsageGettersAreCleanDescendants` 的 `paths` 列表）

**Interfaces**
- Consumes: `appdata.UsageDataRootPath() string`、`UsagePriceCatalogPath()`、`UsagePriceCatalogLockPath()`
- Produces: `func UsageCommunityPricePath() string`、`func UsageCommunityPriceMetaPath() string`、`func UsageCommunityPriceLockPath() string`

- [ ] **Step 1: 写失败测试** `internal/appdata/usage_community_price_paths_test.go`

```go
package appdata

import (
	"path/filepath"
	"testing"
)

// 社区价格表、元数据与锁各占一个文件,都在 usage 根下,且不与精选表的文件或锁重名。
func TestUsageCommunityPricePathsAreIndependentUnderUsageRoot(t *testing.T) {
	want := map[string]string{
		UsageCommunityPricePath():     "community-prices.json",
		UsageCommunityPriceMetaPath(): "community-prices.meta.json",
		UsageCommunityPriceLockPath(): "community-prices.lock",
	}
	if len(want) != 3 {
		t.Fatalf("community price paths collide: %v", want)
	}
	for path, name := range want {
		if filepath.Dir(path) != UsageDataRootPath() || filepath.Base(path) != name {
			t.Errorf("path = %q, want %s under %s", path, name, UsageDataRootPath())
		}
		if path == UsagePriceCatalogPath() || path == UsagePriceCatalogLockPath() {
			t.Errorf("community price path %q collides with the curated catalog", path)
		}
	}
}
```

在 `usage_paths_test.go` 的 `paths := []string{...}` 末尾 `UsagePriceCatalogTempPath(), UsageAgentLockPath(),` 后面追加 `UsageCommunityPricePath(), UsageCommunityPriceMetaPath(), UsageCommunityPriceLockPath(),`。

- [ ] **Step 2: 运行** `go test ./internal/appdata -run 'TestUsageCommunityPricePaths|TestAllUsageGettersAreCleanDescendants' -count=1`
  预期 FAIL：编译错误 `undefined: UsageCommunityPricePath`。

- [ ] **Step 3: 实现** `internal/appdata/usage_community_price_paths.go`

```go
package appdata

import "path/filepath"

// UsageCommunityPricePath 是下载的 LiteLLM 社区价格表副本。
func UsageCommunityPricePath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.json")
}

// UsageCommunityPriceMetaPath 记录社区价格表的 ETag、拉取时间、sha256 与条目数。
func UsageCommunityPriceMetaPath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.meta.json")
}

// UsageCommunityPriceLockPath 是社区价格表独立的事务锁,与精选表安装锁互不阻塞。
func UsageCommunityPriceLockPath() string {
	return filepath.Join(UsageDataRootPath(), "community-prices.lock")
}
```

- [ ] **Step 4: 运行** 同 Step 2 的命令。预期 PASS。
- [ ] **Step 5: 提交**
  `git add internal/appdata/usage_community_price_paths.go internal/appdata/usage_community_price_paths_test.go internal/appdata/usage_paths_test.go && git commit -m "feat(appdata): 新增社区价格表的存放路径"`

---

### Task 4.2: 社区价格表的元数据与 secure 存储

**Files**
- Create: `internal/usage/pricing/community_meta.go`
- Create: `internal/usage/pricing/community_storage.go`
- Create: `internal/usage/pricing/community_storage_test.go`

**Interfaces**
- Consumes：
  - 第 2 批常量 `MaxCommunityTableBytes`（本批不另设体积常量）。
  - 现有包内函数：`catalogUsageRelative(path string) (string, error)`、`openSecureCatalogLock(ctx, relative string) (*os.File, error)`、`acquireCatalogFileLock(ctx, *os.File) (*filelock.Lock, error)`、`readLimitedFile(*os.File, int64) ([]byte, error)`、`writeAndSync(*os.File, []byte) error`，常量 `secureCatalogTempDir`；`secureCatalogStorage{}.acquire(ctx)`（测试用）。
  - appdata：`SecureOpenFile`、`SecureCreateTemp`、`FinalizeUsageAtomic`、`SecureRemove`、`EnsureUsageSubdir`、`UsageFileMode`。
- Produces（包内）：
  - `type communityMeta struct{ETag string; LastAttemptAt, LastSuccessAt time.Time; SHA256 string; Entries int}`
  - `decodeCommunityMeta([]byte) (communityMeta, error)`、`validCommunityETag(string) bool`、`validSHA256Hex(string) bool`
  - `type communityStorage struct{}`，方法 `readPayload() ([]byte, bool, error)`、`readMeta() (communityMeta, error)`、`writePayload([]byte) error`、`writeMeta(communityMeta) error`、`readVerifiedPayload(expected string) ([]byte, error)`（读本地副本并核对 sha256）、`payloadMatches(expected string) bool`（副本读得出且与 expected 一致才为真，expected 为空时为假）、`lock(ctx) (*filelock.Lock, error)`
  - `publishCommunityFile(path string, payload []byte) error`

- [ ] **Step 1: 写失败测试** `internal/usage/pricing/community_storage_test.go`

```go
package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// storageGuardTimeout 只是挂起守卫:两把锁互不阻塞时立即拿到。
const storageGuardTimeout = 10 * time.Second

var testCommunityNow = time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)

// useCommunityHome 让本测试走 appdata 的 secure 分支(生产唯一的分支)。
func useCommunityHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
}

func TestCommunityStorageRoundTripsPayloadAndMeta(t *testing.T) {
	useCommunityHome(t)
	storage := communityStorage{}
	if meta, err := storage.readMeta(); err != nil || meta != (communityMeta{}) {
		t.Fatalf("missing meta = %#v, %v", meta, err)
	}
	if _, exists, err := storage.readPayload(); exists || err != nil || storage.payloadMatches(strings.Repeat("a", 64)) {
		t.Fatalf("missing payload exists=%v err=%v", exists, err)
	}
	payload := []byte(`{"gpt-x":{}}`)
	want := communityMeta{ETag: `"v1"`, LastAttemptAt: testCommunityNow, LastSuccessAt: testCommunityNow,
		SHA256: strings.Repeat("a", 64), Entries: 60}
	if err := storage.writePayload(payload); err != nil {
		t.Fatal(err)
	}
	if err := storage.writeMeta(want); err != nil {
		t.Fatal(err)
	}
	got, err := storage.readMeta()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("meta = %#v, %v; want %#v", got, err, want)
	}
	own := sha256.Sum256(payload)
	read, exists, err := storage.readPayload()
	if err != nil || !exists || string(read) != string(payload) || !storage.payloadMatches(hex.EncodeToString(own[:])) {
		t.Fatalf("payload = %q exists=%v err=%v", read, exists, err)
	}
	if storage.payloadMatches(want.SHA256) || storage.payloadMatches("") {
		t.Fatal("payload matched a sha256 that is not its own")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(appdata.UsageCommunityPricePath())
		if err != nil || info.Mode().Perm() != appdata.UsageFileMode() {
			t.Fatalf("payload mode = %v, %v", info, err)
		}
	}
}

func TestCommunityStorageRejectsInvalidMeta(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown_field": `{"entries":1,"etagX":"a"}`,
		"control_etag":  `{"etag":"\u0007"}`,
		"bad_sha":       `{"sha256":"XYZ"}`,
		"negative":      `{"entries":-1}`,
	} {
		t.Run(name, func(t *testing.T) {
			useCommunityHome(t)
			if err := publishCommunityFile(appdata.UsageCommunityPriceMetaPath(), []byte(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err := (communityStorage{}).readMeta(); err == nil {
				t.Fatalf("invalid meta %s accepted", raw)
			}
		})
	}
}

// 社区价格表与精选表各有一把锁:拉取社区表时,手动「检查价格表」不被挡住。
func TestCommunityLockDoesNotBlockCatalogLock(t *testing.T) {
	useCommunityHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), storageGuardTimeout)
	defer cancel()
	community, err := (communityStorage{}).lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer community.Release()
	catalog, err := secureCatalogStorage{}.acquire(ctx)
	if err != nil {
		t.Fatalf("catalog lock blocked by community lock: %v", err)
	}
	if err := catalog.Release(); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: 运行** `go test ./internal/usage/pricing -run 'TestCommunityStorage|TestCommunityLock' -count=1`
  预期 FAIL：`undefined: communityStorage` / `undefined: communityMeta`。

- [ ] **Step 3: 实现** `internal/usage/pricing/community_meta.go`

```go
package pricing

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

const (
	maxCommunityMetaBytes = 64 << 10
	maxCommunityETagBytes = 256
)

// communityMeta 是社区价格表副本的元数据;SHA256 为空表示还没有下载的好副本。
type communityMeta struct {
	ETag          string    `json:"etag,omitempty"`
	LastAttemptAt time.Time `json:"lastAttemptAt"`
	LastSuccessAt time.Time `json:"lastSuccessAt"`
	SHA256        string    `json:"sha256,omitempty"`
	Entries       int       `json:"entries"`
}

func decodeCommunityMeta(payload []byte) (communityMeta, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var meta communityMeta
	if err := decoder.Decode(&meta); err != nil {
		return communityMeta{}, fmt.Errorf("decode community price meta: %w", err)
	}
	if meta.Entries < 0 || !validCommunityETag(meta.ETag) || !validSHA256Hex(meta.SHA256) {
		return communityMeta{}, fmt.Errorf("community price meta is invalid")
	}
	return meta, nil
}

// validCommunityETag 只收可打印 ASCII,避免把上游的怪值原样写回请求头。
func validCommunityETag(value string) bool {
	if len(value) > maxCommunityETagBytes {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < ' ' || value[index] > '~' {
			return false
		}
	}
	return true
}

func validSHA256Hex(value string) bool {
	if value == "" {
		return true
	}
	if len(value) != sha256.Size*2 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
```

`internal/usage/pricing/community_storage.go`

```go
package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const communityTempPattern = "community-prices"

// communityStorage 经 appdata 安全原语读写 usage 根下的社区价格表、元数据与锁。
type communityStorage struct{}

// readPayload 的上限与下载上限、解析上限是同一个常量 MaxCommunityTableBytes。
func (communityStorage) readPayload() ([]byte, bool, error) {
	return readCommunityFile(appdata.UsageCommunityPricePath(), MaxCommunityTableBytes)
}

// readMeta 在元数据缺失时返回零值;内容非法时返回错误,调用方按「没有好副本」处理。
func (communityStorage) readMeta() (communityMeta, error) {
	payload, exists, err := readCommunityFile(appdata.UsageCommunityPriceMetaPath(), maxCommunityMetaBytes)
	if err != nil || !exists {
		return communityMeta{}, err
	}
	return decodeCommunityMeta(payload)
}

func (communityStorage) writePayload(payload []byte) error {
	return publishCommunityFile(appdata.UsageCommunityPricePath(), payload)
}

func (communityStorage) writeMeta(meta communityMeta) error {
	payload, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encode community price meta: %w", err)
	}
	return publishCommunityFile(appdata.UsageCommunityPriceMetaPath(), payload)
}

// readVerifiedPayload 读本地副本并核对它与元数据里的 sha256 一致;缺失、读失败、不一致都返回错误。
func (storage communityStorage) readVerifiedPayload(expected string) ([]byte, error) {
	payload, exists, err := storage.readPayload()
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("community price copy is missing")
	}
	sum := sha256.Sum256(payload)
	if actual := hex.EncodeToString(sum[:]); actual != expected {
		return nil, fmt.Errorf("community price copy sha256 %s does not match meta %s", actual, expected)
	}
	return payload, nil
}

// payloadMatches 只在本地副本读得出、且内容与 expected(元数据里的 sha256)一致时为真。
func (storage communityStorage) payloadMatches(expected string) bool {
	if expected == "" {
		return false
	}
	_, err := storage.readVerifiedPayload(expected)
	return err == nil
}

func (communityStorage) lock(ctx context.Context) (*filelock.Lock, error) {
	relative, err := catalogUsageRelative(appdata.UsageCommunityPriceLockPath())
	if err != nil {
		return nil, err
	}
	file, err := openSecureCatalogLock(ctx, relative)
	if err != nil {
		return nil, fmt.Errorf("securely open community price lock: %w", err)
	}
	return acquireCatalogFileLock(ctx, file)
}

func readCommunityFile(path string, limit int64) ([]byte, bool, error) {
	relative, err := catalogUsageRelative(path)
	if err != nil {
		return nil, false, err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("securely open %s: %w", relative, err)
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}

// publishCommunityFile 先写 usage/tmp 下的临时文件并落盘,再原子替换目标。
func publishCommunityFile(path string, payload []byte) error {
	relative, err := catalogUsageRelative(path)
	if err != nil {
		return err
	}
	if err := appdata.EnsureUsageSubdir(secureCatalogTempDir); err != nil {
		return fmt.Errorf("prepare community price temp: %w", err)
	}
	file, temporary, err := appdata.SecureCreateTemp(secureCatalogTempDir, communityTempPattern)
	if err != nil {
		return fmt.Errorf("securely create community price temp: %w", err)
	}
	defer appdata.SecureRemove(temporary)
	if err := writeAndSync(file, payload); err != nil {
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporary, relative); err != nil {
		return fmt.Errorf("securely install %s: %w", relative, err)
	}
	return nil
}
```

- [ ] **Step 4: 运行** 同 Step 2 的命令。预期 PASS（Windows 上跳过文件权限断言）。
- [ ] **Step 5: 提交**
  `git add internal/usage/pricing/community_meta.go internal/usage/pricing/community_storage.go internal/usage/pricing/community_storage_test.go && git commit -m "feat(pricing): 社区价格表元数据与安全存储"`

---

### Task 4.3: 社区价格表下载（固定地址、重定向白名单、netproxy、通用 UA、ETag、30 秒、16 MiB、失败分类）

**Files**
- Create: `internal/usage/pricing/community_fetch.go`
- Create: `internal/usage/pricing/community_fetch_test.go`
- Create: `internal/usage/pricing/community_fetch_proxy_test.go`

**Interfaces**
- Consumes：
  - 第 2 批 `CommunityTableURL`、`MaxCommunityTableBytes`、`MinCommunityEntries`
  - 包内 `allowedTestEndpoint(*url.URL, bool) bool`、`*HTTPStatusError`
  - `netproxy.NewHTTPClient(time.Duration) *http.Client`
- Produces：
  - `var ErrCommunityFetchFailed`（没拿到表：网络、HTTP 状态、不可信重定向）、`var ErrCommunityTableRejected`（拿到了但没通过校验：超过体积上限、解析失败、条目过少或骤减）
  - `type CommunityFetcherConfig struct{ Client *http.Client; Now func() time.Time; endpoint string; allowTestHTTP bool }`
  - `type CommunityFetcher struct{...}`、`func NewCommunityFetcher(CommunityFetcherConfig) (*CommunityFetcher, error)`
  - 包内：`(*CommunityFetcher).download(ctx, etag string) (communityResponse, error)`、`readCommunityBody(io.Reader) ([]byte, error)`、`fetchFailed(error) error`、`tableRejected(error) error`、`validateCommunityEndpoint(*url.URL, bool) error`、`productionCommunityFetchAllowed atomic.Bool`

- [ ] **Step 1: 写失败测试** `internal/usage/pricing/community_fetch_test.go`

```go
package pricing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestCommunityFetcher(t *testing.T, server *httptest.Server, now func() time.Time) *CommunityFetcher {
	t.Helper()
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{Client: server.Client(), Now: now,
		endpoint: server.URL + "/model_prices_and_context_window.json", allowTestHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	return fetcher
}

// communityFixtureWith 生成 count 条可用的 OpenAI chat 条目,外加 sample_spec 与 extra。
func communityFixtureWith(t *testing.T, count int, salt string, extra map[string]any) []byte {
	t.Helper()
	entries := map[string]any{"sample_spec": map[string]any{"litellm_provider": "openai", "mode": "chat"}}
	for index := range count {
		entries[fmt.Sprintf("gpt-fixture-%s-%03d", salt, index)] = map[string]any{
			"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06,
		}
	}
	for name, value := range extra {
		entries[name] = value
	}
	payload, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func communityFixture(t *testing.T, count int, salt string) []byte {
	return communityFixtureWith(t, count, salt, nil)
}

// 请求只带通用 UA、gzip 协商与 If-None-Match:不带应用名、版本、设备信息,也不带查询参数。
func TestCommunityDownloadSendsOnlyGenericHeaders(t *testing.T) {
	payload := communityFixture(t, MinCommunityEntries, "headers")
	seen := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen <- request.Clone(context.Background())
		writer.Header().Set("ETag", `"v1"`)
		_, _ = writer.Write(payload)
	}))
	t.Cleanup(server.Close)
	response, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), `"v0"`)
	if err != nil || response.etag != `"v1"` || response.notModified {
		t.Fatalf("download = %#v, %v", response, err)
	}
	request := <-seen
	if request.Method != http.MethodGet || request.URL.RawQuery != "" {
		t.Fatalf("request = %s %s", request.Method, request.URL)
	}
	if got := request.Header.Get("User-Agent"); got != communityUserAgent {
		t.Fatalf("User-Agent = %q, want %q", got, communityUserAgent)
	}
	if got := request.Header.Get("If-None-Match"); got != `"v0"` {
		t.Fatalf("If-None-Match = %q", got)
	}
	allowed := map[string]bool{"User-Agent": true, "Accept-Encoding": true, "If-None-Match": true}
	for name := range request.Header {
		if !allowed[name] {
			t.Errorf("unexpected identifying request header %q", name)
		}
	}
}

func TestCommunityDownloadHandlesNotModifiedOnlyWithETag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotModified)
	}))
	t.Cleanup(server.Close)
	fetcher := newTestCommunityFetcher(t, server, time.Now)
	response, err := fetcher.download(context.Background(), `"v1"`)
	if err != nil || !response.notModified || response.etag != `"v1"` {
		t.Fatalf("conditional 304 = %#v, %v", response, err)
	}
	if _, err := fetcher.download(context.Background(), ""); !errors.Is(err, ErrCommunityFetchFailed) {
		t.Fatalf("unconditional 304 err = %v, want ErrCommunityFetchFailed", err)
	}
}

func TestCommunityDownloadRejectsOversizeBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write(bytes.Repeat([]byte(" "), MaxCommunityTableBytes+1))
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityTableRejected) || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("oversize body error = %v", err)
	}
}

func TestCommunityDownloadClassifiesHTTPStatusAsFetchFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("503 error = %v", err)
	}
}

func TestCommunityDownloadRejectsUntrustedRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "https://evil.example/prices.json", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	_, err := newTestCommunityFetcher(t, server, time.Now).download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("redirect error = %v", err)
	}
}

func TestCommunityEndpointAllowsOnlyHTTPSGitHubUserContent(t *testing.T) {
	for raw, trusted := range map[string]bool{
		CommunityTableURL: true,
		"https://objects.githubusercontent.com/x.json":       true,
		"http://raw.githubusercontent.com/x.json":            false,
		"https://raw.githubusercontent.com:8443/x.json":      false,
		"https://githubusercontent.com.evil.example/x.json":  false,
		"https://user:pass@raw.githubusercontent.com/x.json": false,
		"https://evil.example/x.json":                        false,
	} {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateCommunityEndpoint(parsed, false); (err == nil) != trusted {
			t.Errorf("%s trusted=%v err=%v", raw, trusted, err)
		}
	}
}

// 测试进程默认不访问真实地址:整包跑 app 测试时,定价维护 hook 不会真的联网。
func TestProductionCommunityFetcherRefusesNetworkInTests(t *testing.T) {
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fetcher.download(context.Background(), "")
	if !errors.Is(err, ErrCommunityFetchFailed) || !strings.Contains(err.Error(), "测试进程拒绝") {
		t.Fatalf("production download in test = %v", err)
	}
}
```

`internal/usage/pricing/community_fetch_proxy_test.go`

```go
package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"cursor/internal/netproxy"
)

// 联网清单写着「拉取社区价格表」受出站代理设置管辖:生产客户端来自 netproxy,手动代理必须生效。
func TestCommunityDownloadFollowsManualProxy(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		hits = append(hits, request.Method+" "+request.Host)
		mu.Unlock()
		writer.WriteHeader(http.StatusForbidden) // 不放行 CONNECT,不会真的连 GitHub
	}))
	t.Cleanup(proxy.Close)
	if err := netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeManual, URL: proxy.URL}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netproxy.SetManualProxy(netproxy.Settings{Mode: netproxy.ModeSystem}) })
	productionCommunityFetchAllowed.Store(true)
	t.Cleanup(func() { productionCommunityFetchAllowed.Store(false) })
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetcher.download(context.Background(), ""); err == nil {
		t.Fatal("download error = nil, want the proxy's refusal")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"CONNECT raw.githubusercontent.com:443"}; !reflect.DeepEqual(hits, want) {
		t.Fatalf("manual proxy hits = %q, want %q", hits, want)
	}
}
```

- [ ] **Step 2: 运行** `go test ./internal/usage/pricing -run 'TestCommunityDownload|TestCommunityEndpoint|TestProductionCommunityFetcher' -count=1`
  预期 FAIL：`undefined: NewCommunityFetcher` / `undefined: ErrCommunityFetchFailed` / `undefined: communityUserAgent`。

- [ ] **Step 3: 实现** `internal/usage/pricing/community_fetch.go`

```go
package pricing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/netproxy"
)

const (
	communityFetchTimeout = 30 * time.Second
	communityMaxRedirects = 3
	// communityUserAgent 与 Go 默认值相同:不带应用名、版本与设备信息。
	communityUserAgent = "Go-http-client/1.1"
	// communityTrustedSuffix:重定向只允许落在 githubusercontent 域。
	communityTrustedSuffix = ".githubusercontent.com"
)

var (
	// ErrCommunityFetchFailed:没拿到社区价格表(网络、HTTP 状态、重定向不可信)。
	ErrCommunityFetchFailed = errors.New("community price fetch failed")
	// ErrCommunityTableRejected:拿到了,但内容没通过校验;现有副本保留不动。
	ErrCommunityTableRejected = errors.New("community price table rejected")
)

// productionCommunityFetchAllowed 只由代理测试临时置位;其余测试进程一律不访问真实地址。
var productionCommunityFetchAllowed atomic.Bool

// CommunityFetcherConfig 配置社区价格表的拉取;生产只传零值,地址写死为 CommunityTableURL。
type CommunityFetcherConfig struct {
	Client        *http.Client // nil = 按应用内出站代理设置选路的客户端
	Now           func() time.Time
	endpoint      string
	allowTestHTTP bool
}

// CommunityFetcher 拉取、校验并存放 LiteLLM 社区价格表,缓存当前生效的一份。
type CommunityFetcher struct {
	client        *http.Client
	endpoint      string
	allowTestHTTP bool
	now           func() time.Time
	storage       communityStorage
	mu            sync.Mutex
	cached        *CommunityTable
	failedSHA     string // 读失败的副本;failedAt 之后 communityReloadInterval 内不重读
	failedAt      time.Time
}

type communityResponse struct {
	payload     []byte
	etag        string
	notModified bool
}

// NewCommunityFetcher 只校验配置,不做任何 I/O。
func NewCommunityFetcher(config CommunityFetcherConfig) (*CommunityFetcher, error) {
	endpoint := config.endpoint
	if endpoint == "" {
		endpoint = CommunityTableURL
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || !parsed.IsAbs() {
		return nil, fmt.Errorf("invalid community price endpoint %q", endpoint)
	}
	if err := validateCommunityEndpoint(parsed, config.allowTestHTTP); err != nil {
		return nil, err
	}
	client := config.Client
	if client == nil {
		client = netproxy.NewHTTPClient(communityFetchTimeout)
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &CommunityFetcher{client: communityHTTPClient(client, config.allowTestHTTP), endpoint: endpoint,
		allowTestHTTP: config.allowTestHTTP, now: now}, nil
}

func (fetcher *CommunityFetcher) download(ctx context.Context, etag string) (communityResponse, error) {
	if err := fetcher.refuseInTests(); err != nil {
		return communityResponse{}, fetchFailed(err)
	}
	ctx, cancel := context.WithTimeout(ctx, communityFetchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fetcher.endpoint, nil)
	if err != nil {
		return communityResponse{}, fmt.Errorf("create community price request: %w", err)
	}
	request.Header.Set("User-Agent", communityUserAgent)
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := fetcher.client.Do(request)
	if err != nil {
		return communityResponse{}, fetchFailed(fmt.Errorf("fetch community prices: %w", err))
	}
	defer response.Body.Close()
	return fetcher.readResponse(response, etag)
}

func (fetcher *CommunityFetcher) readResponse(response *http.Response, etag string) (communityResponse, error) {
	if response.Request == nil || response.Request.URL == nil {
		return communityResponse{}, fetchFailed(fmt.Errorf("community price response is missing final URL"))
	}
	if err := validateCommunityEndpoint(response.Request.URL, fetcher.allowTestHTTP); err != nil {
		return communityResponse{}, fetchFailed(err)
	}
	switch response.StatusCode {
	case http.StatusNotModified:
		if etag == "" {
			return communityResponse{}, fetchFailed(fmt.Errorf("community prices returned 304 without a conditional request"))
		}
		return communityResponse{notModified: true, etag: etag}, nil
	case http.StatusOK:
		payload, err := readCommunityBody(response.Body)
		if err != nil {
			return communityResponse{}, err
		}
		received := response.Header.Get("ETag")
		if !validCommunityETag(received) {
			received = ""
		}
		return communityResponse{payload: payload, etag: received}, nil
	default:
		return communityResponse{}, fetchFailed(&HTTPStatusError{StatusCode: response.StatusCode})
	}
}

// readCommunityBody:读一半断开算没拿到;超过体积上限算内容不合格。
func readCommunityBody(body io.Reader) ([]byte, error) {
	payload, err := io.ReadAll(io.LimitReader(body, MaxCommunityTableBytes+1))
	if err != nil {
		return nil, fetchFailed(fmt.Errorf("read community prices: %w", err))
	}
	if len(payload) > MaxCommunityTableBytes {
		return nil, tableRejected(fmt.Errorf("community prices exceed %d bytes", MaxCommunityTableBytes))
	}
	return payload, nil
}

func fetchFailed(err error) error { return fmt.Errorf("%w: %w", ErrCommunityFetchFailed, err) }

func tableRejected(err error) error { return fmt.Errorf("%w: %w", ErrCommunityTableRejected, err) }

func (fetcher *CommunityFetcher) refuseInTests() error {
	if !testing.Testing() || fetcher.allowTestHTTP || productionCommunityFetchAllowed.Load() {
		return nil
	}
	return fmt.Errorf("测试进程拒绝访问 %s", CommunityTableURL)
}

func communityHTTPClient(base *http.Client, allowTestHTTP bool) *http.Client {
	client := *base
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= communityMaxRedirects {
			return fmt.Errorf("community prices: stopped after %d redirects", communityMaxRedirects)
		}
		return validateCommunityEndpoint(request.URL, allowTestHTTP)
	}
	return &client
}

// validateCommunityEndpoint 只放行 https 的 githubusercontent 域;测试另放行本机回环。
func validateCommunityEndpoint(target *url.URL, allowTestHTTP bool) error {
	if allowedTestEndpoint(target, allowTestHTTP) {
		return nil
	}
	host := strings.ToLower(target.Hostname())
	trusted := host == strings.TrimPrefix(communityTrustedSuffix, ".") || strings.HasSuffix(host, communityTrustedSuffix)
	if target.Scheme != "https" || target.User != nil || target.Port() != "" || !trusted {
		return fmt.Errorf("community price URL is not trusted: %q", target.Redacted())
	}
	return nil
}
```

- [ ] **Step 4: 运行** 同 Step 2 的命令。预期 PASS。

- [ ] **Step 5: 变异检验（请求头）**

```bash
MUT=$(mktemp -d) && cp internal/usage/pricing/community_fetch.go "$MUT/community_fetch.go"
perl -pi -e 's/(\trequest\.Header\.Set\("User-Agent", communityUserAgent\))/$1\n\trequest.Header.Set("X-VibeOne-Version", "1")/' "$MUT/community_fetch.go"
grep -c 'X-VibeOne-Version' "$MUT/community_fetch.go"
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/pricing/community_fetch.go" "$MUT/community_fetch.go" > "$MUT/overlay.json"
go test -overlay "$MUT/overlay.json" ./internal/usage/pricing -run TestCommunityDownloadSendsOnlyGenericHeaders -count=1
```
  `grep -c` 预期输出 `1`（确认替换生效）；`go test` 预期 FAIL，报 `unexpected identifying request header "X-Vibeone-Version"`。把输出摘录进提交说明。

- [ ] **Step 6: 提交**
  `git add internal/usage/pricing/community_fetch.go internal/usage/pricing/community_fetch_test.go internal/usage/pricing/community_fetch_proxy_test.go && git commit -m "feat(pricing): 社区价格表下载走代理并限制来源与大小"`

---

### Task 4.4: 内置社区副本（过滤脚本 + go:embed + MIT 声明）

**Files**
- Create: `scripts/litellm-subset/main.go`
- Create: `scripts/litellm-subset/main_test.go`
- Create: `scripts/litellm-subset/testhome_main_test.go`
- Create: `internal/usage/pricing/community/NOTICE`
- Create（生成物）: `internal/usage/pricing/community/litellm-subset.json`
- Create: `internal/usage/pricing/community_bundled.go`
- Create: `internal/usage/pricing/community_bundled_test.go`

**Interfaces**
- Consumes：`pricing.ParseCommunityTable`、`pricing.ValidateCommunityReport`、`pricing.MinCommunityEntries`、`pricing.MaxCommunityTableBytes`、`CommunityTableURL`、`(*CommunityTable).Lookup|Len`
- Produces：
  - 包内 `bundledCommunityTable() (*CommunityTable, error)`、`bundledCommunityJSON []byte`
  - 命令 `go run ./scripts/litellm-subset -in <原表> -out <副本>`

- [ ] **Step 1: 写失败测试（脚本）**

`scripts/litellm-subset/testhome_main_test.go`（与 `scripts/release-usage-catalog/testhome_main_test.go` 同一写法）

```go
package main

import (
	"testing"

	"cursor/internal/testhome"
)

func TestMain(m *testing.M) {
	testhome.Main(m)
}
```

`scripts/litellm-subset/main_test.go`

```go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage/pricing"
)

func priced(provider, mode string) map[string]any {
	return map[string]any{"litellm_provider": provider, "mode": mode,
		"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06}
}

func writeInput(t *testing.T, entries map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "full.json")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunKeepsOnlyUnprefixedAnthropicAndOpenAIChatEntries(t *testing.T) {
	entries := map[string]any{
		"sample_spec":                 priced("openai", "chat"),
		"azure/gpt-6-sol":             priced("azure", "chat"),
		"openrouter/openai/gpt-6-sol": priced("openai", "chat"),
		"text-embedding-9":            priced("openai", "embedding"),
		"gemini-9":                    priced("vertex_ai", "chat"),
		"claude-opus-5-5":             priced("anthropic", "chat"),
		"gpt-6-sol":                   priced("openai", "responses"),
	}
	for index := range pricing.MinCommunityEntries {
		entries[fmt.Sprintf("gpt-pad-%03d", index)] = priced("openai", "chat")
	}
	output := filepath.Join(t.TempDir(), "subset.json")
	var stdout bytes.Buffer
	if err := run([]string{"-in", writeInput(t, entries), "-out", output}, &stdout); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var subset map[string]json.RawMessage
	if err := json.Unmarshal(payload, &subset); err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"claude-opus-5-5", "gpt-6-sol"} {
		if _, ok := subset[kept]; !ok {
			t.Errorf("subset dropped %s", kept)
		}
	}
	for _, dropped := range []string{"sample_spec", "azure/gpt-6-sol", "openrouter/openai/gpt-6-sol", "text-embedding-9", "gemini-9"} {
		if _, ok := subset[dropped]; ok {
			t.Errorf("subset kept %s", dropped)
		}
	}
	if len(subset) != pricing.MinCommunityEntries+2 || !strings.Contains(stdout.String(), "kept=") {
		t.Fatalf("subset size = %d, stdout = %q", len(subset), stdout.String())
	}
}

func TestRunRefusesSubsetBelowMinimumAndWritesNothing(t *testing.T) {
	output := filepath.Join(t.TempDir(), "subset.json")
	input := writeInput(t, map[string]any{"gpt-6-sol": priced("openai", "chat")})
	if err := run([]string{"-in", input, "-out", output}, &bytes.Buffer{}); err == nil {
		t.Fatal("subset below MinCommunityEntries accepted")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output written on failure: %v", err)
	}
}

func TestRunRequiresInputAndOutput(t *testing.T) {
	if err := run([]string{"-in", "x.json"}, &bytes.Buffer{}); err == nil {
		t.Fatal("missing -out accepted")
	}
}
```

- [ ] **Step 2: 运行** `go test ./scripts/litellm-subset -count=1`
  预期 FAIL：`undefined: run`。

- [ ] **Step 3: 实现脚本** `scripts/litellm-subset/main.go`

```go
// Command litellm-subset 从 LiteLLM 原版价格表过滤出 Anthropic / OpenAI 的 chat、responses 条目,
// 生成随二进制发布的内置副本。只读本地文件,不联网。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"cursor/internal/usage/pricing"
)

const (
	sampleSpecKey = "sample_spec"
	subsetMode    = 0o644
)

var keptProviders = map[string]bool{"anthropic": true, "openai": true}
var keptModes = map[string]bool{"chat": true, "responses": true}

type entryHeader struct {
	Provider string `json:"litellm_provider"`
	Mode     string `json:"mode"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("litellm-subset", flag.ContinueOnError)
	input := flags.String("in", "", "LiteLLM model_prices_and_context_window.json 的本地路径")
	output := flags.String("out", "", "内置副本的输出路径")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *input == "" || *output == "" {
		return fmt.Errorf("-in 与 -out 都必须指定")
	}
	encoded, kept, err := buildSubset(*input)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*output, encoded, subsetMode); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "kept=%d bytes=%d\n", kept, len(encoded))
	return err
}

// buildSubset 过滤并按 key 排序输出,再用与运行时相同的解析器和校验确认副本可用。
func buildSubset(path string) ([]byte, int, error) {
	raw, err := readLimited(path)
	if err != nil {
		return nil, 0, err
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, 0, fmt.Errorf("LiteLLM 价格表不是 JSON 对象: %w", err)
	}
	subset := make(map[string]json.RawMessage)
	for name, value := range entries {
		if keepEntry(name, value) {
			subset[name] = value
		}
	}
	encoded, err := json.MarshalIndent(subset, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	encoded = append(encoded, '\n')
	_, report, err := pricing.ParseCommunityTable(encoded)
	if err != nil {
		return nil, 0, fmt.Errorf("生成的副本解析失败: %w", err)
	}
	if err := pricing.ValidateCommunityReport(report, 0); err != nil {
		return nil, 0, fmt.Errorf("生成的副本不可用: %w", err)
	}
	return encoded, len(subset), nil
}

func keepEntry(name string, value json.RawMessage) bool {
	if name == sampleSpecKey || strings.Contains(name, "/") {
		return false
	}
	var header entryHeader
	if json.Unmarshal(value, &header) != nil {
		return false
	}
	return keptProviders[header.Provider] && keptModes[header.Mode]
}

func readLimited(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, pricing.MaxCommunityTableBytes+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > pricing.MaxCommunityTableBytes {
		return nil, fmt.Errorf("%s 超过 %d 字节", path, pricing.MaxCommunityTableBytes)
	}
	return payload, nil
}
```

- [ ] **Step 4: 运行** `go test ./scripts/litellm-subset -count=1`。预期 PASS。

- [ ] **Step 5: 写失败测试（内置副本）** `internal/usage/pricing/community_bundled_test.go`

  探测的两个模型 `claude-opus-5-5`（anthropic）与 `gpt-6-sol`（openai）已在 2026-10-09 核实存在于 BerriAI/litellm main 的原表里。以后刷新副本时若上游删了它们，这条测试会红，这正是想要的提醒。

```go
package pricing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxBundledCommunityBytes 防止误把 3 MiB 的原表整份嵌进二进制。
const maxBundledCommunityBytes = 1 << 20

func TestBundledCommunitySubsetIsUsableAndSmall(t *testing.T) {
	if len(bundledCommunityJSON) > maxBundledCommunityBytes {
		t.Fatalf("bundled subset = %d bytes, cap %d", len(bundledCommunityJSON), maxBundledCommunityBytes)
	}
	table, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table.Len() < MinCommunityEntries || table.SourceURL != CommunityTableURL {
		t.Fatalf("bundled table entries=%d source=%q", table.Len(), table.SourceURL)
	}
	again, err := bundledCommunityTable()
	if err != nil || again != table {
		t.Fatal("bundled table must be parsed once and reused")
	}
	for _, probe := range []struct{ provider, model string }{
		{"anthropic", "claude-opus-5-5"}, {"openai", "gpt-6-sol"},
	} {
		if _, found := table.Lookup(probe.provider, probe.model); !found {
			t.Errorf("bundled subset is missing %s/%s", probe.provider, probe.model)
		}
	}
}

func TestBundledCommunityNoticeCarriesMITCopyright(t *testing.T) {
	notice, err := os.ReadFile(filepath.Join("community", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"MIT License", "Copyright (c) 2023 Berri AI", "Permission is hereby granted",
		"BerriAI/litellm", `"enterprise/"`} {
		if !strings.Contains(string(notice), phrase) {
			t.Errorf("NOTICE is missing %q", phrase)
		}
	}
}
```

- [ ] **Step 6: 运行** `go test ./internal/usage/pricing -run TestBundledCommunity -count=1`
  预期 FAIL：`undefined: bundledCommunityJSON`。

- [ ] **Step 7: 生成内置副本并实现 embed**

  1. 生成副本（下载物放进单独的空临时目录，脚本从仓库根以 `go run` 运行，不在下载目录里执行任何东西）：

```bash
SUBSET_DIR=$(mktemp -d)
curl -fsSL https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json -o "$SUBSET_DIR/full.json"
mkdir -p internal/usage/pricing/community
go run ./scripts/litellm-subset -in "$SUBSET_DIR/full.json" -out internal/usage/pricing/community/litellm-subset.json
rm -r "$SUBSET_DIR"
```
  预期 stdout：`kept=<N> bytes=<M>`，其中 N ≥ 50、M < 1048576。把 N 和 M 记进提交说明（spec §9「内置社区副本的体积」的核实记录）。

  2. 写 `internal/usage/pricing/community/NOTICE`。版权行与 MIT 段落按 2026-10-09 读取的 `https://raw.githubusercontent.com/BerriAI/litellm/main/LICENSE` 原文；上游 LICENSE 声明 `enterprise/` 目录另行授权，原表不在该目录下：

```text
litellm-subset.json is a filtered subset (Anthropic and OpenAI chat / responses
entries) of model_prices_and_context_window.json from BerriAI/litellm
(https://github.com/BerriAI/litellm).

BerriAI/litellm licenses content under its "enterprise/" directory separately,
under "enterprise/LICENSE". model_prices_and_context_window.json lives outside
that directory, and nothing from "enterprise/" is included here. This subset is
redistributed under the MIT License that BerriAI/litellm applies to content
outside "enterprise/", reproduced below.

MIT License

Copyright (c) 2023 Berri AI

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

  3. 写 `internal/usage/pricing/community_bundled.go`：

```go
package pricing

import (
	_ "embed"
	"fmt"
	"sync"
)

// bundledCommunityJSON 是发版时用 scripts/litellm-subset 从 LiteLLM 原表过滤出的内置副本,
// 版权声明见 community/NOTICE(MIT)。下载的好副本永远优先于它,它也永远不会写回磁盘。
//
//go:embed community/litellm-subset.json
var bundledCommunityJSON []byte

var bundledCommunity = sync.OnceValues(func() (*CommunityTable, error) {
	table, report, err := ParseCommunityTable(bundledCommunityJSON)
	if err != nil {
		return nil, fmt.Errorf("parse bundled community prices: %w", err)
	}
	// 与下载副本同一个校验入口;内置副本没有「上次的好副本」可比。
	if err := ValidateCommunityReport(report, 0); err != nil {
		return nil, fmt.Errorf("bundled community prices: %w", err)
	}
	return &table, nil
})

// bundledCommunityTable 返回内置副本;整个进程只解析一次。
func bundledCommunityTable() (*CommunityTable, error) {
	return bundledCommunity()
}
```

- [ ] **Step 8: 运行** `go test ./internal/usage/pricing -run TestBundledCommunity -count=1 && go test ./scripts/litellm-subset -count=1`。预期 PASS。
- [ ] **Step 9: 提交**
  `git add scripts/litellm-subset internal/usage/pricing/community internal/usage/pricing/community_bundled.go internal/usage/pricing/community_bundled_test.go && git commit -m "feat(pricing): 内置 LiteLLM 社区价格表子集与过滤脚本"`

---

### Task 4.5: Refresh（校验、保留好副本、每日一次）与 Current / Status（按 sha256 缓存）

**Files**
- Create: `internal/usage/pricing/community_refresh.go`
- Create: `internal/usage/pricing/community_fetcher_current.go`
- Create: `internal/usage/pricing/community_refresh_test.go`
- Create: `internal/usage/pricing/community_repair_test.go`（合入后审查补上：本地副本损坏、一时读失败时的修复）

（第 2 批的 `community_current.go` 不在本任务里动，Task 4.6 删除它。）

**Interfaces**
- Consumes：Task 4.2–4.4 的产出，以及第 2 批的 `ParseCommunityTable`、`ValidateCommunityReport`、`communityShrinkDivisor`（只在测试里用来造骤减夹具）、`logger.Errorf`
- Produces：
  - `func (fetcher *CommunityFetcher) Refresh(ctx context.Context, force bool) (changed bool, err error)`：失败时错误链里带 `ErrCommunityFetchFailed` 或 `ErrCommunityTableRejected`（锁和磁盘错误两者都不带）
  - `func (fetcher *CommunityFetcher) Current(ctx context.Context) (*CommunityTable, error)`：只在 ctx 结束时返回错误
  - `func (fetcher *CommunityFetcher) Status(ctx context.Context) (CommunityStatus, error)`
  - `type CommunityStatus struct{ Version string "version"; SHA256 string "sha256"; Entries int "entries"; FetchedAt time.Time "fetchedAt"; Bundled bool "bundled" }`
  - 包内 `communityRefreshDue(communityMeta, time.Time) bool`
  - 包内常量 `communityReloadInterval`（下载副本读失败后隔这么久才重读）
- 副本修复的约定（合入后审查补上）：带 If-None-Match 之前、以及「上游内容与元数据 sha256 相同」时，都按内容核对本地副本（`payloadMatches`），不只看文件在不在；副本缺失或损坏就不带 If-None-Match，拿到完整内容后重写副本，`changed` 为 true（此前 `Current` 用的是内置副本，需要补价）。核对一致的 304 与同内容 200 会清掉读失败标记，`Current` 立即重读。读失败标记只在 `communityReloadInterval` 内有效，过期后 `Current` 重读，一时的读失败不会把整个进程钉在内置副本上。

- [ ] **Step 1: 写失败测试** `internal/usage/pricing/community_refresh_test.go`

```go
package pricing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *testClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *testClock) set(now time.Time) {
	clock.mu.Lock()
	clock.now = now
	clock.mu.Unlock()
}

type communityHandler struct {
	mu       sync.Mutex
	respond  http.HandlerFunc
	requests []*http.Request
}

func (handler *communityHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.mu.Lock()
	handler.requests = append(handler.requests, request.Clone(context.Background()))
	respond := handler.respond
	handler.mu.Unlock()
	respond(writer, request)
}

func (handler *communityHandler) set(respond http.HandlerFunc) {
	handler.mu.Lock()
	handler.respond = respond
	handler.mu.Unlock()
}

func (handler *communityHandler) count() int {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return len(handler.requests)
}

func (handler *communityHandler) last() *http.Request {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return handler.requests[len(handler.requests)-1]
}

func serveCommunity(payload []byte, etag string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if etag != "" && request.Header.Get("If-None-Match") == etag {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		if etag != "" {
			writer.Header().Set("ETag", etag)
		}
		_, _ = writer.Write(payload)
	}
}

func serveStatus(status int) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(status) }
}

// fixtureEntryCount 让首次下载不触发「比内置副本少一半」的骤减校验。
func fixtureEntryCount(t *testing.T) int {
	t.Helper()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	return max(MinCommunityEntries, bundled.Len())
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

type refreshRig struct {
	handler *communityHandler
	clock   *testClock
	fetcher *CommunityFetcher
	server  *httptest.Server
}

func newRefreshRig(t *testing.T, respond http.HandlerFunc) refreshRig {
	t.Helper()
	useCommunityHome(t)
	rig := refreshRig{handler: &communityHandler{respond: respond}, clock: &testClock{now: testCommunityNow}}
	rig.server = httptest.NewServer(rig.handler)
	t.Cleanup(rig.server.Close)
	rig.fetcher = newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	return rig
}

func TestRefreshInstallsCommunityTableAndPrefersItOverBundled(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "first")
	rig := newRefreshRig(t, serveCommunity(payload, `"v1"`))
	ctx := context.Background()
	if changed, err := rig.fetcher.Refresh(ctx, false); err != nil || !changed {
		t.Fatalf("first refresh changed=%v err=%v", changed, err)
	}
	table, err := rig.fetcher.Current(ctx)
	if err != nil || table.SHA256 != sha256Hex(payload) {
		t.Fatalf("current = %v, %v; want downloaded copy", table, err)
	}
	status, err := rig.fetcher.Status(ctx)
	if err != nil || status.Bundled || !status.FetchedAt.Equal(testCommunityNow) || status.Entries != table.Len() {
		t.Fatalf("status = %#v, %v", status, err)
	}
	reloaded, err := newTestCommunityFetcher(t, rig.server, rig.clock.Now).Current(ctx)
	if err != nil || reloaded.SHA256 != table.SHA256 {
		t.Fatalf("fresh process current = %v, %v", reloaded, err)
	}
}

func TestRefreshSendsETagAndKeepsCopyOnNotModified(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "etag")
	rig := newRefreshRig(t, serveCommunity(payload, `"v1"`))
	ctx := context.Background()
	if _, err := rig.fetcher.Refresh(ctx, false); err != nil {
		t.Fatal(err)
	}
	later := testCommunityNow.Add(25 * time.Hour)
	rig.clock.set(later)
	changed, err := rig.fetcher.Refresh(ctx, false)
	if err != nil || changed {
		t.Fatalf("304 refresh changed=%v err=%v", changed, err)
	}
	if got := rig.handler.last().Header.Get("If-None-Match"); got != `"v1"` {
		t.Fatalf("If-None-Match = %q", got)
	}
	status, err := rig.fetcher.Status(ctx)
	if err != nil || status.SHA256 != sha256Hex(payload) || !status.FetchedAt.Equal(later) {
		t.Fatalf("status after 304 = %#v, %v", status, err)
	}
}

// 任一校验不过都保留上次的好副本,并按「没拿到 / 拿到但不合格」分类,供「立即更新」报给用户。
func TestRefreshKeepsLastGoodCopyWhenCandidateIsRejected(t *testing.T) {
	good := max(4*MinCommunityEntries, fixtureEntryCount(t))
	cases := []struct {
		name    string
		respond http.HandlerFunc
		kind    error
		wantErr string
	}{
		{"http_error", serveStatus(http.StatusBadGateway), ErrCommunityFetchFailed, "HTTP 502"},
		{"oversize", serveCommunity(bytes.Repeat([]byte(" "), MaxCommunityTableBytes+1), ""), ErrCommunityTableRejected, "exceed"},
		{"invalid_json", serveCommunity([]byte("{"), ""), ErrCommunityTableRejected, "parse community prices"},
		{"not_object", serveCommunity([]byte("[]"), ""), ErrCommunityTableRejected, "parse community prices"},
		{"too_few", serveCommunity(communityFixture(t, MinCommunityEntries-1, "few"), ""), ErrCommunityTableRejected, "usable entries"},
		{"shrink", serveCommunity(communityFixture(t, good/communityShrinkDivisor-1, "shrink"), ""), ErrCommunityTableRejected, "shrank"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			goodPayload := communityFixture(t, good, "good")
			rig := newRefreshRig(t, serveCommunity(goodPayload, ""))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			rig.handler.set(tc.respond)
			_, err := rig.fetcher.Refresh(ctx, true)
			if !errors.Is(err, tc.kind) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("rejected refresh err = %v, want %v containing %q", err, tc.kind, tc.wantErr)
			}
			table, err := rig.fetcher.Current(ctx)
			if err != nil || table.SHA256 != sha256Hex(goodPayload) {
				t.Fatalf("current after rejection = %v, %v", table, err)
			}
			onDisk, _, err := (communityStorage{}).readPayload()
			if err != nil || sha256Hex(onDisk) != sha256Hex(goodPayload) {
				t.Fatalf("good copy on disk was replaced: %v", err)
			}
		})
	}
}

func TestRefreshWaitsADayAfterSuccessAndAnHourAfterFailure(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "due"), ""))
	ctx := context.Background()
	step := func(offset time.Duration, wantRequests int) {
		t.Helper()
		rig.clock.set(testCommunityNow.Add(offset))
		_, _ = rig.fetcher.Refresh(ctx, false)
		if got := rig.handler.count(); got != wantRequests {
			t.Fatalf("at +%s requests = %d, want %d", offset, got, wantRequests)
		}
	}
	step(0, 1)
	step(30*time.Minute, 1)
	step(23*time.Hour, 1)
	rig.handler.set(serveStatus(http.StatusBadGateway))
	step(24*time.Hour, 2)
	step(24*time.Hour+30*time.Minute, 2)
	step(25*time.Hour+time.Minute, 3)
}

func TestCurrentFallsBackToBundledWhenDownloadedCopyIsCorrupt(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "corrupt"), ""))
	ctx := context.Background()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := rig.fetcher.Current(ctx); err != nil || table != bundled {
		t.Fatalf("no download yet: current = %v, %v; want bundled", table, err)
	}
	if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := publishCommunityFile(appdata.UsageCommunityPricePath(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	table, err := fresh.Current(ctx)
	if err != nil || table != bundled {
		t.Fatalf("corrupt copy: current = %v, %v; want bundled", table, err)
	}
	status, err := fresh.Status(ctx)
	if err != nil || !status.Bundled || !status.FetchedAt.IsZero() {
		t.Fatalf("corrupt copy status = %#v, %v", status, err)
	}
}

func TestCurrentParsesEachDownloadedCopyOnce(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "cache"), ""))
	ctx := context.Background()
	if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
		t.Fatal(err)
	}
	first, err := rig.fetcher.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rig.fetcher.Current(ctx)
	if err != nil || first != second {
		t.Fatal("same sha256 must reuse the parsed table")
	}
	rig.handler.set(serveCommunity(communityFixture(t, fixtureEntryCount(t), "cache-next"), ""))
	if changed, err := rig.fetcher.Refresh(ctx, true); err != nil || !changed {
		t.Fatalf("content change refresh changed=%v err=%v", changed, err)
	}
	if third, _ := rig.fetcher.Current(ctx); third == first {
		t.Fatal("changed content still served from the old cache")
	}
}
```

  以及 `internal/usage/pricing/community_repair_test.go`（用到上面的 `newRefreshRig`、`serveCommunity`、`fixtureEntryCount`、`sha256Hex`）：

```go
package pricing

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// repairCases:上游带 ETag(会回 304)与不带 ETag(回同样的内容)两种形态。
var repairCases = []struct {
	name string
	etag string
}{
	{"etag_304", `"v1"`},
	{"no_etag", ""},
}

// 本地副本坏了而上游没变:不能带 If-None-Match 换来 304,要拿完整内容重写副本,Current 回到下载的副本。
func TestRefreshRepairsCorruptCopyWhenUpstreamIsUnchanged(t *testing.T) {
	for _, tc := range repairCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := communityFixture(t, fixtureEntryCount(t), "repair")
			rig := newRefreshRig(t, serveCommunity(payload, tc.etag))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			if err := publishCommunityFile(appdata.UsageCommunityPricePath(), []byte("{}")); err != nil {
				t.Fatal(err)
			}
			fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
			assertCurrentIsBundled(t, fresh)
			changed, err := fresh.Refresh(ctx, true)
			if err != nil || !changed {
				t.Fatalf("repair refresh changed=%v err=%v; want the corrupt copy rewritten", changed, err)
			}
			if got := rig.handler.last().Header.Get("If-None-Match"); got != "" {
				t.Fatalf("corrupt copy still sent If-None-Match %q", got)
			}
			assertCurrentIsDownloaded(t, fresh, payload)
			onDisk, _, err := (communityStorage{}).readPayload()
			if err != nil || sha256Hex(onDisk) != sha256Hex(payload) {
				t.Fatalf("corrupt copy on disk was not rewritten: %v", err)
			}
		})
	}
}

// 一时读失败(副本本身完好):304 或同内容的成功拉取核对过副本后,Current 要重读,不能整个进程停在内置副本。
func TestRefreshClearsReadFailureOnceCopyIsVerified(t *testing.T) {
	for _, tc := range repairCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := communityFixture(t, fixtureEntryCount(t), "transient")
			rig := newRefreshRig(t, serveCommunity(payload, tc.etag))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
			failCurrentOnce(t, fresh, payload)
			changed, err := fresh.Refresh(ctx, true)
			if err != nil || changed {
				t.Fatalf("intact copy refresh changed=%v err=%v; want nothing rewritten", changed, err)
			}
			if got := rig.handler.last().Header.Get("If-None-Match"); got != tc.etag {
				t.Fatalf("intact copy If-None-Match = %q, want %q", got, tc.etag)
			}
			assertCurrentIsDownloaded(t, fresh, payload)
		})
	}
}

// 读失败的标记有期限:期限内不反复读盘、刷日志;过了期限重读,一时的读失败不会把进程钉在内置副本上。
func TestCurrentRereadsFailedCopyAfterReloadInterval(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "reload")
	rig := newRefreshRig(t, serveCommunity(payload, ""))
	if _, err := rig.fetcher.Refresh(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	failCurrentOnce(t, fresh, payload)
	rig.clock.set(testCommunityNow.Add(communityReloadInterval - time.Second))
	assertCurrentIsBundled(t, fresh)
	rig.clock.set(testCommunityNow.Add(communityReloadInterval))
	assertCurrentIsDownloaded(t, fresh, payload)
}

// failCurrentOnce 让 fetcher 读一次坏副本(记下读失败),再把完好的副本放回去,模拟一时的读失败。
func failCurrentOnce(t *testing.T, fetcher *CommunityFetcher, payload []byte) {
	t.Helper()
	path := appdata.UsageCommunityPricePath()
	if err := publishCommunityFile(path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	assertCurrentIsBundled(t, fetcher)
	if err := publishCommunityFile(path, payload); err != nil {
		t.Fatal(err)
	}
	assertCurrentIsBundled(t, fetcher)
}

func assertCurrentIsBundled(t *testing.T, fetcher *CommunityFetcher) {
	t.Helper()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := fetcher.Current(context.Background()); err != nil || table != bundled {
		t.Fatalf("current sha256 = %s, err = %v; want the bundled copy", communityTableSHA(table), err)
	}
}

func assertCurrentIsDownloaded(t *testing.T, fetcher *CommunityFetcher, payload []byte) {
	t.Helper()
	table, err := fetcher.Current(context.Background())
	if err != nil || communityTableSHA(table) != sha256Hex(payload) {
		t.Fatalf("current sha256 = %s, err = %v; want the downloaded copy %s",
			communityTableSHA(table), err, sha256Hex(payload))
	}
}

func communityTableSHA(table *CommunityTable) string {
	if table == nil {
		return "<nil>"
	}
	return table.SHA256
}
```

- [ ] **Step 2: 运行** `go test ./internal/usage/pricing -run 'TestRefresh|TestCurrent' -count=1`
  预期 FAIL：`fetcher.Refresh undefined` / `fetcher.Current undefined` / `undefined: communityReloadInterval`。

- [ ] **Step 3: 实现** `internal/usage/pricing/community_refresh.go`

```go
package pricing

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// communityRefreshInterval:自动拉取每天最多一次。
	communityRefreshInterval = 24 * time.Hour
	// communityRetryInterval:失败后至少隔一小时再试,反复重启也不会连续请求。
	communityRetryInterval = time.Hour
)

// Refresh 拉取一次社区价格表。force=false 时未到期直接跳过;任一校验不过都保留现有副本。
// changed 只在落盘的副本真的被换掉时为 true:内容(sha256)变了,或重写了与元数据不符的本地副本
// (此前 Current 用的是内置副本,需要补价)。
func (fetcher *CommunityFetcher) Refresh(ctx context.Context, force bool) (changed bool, err error) {
	lock, err := fetcher.storage.lock(ctx)
	if err != nil {
		return false, fmt.Errorf("lock community prices: %w", err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	// 元数据坏了就当没有好副本;成功拉取后整份重写。
	meta, metaErr := fetcher.storage.readMeta()
	if metaErr != nil {
		meta = communityMeta{}
	}
	now := fetcher.now().UTC()
	if !force && !communityRefreshDue(meta, now) {
		return false, nil
	}
	meta.LastAttemptAt = now
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return false, err
	}
	response, err := fetcher.download(ctx, fetcher.conditionalETag(meta))
	if err != nil {
		return false, err
	}
	return fetcher.apply(meta, response, now)
}

// conditionalETag 只在本地副本与元数据一致时带 If-None-Match:副本缺失或损坏时,304 会让它一直修不好。
func (fetcher *CommunityFetcher) conditionalETag(meta communityMeta) string {
	if !fetcher.storage.payloadMatches(meta.SHA256) {
		return ""
	}
	return meta.ETag
}

func (fetcher *CommunityFetcher) apply(meta communityMeta, response communityResponse, now time.Time) (bool, error) {
	if response.notModified {
		// 只有带了 If-None-Match 才会收到 304,而 conditionalETag 只在副本核对一致时才带。
		meta.LastSuccessAt = now
		return false, fetcher.keepVerifiedCopy(meta)
	}
	table, report, err := ParseCommunityTable(response.payload)
	if err != nil {
		return false, tableRejected(fmt.Errorf("parse community prices: %w", err))
	}
	if err := ValidateCommunityReport(report, fetcher.baselineEntries(meta)); err != nil {
		return false, tableRejected(err)
	}
	meta.ETag, meta.LastSuccessAt = response.etag, now
	if table.SHA256 == meta.SHA256 && fetcher.storage.payloadMatches(table.SHA256) {
		return false, fetcher.keepVerifiedCopy(meta)
	}
	// 先换内容再换元数据:读方按元数据里的 sha256 核对内容,中途读到的只会是旧的一致状态。
	if err := fetcher.storage.writePayload(response.payload); err != nil {
		return false, err
	}
	meta.SHA256, meta.Entries = table.SHA256, table.Len()
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return false, err
	}
	fetcher.remember(&table)
	return true, nil
}

// keepVerifiedCopy:本地副本已核对与上游一致,只更新元数据,并清掉读失败标记让 Current 重读。
func (fetcher *CommunityFetcher) keepVerifiedCopy(meta communityMeta) error {
	if err := fetcher.storage.writeMeta(meta); err != nil {
		return err
	}
	fetcher.forgetReadFailure()
	return nil
}

// baselineEntries 是骤减校验的基准:有下载的好副本时用它,否则用内置副本。
func (fetcher *CommunityFetcher) baselineEntries(meta communityMeta) int {
	if meta.SHA256 != "" {
		return meta.Entries
	}
	bundled, err := bundledCommunityTable()
	if err != nil {
		return 0
	}
	return bundled.Len()
}

// communityRefreshDue:距上次尝试不足一小时、或距上次成功不足一天时不拉取;时钟回拨按到期处理。
func communityRefreshDue(meta communityMeta, now time.Time) bool {
	if withinWindow(meta.LastAttemptAt, now, communityRetryInterval) {
		return false
	}
	return !withinWindow(meta.LastSuccessAt, now, communityRefreshInterval)
}

func withinWindow(since, now time.Time, window time.Duration) bool {
	if since.IsZero() {
		return false
	}
	elapsed := now.Sub(since)
	return elapsed >= 0 && elapsed < window
}
```

`internal/usage/pricing/community_fetcher_current.go`

```go
package pricing

import (
	"context"
	"fmt"
	"time"

	"cursor/internal/logger"
)

// communityReloadInterval:下载副本读失败后隔这么久才重读,期间用内置副本,不反复读盘、刷日志;
// 一时的读失败(文件句柄耗尽、文件被占用)过后能自己恢复,成功拉取核对过副本也会立即清掉这个标记。
const communityReloadInterval = time.Hour

// CommunityStatus 是生效中的社区价格表;Bundled 为真时 FetchedAt 为零。
type CommunityStatus struct {
	Version   string    `json:"version"`
	SHA256    string    `json:"sha256"`
	Entries   int       `json:"entries"`
	FetchedAt time.Time `json:"fetchedAt"`
	Bundled   bool      `json:"bundled"`
}

// Current 返回生效的社区价格表:下载的好副本优先,没有或读不出时用内置副本。
// 解析结果按元数据里的 sha256 缓存,同一份内容只解析一次。只在 ctx 结束时返回错误。
func (fetcher *CommunityFetcher) Current(ctx context.Context) (*CommunityTable, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	meta, err := fetcher.storage.readMeta()
	if err != nil || meta.SHA256 == "" {
		return fetcher.fallback(), nil
	}
	fetcher.mu.Lock()
	defer fetcher.mu.Unlock()
	if fetcher.cached != nil && fetcher.cached.SHA256 == meta.SHA256 {
		return fetcher.cached, nil
	}
	now := fetcher.now()
	if fetcher.failedSHA == meta.SHA256 && withinWindow(fetcher.failedAt, now, communityReloadInterval) {
		return fetcher.fallback(), nil
	}
	table, err := loadDownloadedCommunity(fetcher.storage, meta.SHA256)
	if err != nil {
		fetcher.failedSHA, fetcher.failedAt = meta.SHA256, now
		logger.Errorf("读取下载的社区价格表失败,改用内置副本: %v", err)
		return fetcher.fallback(), nil
	}
	fetcher.cached = table
	return table, nil
}

// fallback 返回内置副本;内置副本坏了只会是打包错误(TestBundledCommunity 钉着),此时只按精选表计价。
func (fetcher *CommunityFetcher) fallback() *CommunityTable {
	table, err := bundledCommunityTable()
	if err != nil {
		return nil
	}
	return table
}

// Status 报告当前生效的是下载副本还是内置副本。
func (fetcher *CommunityFetcher) Status(ctx context.Context) (CommunityStatus, error) {
	table, err := fetcher.Current(ctx)
	if err != nil || table == nil {
		return CommunityStatus{}, err
	}
	status := CommunityStatus{Version: table.Version, SHA256: table.SHA256, Entries: table.Len(), Bundled: true}
	meta, err := fetcher.storage.readMeta()
	if err == nil && meta.SHA256 != "" && meta.SHA256 == table.SHA256 {
		status.Bundled, status.FetchedAt = false, meta.LastSuccessAt
	}
	return status, nil
}

func (fetcher *CommunityFetcher) remember(table *CommunityTable) {
	fetcher.mu.Lock()
	fetcher.cached, fetcher.failedSHA = table, ""
	fetcher.mu.Unlock()
}

// forgetReadFailure 在拉取核对过本地副本与元数据一致后调用,让 Current 立即重读。
func (fetcher *CommunityFetcher) forgetReadFailure() {
	fetcher.mu.Lock()
	fetcher.failedSHA = ""
	fetcher.mu.Unlock()
}

func loadDownloadedCommunity(storage communityStorage, expected string) (*CommunityTable, error) {
	payload, err := storage.readVerifiedPayload(expected)
	if err != nil {
		return nil, err
	}
	table, report, err := ParseCommunityTable(payload)
	if err != nil {
		return nil, fmt.Errorf("parse community price copy: %w", err)
	}
	if err := ValidateCommunityReport(report, 0); err != nil {
		return nil, fmt.Errorf("community price copy: %w", err)
	}
	return &table, nil
}
```

- [ ] **Step 4: 运行** 同 Step 2 的命令，再跑 `go test ./internal/usage/pricing -count=1`。预期 PASS（包括第 2 批的 `TestValidateCommunityReportEnforcesFloorAndShrink`；最少条数与骤减两条规则本身的变异检验在第 2 批 Task 2.3 做过，本批只检验调用点）。

- [ ] **Step 5: 变异检验（校验调用点与 ETag）**

```bash
MUT=$(mktemp -d)
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/pricing/community_refresh.go" "$MUT/community_refresh.go" > "$MUT/o.json"
# 1. 骤减基准被丢掉
cp internal/usage/pricing/community_refresh.go "$MUT/community_refresh.go"
perl -pi -e 's/ValidateCommunityReport\(report, fetcher\.baselineEntries\(meta\)\)/ValidateCommunityReport(report, 0)/' "$MUT/community_refresh.go"
grep -c 'ValidateCommunityReport(report, 0)' "$MUT/community_refresh.go"
go test -overlay "$MUT/o.json" ./internal/usage/pricing -run 'TestRefreshKeepsLastGoodCopyWhenCandidateIsRejected/shrink' -count=1
# 2. 校验实际上不看候选表
cp internal/usage/pricing/community_refresh.go "$MUT/community_refresh.go"
perl -pi -e 's/ValidateCommunityReport\(report, fetcher\.baselineEntries\(meta\)\)/ValidateCommunityReport(CommunityReport{Usable: report.Usable + MinCommunityEntries}, 0)/' "$MUT/community_refresh.go"
grep -c 'report.Usable + MinCommunityEntries' "$MUT/community_refresh.go"
go test -overlay "$MUT/o.json" ./internal/usage/pricing -run 'TestRefreshKeepsLastGoodCopyWhenCandidateIsRejected/too_few' -count=1
# 3. 不再带 If-None-Match
cp internal/usage/pricing/community_refresh.go "$MUT/community_refresh.go"
perl -pi -e 's/^\treturn meta\.ETag$/\treturn ""/' "$MUT/community_refresh.go"
grep -c 'return meta.ETag' "$MUT/community_refresh.go"
go test -overlay "$MUT/o.json" ./internal/usage/pricing -run 'TestRefreshSendsETagAndKeepsCopyOnNotModified' -count=1
```
  三个 `grep -c` 依次预期 `1`、`1`、`0`（确认替换生效）。三次 `go test` 都预期 FAIL，依次报 `rejected refresh err = <nil>, want ... containing "shrank"`、`rejected refresh err = <nil>, want ... containing "usable entries"`、`If-None-Match = ""`。把输出摘录进提交说明。

  副本修复（合入后审查补上）的变异用 `/tmp/vibeone-mutate.sh`，八条都预期输出「变异被杀死」：

```bash
R='TestRefreshRepairsCorruptCopy|TestRefreshClearsReadFailure|TestCurrentRereadsFailedCopy|TestCommunityStorageRoundTrips'
P=./internal/usage/pricing/
/tmp/vibeone-mutate.sh internal/usage/pricing/community_refresh.go 's/if !fetcher.storage.payloadMatches(meta.SHA256) {/if meta.SHA256 == "" {/' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_refresh.go 's/fetcher.storage.payloadMatches(table.SHA256)/true/' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_refresh.go '/fetcher.forgetReadFailure()/d' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_refresh.go '/if response.notModified {/,/^	}/s/fetcher.keepVerifiedCopy(meta)/fetcher.storage.writeMeta(meta)/' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_refresh.go '/payloadMatches(table.SHA256)/,/^	}/s/fetcher.keepVerifiedCopy(meta)/fetcher.storage.writeMeta(meta)/' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_fetcher_current.go 's/ \&\& withinWindow(fetcher.failedAt, now, communityReloadInterval)//' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_fetcher_current.go 's/if fetcher.failedSHA == meta.SHA256 \&\& withinWindow/if false \&\& withinWindow/' $P "$R"
/tmp/vibeone-mutate.sh internal/usage/pricing/community_storage.go 's/	return err == nil$/	return err == nil || true/' $P "$R"
```
  依次由这些测试杀死：`TestRefreshRepairsCorruptCopyWhenUpstreamIsUnchanged/etag_304`（`repair refresh changed=false`）；同一测试的两个子测试；`TestRefreshClearsReadFailureOnceCopyIsVerified` 的两个子测试（`want the downloaded copy`）；它的 `etag_304`；它的 `no_etag`；`TestCurrentRereadsFailedCopyAfterReloadInterval`（`want the downloaded copy`）；它与 `TestRefreshClearsReadFailureOnceCopyIsVerified`（`want the bundled copy`，期限内不应重读）；`TestCommunityStorageRoundTripsPayloadAndMeta`（`missing payload`）与 `TestRefreshRepairsCorruptCopyWhenUpstreamIsUnchanged`。

- [ ] **Step 6: 提交**
  `git add internal/usage/pricing/community_refresh.go internal/usage/pricing/community_fetcher_current.go internal/usage/pricing/community_refresh_test.go internal/usage/pricing/community_repair_test.go && git commit -m "feat(pricing): 社区价格表每日拉取、校验与好副本保留"`

---

### Task 4.6: Updater 暴露社区价格表（CurrentCommunity / CommunityStatus），删除第 2 批的桩

**Files**
- Modify: `internal/usage/pricing/update.go:25-34`（`UpdateConfig`）、`Updater` 结构体、`newUpdater` 的返回字面量
- Delete: `internal/usage/pricing/community_current.go`（第 2 批 Task 2.6 的桩，本任务的 `community_runtime.go` 取代它）
- Create: `internal/usage/pricing/community_runtime.go`
- Create: `internal/usage/pricing/community_runtime_test.go`
- 保留不动: `internal/usage/pricing/community_current_test.go`（第 2 批；没有拉取器的 Updater 仍返回 `nil, nil`，取消的 ctx 仍返回 `context.Canceled`）

**Interfaces**
- Produces：
  - `UpdateConfig.Community *CommunityFetcher`
  - `func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error)`（取代第 2 批的桩；契约不变：只在 ctx 结束时返回错误）
  - `func (updater *Updater) CommunityStatus(ctx context.Context) (CommunityStatus, error)`

- [ ] **Step 1: 写失败测试** `internal/usage/pricing/community_runtime_test.go`

```go
package pricing

import (
	"context"
	"testing"

	"cursor/internal/appdata"
)

func TestUpdaterExposesConfiguredCommunityFetcher(t *testing.T) {
	useCommunityHome(t)
	ctx := context.Background()
	plain, err := NewUpdater(UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath()})
	if err != nil {
		t.Fatal(err)
	}
	if table, err := plain.CurrentCommunity(ctx); table != nil || err != nil {
		t.Fatalf("no fetcher: table=%v err=%v", table, err)
	}
	if status, err := plain.CommunityStatus(ctx); status != (CommunityStatus{}) || err != nil {
		t.Fatalf("no fetcher: status=%#v err=%v", status, err)
	}
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	updater, err := NewUpdater(UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: fetcher})
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := updater.CurrentCommunity(ctx); err != nil || table != bundled {
		t.Fatalf("current community = %v, %v; want bundled", table, err)
	}
	status, err := updater.CommunityStatus(ctx)
	if err != nil || !status.Bundled || status.Entries != bundled.Len() {
		t.Fatalf("community status = %#v, %v", status, err)
	}
}
```

- [ ] **Step 2: 运行** `go test ./internal/usage/pricing -run TestUpdaterExposesConfiguredCommunityFetcher -count=1`
  预期 FAIL：`unknown field Community in struct literal of type UpdateConfig`。

- [ ] **Step 3: 实现**
  - `update.go` 的 `UpdateConfig` 里，在 `allowTestFilesystem bool` 之前加：
    `Community           *CommunityFetcher // 可选:LiteLLM 社区价格表;为空时只用精选表`
  - `Updater` 结构体在 `storage catalogStorage` 之后加 `community *CommunityFetcher`。
  - `newUpdater` 的返回字面量里，把 `storage: storage,` 改成 `storage: storage, community: config.Community,`。
  - `git rm internal/usage/pricing/community_current.go`。
  - 新建 `internal/usage/pricing/community_runtime.go`：

```go
package pricing

import "context"

// CurrentCommunity 返回生效的社区价格表;没有配置拉取器时返回 nil(只用精选表)。
// 只在 ctx 结束时返回错误;读取失败由拉取器自行回退内置副本并记 app.log。
func (updater *Updater) CurrentCommunity(ctx context.Context) (*CommunityTable, error) {
	if updater.community == nil {
		return nil, ctx.Err()
	}
	return updater.community.Current(ctx)
}

// CommunityStatus 报告社区价格表副本状态,供设置页展示。
func (updater *Updater) CommunityStatus(ctx context.Context) (CommunityStatus, error) {
	if updater.community == nil {
		return CommunityStatus{}, ctx.Err()
	}
	return updater.community.Status(ctx)
}
```

- [ ] **Step 4: 运行** `go test ./internal/usage/pricing ./internal/usage/runtime -count=1 && go build ./internal/app/`。预期 PASS（`*pricing.Updater` 仍满足 `runtime.CatalogRuntime`）。
- [ ] **Step 5: 提交**
  `git add internal/usage/pricing/update.go internal/usage/pricing/community_runtime.go internal/usage/pricing/community_runtime_test.go && git rm --cached -q --ignore-unmatch internal/usage/pricing/community_current.go && git commit -m "feat(pricing): Updater 读取社区价格表与其状态"`

---

### Task 4.7: 设置开关 `communityPriceAutoUpdate`（默认 true，严格白名单）

**Files**
- Modify: `internal/usage/types.go:12-21`（常量块）、`:70-77`（`Settings`）、`:98-138`（`UnmarshalJSON`）、`DefaultSettings`
- Modify: `internal/usage/settings_update.go:10-15`、`:29-73`
- Modify: `internal/usage/service/settings.go`（`rebaseSettings`）
- Create: `internal/usage/settings_community_test.go`
- Create: `internal/usage/service/settings_community_test.go`

**Interfaces**
- Produces：
  - `const DefaultCommunityPriceAutoUpdate = true`
  - `Settings.CommunityPriceAutoUpdate bool` → `json:"communityPriceAutoUpdate"`
  - `SettingsUpdate.CommunityPriceAutoUpdate *bool` → `json:"communityPriceAutoUpdate,omitempty"`（省略 = 保持原值，`null` 拒绝）

- [ ] **Step 1: 写失败测试** `internal/usage/settings_community_test.go`

```go
package usage

import (
	"encoding/json"
	"testing"
)

func TestSettingsCommunityAutoUpdateDefaultsToTrue(t *testing.T) {
	if !DefaultSettings().CommunityPriceAutoUpdate {
		t.Fatal("default settings must auto-update community prices")
	}
	var legacy Settings
	if err := json.Unmarshal([]byte(`{"otelEnabled":true}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if !legacy.CommunityPriceAutoUpdate {
		t.Fatal("旧版设置没有这个字段时必须按默认打开")
	}
	var off Settings
	if err := json.Unmarshal([]byte(`{"communityPriceAutoUpdate":false}`), &off); err != nil || off.CommunityPriceAutoUpdate {
		t.Fatalf("explicit false = %v, %v", off.CommunityPriceAutoUpdate, err)
	}
	if err := json.Unmarshal([]byte(`{"communityPriceAutoUpdate":null}`), &off); err == nil {
		t.Fatal("null communityPriceAutoUpdate accepted")
	}
}

func TestSettingsUpdateCommunityAutoUpdateIsOptional(t *testing.T) {
	base := `"sources":{"claudeCode":{"enabled":true},"codex":{"enabled":true}},"scanIntervalMinutes":30,"backfillDays":90`
	var omitted SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`}`), &omitted); err != nil || omitted.CommunityPriceAutoUpdate != nil {
		t.Fatalf("omitted = %v, %v", omitted.CommunityPriceAutoUpdate, err)
	}
	var off SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`,"communityPriceAutoUpdate":false}`), &off); err != nil ||
		off.CommunityPriceAutoUpdate == nil || *off.CommunityPriceAutoUpdate {
		t.Fatalf("explicit false = %v, %v", off.CommunityPriceAutoUpdate, err)
	}
	var null SettingsUpdate
	if err := json.Unmarshal([]byte(`{`+base+`,"communityPriceAutoUpdate":null}`), &null); err == nil {
		t.Fatal("null communityPriceAutoUpdate accepted in update")
	}
}
```

`internal/usage/service/settings_community_test.go`

```go
package service

import (
	"context"
	"testing"

	"cursor/internal/usage"
)

func TestUpdateSettingsAppliesCommunityAutoUpdateOnlyWhenPresent(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	off := false
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 30,
		BackfillDays: 90, CommunityPriceAutoUpdate: &off}
	settings, err := service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("explicit off = %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
	update.CommunityPriceAutoUpdate = nil
	settings, err = service.UpdateSettings(context.Background(), update)
	if err != nil || settings.CommunityPriceAutoUpdate {
		t.Fatalf("omitted field must keep the saved value: %v, %v", settings.CommunityPriceAutoUpdate, err)
	}
}
```

- [ ] **Step 2: 运行** `go test ./internal/usage ./internal/usage/service -run 'CommunityAutoUpdate' -count=1`
  预期 FAIL：`settings.CommunityPriceAutoUpdate undefined`。

- [ ] **Step 3: 实现**
  - `types.go` 常量块在 `RelayCaptureEnabled = true` 之后加（gofmt 会重新对齐）：

```go
	// DefaultCommunityPriceAutoUpdate:LiteLLM 社区价格表默认每天自动拉取一次。
	DefaultCommunityPriceAutoUpdate = true
```
  - `Settings` 在 `BackfillDays` 后加 `CommunityPriceAutoUpdate bool \`json:"communityPriceAutoUpdate"\``。
  - `Settings.UnmarshalJSON` 两处字段名单（`strictJSONObject` 与 `rejectNullJSONFields`）都在 `"pricing"` 后追加 `"communityPriceAutoUpdate"`。
  - 把 `var decoded plain` 换成：

```go
	// 旧版设置没有这个字段:先填默认值,Decode 只覆盖出现的字段。
	decoded := plain{CommunityPriceAutoUpdate: DefaultCommunityPriceAutoUpdate}
```
  - `DefaultSettings()` 在 `BackfillDays:        DefaultBackfillDays,` 那一行之后加一行 `CommunityPriceAutoUpdate: DefaultCommunityPriceAutoUpdate,`（现有字面量经 gofmt 对齐，冒号后是 8 个空格，按单空格的写法搜不到；加完跑 `gofmt -w` 重新对齐）。
  - `settings_update.go` 的 `SettingsUpdate` 在 `ModelAliases` 后加字段 `CommunityPriceAutoUpdate *bool \`json:"communityPriceAutoUpdate,omitempty"\``。
  - `SettingsUpdate.UnmarshalJSON` 的 `strictJSONObject` 名单改成 `"sources", "scanIntervalMinutes", "backfillDays", "modelAliases", "communityPriceAutoUpdate"`，并在 `if aliases, ok := fields["modelAliases"]; ok {` 之前加：

```go
	if err := rejectNullJSONFields(fields, "communityPriceAutoUpdate"); err != nil {
		return err
	}
```
  - `wire` 结构加 `CommunityPriceAutoUpdate *bool \`json:"communityPriceAutoUpdate"\``。`result := SettingsUpdate{...}` 那一行改成：
    `result := SettingsUpdate{Sources: *wire.Sources, ScanIntervalMinutes: *wire.ScanIntervalMinutes, BackfillDays: *wire.BackfillDays, ModelAliases: wire.ModelAliases, CommunityPriceAutoUpdate: wire.CommunityPriceAutoUpdate}`
  - `service/settings.go` 的 `rebaseSettings` 在 `if update.ModelAliases != nil {...}` 之后加：

```go
	if update.CommunityPriceAutoUpdate != nil {
		settings.CommunityPriceAutoUpdate = *update.CommunityPriceAutoUpdate
	}
```

- [ ] **Step 4: 运行** `go test ./internal/usage/... ./internal/app ./internal/bridge -count=1`。预期 PASS。
  无需改既有测试：2026-10-09 用 `for f in $(grep -rl 'Settings' --include='*_test.go' internal/usage internal/app internal/bridge); do grep -Hn 'DeepEqual' $f; done` 核对过，命中的 14 处 `DeepEqual` 没有一处比较 `usage.Settings`（都是路径、来源、方法名列表）；Go 侧也没有按字段数反射 `Settings` 的测试。若这一步出现与 `Settings` 相等性有关的红测，说明有新测试在本批之后合入，在其期望字面量里补 `CommunityPriceAutoUpdate: true`（解码默认值）。
- [ ] **Step 5: 提交**
  `git add internal/usage/types.go internal/usage/settings_update.go internal/usage/settings_community_test.go internal/usage/service/settings.go internal/usage/service/settings_community_test.go && git commit -m "feat(usage): 新增社区价格自动更新开关并默认打开"`

---

### Task 4.8: 价格设置视图新增社区价表状态、未定价原因与次数、社区价模型、价格不一致

**Files**
- Modify: `internal/usage/pricing.go`（`UnknownModel` 加 `Count`/`Reason`；`PricingSettingsView` 加三个字段；新类型与 clone 辅助函数）
- Modify: `internal/usage/types.go`（`NormalizeSettings` 把 `FetchedAt` 转成 UTC）
- Modify: `internal/usage/json_values.go:94-146`（白名单）
- Create: `internal/usage/json_community.go`
- Create: `internal/usage/pricing_community_contract_test.go`
- Modify: `internal/usage/pricing/alias.go`：`UnknownModel`（加 `Reason`；`Count` 已存在，不重复加）、`PricingSettingsView`、`SettingsProjectionInput`、第 2 批之后的 `BuildPricingSettingsViewFromSources` 与 `unresolvedModels(sources Sources, input SettingsProjectionInput)`（按函数名定位，不按行号）
- Create: `internal/usage/pricing/settings_community.go`
- Create: `internal/usage/pricing/adapter_community.go`
- Modify: `internal/usage/pricing/adapter.go:10-20`（`ToUsagePricingSettingsView`）、`:66-72`（`rootUnknownModels`）
- Create: `internal/usage/pricing/settings_community_test.go`

**Interfaces**
- Consumes：`Catalog.KnowsModel`（第 1 批）、`Sources`、`ResolveWithSources`、`BuildPricingSettingsViewFromSources`（第 2 批）、`(*CommunityTable).Lookup`，以及包内的 `currentModelOptions`、`ratePointers`、`parseNanoRate`、`cloneRates`、`normalizedRegion`、`normalizedTier`、`rootRates`
- Produces：
  - `usage` 包：
    - `UnknownModel` 加 `Count int64 \`json:"count"\``（不加 omitempty，Wails 绑定据此给出默认 0）和 `Reason string \`json:"reason,omitempty"\``
    - `type CommunityTableStatus{SHA256 string "sha256"; FetchedAt *time.Time "fetchedAt,omitempty"; Entries int "entries"; AutoUpdate bool "autoUpdate"}`：`fetchedAt` 缺省 = 正在用内置副本
    - `type CommunityModelUsage{Provider "provider"; Model "model"; Count int64 "count"}`
    - `type PriceMismatch{Provider, Model string; CatalogRates, CommunityRates PriceRates}`（JSON `provider/model/catalogRates/communityRates`）
    - `PricingSettingsView` 加 `CommunityTable "communityTable"`、`CommunityModels "communityModels"`、`PriceMismatches "priceMismatches"`
    - `func ClonePriceRates(PriceRates) PriceRates`、`func CloneCommunityPricing(*PricingSettingsView)`
    - `type CommunityPriceUpdateResult{CheckedAt time.Time "checkedAt"; Updated bool "updated"; Version string "version,omitempty"; Entries int "entries"}`
  - `pricing` 包：
    - `const UnknownReasonNoPublicPrice = "no_public_price"`、`const UnknownReasonOther = "other"`（界面分别显示「无公开 API 价格」「其他」，第 5 批）
    - `type CommunityModelUsage`、`type PriceMismatch`
    - `UnknownModel.Reason`
    - `SettingsProjectionInput` 加 `CommunityStatus CommunityStatus`、`CommunityModels []CommunityModelUsage`（**不加** `Community *CommunityTable`：社区表只经 `Sources.Community` 传入）
    - `PricingSettingsView` 加 `Community CommunityStatus`、`CommunityModels []CommunityModelUsage`、`PriceMismatches []PriceMismatch`

- [ ] **Step 1: 写失败测试（usage 包）** `internal/usage/pricing_community_contract_test.go`

```go
package usage

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSettingsPricingAcceptsCommunityFields(t *testing.T) {
	fixture := `{"pricing":{
		"communityTable":{"sha256":"ab","fetchedAt":"2026-10-09T16:00:00+08:00","entries":321,"autoUpdate":true},
		"communityModels":[{"provider":"openai","model":"gpt-6-sol","count":4}],
		"priceMismatches":[{"provider":"openai","model":"gpt-5.6-sol","catalogRates":{"input":"5"},"communityRates":{"input":"4"}}],
		"unknownModels":[{"provider":"openai","model":"codex-auto-review","count":7,"reason":"no_public_price"}]}}`
	var settings Settings
	if err := json.Unmarshal([]byte(fixture), &settings); err != nil {
		t.Fatal(err)
	}
	table := settings.Pricing.CommunityTable
	if table.FetchedAt == nil || table.FetchedAt.Location() != time.UTC || table.Entries != 321 || !table.AutoUpdate {
		t.Fatalf("community table = %#v", table)
	}
	if unknown := settings.Pricing.UnknownModels[0]; unknown.Count != 7 || unknown.Reason != "no_public_price" {
		t.Fatalf("unknown model = %#v", unknown)
	}
	if rates := settings.Pricing.PriceMismatches[0].CommunityRates; rates.Input == nil || *rates.Input != "4" {
		t.Fatalf("mismatch rates = %#v", rates)
	}
}

// count 不加 omitempty:为 0 时也写出,前端绑定才有确定的默认值。
func TestUnknownModelAlwaysEncodesCount(t *testing.T) {
	encoded, err := json.Marshal(UnknownModel{Model: "m"})
	if err != nil || string(encoded) != `{"model":"m","count":0}` {
		t.Fatalf("unknown model JSON = %s, %v", encoded, err)
	}
}

func TestSettingsPricingRejectsUnknownCommunityFields(t *testing.T) {
	for _, fixture := range []string{
		`{"pricing":{"communityTable":{"etag":"x"}}}`,
		`{"pricing":{"communityModels":[{"model":"m","cost":1}]}}`,
		`{"pricing":{"priceMismatches":[{"model":"m","catalogRates":{"fast":"1"}}]}}`,
		`{"pricing":{"unknownModels":[{"model":"m","why":"x"}]}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(fixture), &settings); err == nil {
			t.Fatalf("unknown community field accepted: %s", fixture)
		}
	}
}

func TestCloneCommunityPricingDetaches(t *testing.T) {
	fetched, input := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC), "4"
	view := PricingSettingsView{CommunityTable: CommunityTableStatus{FetchedAt: &fetched},
		CommunityModels: []CommunityModelUsage{{Model: "gpt-6-sol", Count: 1}},
		PriceMismatches: []PriceMismatch{{Model: "gpt-5.6-sol", CommunityRates: PriceRates{Input: &input}}}}
	clone := view
	CloneCommunityPricing(&clone)
	*clone.CommunityTable.FetchedAt = fetched.Add(time.Hour)
	clone.CommunityModels[0].Count = 9
	*clone.PriceMismatches[0].CommunityRates.Input = "9"
	if !view.CommunityTable.FetchedAt.Equal(fetched) || view.CommunityModels[0].Count != 1 || input != "4" {
		t.Fatal("CloneCommunityPricing left shared state")
	}
}
```

- [ ] **Step 2: 写失败测试（pricing 包）** `internal/usage/pricing/settings_community_test.go`

  社区表夹具复用 Task 4.3 的 `communityFixtureWith`（同为 `package pricing`）。凡带社区表的用例都走 `BuildPricingSettingsViewFromSources(Sources{Catalog: ..., Community: ...}, input)`，与生产的 `Pricing.Project` 同一条路径。

```go
package pricing

import (
	"testing"
	"time"
)

var projectionAt = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

func mustCommunityTable(t *testing.T, payload []byte) *CommunityTable {
	t.Helper()
	table, _, err := ParseCommunityTable(payload)
	if err != nil {
		t.Fatal(err)
	}
	return &table
}

// openAIEntry 以内置精选表里的一条 openai 条目为模子,改成默认路由上的指定模型与价格。
func openAIEntry(t *testing.T, model, input, output string) Entry {
	t.Helper()
	for _, entry := range mustEmbeddedCatalog(t).Entries {
		if entry.Provider == "openai" {
			copy := cloneEntry(entry)
			copy.CanonicalModel, copy.Aliases = model, nil
			copy.Region, copy.Tier = "", ""
			copy.EffectiveFrom, copy.EffectiveTo = projectionAt.Add(-48*time.Hour), nil
			copy.Rates = Rates{Input: &input, Output: &output}
			copy.LongContext = nil
			return copy
		}
	}
	t.Fatal("embedded catalog has no openai entry")
	return Entry{}
}

func TestSettingsViewClassifiesUnknownModelsAndKeepsCounts(t *testing.T) {
	retired := openAIEntry(t, "gpt-fixture-retired", "1", "2")
	ended := projectionAt.Add(-24 * time.Hour)
	retired.EffectiveTo = &ended
	catalog := Catalog{Version: mustEmbeddedCatalog(t).Version, Entries: []Entry{retired}}
	view, err := BuildPricingSettingsViewFromSources(Sources{Catalog: catalog}, SettingsProjectionInput{At: projectionAt,
		UnknownModels: []UnknownModel{
			{Provider: "openai", BillingSurface: retired.BillingSurface, Model: retired.CanonicalModel, Count: 3},
			{Provider: "openai", BillingSurface: retired.BillingSurface, Model: "codex-auto-review", Count: 7},
		}})
	if err != nil {
		t.Fatal(err)
	}
	byModel := map[string]UnknownModel{}
	for _, model := range view.UnknownQueue {
		byModel[model.Model] = model
	}
	if got := byModel[retired.CanonicalModel]; got.Reason != UnknownReasonOther || got.Count != 3 {
		t.Fatalf("retired model = %#v", got)
	}
	if got := byModel["codex-auto-review"]; got.Reason != UnknownReasonNoPublicPrice || got.Count != 7 {
		t.Fatalf("unpublished model = %#v", got)
	}
}

func TestSettingsViewListsCuratedCommunityMismatchesOncePerModel(t *testing.T) {
	stale := openAIEntry(t, "gpt-fixture-stale", "5", "30")
	priority := cloneEntry(stale)
	priority.Tier = "priority"
	same := openAIEntry(t, "gpt-fixture-same", "1", "2.000")
	catalog := Catalog{Version: "2026-10-09", Entries: []Entry{stale, priority, same}}
	community := mustCommunityTable(t, communityFixtureWith(t, MinCommunityEntries, "pad", map[string]any{
		stale.CanonicalModel: map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05},
		same.CanonicalModel: map[string]any{"litellm_provider": "openai", "mode": "chat",
			"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06},
	}))
	view, err := BuildPricingSettingsViewFromSources(Sources{Catalog: catalog, Community: community},
		SettingsProjectionInput{At: projectionAt})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PriceMismatches) != 1 || view.PriceMismatches[0].Model != stale.CanonicalModel {
		t.Fatalf("mismatches = %#v", view.PriceMismatches)
	}
	got := view.PriceMismatches[0]
	communityInput, err := parseNanoRate(*got.CommunityRates.Input)
	if err != nil || *got.CatalogRates.Input != "5" || communityInput != 4_000 {
		t.Fatalf("mismatch rates = %#v / %#v", got.CatalogRates, got.CommunityRates)
	}
	catalogOnly, err := BuildPricingSettingsView(catalog, SettingsProjectionInput{At: projectionAt})
	if err != nil || catalogOnly.PriceMismatches == nil || len(catalogOnly.PriceMismatches) != 0 {
		t.Fatalf("catalog-only mismatches = %#v, %v", catalogOnly.PriceMismatches, err)
	}
}

func TestSettingsViewCarriesCommunityStatusAndModels(t *testing.T) {
	status := CommunityStatus{Version: "litellm:0123456789ab", SHA256: "ab", Entries: 321, FetchedAt: projectionAt}
	models := []CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	view, err := BuildPricingSettingsView(mustEmbeddedCatalog(t), SettingsProjectionInput{At: projectionAt,
		CommunityStatus: status, CommunityModels: models})
	if err != nil {
		t.Fatal(err)
	}
	models[0].Count = 99
	if view.Community != status || len(view.CommunityModels) != 1 || view.CommunityModels[0].Count != 4 {
		t.Fatalf("view community = %#v / %#v", view.Community, view.CommunityModels)
	}
	root := ToUsagePricingSettingsView(view)
	if root.CommunityTable.FetchedAt == nil || root.CommunityTable.Entries != 321 || root.CommunityModels[0].Count != 4 {
		t.Fatalf("root view = %#v", root.CommunityTable)
	}
	bundledView := ToUsagePricingSettingsView(PricingSettingsView{Community: CommunityStatus{Bundled: true}})
	if bundledView.CommunityTable.FetchedAt != nil {
		t.Fatal("bundled copy must not report a fetch time")
	}
}
```

- [ ] **Step 3: 运行** `go test ./internal/usage ./internal/usage/pricing -run 'Community|Mismatch|ClassifiesUnknown|UnknownModelAlways' -count=1`
  预期 FAIL：`unknown field CommunityTable` / `undefined: UnknownReasonOther`。

- [ ] **Step 4: 实现（usage 包）**
  - `internal/usage/pricing.go` 里，`UnknownModel` 改成：

```go
// UnknownModel identifies an observed model without an official price mapping.
type UnknownModel struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
	Reason   string `json:"reason,omitempty"` // no_public_price | other
}
```
  - `PricingSettingsView` 在 `UnknownModels` 之后加：

```go
	CommunityTable  CommunityTableStatus  `json:"communityTable"`
	CommunityModels []CommunityModelUsage `json:"communityModels"`
	PriceMismatches []PriceMismatch       `json:"priceMismatches"`
```
  - 在文件末尾（`ValidateModelAliases` 之前）加：

```go
// CommunityTableStatus 是设置页展示的 LiteLLM 社区价格表状态。
type CommunityTableStatus struct {
	SHA256     string     `json:"sha256"`
	FetchedAt  *time.Time `json:"fetchedAt,omitempty"` // UTC;只用内置副本时缺省
	Entries    int        `json:"entries"`
	AutoUpdate bool       `json:"autoUpdate"`
}

// CommunityModelUsage 是按社区价估算过的模型及其调用次数。
type CommunityModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
}

// PriceMismatch 是精选价与社区价不一致的模型;只提示精选表可能过时,不影响计价。
type PriceMismatch struct {
	Provider       string     `json:"provider"`
	Model          string     `json:"model"`
	CatalogRates   PriceRates `json:"catalogRates"`
	CommunityRates PriceRates `json:"communityRates"`
}

// CommunityPriceUpdateResult 报告一次手动「立即更新」。CheckedAt 为 UTC。
type CommunityPriceUpdateResult struct {
	CheckedAt time.Time `json:"checkedAt"`
	Updated   bool      `json:"updated"`
	Version   string    `json:"version,omitempty"`
	Entries   int       `json:"entries"`
}

// ClonePriceRates 深拷贝一组展示费率。
func ClonePriceRates(rates PriceRates) PriceRates {
	clone := func(value *string) *string {
		if value == nil {
			return nil
		}
		copy := *value
		return &copy
	}
	return PriceRates{Input: clone(rates.Input), CacheRead: clone(rates.CacheRead), CacheWrite: clone(rates.CacheWrite),
		CacheWrite5m: clone(rates.CacheWrite5m), CacheWrite1h: clone(rates.CacheWrite1h),
		Output: clone(rates.Output), Tool: clone(rates.Tool)}
}

// CloneCommunityPricing 深拷贝价格视图里与社区价相关的字段,供各层 clone 设置时复用;切片恒非 nil。
func CloneCommunityPricing(view *PricingSettingsView) {
	if at := view.CommunityTable.FetchedAt; at != nil {
		fetched := *at
		view.CommunityTable.FetchedAt = &fetched
	}
	view.CommunityModels = append(make([]CommunityModelUsage, 0, len(view.CommunityModels)), view.CommunityModels...)
	mismatches := make([]PriceMismatch, 0, len(view.PriceMismatches))
	for _, mismatch := range view.PriceMismatches {
		mismatch.CatalogRates = ClonePriceRates(mismatch.CatalogRates)
		mismatch.CommunityRates = ClonePriceRates(mismatch.CommunityRates)
		mismatches = append(mismatches, mismatch)
	}
	view.PriceMismatches = mismatches
}
```
  - `types.go` 的 `NormalizeSettings` 在 for 循环之后、`return ValidateSettings(*settings)` 之前加：

```go
	if at := settings.Pricing.CommunityTable.FetchedAt; at != nil {
		utc := at.UTC()
		settings.Pricing.CommunityTable.FetchedAt = &utc
	}
```
  - `json_values.go` 的 `validatePricingJSON` 白名单改成 `"catalogVersion", "effectiveAt", "officialModels", "currentPrices", "modelAliases", "unknownModels", "communityTable", "communityModels", "priceMismatches"`。最后一句 `return validatePricingArray(fields["unknownModels"], validateUnknownModelJSON)` 改成：

```go
	if err := validatePricingArray(fields["unknownModels"], validateUnknownModelJSON); err != nil {
		return err
	}
	return validateCommunityPricingJSON(fields)
```
  - `validatePriceEntryJSON` 里的 `strictJSONObject(rates, "input", "cacheRead", "cacheWrite", "cacheWrite5m", "cacheWrite1h", "output", "tool")` 改成 `strictJSONObject(rates, priceRateJSONFields...)`。
  - `validateUnknownModelJSON` 改成 `strictJSONObject(data, "provider", "model", "count", "reason")`。
  - 新建 `internal/usage/json_community.go`：

```go
package usage

import "encoding/json"

var priceRateJSONFields = []string{"input", "cacheRead", "cacheWrite", "cacheWrite5m", "cacheWrite1h", "output", "tool"}

func validateCommunityPricingJSON(fields map[string]json.RawMessage) error {
	if table, ok := fields["communityTable"]; ok {
		if _, err := strictJSONObject(table, "sha256", "fetchedAt", "entries", "autoUpdate"); err != nil {
			return err
		}
	}
	if err := validatePricingArray(fields["communityModels"], validateCommunityModelJSON); err != nil {
		return err
	}
	return validatePricingArray(fields["priceMismatches"], validatePriceMismatchJSON)
}

func validateCommunityModelJSON(data json.RawMessage) error {
	_, err := strictJSONObject(data, "provider", "model", "count")
	return err
}

func validatePriceMismatchJSON(data json.RawMessage) error {
	fields, err := strictJSONObject(data, "provider", "model", "catalogRates", "communityRates")
	if err != nil {
		return err
	}
	for _, name := range []string{"catalogRates", "communityRates"} {
		if rates, ok := fields[name]; ok {
			if _, err := strictJSONObject(rates, priceRateJSONFields...); err != nil {
				return err
			}
		}
	}
	return nil
}
```

- [ ] **Step 5: 实现（pricing 包）**
  - `alias.go` 的 `UnknownModel` 在已有的 `Count int64 \`json:"count"\`` 之后加 `Reason string \`json:"reason,omitempty"\``。
  - `PricingSettingsView` 在 `UnknownQueue` 后加：

```go
	Community       CommunityStatus       `json:"community"`
	CommunityModels []CommunityModelUsage `json:"communityModels"`
	PriceMismatches []PriceMismatch       `json:"priceMismatches"`
```
  - `SettingsProjectionInput` 在 `UnknownModels` 后加：

```go
	CommunityStatus CommunityStatus       // 设置页展示用;社区表本身经 Sources.Community 传入
	CommunityModels []CommunityModelUsage // 按社区价估算过的模型与次数(store 统计)
```
  - `BuildPricingSettingsViewFromSources`（第 2 批写的函数，按函数名定位：`IsZero` 检查之后是 `catalog := sources.Catalog`，紧接着 `input.Aliases = withoutSupersededAliases(catalog, input.At, input.Aliases)`）：返回的 `PricingSettingsView{...}` 字面量在 `UnknownQueue: unresolvedModels(sources, input),` 之后加三行：

```go
		Community:       input.CommunityStatus,
		CommunityModels: append([]CommunityModelUsage{}, input.CommunityModels...),
		PriceMismatches: priceMismatches(sources.Catalog, sources.Community, input.At),
```
  - `unresolvedModels(sources Sources, input SettingsProjectionInput)`（第 2 批的版本，按函数名定位）：把循环里的

```go
		if !found {
			unknown = append(unknown, model)
		}
```
    改成

```go
		if !found {
			model.Reason = unknownModelReason(sources.Catalog, model)
			unknown = append(unknown, model)
		}
```
  - 新建 `internal/usage/pricing/settings_community.go`：

```go
package pricing

import "time"

const (
	// UnknownReasonNoPublicPrice:精选表与社区表都不认识这个模型名。
	UnknownReasonNoPublicPrice = "no_public_price"
	// UnknownReasonOther:精选表认识这个模型,但当前没有适用的价格(价格已下线等)。
	UnknownReasonOther = "other"
)

// CommunityModelUsage 是按社区价估算过的模型及其调用次数。
type CommunityModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Count    int64  `json:"count"`
}

// PriceMismatch 是精选价与社区价不一致的模型,只用于提示精选表可能过时,不影响计价。
type PriceMismatch struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	CatalogRates   Rates  `json:"catalogRates"`
	CommunityRates Rates  `json:"communityRates"`
}

// unknownModelReason 只在两路都不认识时报「无公开 API 价格」;社区表只在精选表不认识时才会被查,
// 所以进到未定价队列、又被精选表认识的模型,原因一律是「其他」。
func unknownModelReason(catalog Catalog, model UnknownModel) string {
	if catalog.KnowsModel(model.Provider, model.Model) {
		return UnknownReasonOther
	}
	return UnknownReasonNoPublicPrice
}

// priceMismatches 只比较精选表当前生效、且社区表在同一路由有条目的模型;每个模型只报一次。
func priceMismatches(catalog Catalog, community *CommunityTable, at time.Time) []PriceMismatch {
	result := make([]PriceMismatch, 0)
	if community == nil {
		return result
	}
	seen := make(map[string]struct{})
	for _, option := range currentModelOptions(catalog, at) {
		entry, found := community.Lookup(option.Provider, option.CanonicalModel)
		if !found || !sameCommunityRoute(entry, option) {
			continue
		}
		key := option.Provider + "\x00" + option.CanonicalModel
		if _, done := seen[key]; done {
			continue
		}
		seen[key] = struct{}{}
		if !sameTokenRates(option.Rates, entry.Rates) {
			result = append(result, PriceMismatch{Provider: option.Provider, Model: option.CanonicalModel,
				CatalogRates: cloneRates(option.Rates), CommunityRates: cloneRates(entry.Rates)})
		}
	}
	return result
}

func sameCommunityRoute(entry Entry, option OfficialModelOption) bool {
	return entry.BillingSurface == option.BillingSurface &&
		normalizedRegion(entry.Region) == option.Region && normalizedTier(entry.Tier) == option.Tier
}

// sameTokenRates 只比两边都有的 token 费率;按 nano-USD 精度比较,"5" 与 "5.000" 相等。
func sameTokenRates(curated, community Rates) bool {
	left, right := ratePointers(curated), ratePointers(community)
	for index := range left {
		if left[index] == nil || right[index] == nil {
			continue
		}
		leftNano, leftErr := parseNanoRate(*left[index])
		rightNano, rightErr := parseNanoRate(*right[index])
		if leftErr != nil || rightErr != nil || leftNano != rightNano {
			return false
		}
	}
	return true
}
```
  - `adapter.go` 的 `ToUsagePricingSettingsView` 字面量在 `UnknownModels:  rootUnknownModels(view.UnknownQueue),` 后加：

```go
		CommunityTable:  rootCommunityTable(view.Community),
		CommunityModels: rootCommunityModels(view.CommunityModels),
		PriceMismatches: rootPriceMismatches(view.PriceMismatches),
```
  - `rootUnknownModels` 的 append 改成 `usagecontract.UnknownModel{Provider: model.Provider, Model: model.Model, Count: model.Count, Reason: model.Reason}`。
  - 新建 `internal/usage/pricing/adapter_community.go`：

```go
package pricing

import usagecontract "cursor/internal/usage"

// rootCommunityTable:正在用内置副本时不写 fetchedAt(前端据此显示「内置副本」)。
func rootCommunityTable(status CommunityStatus) usagecontract.CommunityTableStatus {
	table := usagecontract.CommunityTableStatus{SHA256: status.SHA256, Entries: status.Entries}
	if !status.Bundled && !status.FetchedAt.IsZero() {
		fetched := status.FetchedAt.UTC()
		table.FetchedAt = &fetched
	}
	return table
}

func rootCommunityModels(models []CommunityModelUsage) []usagecontract.CommunityModelUsage {
	result := make([]usagecontract.CommunityModelUsage, 0, len(models))
	for _, model := range models {
		result = append(result, usagecontract.CommunityModelUsage{Provider: model.Provider, Model: model.Model, Count: model.Count})
	}
	return result
}

func rootPriceMismatches(mismatches []PriceMismatch) []usagecontract.PriceMismatch {
	result := make([]usagecontract.PriceMismatch, 0, len(mismatches))
	for _, mismatch := range mismatches {
		result = append(result, usagecontract.PriceMismatch{Provider: mismatch.Provider, Model: mismatch.Model,
			CatalogRates: rootRates(mismatch.CatalogRates), CommunityRates: rootRates(mismatch.CommunityRates)})
	}
	return result
}
```

- [ ] **Step 6: 运行** `go test ./internal/usage/... -count=1`。预期 PASS（包括第 1 批的 `TestAliasKeysNamingOfficialIdentifiersAreDropped` 与第 2 批的 `TestSettingsUnknownQueueExcludesCommunityPricedModels`）。

- [ ] **Step 7: 变异检验**

```bash
MUT=$(mktemp -d) && cp internal/usage/pricing/settings_community.go "$MUT/settings_community.go"
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/usage/pricing/settings_community.go" "$MUT/settings_community.go" > "$MUT/o.json"
# 1. 原因判定恒为「其他」
perl -pi -e 's/if catalog\.KnowsModel\(model\.Provider, model\.Model\) \{/if true {/' "$MUT/settings_community.go"
grep -c 'if true {' "$MUT/settings_community.go"
go test -overlay "$MUT/o.json" ./internal/usage/pricing -run TestSettingsViewClassifiesUnknownModelsAndKeepsCounts -count=1
# 2. 费率不同也当相同
cp internal/usage/pricing/settings_community.go "$MUT/settings_community.go"
perl -0pi -e 's/leftNano != rightNano \{\n\t\t\treturn false/leftNano != rightNano {\n\t\t\tcontinue/' "$MUT/settings_community.go"
grep -c 'continue' "$MUT/settings_community.go"
go test -overlay "$MUT/o.json" ./internal/usage/pricing -run TestSettingsViewListsCuratedCommunityMismatchesOncePerModel -count=1
```
  `grep -c` 依次预期 `1`、`4`（第二次多出的一个 `continue` 就是替换进去的那个）。两次 `go test` 都预期 FAIL，依次报 `unpublished model = {... Reason:other ...}`、`mismatches = []`。

- [ ] **Step 8: 提交**
  `git add internal/usage/pricing.go internal/usage/types.go internal/usage/json_values.go internal/usage/json_community.go internal/usage/pricing_community_contract_test.go internal/usage/pricing && git commit -m "feat(usage): 价格设置视图展示社区价表状态、未定价原因与价格不一致"`

---

### Task 4.9: 投影接线（store 统计社区价模型、runtime 带出状态、service 带出开关）

**社区价模型统计的查询形态（2026-10-09，Batch 3 的 eda2240 之后改）**：`network_attempts.cost_source` 没有索引（Task 3.1：迁移里建要多阻塞 6~7 秒，开库后后台建又会在 6~8 秒里挡住不走 `usageMutationMu` 的写入者），原文的 `WHERE cost_source=? GROUP BY provider,model` 要扫 `network_attempts` 全表。现在经已有索引定位：社区价行引用的快照 version 都是 `litellm:<sha12>:<hash>`（`snapshotIDFor` 的 catalogVersion 前缀 `pricing.CommunityVersionPrefix`；df3fc3b 之后社区价行保留的旧快照同样是这个前缀），先在 `pricing_snapshots.version` 的唯一索引上取 `[litellm:, litellm;)` 区间，再经 `network_attempts_pricing_snapshot_idx` 取行，另判 `cost_covered=1 AND cost_source=?`（与 `approximateAttemptCondition` 口径一致）。区间上下界由 `pricing.CommunityVersionPrefix` 拼出（`prefixUpperBound` 把末字节加一，即把 `:` 换成 `;`），不写字面量。真机副本上的计划是 `SEARCH a USING INDEX network_attempts_pricing_snapshot_idx (pricing_snapshot_id=?)` + `SEARCH pricing_snapshots USING INDEX sqlite_autoindex_pricing_snapshots_2 (version>? AND version<?)`。所以测试夹具必须让社区价行真的引用 `litellm:` 前缀的快照（照摄入定价落库的形态，连同快照一起 `Ingest`）；原文那种只改 `cost_source` 列造的行，`pricing_snapshot_id` 为空，新查询根本看不到它。查询计划另有一条 EXPLAIN QUERY PLAN 断言：必须出现 `network_attempts_pricing_snapshot_idx`，不得出现任何 `SCAN` 行（SQLite 在计划里写表别名，`network_attempts` 的全表扫描显示为 `SCAN a`，只查 `SCAN network_attempts` 会漏掉）。

**Files**
- Modify: `internal/usage/store/read_api.go`（在 `UnknownPricingModels` 之后新增方法、查询常量与区间上界）
- Create: `internal/usage/store/community_models_test.go`
- Modify: `internal/usage/runtime/repository.go:13-25`（`StoreRepository`）、`:88-93` 之后
- Modify: `internal/usage/runtime/repository_test.go`（`repositoryStub` 补方法）
- Modify: `internal/usage/runtime/settings_schedule_integration_test.go:225-229`（`settingsServiceRepository` 补方法）
- Modify: `internal/usage/runtime/pricing.go`（`CatalogRuntime` 接口；第 2 批之后的 `Project`）
- Modify: `internal/usage/runtime/pricing_test.go`（`catalogRuntimeStub` 补字段与方法；追加测试；import 补 `strings`）
- Modify: `internal/usage/runtime/reprice_sources_fixture_test.go`（第 3 批的 `sourcesRuntimeStub` 补方法）
- Modify: `internal/usage/runtime/settings.go:95-103`（`cloneRuntimeSettings`）
- Modify: `internal/usage/service/interfaces.go:32-35`（`SearchRepository`）
- Modify: `internal/usage/service/settings.go`（`applyPricing`、`cloneSettings`）
- Modify: `internal/usage/service/fakes_test.go:15-26`（`fakeRepository` 字段）及其方法区
- Modify: `internal/usage/service/settings_community_test.go`（追加测试）

**Interfaces**
- Produces：
  - `func (store *Store) CommunityPricedModels(ctx context.Context) ([]pricing.CommunityModelUsage, error)`
  - `StoreRepository.CommunityPricedModels`、`(*runtime.Repository).CommunityPricedModels`、`service.SearchRepository.CommunityPricedModels`（签名都同上）
  - `runtime.CatalogRuntime` 增加 `CommunityStatus(context.Context) (pricing.CommunityStatus, error)`

- [ ] **Step 1: 写失败测试**

`internal/usage/store/community_models_test.go`（`ingest_merge_test.go` 的 `mergeEvidenceBatch` 落一条 `attempt-merge`，按社区价定价并引用 `litellm:` 前缀的快照；快照由 `ingest_pricing_test.go` 的 `pricingSnapshotFact` 换成社区价版本后按内容 sha256 重算 ID 与 version，过得了 `Ingest` 的快照校验；`explainQueryPlan` 在 `reprice_paging_test.go`）

```go
package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 「按社区价估算的模型」只数已定价、cost_source='litellm' 的调用;未定价与精选价的行不算。
// 查询经社区价快照定位,所以夹具照真实摄入那样让调用引用 version 以 litellm: 开头的快照;
// 只改 cost_source 列造的行没有这样的快照,查询根本看不到它。
func TestCommunityPricedModelsCountsOnlyLitellmAttempts(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	if err := db.Ingest(ctx, communityPricedBatch(t)); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		source  string
		covered bool
		want    int
	}{
		{"", true, 0}, {string(pricing.CostSourceCatalog), true, 0},
		{string(pricing.CostSourceCommunity), false, 0}, {string(pricing.CostSourceCommunity), true, 1},
	} {
		if _, err := db.db.ExecContext(ctx, `UPDATE network_attempts SET cost_source=?, cost_covered=? WHERE id=?`,
			step.source, step.covered, "attempt-merge"); err != nil {
			t.Fatal(err)
		}
		models, err := db.CommunityPricedModels(ctx)
		if err != nil || len(models) != step.want {
			t.Fatalf("cost_source=%q covered=%v: community models = %#v, %v", step.source, step.covered, models, err)
		}
	}
	models, err := db.CommunityPricedModels(ctx)
	if err != nil || models[0].Provider != "anthropic" || models[0].Model != "claude-opus" || models[0].Count != 1 {
		t.Fatalf("community models = %#v, %v", models, err)
	}
}

// cost_source 没有索引(迁移 015 不建),统计必须经快照索引定位,不能扫 network_attempts 全表。
// SQLite 在计划里写表别名:全表扫描显示为 SCAN a,所以禁止任何 SCAN 行。
func TestCommunityPricedModelsLocatesRowsThroughSnapshotIndex(t *testing.T) {
	db := openTestStore(t)
	plan := explainQueryPlan(t, db, communityPricedModelsSQL, communityPricedModelsArgs())
	if !strings.Contains(plan, "SEARCH a USING INDEX network_attempts_pricing_snapshot_idx") ||
		strings.Contains(plan, "SCAN ") {
		t.Fatalf("community priced models plan:\n%s", plan)
	}
}

// communityPricedBatch 是 mergeEvidenceBatch 的那条调用,按社区价定价:引用一份 catalogVersion
// 以 pricing.CommunityVersionPrefix 开头的快照,与 runtime 摄入定价落库的形态一致。
func communityPricedBatch(t *testing.T) usage.IngestBatch {
	t.Helper()
	snapshot := communitySnapshotFact(t)
	batch := mergeEvidenceBatch(time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC))
	attempt := &batch.Attempts[0]
	attempt.CostMicroUSD, attempt.CostCovered, attempt.CostFormula = usage.Int64(30), true, "litellm+base"
	attempt.PricingSnapshotID, attempt.CostSource = snapshot.ID, string(pricing.CostSourceCommunity)
	batch.PricingSnapshots = []usage.PricingSnapshot{snapshot}
	return batch
}

// communitySnapshotFact 把 pricingSnapshotFact 的条目换成社区价版本重新封装,ID 与 version 照
// 快照校验的规则(内容 sha256)重算。
func communitySnapshotFact(t *testing.T) usage.PricingSnapshot {
	t.Helper()
	snapshot := pricingSnapshotFact()
	var document struct {
		CatalogVersion string        `json:"catalogVersion"`
		Entry          pricing.Entry `json:"entry"`
	}
	if err := json.Unmarshal([]byte(snapshot.CatalogJSON), &document); err != nil {
		t.Fatal(err)
	}
	document.CatalogVersion = pricing.CommunityVersionPrefix + "0123456789ab"
	payload, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	snapshot.ID, snapshot.Version = "sha256:"+digest, document.CatalogVersion+":"+digest
	snapshot.CatalogJSON = string(payload)
	return snapshot
}
```

在 `internal/usage/runtime/pricing_test.go` 的 import 里补 `"strings"`，并在文件末尾追加：

```go
func TestPricingProjectionCarriesCommunityStatus(t *testing.T) {
	fetched := time.Date(2026, 10, 9, 6, 0, 0, 0, time.UTC)
	runtime := &catalogRuntimeStub{catalog: testCatalog(t), communityStatus: pricing.CommunityStatus{
		Version: "litellm:0123456789ab", SHA256: strings.Repeat("a", 64), Entries: 321, FetchedAt: fetched}}
	adapter, err := NewPricing(runtime)
	if err != nil {
		t.Fatal(err)
	}
	models := []pricing.CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	view, err := adapter.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: fetched, CommunityModels: models})
	if err != nil {
		t.Fatal(err)
	}
	table := view.CommunityTable
	if table.Entries != 321 || table.FetchedAt == nil || !table.FetchedAt.Equal(fetched) {
		t.Fatalf("community table = %#v", table)
	}
	models[0].Count = 99
	if len(view.CommunityModels) != 1 || view.CommunityModels[0].Count != 4 {
		t.Fatalf("community models = %#v", view.CommunityModels)
	}
}
```

在 `internal/usage/service/settings_community_test.go` 的 import 里补 `"cursor/internal/usage/pricing"`，并追加：

```go
func TestGetSettingsCarriesCommunityModelsAndMirrorsAutoUpdate(t *testing.T) {
	config := testServiceConfig()
	repository := usableRepository()
	repository.communityModels = []pricing.CommunityModelUsage{{Provider: "openai", Model: "gpt-6-sol", Count: 4}}
	config.Repository = repository
	price := config.PricingUpdater.(*fakePricing)
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := service.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !settings.CommunityPriceAutoUpdate || !settings.Pricing.CommunityTable.AutoUpdate {
		t.Fatalf("autoUpdate = %v / %v", settings.CommunityPriceAutoUpdate, settings.Pricing.CommunityTable.AutoUpdate)
	}
	if len(price.input.CommunityModels) != 1 || price.input.CommunityModels[0].Model != "gpt-6-sol" {
		t.Fatalf("projection input = %#v", price.input.CommunityModels)
	}
	if settings.Pricing.CommunityModels == nil || settings.Pricing.PriceMismatches == nil {
		t.Fatal("community lists must never be null")
	}
}
```

- [ ] **Step 2: 运行**
  `go test ./internal/usage/store -run TestCommunityPricedModels -count=1 && go test ./internal/usage/runtime ./internal/usage/service -run 'Community' -count=1`
  预期 FAIL：`db.CommunityPricedModels undefined`、`undefined: communityPricedModelsSQL`、`undefined: communityPricedModelsArgs` / `unknown field communityStatus` / `unknown field communityModels`。

- [ ] **Step 3: 实现**
  - `store/read_api.go`：在 `UnknownPricingModels` 之后、`var _ sqlQueryer = (*sql.Tx)(nil)` 之前加（import 已有 `context`、`fmt`、`pricing`）：

```go
// communityVersionCeiling 与 pricing.CommunityVersionPrefix 圈出社区价快照:它们的 version 是
// 「litellm:<sha12>:<hash>」,按字节序恰好落在 [前缀, 前缀末字节加一) 之间。
var communityVersionCeiling = prefixUpperBound(pricing.CommunityVersionPrefix)

// communityPricedModelsSQL 不按 cost_source 扫全表(迁移 015 不给它建索引):先经 version 的
// 唯一索引找出社区价快照,再经 network_attempts_pricing_snapshot_idx 取行。社区价行必然指向
// 社区价快照;cost_covered 与 cost_source 照判,口径与近似统计(approximateAttemptCondition)一致。
const communityPricedModelsSQL = `SELECT a.provider, a.model, COUNT(*) FROM network_attempts a
	WHERE a.pricing_snapshot_id IN (SELECT id FROM pricing_snapshots WHERE version >= ? AND version < ?)
		AND a.cost_covered=1 AND a.cost_source=?
	GROUP BY a.provider, a.model ORDER BY COUNT(*) DESC, a.provider, a.model`

// CommunityPricedModels 按调用次数列出按 LiteLLM 社区价估算过的模型;只读,不拿 mutation 锁。
func (store *Store) CommunityPricedModels(ctx context.Context) ([]pricing.CommunityModelUsage, error) {
	rows, err := store.db.QueryContext(ctx, communityPricedModelsSQL, communityPricedModelsArgs()...)
	if err != nil {
		return nil, fmt.Errorf("query community priced usage models: %w", err)
	}
	defer rows.Close()
	items := make([]pricing.CommunityModelUsage, 0)
	for rows.Next() {
		var item pricing.CommunityModelUsage
		if err := rows.Scan(&item.Provider, &item.Model, &item.Count); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func communityPricedModelsArgs() []any {
	return []any{pricing.CommunityVersionPrefix, communityVersionCeiling, string(pricing.CostSourceCommunity)}
}

// prefixUpperBound 返回以 prefix 开头的所有字符串按字节序的上界(不含):末字节加一。
func prefixUpperBound(prefix string) string {
	last := len(prefix) - 1
	return prefix[:last] + string(prefix[last]+1)
}
```
  - `runtime/repository.go`：`StoreRepository` 在 `UnknownPricingModels` 之后加 `CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error)`，并在 `UnknownPricingModels` 方法之后加：

```go
func (repository *Repository) CommunityPricedModels(ctx context.Context) ([]pricing.CommunityModelUsage, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	return repository.store.CommunityPricedModels(ctx)
}
```
  - `runtime/repository_test.go` 给 `repositoryStub` 加 `func (stub *repositoryStub) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) { return nil, nil }`。
  - `settings_schedule_integration_test.go` 给 `settingsServiceRepository` 加 `func (*settingsServiceRepository) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) { return nil, nil }`。
  - `service/interfaces.go`：`SearchRepository` 加 `CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error)`。
  - `service/fakes_test.go`：`fakeRepository` 加字段 `communityModels []pricing.CommunityModelUsage`，再加方法：
    `func (repo *fakeRepository) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) { return append([]pricing.CommunityModelUsage(nil), repo.communityModels...), nil }`
  - `service/settings.go` 的 `applyPricing` 整个替换为：

```go
func (service *Service) applyPricing(ctx context.Context, settings *usage.Settings) error {
	unknown, err := service.repository.UnknownPricingModels(ctx)
	if err != nil {
		return err
	}
	community, err := service.repository.CommunityPricedModels(ctx)
	if err != nil {
		return err
	}
	input := pricing.SettingsProjectionInput{At: service.now().UTC(), Aliases: cloneAliases(settings.Pricing.ModelAliases),
		UnknownModels: unknown, CommunityModels: community}
	view, err := service.pricing.Project(ctx, input)
	if err != nil {
		return err
	}
	settings.Pricing = mapPricingView(view)
	settings.Pricing.CommunityTable.AutoUpdate = settings.CommunityPriceAutoUpdate
	return validateProjectedPricing(settings.Pricing)
}
```
  - `cloneSettings` 在 `settings.Pricing.UnknownModels = ...` 那行之后加 `usage.CloneCommunityPricing(&settings.Pricing)`。
  - `runtime/settings.go` 的 `cloneRuntimeSettings` 在 `UnknownModels` 那行之后同样加 `usage.CloneCommunityPricing(&settings.Pricing)`。
  - `runtime/pricing.go` 的 `CatalogRuntime` 在 `CurrentCommunity` 之后加：

```go
	// CommunityStatus 报告社区价格表副本状态(下载副本或内置副本),只给设置页展示用。
	CommunityStatus(context.Context) (pricing.CommunityStatus, error)
```
  - `runtime/pricing.go` 的 `Project`（第 2 批之后的版本）：在

```go
	sources, err := adapter.currentSources(ctx)
	if err != nil {
		return pricing.PricingSettingsView{}, err
	}
```
    之后插入

```go
	if input.CommunityStatus, err = adapter.runtime.CommunityStatus(ctx); err != nil {
		return pricing.PricingSettingsView{}, err
	}
```
    并在 `input.UnknownModels = append([]pricing.UnknownModel(nil), input.UnknownModels...)` 之后加
    `input.CommunityModels = append([]pricing.CommunityModelUsage(nil), input.CommunityModels...)`。
    社区表本身已在 `sources.Community` 里，`BuildPricingSettingsViewFromSources(sources, input)` 那一行不变，不再单独取一次。
  - `runtime/pricing_test.go` 的 `catalogRuntimeStub` 在 `community *pricing.CommunityTable` 之后加字段 `communityStatus pricing.CommunityStatus`，再加方法：
    `func (runtime *catalogRuntimeStub) CommunityStatus(context.Context) (pricing.CommunityStatus, error) { return runtime.communityStatus, nil }`
  - `runtime/reprice_sources_fixture_test.go`（第 3 批）在 `sourcesRuntimeStub.CurrentCommunity` 之后加：
    `func (stub *sourcesRuntimeStub) CommunityStatus(context.Context) (pricing.CommunityStatus, error) { return pricing.CommunityStatus{}, nil }`

- [ ] **Step 4: 运行** `go test ./internal/usage/... -count=1 && go build ./internal/app/`。预期 PASS。

- [ ] **Step 5: 变异检验（来源筛选、口径、经快照定位、区间上界）**

```bash
/tmp/vibeone-mutate.sh internal/usage/store/read_api.go 's/AND a.cost_covered=1 AND a.cost_source=?/AND a.cost_covered=1 AND (a.cost_source=? OR 1=1)/' ./internal/usage/store/ '^TestCommunityPricedModels'
/tmp/vibeone-mutate.sh internal/usage/store/read_api.go 's/AND a.cost_covered=1 AND a.cost_source=?/AND a.cost_source=?/' ./internal/usage/store/ '^TestCommunityPricedModels'
/tmp/vibeone-mutate.sh internal/usage/store/read_api.go 's/WHERE a.pricing_snapshot_id IN (SELECT/WHERE +a.pricing_snapshot_id IN (SELECT/' ./internal/usage/store/ '^TestCommunityPricedModels'
/tmp/vibeone-mutate.sh internal/usage/store/read_api.go 's/string(prefix\[last\]+1)/string(prefix[last])/' ./internal/usage/store/ '^TestCommunityPricedModels'
```
  四条都预期输出「变异被杀死」（sed 没改到内容时脚本退出码 2，说明原文对不上，先停下核对）。对应的失败信息（加 `-v` 重跑可见）：
  1. 不按来源筛：`cost_source="" covered=true: community models = []pricing.CommunityModelUsage{pricing.CommunityModelUsage{Provider:"anthropic", Model:"claude-opus", Count:1}}, <nil>`。
  2. 不判 `cost_covered`：`cost_source="litellm" covered=false: community models = [...Count:1}], <nil>`。
  3. 一元 `+` 让 SQLite 不能用 `pricing_snapshot_id` 上的索引，结果不变、只有计划变：`TestCommunityPricedModelsLocatesRowsThroughSnapshotIndex` 报 `community priced models plan:` 后跟 `SCAN a`。把查询退回原文的 `WHERE cost_source=?` 同样落在这一条上。
  4. 区间上界等于前缀（空区间）：`cost_source="litellm" covered=true: community models = []pricing.CommunityModelUsage{}, <nil>`。

- [ ] **Step 6: 提交**
  `git add internal/usage/store internal/usage/runtime internal/usage/service && git commit -m "feat(usage): 设置页带出社区价模型、社区价表状态与自动更新开关"`

---

### Task 4.10: 「立即更新」动作贯通 service → agent → in-process → bridge → 前端 API，失败归成三句公开文案

**Files**
- Modify: `internal/usage/service/interfaces.go`（新接口；`Config.CommunityPrices`）
- Modify: `internal/usage/service/service.go:30-45`（`Service.community`）、`:58-65`（`New`）、`:142-153`（`publicError`）
- Create: `internal/usage/service/community.go`、`internal/usage/service/community_test.go`
- Modify: `internal/usage/agent/server.go:31-51`（常量）、`:53-73`（`Service` 接口）、`:199`（`rpcMethods`）
- Modify: `internal/usage/agent/client.go`（在 `CheckPriceCatalogUpdate` 之后）
- Modify: `internal/usage/agent/server_test.go:18-23`（`serviceStub` 字段）、`:114-116` 之后（方法）、`:193-197`
- Modify: `internal/usage/agent/client_test.go`（追加测试）
- Modify: `internal/app/usage_inprocess.go`（在 `CheckPriceCatalogUpdate` 之后）
- Modify: `internal/bridge/usage.go:45`（接口加一行）
- Create: `internal/bridge/usage_community.go`
- Modify: `internal/bridge/usage_test.go:94-96` 之后、`:127-143`
- Modify: `frontend/src/services/usageApi.js:131`、`frontend/tests/usageApi.test.mjs:28,48`、`frontend/tests/usageBinding.test.mjs:5-30`

**Interfaces**
- Produces：
  - `service.CommunityPriceUpdater interface{ UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error) }`
  - `service.Config.CommunityPrices CommunityPriceUpdater`（可选）
  - `var service.ErrCommunityPricesUnavailable`
  - 公开错误（`publicError` 原样放行，界面直接显示）：
    - `var service.ErrCommunityPricesUnreachable = errors.New("无法连接社区价格表")`：网络或 HTTP 失败
    - `var service.ErrCommunityPricesRejected = errors.New("社区价格表未通过校验，已保留上次的副本")`：校验不过
    - `var service.ErrCommunityPricesBusy = errors.New("社区价格表正在更新")`：后台定价工作正占着
  - `func (*service.Service) UpdateCommunityPrices(ctx) (usage.CommunityPriceUpdateResult, error)`
  - `agent.Service.UpdateCommunityPrices`；RPC 方法名 `"UpdateUsageCommunityPrices"`（总数 19→20）；`(*agent.Client).UpdateCommunityPrices`
  - `bridge.UsageAgentClient.UpdateCommunityPrices`；Wails 方法 `(*UsageService).UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error)`（总数 20→21）
  - 前端 `usageApi.updateCommunityPrices()`（第 5 批直接使用，只读结果里的 `updated`）

- [ ] **Step 1: 写失败测试**

`internal/usage/service/community_test.go`

```go
package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

type fakeCommunityPrices struct {
	result   usage.CommunityPriceUpdateResult
	err      error
	deadline bool
}

func (fake *fakeCommunityPrices) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	_, fake.deadline = ctx.Deadline()
	return fake.result, fake.err
}

func TestUpdateCommunityPricesDelegatesWithMutationBudget(t *testing.T) {
	config := testServiceConfig()
	local := time.Date(2026, 10, 9, 16, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	fake := &fakeCommunityPrices{result: usage.CommunityPriceUpdateResult{CheckedAt: local, Updated: true,
		Version: "litellm:0123456789ab", Entries: 321}}
	config.CommunityPrices = fake
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != 321 || result.CheckedAt.Location() != time.UTC || !fake.deadline {
		t.Fatalf("result = %#v err=%v deadline=%v", result, err, fake.deadline)
	}
}

// 三句公开文案原样到达界面;其他原因仍然只报操作名(真实原因走 OnError 写日志)。
func TestUpdateCommunityPricesPassesPublicFailuresThrough(t *testing.T) {
	for _, public := range []error{ErrCommunityPricesUnreachable, ErrCommunityPricesRejected, ErrCommunityPricesBusy} {
		config := testServiceConfig()
		config.CommunityPrices = &fakeCommunityPrices{err: public}
		service, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.UpdateCommunityPrices(context.Background()); err != public {
			t.Fatalf("public failure = %v, want %v", err, public)
		}
	}
	config := testServiceConfig()
	config.CommunityPrices = &fakeCommunityPrices{err: errors.New("disk full")}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateCommunityPrices(context.Background()); err == nil ||
		err.Error() != "update community prices failed" {
		t.Fatalf("internal failure = %v", err)
	}
}

func TestUpdateCommunityPricesWithoutOwnerFails(t *testing.T) {
	service, err := New(testServiceConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateCommunityPrices(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "update community prices failed") {
		t.Fatalf("missing owner err = %v", err)
	}
}
```

`internal/usage/agent/client_test.go` 末尾追加：

```go
func TestClientUpdatesCommunityPricesAcrossRPC(t *testing.T) {
	token := strings.Repeat("f", 43)
	stub := &serviceStub{community: usage.CommunityPriceUpdateResult{Updated: true, Entries: 321}}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	client, err := NewClient(ClientConfig{Paths: IPCPaths{Endpoint: "injected"}, Token: token,
		HTTPClient: rewriteClient(httpServer.Client(), httpServer.URL)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != 321 {
		t.Fatalf("community update = %#v, %v", result, err)
	}
}
```

`server_test.go` 的改动：
- `serviceStub` 加字段 `community usage.CommunityPriceUpdateResult`，在 `CheckPriceCatalogUpdate` 方法之后加：
  `func (stub *serviceStub) UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error) { return stub.community, nil }`
- 测试 `TestServerRegistersExactlyNineteenOperationsAndLimitsBodies` 改名为 `TestServerRegistersExactlyTwentyOperationsAndLimitsBodies`，`got != 19` 改成 `got != 20`，消息改成 `want 20`。

`internal/bridge/usage_test.go` 的改动：
- `bridgeClientStub` 在 `CheckPriceCatalogUpdate` 方法之后加：
  `func (*bridgeClientStub) UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error) { return usage.CommunityPriceUpdateResult{Updated: true}, nil }`
- 测试 `TestUsageServiceExportsExactlyTwentyMethods` 改名为 `TestUsageServiceExportsExactlyTwentyOneMethods`，`want` 列表在 `"UpdateUsageSettings",` 之前插入 `"UpdateUsageCommunityPrices",`（列表按字母序）。
- 再追加一个测试：

```go
func TestUpdateUsageCommunityPricesForwardsToAgent(t *testing.T) {
	service := newBridgeForTest(t, &bridgeClientStub{}, &agentControlStub{}, UsageServiceConfig{})
	result, err := service.UpdateUsageCommunityPrices()
	if err != nil || !result.Updated {
		t.Fatalf("bridge community update = %#v, %v", result, err)
	}
}
```

前端的改动：
- `usageBinding.test.mjs` 的 `expectedUsageServiceMethods` 在 `"UpdateUsageSettings",` 之前插入 `"UpdateUsageCommunityPrices",`，第 28 行测试标题「只暴露 20 个服务方法」改成「只暴露 21 个服务方法」。
- `usageApi.test.mjs` 第 28 行 `["checkPriceCatalogUpdate", "CheckUsagePriceCatalogUpdate", []],` 之后加 `["updateCommunityPrices", "UpdateUsageCommunityPrices", []],`；第 48 行标题「UsageService 的 18 个方法」改成「UsageService 的 19 个方法」。

- [ ] **Step 2: 运行**
  `go test ./internal/usage/service ./internal/usage/agent ./internal/bridge -run 'Community|Registers|ExportsExactly' -count=1`
  预期 FAIL：`unknown field CommunityPrices` / `undefined: ErrCommunityPricesUnreachable` / `client.UpdateCommunityPrices undefined`。

- [ ] **Step 3: 实现**
  - `service/interfaces.go` 在 `OTelControl` 接口之后加：

```go
// CommunityPriceUpdater 是社区价格表「立即更新」的属主,与自动拉取、补价串行。
type CommunityPriceUpdater interface {
	UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)
}
```
    `Config` 在 `OTelControl OTelControl` 之后加 `CommunityPrices CommunityPriceUpdater // 可选;为空时「立即更新」报不可用`。
  - `service.go`：`Service` 结构在 `otel OTelControl` 之后加 `community CommunityPriceUpdater`。`New` 的字面量里把 `otel: config.OTelControl, queryTimeout: config.QueryTimeout,` 改成 `otel: config.OTelControl, community: config.CommunityPrices, queryTimeout: config.QueryTimeout,`。
  - `service.go` 的包级 `publicError` 在 `if errors.Is(err, ErrOTelRollback) {...}` 之后、`return fmt.Errorf("%s failed", operation)` 之前加：

```go
	if public := communityPricePublicError(err); public != nil {
		return public
	}
```
  - 新建 `service/community.go`：

```go
package service

import (
	"context"
	"errors"

	"cursor/internal/usage"
)

// ErrCommunityPricesUnavailable 表示本运行时没有社区价格表的属主。
var ErrCommunityPricesUnavailable = errors.New("community price updater is unavailable")

// 「立即更新」可以原样告诉用户的三种失败;真实原因由属主写 app.log。
var (
	ErrCommunityPricesUnreachable = errors.New("无法连接社区价格表")
	ErrCommunityPricesRejected    = errors.New("社区价格表未通过校验，已保留上次的副本")
	ErrCommunityPricesBusy        = errors.New("社区价格表正在更新")
)

var communityPricePublicErrors = []error{ErrCommunityPricesUnreachable, ErrCommunityPricesRejected, ErrCommunityPricesBusy}

// communityPricePublicError 找出可以原样显示的那一句;不是这三种时返回 nil。
func communityPricePublicError(err error) error {
	for _, public := range communityPricePublicErrors {
		if errors.Is(err, public) {
			return public
		}
	}
	return nil
}

// UpdateCommunityPrices 立即拉取一次 LiteLLM 社区价格表;内容变了由属主在后台补价。
func (service *Service) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return withMutation(service, ctx, "update community prices",
		func(operationContext context.Context) (usage.CommunityPriceUpdateResult, error) {
			if service.community == nil {
				return usage.CommunityPriceUpdateResult{}, ErrCommunityPricesUnavailable
			}
			result, err := service.community.UpdateCommunityPrices(operationContext)
			result.CheckedAt = result.CheckedAt.UTC()
			return result, err
		})
}
```
  - `agent/server.go`：
    - 常量块在 `methodCheckPrice = "CheckUsagePriceCatalogUpdate"` 之后加 `methodUpdateCommunity = "UpdateUsageCommunityPrices"`（gofmt 对齐）。
    - `Service` 接口在 `CheckPriceCatalogUpdate` 之后加 `UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)`。
    - `rpcMethods` 第 199 行 `methodCheckPrice: invokeEmpty(service.CheckPriceCatalogUpdate),` 改成 `methodCheckPrice: invokeEmpty(service.CheckPriceCatalogUpdate), methodUpdateCommunity: invokeEmpty(service.UpdateCommunityPrices),`。
  - `agent/client.go` 在 `CheckPriceCatalogUpdate` 之后加：

```go
func (client *Client) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return callRPC[usage.CommunityPriceUpdateResult](client, ctx, methodUpdateCommunity, struct{}{})
}
```
  - `internal/app/usage_inprocess.go` 在 `CheckPriceCatalogUpdate` 之后加：

```go
func (client *inProcessUsageClient) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return inProcessCall(client, ctx, func(service agent.Service) (usage.CommunityPriceUpdateResult, error) {
		return service.UpdateCommunityPrices(ctx)
	})
}
```
  - `internal/bridge/usage.go` 的 `UsageAgentClient` 在第 45 行 `CheckPriceCatalogUpdate` 之后加一行：
    `UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)`
  - 新建 `internal/bridge/usage_community.go`：

```go
package bridge

import "cursor/internal/usage"

// UpdateUsageCommunityPrices 立即拉取一次 LiteLLM 社区价格表(设置 › 用量的「立即更新」)。
func (service *UsageService) UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error) {
	return bridgeCall(service, service.mutationTimeout, service.client.UpdateCommunityPrices)
}
```
  - `frontend/src/services/usageApi.js` 第 131 行 `checkPriceCatalogUpdate: () => invoke("CheckUsagePriceCatalogUpdate"),` 之后加：
    `updateCommunityPrices: () => invoke("UpdateUsageCommunityPrices"),`
  - 重新生成 bindings（`frontend/bindings` 已在 `.gitignore`，生成物不入库）：在仓库根执行 `wails3 generate bindings -f '' -clean=true`。

- [ ] **Step 4: 运行**
  `go test ./internal/usage/... ./internal/bridge ./internal/app -count=1 && (cd frontend && npm test)`
  预期 PASS。`internal/app` 此时能编译：`inProcessUsageClient` 已实现新方法，`usageAgentSelfControl` 等不受影响；`service.Config.CommunityPrices` 为空时「立即更新」报 `update community prices failed`，Task 4.11 接上属主。
- [ ] **Step 5: 提交**
  `git add internal/usage/service internal/usage/agent internal/app/usage_inprocess.go internal/bridge frontend/src/services/usageApi.js frontend/tests/usageApi.test.mjs frontend/tests/usageBinding.test.mjs && git commit -m "feat(usage): 新增社区价格表立即更新动作"`

---

### Task 4.11: `pricingMaintenanceHook` 替换 `repriceHook`，接入社区价格表拉取器与「检查价格表」后的补价

**Files**
- Create: `internal/app/usage_pricing_maintenance.go`（hook 主体、串行令牌、补价请求、关停）
- Create: `internal/app/usage_pricing_manual.go`（手动「立即更新」、失败归类、`catalogCheckReprice`）
- Create: `internal/app/usage_pricing_maintenance_test.go`
- Create: `internal/app/usage_pricing_manual_test.go`
- Create: `internal/app/usage_agent_community_test.go`
- Modify: `internal/app/usage_agent.go:138-167`（`composeUsageAgent`）、`:169-200`（删除 `repriceHook` 连同上方 3 行注释；第 3 批合入后的行号）、`:303`（`service.New` 里 `PricingUpdater: input.adapters.pricing, AgentControl: ...` 那一行，改成带 `CommunityPrices` 的两行；第 3 批合入后的行号）
- Modify: `internal/app/usage_agent_components.go:32-41`（`usageAgentServiceInput.maintenance`）
- Modify: `internal/app/usage_agent_adapters.go:15-28`、`:53-60`、`:111-128`
- Modify: `internal/app/usage_probe_scan_test.go:54`、`internal/app/usage_probe_incremental_test.go:43`（调用改成 `buildUsagePricingAdapters(database, indexedIngest, nil)`）
- Modify: `internal/app/usage_agent_test.go:196-207`（`assertUsageAgentRunnerGraph`）

**Interfaces**
- Consumes：
  - `func (adapter *usageruntime.Pricing) RepriceStored(ctx context.Context, repo usageruntime.RepriceStore, scope usageruntime.RepriceScope) (int, error)`（第 1、3 批；`*store.Store` 满足 `RepriceStore`）
  - `(*pricing.CommunityFetcher).Refresh|Status`、`pricing.ErrCommunityFetchFailed`、`pricing.ErrCommunityTableRejected`
  - `usageService.ErrCommunityPricesUnreachable|Rejected|Busy`、`usageService.PricingUpdater`、`usageService.SettingsSnapshot`
  - `(*usageruntime.SettingsAdapter).Load`
  - 测试辅助 `waitForGoroutineStack` / `stackWait`（`usage_bucket_warm_test.go`）
- Produces：
  - `type pricingMaintenanceHook`：实现 `agent.LifecycleHook`、`agent.ShutdownPreparer`、`usageService.CommunityPriceUpdater`
  - `newPricingMaintenanceHook(pricingMaintenanceInput) *pricingMaintenanceHook`、`(*pricingMaintenanceHook).catalogInstalled()`
  - `type catalogCheckReprice struct{ usageService.PricingUpdater; onInstalled func() }`：手动「检查价格表」装上新精选表（`UpdateResult.Updated`）后请 hook 在后台补价
  - `startupRepriceScope = RepriceScope{Corrections: true, Community: true}`（与第 3 批 `repriceHook.Start` 逐字段一致）、`communityRepriceScope = RepriceScope{Community: true}`、`catalogRepriceScope = RepriceScope{Corrections: true, Community: true}`
  - `buildUsagePricingAdapters(database, ingest, community *pricing.CommunityFetcher)`、`usageAgentAdapters.community`

- [ ] **Step 1: 写失败测试**

`internal/app/usage_pricing_maintenance_test.go`

```go
package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/pricing"
	usageruntime "cursor/internal/usage/runtime"
	usageService "cursor/internal/usage/service"
)

const (
	testMaintenanceFirstDelay = 17 * time.Minute
	// maintenanceHangGuard 只是挂起守卫,不是性能预算。
	maintenanceHangGuard   = 10 * time.Second
	maintenanceChannelSize = 8
	testCommunityEntries   = 321
)

var (
	_ agent.ShutdownPreparer             = (*pricingMaintenanceHook)(nil)
	_ usageService.CommunityPriceUpdater = (*pricingMaintenanceHook)(nil)
)

// maintenanceFixture 记录 hook 做了哪些步骤,并检查任何两步不会同时进行。
// 第一次补价(即启动补价)可以按需卡住:startupGate 不理会取消,waitCancel 一直等到取消。
type maintenanceFixture struct {
	mu          sync.Mutex
	steps       []string
	active      atomic.Int32
	calls       atomic.Int32
	overlap     atomic.Bool
	enabled     bool
	changed     bool
	refreshErr  error
	startupGate chan struct{}
	waitCancel  bool
	entered     chan struct{}
	repriced    chan usageruntime.RepriceScope
	cancelErr   chan error
	afterCalls  chan time.Duration
	wake        chan time.Time
}

func newMaintenanceFixture(enabled, changed bool) *maintenanceFixture {
	return &maintenanceFixture{enabled: enabled, changed: changed, entered: make(chan struct{}, 1),
		repriced: make(chan usageruntime.RepriceScope, maintenanceChannelSize), cancelErr: make(chan error, 1),
		afterCalls: make(chan time.Duration, maintenanceChannelSize), wake: make(chan time.Time)}
}

func (fixture *maintenanceFixture) enter(step string) func() {
	if fixture.active.Add(1) > 1 {
		fixture.overlap.Store(true)
	}
	fixture.mu.Lock()
	fixture.steps = append(fixture.steps, step)
	fixture.mu.Unlock()
	return func() { fixture.active.Add(-1) }
}

func (fixture *maintenanceFixture) snapshot() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return slices.Clone(fixture.steps)
}

func (fixture *maintenanceFixture) reprice(ctx context.Context, scope usageruntime.RepriceScope) (int, error) {
	defer fixture.enter(repriceStep(scope))()
	if fixture.calls.Add(1) == 1 {
		fixture.blockFirstCall(ctx)
	}
	fixture.repriced <- scope
	return 0, nil
}

func (fixture *maintenanceFixture) blockFirstCall(ctx context.Context) {
	fixture.entered <- struct{}{}
	if fixture.startupGate != nil {
		<-fixture.startupGate
	}
	if fixture.waitCancel {
		<-ctx.Done()
		fixture.cancelErr <- ctx.Err()
	}
}

func (fixture *maintenanceFixture) refresh(_ context.Context, force bool) (bool, error) {
	step := "refresh:auto"
	if force {
		step = "refresh:manual"
	}
	defer fixture.enter(step)()
	return fixture.changed, fixture.refreshErr
}

func repriceStep(scope usageruntime.RepriceScope) string {
	switch {
	case scope.Corrections && scope.Community:
		return "reprice:full"
	case scope.Community:
		return "reprice:community"
	}
	return "reprice:other"
}

func newTestMaintenanceHook(fixture *maintenanceFixture) *pricingMaintenanceHook {
	hook := &pricingMaintenanceHook{
		reprice: fixture.reprice, refresh: fixture.refresh,
		status: func(context.Context) (pricing.CommunityStatus, error) {
			return pricing.CommunityStatus{Version: "litellm:0123456789ab", Entries: testCommunityEntries}, nil
		},
		autoUpdate: func(context.Context) (bool, error) { return fixture.enabled, nil },
		firstDelay: func() time.Duration { return testMaintenanceFirstDelay },
		after: func(delay time.Duration) <-chan time.Time {
			fixture.afterCalls <- delay
			return fixture.wake
		},
		now: func() time.Time { return time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC) },
	}
	return hook.init()
}

func startMaintenance(t *testing.T, hook *pricingMaintenanceHook) {
	t.Helper()
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), maintenanceHangGuard)
		defer cancel()
		_ = hook.Shutdown(ctx)
	})
}

func receive[T any](t *testing.T, channel <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(maintenanceHangGuard):
		t.Fatalf("%s 内没有等到%s", maintenanceHangGuard, what)
	}
	var zero T
	return zero
}

func TestPricingMaintenanceStartupRepricesRefreshesThenRepricesCommunity(t *testing.T) {
	fixture := newMaintenanceFixture(true, true)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	if delay := receive(t, fixture.afterCalls, "首次定时检查"); delay != testMaintenanceFirstDelay {
		t.Fatalf("first check delay = %s, want jittered %s", delay, testMaintenanceFirstDelay)
	}
	want := []string{"reprice:full", "refresh:auto", "reprice:community"}
	if got := fixture.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("startup steps = %q, want %q", got, want)
	}
}

func TestPricingMaintenanceSkipsFetchWhenAutoUpdateIsOff(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	receive(t, fixture.afterCalls, "首次定时检查")
	if got := fixture.snapshot(); !slices.Equal(got, []string{"reprice:full"}) {
		t.Fatalf("steps with auto update off = %q", got)
	}
}

func TestPricingMaintenanceChecksHourlyAfterJitteredFirstCheck(t *testing.T) {
	fixture := newMaintenanceFixture(true, false)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	receive(t, fixture.afterCalls, "首次定时检查")
	select {
	case fixture.wake <- time.Time{}:
	case <-time.After(maintenanceHangGuard):
		t.Fatal("后台循环没有在等定时检查")
	}
	if delay := receive(t, fixture.afterCalls, "下一次定时检查"); delay != pricingCheckInterval {
		t.Fatalf("next check delay = %s, want %s", delay, pricingCheckInterval)
	}
	want := []string{"reprice:full", "refresh:auto", "refresh:auto"}
	if got := fixture.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("hourly steps = %q, want %q", got, want)
	}
}

// Shutdown 必须等后台工作退出(受关停预算约束);补价卡在写锁上不理会取消时也一样。
func TestPricingMaintenanceShutdownWaitsForRunningWork(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	fixture.startupGate = make(chan struct{})
	release := sync.OnceFunc(func() { close(fixture.startupGate) })
	hook := newTestMaintenanceHook(fixture)
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	receive(t, fixture.entered, "启动补价开始")
	hook.PrepareShutdown()
	ctx, cancel := context.WithTimeout(context.Background(), maintenanceHangGuard)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- hook.Shutdown(ctx) }()
	waitForGoroutineStack(t, stackWait{what: "Shutdown 等后台工作退出", match: func(stack string) bool {
		return strings.Contains(stack, "(*pricingMaintenanceHook).waitIdle(")
	}, returned: shutdownDone})
	release()
	if err := receive(t, shutdownDone, "Shutdown 返回"); err != nil || ctx.Err() != nil {
		t.Fatalf("Shutdown err=%v ctx=%v", err, ctx.Err())
	}
	select {
	case <-hook.done:
	default:
		t.Fatal("Shutdown 返回时后台循环仍在跑")
	}
}

func TestPricingMaintenancePrepareShutdownCancelsRunningReprice(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	fixture.waitCancel = true
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	receive(t, fixture.entered, "启动补价开始")
	hook.PrepareShutdown()
	if err := receive(t, fixture.cancelErr, "补价看到取消"); !errors.Is(err, context.Canceled) {
		t.Fatalf("reprice ctx err = %v, want context.Canceled", err)
	}
}

func TestCommunityAutoUpdateDefaultsOnUntilSettingsSaved(t *testing.T) {
	if !communityAutoUpdate(usageService.SettingsSnapshot{}) {
		t.Fatal("unsaved settings must auto-update by default")
	}
	saved := usageService.SettingsSnapshot{Exists: true, Settings: usage.Settings{CommunityPriceAutoUpdate: false}}
	if communityAutoUpdate(saved) {
		t.Fatal("saved off switch ignored")
	}
}
```

`internal/app/usage_pricing_manual_test.go`

```go
package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
)

// 启动补价占着令牌时,「立即更新」不排队、立即报「正在更新」;令牌放回后照常执行。全程不靠睡眠。
func TestPricingMaintenanceManualUpdateIsBusyWhileStartupWorkRuns(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	fixture.startupGate = make(chan struct{})
	release := sync.OnceFunc(func() { close(fixture.startupGate) })
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	t.Cleanup(release)
	receive(t, fixture.entered, "启动补价开始")
	if _, err := hook.UpdateCommunityPrices(context.Background()); !errors.Is(err, usageService.ErrCommunityPricesBusy) {
		t.Fatalf("manual update during startup err = %v, want busy", err)
	}
	release()
	receive(t, fixture.repriced, "启动补价结束")
	receive(t, fixture.afterCalls, "启动工作放回令牌")
	result, err := hook.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != testCommunityEntries || result.CheckedAt.IsZero() {
		t.Fatalf("manual result = %#v, %v", result, err)
	}
	if scope := receive(t, fixture.repriced, "手动更新后的社区价补价"); scope != communityRepriceScope {
		t.Fatalf("follow-up reprice scope = %#v", scope)
	}
	want := []string{"reprice:full", "refresh:manual", "reprice:community"}
	if got := fixture.snapshot(); !slices.Equal(got, want) || fixture.overlap.Load() {
		t.Fatalf("steps = %q overlap=%v, want %q", got, fixture.overlap.Load(), want)
	}
}

func TestPricingMaintenanceManualUpdateReportsPublicFailures(t *testing.T) {
	for name, tc := range map[string]struct{ cause, want error }{
		"unreachable": {fmt.Errorf("%w: dial tcp: connection refused", pricing.ErrCommunityFetchFailed),
			usageService.ErrCommunityPricesUnreachable},
		"rejected": {fmt.Errorf("%w: community price table shrank", pricing.ErrCommunityTableRejected),
			usageService.ErrCommunityPricesRejected},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newMaintenanceFixture(false, false)
			fixture.refreshErr = tc.cause
			if _, err := newTestMaintenanceHook(fixture).UpdateCommunityPrices(context.Background()); err != tc.want {
				t.Fatalf("manual failure = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCommunityUpdateErrorKeepsCancellationAndUnknownCauses(t *testing.T) {
	canceled := fmt.Errorf("%w: %w", pricing.ErrCommunityFetchFailed, context.Canceled)
	if err := communityUpdateError(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v", err)
	}
	disk := errors.New("disk full")
	if err := communityUpdateError(disk); err != disk {
		t.Fatalf("unknown cause = %v", err)
	}
}

func TestPricingMaintenanceRefusesManualUpdateAfterShutdown(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	hook := newTestMaintenanceHook(fixture)
	if err := hook.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := hook.UpdateCommunityPrices(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("manual after shutdown err = %v", err)
	}
	if steps := fixture.snapshot(); len(steps) != 0 {
		t.Fatalf("steps after shutdown = %q", steps)
	}
}

type catalogCheckStub struct {
	usageService.PricingUpdater
	result pricing.UpdateResult
	err    error
}

func (stub catalogCheckStub) Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error) {
	return stub.result, stub.err
}

func TestCatalogCheckRepriceOnlyAfterInstall(t *testing.T) {
	for name, tc := range map[string]struct {
		stub  catalogCheckStub
		calls int
	}{
		"installed":       {catalogCheckStub{result: pricing.UpdateResult{Updated: true}}, 1},
		"already_current": {catalogCheckStub{result: pricing.UpdateResult{Updated: false}}, 0},
		"failed":          {catalogCheckStub{result: pricing.UpdateResult{Updated: true}, err: errors.New("bad signature")}, 0},
	} {
		calls := 0
		checker := catalogCheckReprice{PricingUpdater: tc.stub, onInstalled: func() { calls++ }}
		_, _ = checker.Check(context.Background(), pricing.CheckInput{})
		if calls != tc.calls {
			t.Errorf("%s: onInstalled calls = %d, want %d", name, calls, tc.calls)
		}
	}
}

// 手动「检查价格表」装上新精选表后,hook 在后台补价(修正 + 社区 + 未定价),与其他定价工作串行。
func TestPricingMaintenanceRepricesCorrectionsAfterCatalogInstall(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	receive(t, fixture.repriced, "启动补价")
	receive(t, fixture.afterCalls, "首次定时检查")
	checker := catalogCheckReprice{PricingUpdater: catalogCheckStub{result: pricing.UpdateResult{Updated: true}},
		onInstalled: hook.catalogInstalled}
	if _, err := checker.Check(context.Background(), pricing.CheckInput{}); err != nil {
		t.Fatal(err)
	}
	if scope := receive(t, fixture.repriced, "装上新精选表后的补价"); scope != catalogRepriceScope {
		t.Fatalf("catalog reprice scope = %#v", scope)
	}
	if got := fixture.snapshot(); !slices.Equal(got, []string{"reprice:full", "reprice:full"}) || fixture.overlap.Load() {
		t.Fatalf("steps = %q overlap=%v", got, fixture.overlap.Load())
	}
}
```

`internal/app/usage_agent_community_test.go`

```go
package app

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// 生产接线:适配器带着社区价格表拉取器,设置投影能读到内置副本(还没下载过,没有拉取时间)。
func TestUsageAgentAdaptersProjectBundledCommunityTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	database.AwaitStartupMaintenance()
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	if err != nil {
		t.Fatal(err)
	}
	if adapters.community == nil {
		t.Fatal("usage adapters are missing the community price fetcher")
	}
	view, err := adapters.pricing.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if view.CommunityTable.Entries < pricing.MinCommunityEntries || view.CommunityTable.FetchedAt != nil {
		t.Fatalf("community table = %#v", view.CommunityTable)
	}
}
```

`usage_agent_test.go` 的 `assertUsageAgentRunnerGraph` 改动：
- `(*repriceHook)` 换成 `(*pricingMaintenanceHook)`。
- 失败消息 `"hook = %T, want reprice backfill"` 改成 `"hook = %T, want pricing maintenance"`。
- 计数消息 `want store/index/orphan/realtime/otel/reprice/bucket-warm` 改成 `want store/index/orphan/realtime/otel/pricing-maintenance/bucket-warm`。

- [ ] **Step 2: 运行** `go test ./internal/app -run 'PricingMaintenance|CommunityAutoUpdate|CommunityUpdateError|CatalogCheckReprice|UsageAgentAdaptersProject|BuildUsageAgent' -count=1`
  预期 FAIL：`undefined: pricingMaintenanceHook`。

- [ ] **Step 3: 实现** `internal/app/usage_pricing_maintenance.go`

```go
package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageruntime "cursor/internal/usage/runtime"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

// pricingCheckInterval 是检查社区价格表是否过期的周期;是否真的拉取由 Refresh 按「每天一次」判定。
const pricingCheckInterval = time.Hour

var (
	// startupRepriceScope:启动补价覆盖未定价、社区价与精选价被修正的行(与第 3 批的启动范围一致)。
	startupRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}
	// communityRepriceScope:社区价格表内容变了以后,只重算社区价行与未定价行。
	communityRepriceScope = usageruntime.RepriceScope{Community: true}
	// catalogRepriceScope:手动「检查价格表」装上新精选表后,重算被修正的精选价行,连同社区价行与未定价行。
	catalogRepriceScope = usageruntime.RepriceScope{Corrections: true, Community: true}
)

type pricingMaintenanceInput struct {
	pricing   *usageruntime.Pricing
	store     *store.Store
	community *pricing.CommunityFetcher
	settings  *usageruntime.SettingsAdapter
}

// pricingMaintenanceHook 是定价后台工作的唯一属主:启动补价、社区价格表定时拉取、手动「立即更新」、
// 装上新精选表后的补价,都经同一个令牌串行执行;关停一开始就取消,Shutdown 在关停预算内等它们退出。
type pricingMaintenanceHook struct {
	reprice    func(context.Context, usageruntime.RepriceScope) (int, error)
	refresh    func(context.Context, bool) (bool, error)
	status     func(context.Context) (pricing.CommunityStatus, error)
	autoUpdate func(context.Context) (bool, error)
	firstDelay func() time.Duration
	after      func(time.Duration) <-chan time.Time
	now        func() time.Time

	token     chan struct{} // 串行令牌:拿到它才能拉取或补价
	requested chan struct{} // 有待补价的请求(容量 1,多次请求合并)
	mu        sync.Mutex
	pending   usageruntime.RepriceScope
	lifetime  context.Context
	stop      context.CancelFunc
	done      chan struct{}
}

func newPricingMaintenanceHook(input pricingMaintenanceInput) *pricingMaintenanceHook {
	hook := &pricingMaintenanceHook{
		reprice: func(ctx context.Context, scope usageruntime.RepriceScope) (int, error) {
			return input.pricing.RepriceStored(ctx, input.store, scope)
		},
		refresh: input.community.Refresh, status: input.community.Status,
		autoUpdate: func(ctx context.Context) (bool, error) {
			snapshot, err := input.settings.Load(ctx)
			return communityAutoUpdate(snapshot), err
		},
		// 首次检查加随机抖动,避免大量客户端在同一时刻请求。
		firstDelay: func() time.Duration { return rand.N(pricingCheckInterval) },
		after:      time.After, now: time.Now,
	}
	return hook.init()
}

func (hook *pricingMaintenanceHook) init() *pricingMaintenanceHook {
	hook.token = make(chan struct{}, 1)
	hook.token <- struct{}{}
	hook.requested = make(chan struct{}, 1)
	hook.lifetime, hook.stop = context.WithCancel(context.Background())
	return hook
}

// communityAutoUpdate 读设置里的开关;还没保存过设置时按默认值(打开)。
func communityAutoUpdate(snapshot usageService.SettingsSnapshot) bool {
	if !snapshot.Exists {
		return usage.DefaultCommunityPriceAutoUpdate
	}
	return snapshot.Settings.CommunityPriceAutoUpdate
}

func (hook *pricingMaintenanceHook) Start(context.Context) error {
	hook.done = make(chan struct{})
	go hook.run(hook.lifetime)
	return nil
}

func (hook *pricingMaintenanceHook) run(ctx context.Context) {
	defer close(hook.done)
	hook.serialized(ctx, func() {
		hook.repriceLogged(ctx, startupRepriceScope)
		hook.refreshIfDue(ctx)
	})
	wake := hook.after(hook.firstDelay())
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			hook.serialized(ctx, func() { hook.refreshIfDue(ctx) })
			wake = hook.after(pricingCheckInterval)
		case <-hook.requested:
			scope := hook.takePending()
			hook.serialized(ctx, func() { hook.repriceLogged(ctx, scope) })
		}
	}
}

// serialized 拿到串行令牌后执行 work;关停时放弃。后台工作排队等令牌,手动更新不排队(见 refreshNow)。
func (hook *pricingMaintenanceHook) serialized(ctx context.Context, work func()) {
	if hook.acquire(ctx) != nil {
		return
	}
	defer hook.release()
	work()
}

func (hook *pricingMaintenanceHook) acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-hook.token:
		return nil
	}
}

func (hook *pricingMaintenanceHook) tryAcquire() bool {
	select {
	case <-hook.token:
		return true
	default:
		return false
	}
}

func (hook *pricingMaintenanceHook) release() { hook.token <- struct{}{} }

func (hook *pricingMaintenanceHook) refreshIfDue(ctx context.Context) {
	enabled, err := hook.autoUpdate(ctx)
	if err != nil || !enabled {
		if err != nil && ctx.Err() == nil {
			logger.Errorf("读取社区价格自动更新开关失败: %v", err)
		}
		return
	}
	changed, err := hook.refresh(ctx, false)
	if err != nil {
		if ctx.Err() == nil {
			logger.Errorf("社区价格表更新失败,保留现有副本: %v", err)
		}
		return
	}
	if changed {
		hook.repriceLogged(ctx, communityRepriceScope)
	}
}

func (hook *pricingMaintenanceHook) repriceLogged(ctx context.Context, scope usageruntime.RepriceScope) {
	count, err := hook.reprice(ctx, scope)
	if err != nil {
		// 关停叫停导致的取消是正常退出,不记成故障。
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			logger.Errorf("历史用量补价失败: %v", err)
		}
		return
	}
	if count > 0 {
		logger.Infof("历史用量补价完成 repriced=%d", count)
	}
}

// requestReprice 请后台循环补一次价;尚未处理的请求按字段取并集合并,不阻塞调用方。
func (hook *pricingMaintenanceHook) requestReprice(scope usageruntime.RepriceScope) {
	hook.mu.Lock()
	hook.pending.Corrections = hook.pending.Corrections || scope.Corrections
	hook.pending.Community = hook.pending.Community || scope.Community
	hook.mu.Unlock()
	select {
	case hook.requested <- struct{}{}:
	default:
	}
}

func (hook *pricingMaintenanceHook) takePending() usageruntime.RepriceScope {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	scope := hook.pending
	hook.pending = usageruntime.RepriceScope{}
	return scope
}

// catalogInstalled 是手动「检查价格表」装上新精选表后的回调(经 catalogCheckReprice)。
func (hook *pricingMaintenanceHook) catalogInstalled() { hook.requestReprice(catalogRepriceScope) }

// PrepareShutdown 在关停一开始叫停补价与拉取,免得后面的关停步骤排在写锁后面。
func (hook *pricingMaintenanceHook) PrepareShutdown() { hook.stop() }

// Shutdown 叫停并在关停预算内等后台循环退出、手动更新放回令牌;owner 关库时不再有定价工作。
func (hook *pricingMaintenanceHook) Shutdown(ctx context.Context) error {
	hook.stop()
	return hook.waitIdle(ctx)
}

func (hook *pricingMaintenanceHook) waitIdle(ctx context.Context) error {
	if hook.done != nil {
		select {
		case <-hook.done:
		case <-ctx.Done():
			return nil
		}
	}
	if hook.acquire(ctx) == nil {
		hook.release()
	}
	return nil
}
```

`internal/app/usage_pricing_manual.go`

```go
package app

import (
	"context"
	"errors"

	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
)

// UpdateCommunityPrices 是「立即更新」:与自动拉取共用 Refresh 和令牌;内容变了就请后台补价,
// 不在调用方的超时里等补价跑完。
func (hook *pricingMaintenanceHook) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	if err := hook.lifetime.Err(); err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopWatch := context.AfterFunc(hook.lifetime, cancel)
	defer stopWatch()
	changed, err := hook.refreshNow(ctx)
	if err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	if changed {
		hook.requestReprice(communityRepriceScope)
	}
	status, err := hook.status(ctx)
	if err != nil {
		return usage.CommunityPriceUpdateResult{}, err
	}
	return usage.CommunityPriceUpdateResult{CheckedAt: hook.now().UTC(), Updated: changed,
		Version: status.Version, Entries: status.Entries}, nil
}

// refreshNow 不排队:令牌被启动补价或自动拉取占着时立即报「正在更新」,
// 免得手动请求在 30 秒的调用预算里干等后台工作。
func (hook *pricingMaintenanceHook) refreshNow(ctx context.Context) (bool, error) {
	if !hook.tryAcquire() {
		return false, usageService.ErrCommunityPricesBusy
	}
	defer hook.release()
	changed, err := hook.refresh(ctx, true)
	if err != nil {
		return false, communityUpdateError(err)
	}
	return changed, nil
}

// communityUpdateError 把拉取失败归成界面能直接显示的两句,真实原因写 app.log;
// 取消原样返回;锁、磁盘这类内部错误也原样返回,由 service 统一报「操作失败」并记日志。
func communityUpdateError(err error) error {
	var public error
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, pricing.ErrCommunityTableRejected):
		public = usageService.ErrCommunityPricesRejected
	case errors.Is(err, pricing.ErrCommunityFetchFailed):
		public = usageService.ErrCommunityPricesUnreachable
	default:
		return err
	}
	logger.Errorf("社区价格表手动更新失败: %v", err)
	return public
}

// catalogCheckReprice 包住设置服务用的 PricingUpdater:手动「检查价格表」装上新精选表后,
// 请定价维护 hook 在后台补价(与其他定价工作串行),不在用户的请求里等它跑完。
type catalogCheckReprice struct {
	usageService.PricingUpdater
	onInstalled func()
}

func (checker catalogCheckReprice) Check(ctx context.Context, input pricing.CheckInput) (pricing.UpdateResult, error) {
	result, err := checker.PricingUpdater.Check(ctx, input)
	if err == nil && result.Updated {
		checker.onInstalled()
	}
	return result, err
}
```

接线改动：

- `usage_agent_adapters.go`：
  - `usageAgentAdapters` 在 `indexing` 之后加字段 `community *pricing.CommunityFetcher`。
  - `buildUsageAgentAdapters` 在 `buildUsageIndexAdapters` 的错误分支之后插入：

```go
	community, err := pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})
	if err != nil {
		return usageAgentAdapters{}, fmt.Errorf("create community price fetcher: %w", err)
	}
```
  - 下一行改成 `pricingAdapter, pricedIngest, repository, err := buildUsagePricingAdapters(database, indexedIngest, community)`，函数末尾返回的 `usageAgentAdapters{...}` 字面量补 `community: community,`。
  - `buildUsagePricingAdapters` 的形参改成 `(database *store.Store, ingest collector.IngestStore, community *pricing.CommunityFetcher)`，`NewUpdater` 那行改成 `pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: community}`。
  - `usage_probe_scan_test.go:54` 与 `usage_probe_incremental_test.go:43` 的调用改成 `buildUsagePricingAdapters(database, indexedIngest, nil)`（探针只按精选表计价，与改动前一致）。
- `usage_agent_components.go`：`usageAgentServiceInput` 在 `fanoutAppender` 之后加 `maintenance *pricingMaintenanceHook`。
- `usage_agent.go`：
  - `composeUsageAgent` 在 `buildUsageCollection` 的错误分支之后加：

```go
	maintenance := newPricingMaintenanceHook(pricingMaintenanceInput{pricing: adapters.pricing,
		store: input.database, community: adapters.community, settings: settings})
```
  - `buildUsageAgentService(usageAgentServiceInput{... fanoutAppender: appender})` 的字面量把 `fanoutAppender: appender})` 改成 `fanoutAppender: appender, maintenance: maintenance})`。
  - `hooks = append(hooks, &repriceHook{pricing: adapters.pricing, store: input.database},\n\t\t&bucketWarmHook{store: input.database})` 改成 `hooks = append(hooks, maintenance, &bucketWarmHook{store: input.database})`。
  - 删除 `repriceHook` 类型及其 `Start` / `Shutdown`（连同上方 3 行注释）。删除后若 `usageruntime` 别名在本文件已无引用，`goimports` 会去掉该 import；`store` 仍被 `bucketWarmHook` 使用。
  - `buildUsageAgentService` 里 `service.New(service.Config{...` 的 `PricingUpdater: input.adapters.pricing, AgentControl: usageAgentSelfControl{}, OTelControl: otelControl,` 改成：

```go
		PricingUpdater: catalogCheckReprice{PricingUpdater: input.adapters.pricing,
			onInstalled: input.maintenance.catalogInstalled},
		AgentControl: usageAgentSelfControl{}, OTelControl: otelControl, CommunityPrices: input.maintenance,
```

- [ ] **Step 4: 运行** `go test ./internal/app -count=1 && go test -race ./internal/app -run 'PricingMaintenance|CatalogCheckReprice|CommunityUpdateError' -count=20`。预期 PASS。
  整包测试里构建出的真实 agent 会调用拉取器。因为 `refuseInTests` 拦着，它只会在临时 HOME 的 app.log 里记一条「社区价格表更新失败」，不联网。`internal/app` 现有测试没有断言费用或未定价队列（2026-10-09 `grep -rln 'CostCovered\|UnknownModels\|cost_unknown\|model_unpriced\|KnownCost' internal/app/*_test.go` 无命中），内置副本生效不影响它们。

- [ ] **Step 5: 变异检验（手动更新不排队、Shutdown 等退出、只在装上新表后补价）**

```bash
MUT=$(mktemp -d)
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/app/usage_pricing_manual.go" "$MUT/manual.go" > "$MUT/manual.json"
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/app/usage_pricing_maintenance.go" "$MUT/maintenance.go" > "$MUT/maintenance.json"
# 1. 去掉手动更新的令牌检查
cp internal/app/usage_pricing_manual.go "$MUT/manual.go"
perl -0pi -e 's/\tif !hook\.tryAcquire\(\) \{\n\t\treturn false, usageService\.ErrCommunityPricesBusy\n\t\}\n\tdefer hook\.release\(\)\n//' "$MUT/manual.go"
grep -c 'tryAcquire' "$MUT/manual.go"
go test -overlay "$MUT/manual.json" ./internal/app -run TestPricingMaintenanceManualUpdateIsBusyWhileStartupWorkRuns -count=1
# 2. Shutdown 不再等后台工作
cp internal/app/usage_pricing_maintenance.go "$MUT/maintenance.go"
perl -pi -e 's/^\treturn hook\.waitIdle\(ctx\)$/\treturn nil/' "$MUT/maintenance.go"
grep -c 'return hook.waitIdle' "$MUT/maintenance.go"
go test -overlay "$MUT/maintenance.json" ./internal/app -run TestPricingMaintenanceShutdownWaitsForRunningWork -count=1
# 3. 检查价格表没装上新表也触发补价
cp internal/app/usage_pricing_manual.go "$MUT/manual.go"
perl -pi -e 's/if err == nil && result\.Updated \{/if err == nil {/' "$MUT/manual.go"
grep -c 'result.Updated {' "$MUT/manual.go"
go test -overlay "$MUT/manual.json" ./internal/app -run TestCatalogCheckRepriceOnlyAfterInstall -count=1
```
  三个 `grep -c` 都预期 `0`（确认替换生效；第 2 个变异只改 `return` 的表达式，没有不可达代码，vet 不拦）。三次 `go test` 都预期 FAIL，依次报：
  - `manual update during startup err = <nil>, want busy`
  - `等待「Shutdown 等后台工作退出」时调用已提前返回(err=<nil>),没有等预热退出`（`waitIdle` 从不被调用，栈握手等不到，Shutdown 先返回）
  - `already_current: onInstalled calls = 1, want 0`

  把三段输出摘录进提交说明。

- [ ] **Step 6: 提交**
  `git add internal/app && git commit -m "feat(app): 定价维护 hook 统一负责启动补价、社区价格表拉取与检查价格表后的补价"`

---

### Task 4.12: 联网披露（README、指南、设置页代理说明三处一致）与发布文档

**Files**
- Modify: `README.md:35`（在其后插入一行）、`:39`（代理作用范围句）
- Modify: `frontend/src/components/guide/NetworkList.vue:11-12`（注释）、`key: "github"` 那一项之后（新行）、`:134`
- Modify: `frontend/src/components/settings/NetworkProxySection.vue:96`
- Modify: `frontend/tests/netProxy.test.mjs:110-129`、文件末尾（新测试）
- Modify: `frontend/src/i18n/locales/en-US.json`、`ja-JP.json`、`ru-RU.json`
- Regenerate: `frontend/src/i18n/generated/catalog.json`、`frontend/src/i18n/locales/zh-CN.json`
- Modify: `docs/release/usage-price-catalog.md:3`、`:30`，末尾追加一节

**Interfaces**
- 拉取频率的对外说法（19984a5 起）：一律写「每天最多一次，失败后每小时最多重试一次」——失败（连不上或没通过校验）不记成功时间，定价维护 hook 每小时检查一次就会再拉，只写「每天最多一次」与代码不符。`netProxy.test.mjs` 的 `COMMUNITY_FETCH_FREQUENCY` 是这句短语的唯一出处，并从 Go 源码核对 `communityRefreshInterval`、`communityRetryInterval` 与 `pricingCheckInterval`；第 5 批设置页说明的测试从这里取短语。本 Task 的代码块、id 与译文都已同步为合入后的版本。
- 设置页文案契约（第 5 批照写）：开关「自动更新社区价格」（en `Auto-update community prices`、ja `コミュニティ価格を自動更新`、ru `Автообновление цен сообщества`），按钮「立即更新」（en `Update now`、ja `今すぐ更新`、ru `Обновить сейчас`）。开关文案 id `d7996ed4aeb78910` 的译文由第 5 批加（它引入这个文案）。

- [ ] **Step 1: 写失败测试**
  - `netProxy.test.mjs` 的 `PROXY_SCOPE` 里，`检查更新与检查价格表，以及` 改成 `检查更新与检查价格表、拉取社区价格表，以及`。
  - `PROXY_SCOPE_BY_ROW` 在 `github: ["检查更新", "检查价格表"],` 之后插入 `"community-prices": ["拉取社区价格表"],`。
  - 在顶部注释「价格表检查用 http.DefaultClient…」那一行之后补一句：`// 社区价格表拉取用 netproxy.NewHTTPClient(internal/usage/pricing/community_fetch.go)。`
  - 文件末尾追加：

```js
// 拉取频率按 Go 代码核实:成功后 24 小时内不再拉(communityRefreshInterval);失败不记成功时间,
// 距上次尝试满 1 小时(communityRetryInterval)、定价维护 hook 每小时检查一次(pricingCheckInterval)就再拉,
// 所以失败期间最多每小时一次,不能只写「每天最多一次」。
const COMMUNITY_FETCH_FREQUENCY = "每天最多一次，失败后每小时最多重试一次";

test("社区价格表一行:README 与指南写同一个 host、频率与关闭方式", () => {
  const refresh = source("../internal/usage/pricing/community_refresh.go");
  assert.match(refresh, /communityRefreshInterval\s*=\s*24 \* time\.Hour/, "成功后的拉取间隔变了,改联网清单的频率");
  assert.match(refresh, /communityRetryInterval\s*=\s*time\.Hour/, "失败后的重试间隔变了,改联网清单的频率");
  const hook = source("../internal/app/usage_pricing_maintenance.go");
  assert.match(hook, /const pricingCheckInterval = time\.Hour/, "定价维护 hook 的检查周期变了,改联网清单的频率");
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [["README", readme], ["NetworkList", source("src/components/guide/NetworkList.vue")]]) {
    assert.ok(text.includes("raw.githubusercontent.com"), `${name} 缺社区价格表的 host`);
    assert.ok(text.includes(COMMUNITY_FETCH_FREQUENCY), `${name} 的拉取频率没写失败后的重试`);
    assert.ok(text.includes("关闭「自动更新社区价格」"), `${name} 缺社区价格表的关闭方式`);
  }
});
```

- [ ] **Step 2: 运行** `cd frontend && node --test tests/netProxy.test.mjs`
  预期 FAIL：「NetworkProxySection 的代理作用范围与另外两处不一致」，以及「联网清单的行变了」。

- [ ] **Step 3: 实现**
  - `NetworkList.vue` 的 `ROWS` 在 `key: "github"` 那一项之后插入：

```js
  {
    key: "community-prices",
    dest: "GitHub",
    host: "raw.githubusercontent.com",
    when: "自动更新社区价格打开时（默认打开）每天最多一次，失败后每小时最多重试一次；你点「立即更新」时",
    sends: "下载 LiteLLM 社区价格表的普通请求，不带应用版本与设备信息",
    off: "可以：在「设置 › 用量」关闭「自动更新社区价格」",
  },
```
    文件头注释在「所以 GitHub 行写…」那一行之后加两行：`// 社区价格表(internal/usage/pricing/community_fetch.go)由定价维护 hook 拉取,地址写死、走 netproxy、只带通用 UA;` 与 `// 成功后每天最多一次,失败(连不上或没通过校验)不记成功时间,每小时检查时会再拉,所以写明失败后每小时最多重试一次(community_refresh.go)。`。
    第 134 行和 `NetworkProxySection.vue` 第 96 行，都把 `检查更新与检查价格表，以及` 改成 `检查更新与检查价格表、拉取社区价格表，以及`。
  - `README.md` 在 GitHub 行（第 35 行）之后插入：

```
| GitHub（`raw.githubusercontent.com`） | 自动更新社区价格打开时（默认打开）每天最多一次，失败后每小时最多重试一次；你点「立即更新」时 | 下载 LiteLLM 社区价格表的普通请求，不带应用版本与设备信息 | 可以：在「设置 › 用量」关闭「自动更新社区价格」 |
```
    第 39 行做同样的 `检查更新与检查价格表、拉取社区价格表，以及` 替换。
  - 重新生成 catalog：`cd frontend && npm run build`。2026-10-09 按 `plugins/static-i18n-plugin.js` 的 `sha256(源串).slice(0, 16)` 算过：会新增 `c2380b37a970e532`（设置页代理说明）、`d3d32668a7a40339`（指南代理说明）、`950c936548cdf39c`（when）、`51ea353aaf17d84f`（sends）、`5ca70c3215c39833`（off），并移除 `01753a518749d924`、`6a550311223fbb80`。
  - 在 `en-US.json`、`ja-JP.json`、`ru-RU.json` 里删掉 `01753a518749d924` 和 `6a550311223fbb80` 两条，按键序加入以下五条（完整译文；前两条只在旧译文的「检查价格表」之后插入「拉取社区价格表」一项，其余逐字不变）：
    - `c2380b37a970e532`
      - en-US：`Applies to requests VibeOne itself sends: provider requests (including the Local Codex account), model lists and speed tests, web search and page fetching, requests forwarded to Cursor's official servers, Cursor account requests, license checks, update checks and pricing catalog checks, community price table downloads, and forwarding to the OTel export endpoint you originally configured. With "Manual" they go through the proxy you entered; with "Direct" they always connect directly, ignoring proxies from environment variables and the system. Local addresses always connect directly; Cursor connections that are not taken over locally and are passed straight through are not affected by this setting. Proxy addresses with a username and password are not supported yet.`
      - ja-JP：`VibeOne 自身が送るリクエストに適用されます：チャネルへのリクエスト（ローカル Codex アカウントを含む）、モデル一覧と速度テスト、Web 検索とページ取得、Cursor 公式へ転送するリクエスト、Cursor アカウントのリクエスト、ライセンス確認、アップデート確認と価格カタログ確認、コミュニティ価格表の取得、元々自分で設定していた OTel エクスポート先への転送。「手動」では入力したプロキシを経由し、「直接接続」では常に直接接続して、環境変数やシステムのプロキシも使いません。ローカルアドレスは常に直接接続します。ローカルで引き継がれずそのまま通過する Cursor の接続は、この設定の影響を受けません。ユーザー名とパスワード付きのプロキシアドレスにはまだ対応していません。`
      - ru-RU：`Действует на запросы, которые отправляет сам VibeOne: запросы к каналам (включая локальный аккаунт Codex), списки моделей и тесты скорости, веб-поиск и загрузка страниц, запросы, пересылаемые на официальные серверы Cursor, запросы аккаунта Cursor, проверка лицензии, проверка обновлений и каталога цен, загрузка таблицы цен сообщества, а также пересылка на адрес экспорта OTel, который вы настроили ранее. В режиме «Вручную» они идут через указанный вами прокси, в режиме «Напрямую» всегда подключаются напрямую, без прокси из переменных окружения и системы. Локальные адреса всегда подключаются напрямую; на соединения Cursor, которые не перехватываются локально и пропускаются напрямую, эта настройка не влияет. Адреса прокси с логином и паролем пока не поддерживаются.`
    - `d3d32668a7a40339`
      - en-US：`The outbound proxy under Settings > Network applies to requests VibeOne itself sends: provider requests (including the Local Codex account), model lists and speed tests, web search and page fetching, requests forwarded to Cursor's official servers, Cursor account requests, license checks, update checks and pricing catalog checks, community price table downloads, and forwarding to the OTel export endpoint you originally configured. With "Manual" they go through the proxy you entered; with "Direct" they always connect directly, ignoring proxies from environment variables and the system. Local addresses always connect directly; Cursor connections that are not taken over locally and are passed straight through are not affected by this setting.`
      - ja-JP：`設定の「ネットワーク」にある送信プロキシは、VibeOne 自身が送るリクエストに適用されます：チャネルへのリクエスト（ローカル Codex アカウントを含む）、モデル一覧と速度テスト、Web 検索とページ取得、Cursor 公式へ転送するリクエスト、Cursor アカウントのリクエスト、ライセンス確認、アップデート確認と価格カタログ確認、コミュニティ価格表の取得、元々自分で設定していた OTel エクスポート先への転送。「手動」では入力したプロキシを経由し、「直接接続」では常に直接接続して、環境変数やシステムのプロキシも使いません。ローカルアドレスは常に直接接続します。ローカルで引き継がれずそのまま通過する Cursor の接続は、この設定の影響を受けません。`
      - ru-RU：`Исходящий прокси в разделе «Настройки › Сеть» действует на запросы, которые отправляет сам VibeOne: запросы к каналам (включая локальный аккаунт Codex), списки моделей и тесты скорости, веб-поиск и загрузка страниц, запросы, пересылаемые на официальные серверы Cursor, запросы аккаунта Cursor, проверка лицензии, проверка обновлений и каталога цен, загрузка таблицы цен сообщества, а также пересылка на адрес экспорта OTel, который вы настроили ранее. В режиме «Вручную» они идут через указанный вами прокси, в режиме «Напрямую» всегда подключаются напрямую, без прокси из переменных окружения и системы. Локальные адреса всегда подключаются напрямую; на соединения Cursor, которые не перехватываются локально и пропускаются напрямую, эта настройка не влияет.`
    - `950c936548cdf39c`
      - en-US：`At most once a day while “Auto-update community prices” is on (on by default), retried at most once an hour after a failure; when you click “Update now”`
      - ja-JP：`「コミュニティ価格を自動更新」がオンのとき（既定でオン）1 日に最大 1 回、失敗した場合は 1 時間に最大 1 回再試行。「今すぐ更新」をクリックしたとき`
      - ru-RU：`Не чаще раза в день, пока включено «Автообновление цен сообщества» (по умолчанию включено), после сбоя — повтор не чаще раза в час; когда вы нажимаете «Обновить сейчас»`
    - `51ea353aaf17d84f`
      - en-US：`A regular download request for the LiteLLM community price table, without the app version or device information`
      - ja-JP：`LiteLLM コミュニティ価格表をダウンロードする通常のリクエスト。アプリのバージョンや端末情報は含みません`
      - ru-RU：`Обычный запрос на загрузку таблицы цен сообщества LiteLLM, без версии приложения и сведений об устройстве`
    - `5ca70c3215c39833`
      - en-US：`Yes: turn off “Auto-update community prices” in “Settings › Usage”`
      - ja-JP：`可能：「設定 › 使用量」で「コミュニティ価格を自動更新」をオフにする`
      - ru-RU：`Да: выключите «Автообновление цен сообщества» в разделе «Настройки › Расход»`

    JSON 里英文译文中的直引号写成 `\"`（与旧条目一致）。改完后用下面的命令核对 id 集合：
    `node -e 'for (const l of ["en-US","ja-JP","ru-RU"]) { const m=require("./src/i18n/locales/"+l+".json"); const c=require("./src/i18n/generated/catalog.json").entries; const a=Object.keys(m).sort(), b=Object.keys(c).sort(); console.log(l, JSON.stringify(a)===JSON.stringify(b)) }'`
    预期三行都是 `true`。
  - `docs/release/usage-price-catalog.md`：
    - 第 3 行改成：`精选价格目录只随**已有 VibeOne 应用 release** 手动发布。应用启动与后台 agent 不检查精选目录的更新；用户只有点击“检查价格表更新”时才访问固定的 `jiji262/vibeone` latest-release API；装上新目录后，后台按新目录重算被修正的历史费用；计价纯函数不联网。LiteLLM 社区价格表是另一条通道，后台每天最多拉取一次、失败后每小时最多重试一次（设置 › 用量可关闭），见文末「LiteLLM 社区价格表」。`
    - 第 30 行末句 `不要把该 workflow 改成定时任务，也不要在应用启动时调用更新检查。` 改成：`不要把该 workflow 改成定时任务，也不要在应用启动时调用精选目录的更新检查（社区价格表的每日拉取不经过这条签名通道）。`
    - 文末追加：

````markdown
## LiteLLM 社区价格表

- 地址写死为 `https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`；重定向只允许 https 的 githubusercontent 域；走应用内出站代理；请求只带通用 User-Agent 与 If-None-Match，超时 30 秒，响应上限 16 MiB。
- 自动拉取每天最多一次，失败后至少隔一小时再试；设置 › 用量的「自动更新社区价格」可关闭，「立即更新」随时手动拉取。两者经定价维护 hook 串行执行，不与补价并发；后台工作正在跑时「立即更新」直接提示「社区价格表正在更新」，不排队。
- 「立即更新」失败时界面只显示三句之一：「无法连接社区价格表」（网络或 HTTP 失败）、「社区价格表未通过校验，已保留上次的副本」、「社区价格表正在更新」；真实原因写进 app.log。
- 副本存放在 `~/.vibeone/data/usage/community-prices.json`，元数据 `community-prices.meta.json`，锁 `community-prices.lock`。可用条目少于 50 条，或少于上次好副本（没有时用内置副本）的一半，就不替换，只记 app.log。
- 内置副本 `internal/usage/pricing/community/litellm-subset.json` 随二进制发布，附 BerriAI 的 MIT 声明 `internal/usage/pricing/community/NOTICE`（上游 `enterprise/` 目录另行授权，原表不在其中）。下载的好副本优先于内置副本，内置副本永远不会写回磁盘。发版前刷新：

```bash
SUBSET_DIR=$(mktemp -d)
curl -fsSL https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json -o "$SUBSET_DIR/full.json"
go run ./scripts/litellm-subset -in "$SUBSET_DIR/full.json" -out internal/usage/pricing/community/litellm-subset.json
go test ./internal/usage/pricing -run 'TestBundledCommunity' -count=1
rm -r "$SUBSET_DIR"
```
````

- [ ] **Step 4: 运行** `cd frontend && npm run build && npm test`。预期 PASS，其中 `netProxy.test.mjs` 与 `i18nLocales.test.mjs` 全绿。
- [ ] **Step 5: 提交**
  `git add README.md frontend/src/components/guide/NetworkList.vue frontend/src/components/settings/NetworkProxySection.vue frontend/tests/netProxy.test.mjs frontend/src/i18n docs/release/usage-price-catalog.md && git commit -m "docs(network): 联网清单与代理说明加入社区价格表拉取"`

---

### Batch 4 verification

```bash
cd "$(git rev-parse --show-toplevel)"   # 本批 worktree 的根目录,不要切到主仓库
test -z "$(gofmt -l internal/ scripts/)" && go vet ./internal/usage/... ./internal/app/ ./internal/bridge/ ./scripts/...
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
GOOS=linux   go build ./scripts/litellm-subset/
GOOS=windows go build ./internal/usage/pricing/ ./scripts/litellm-subset/
go test -race ./internal/usage/pricing ./internal/app -run 'Community|PricingMaintenance|Refresh|CatalogCheckReprice' -count=5
go test ./scripts/litellm-subset -count=1
wails3 generate bindings -f '' -clean=true
cd frontend && npm run build && npm test && cd ..
git diff --check
```
另外要汇总 Task 4.3、4.5、4.8、4.9、4.11 的变异检验输出（每条都必须先确认 `grep -c` 的替换生效，再看到 `go test` 变红），附在本批审查请求里。

### Open items for this batch

1. **独立 agent 进程的 RPC 不带错误原文**：`agent/server.go` 对所有业务错误只写 `{"error":{"code":"operation_failed"}}`，客户端得到 `RemoteError`。所以三句公开文案只在进程内客户端路径上原样到达界面。桌面应用用的就是这条路径（`internal/app/usage_desktop.go:65` 的 `newInProcessUsageClient`），本批不改 RPC 契约。若以后恢复独立 agent 进程，需要给这三句各加一个 RPC code，并在 `decodeRPCResponse` 里映射回 sentinel。
2. **社区表在 `pricingMode=current` 下没有近似披露**：当前价口径的投影经 `ResolveWithSources` 已含社区价，但 `PriceProjector` 不带来源，近似统计恒为 0（第 3 批的取舍）。第 5 批写明近似说明只作用于快照价口径；本批不改投影接口。
3. **手动更新与 service 的 30 秒预算**：下载超时与 `defaultMutationTimeout` 都是 30 秒，网络卡住时先到期的通常是 service 的 deadline。`communityUpdateError` 只对 `context.Canceled` 原样返回，带 `ErrCommunityFetchFailed` 的超时（含调用方 deadline）一律报「无法连接社区价格表」，所以用户看不到 `context deadline exceeded`。bridge 的上限是 35 秒，长于这两者。
4. **`usage_agent.go` 超 300 行是既有问题**：本批删掉 `repriceHook` 后它会变短，但仍超限。本批不顺手拆分。

---

## Batch 5: 界面：费用卡片近似与未定价、设置页三张列表、文案与翻译、真机前后对比

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用量页费用卡片如实区分三种状态:内置价精确、社区价近似、未定价。设置 › 用量 › 价格展示社区价格表状态、「自动更新社区价格」开关、「立即更新」按钮和三张模型清单。改写过时的价格表说明,补齐英日俄翻译。最后用真机用量库副本比较修复前后的费用与计数。

**Architecture:** Task 5.1–5.7 只改前端。费用卡片逻辑从已超长的 `usageLocalModel.js`(314 行)搬到新模块 `state/usageCostView.js`,分支只看数值与状态码。社区价的展示文案和清单规整放进新模块 `state/usagePricingView.js`。新组件 `components/settings/UsagePricingPanel.vue` 只负责展示和转发事件,读写仍由 `usageSettings.js` 的 store 承担。中文文案只在最后一步取用,因为打包后它们是 i18n 对象。凡是文案依赖的后端事实(下载地址、原因码、拉取频率、UA、代理、三种失败文案),都由测试直接读 Go 源码核对。Task 5.8 是收尾验证:在 `internal/usage/runtime` 加一个 env 门控的真机副本探针,只加测试,不改生产代码。

**Tech Stack:** Vue 3.5 `<script setup>`、Tailwind token(radius 归零、无阴影、语义色)、`node --test`、`vue/server-renderer`、静态 i18n 插件(`npm run build` 生成 catalog)、Go 1.25 `testing` + modernc sqlite(只读旁路连接)。

**前置依赖(Batch 1–4 已合入):**
- `usage.PriceCoverage` 新增 `approximateAttempts` / `approximateCostMicroUsd`(Batch 3)。两者是 `pricedAttempts` / `knownCostMicroUsd` 的子集,只统计 `cost_source='litellm'` 的行,而且只在快照价口径下统计。
- `usage.Settings.communityPriceAutoUpdate`,以及 `usage.SettingsUpdate` 接受该字段(Batch 4 Task 4.7)。
- `usage.PricingSettingsView` 新增 `communityTable {sha256, fetchedAt?, entries, autoUpdate}`(用内置副本时没有 `fetchedAt`)、`communityModels`、`priceMismatches`。`usage.UnknownModel` 新增 `count`(不带 omitempty)和 `reason`(带 omitempty)。见 Batch 4 Task 4.8。
- bridge 方法 `UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error)`。前端 `usageApi.updateCommunityPrices()`、`usageApi.test.mjs` 与 `usageBinding.test.mjs` 的方法清单都由 Batch 4 Task 4.10 改好,本批不再重复改。
- pricing 常量 `CommunityTableURL`(Batch 2),以及 `UnknownReasonNoPublicPrice = "no_public_price"` / `UnknownReasonOther = "other"`、`communityRefreshInterval`、`communityUserAgent`(Batch 4)。
- `frontend/tests/netProxy.test.mjs` 的 `const COMMUNITY_FETCH_FREQUENCY = "每天最多一次，失败后每小时最多重试一次";`(Batch 4 Task 4.12、19984a5):联网清单拉取频率的唯一出处,设置页说明必须原样包含这句。
- 「立即更新」失败时,publicError 会原样放行三种对外文案:「无法连接社区价格表」「社区价格表未通过校验，已保留上次的副本」「社区价格表正在更新」(Batch 4)。
- `RepriceStored(ctx, repo RepriceStore, scope RepriceScope) (int, error)`,其中 `RepriceScope{Corrections, Community}`(Batch 1 + Batch 3)。
- **核实情况(2026-10-09,Batch 2 合入后)**:在先后逐字落地了 Batch 3 与 Batch 4 Go 部分的 `git archive` 副本里,Task 5.1 Step 1 的 Go 侧 grep(第 1–6、9–11 条)全部按预期命中;Task 5.8 的两个测试文件按原文落地后 `go vet` 通过,`TestProbeSourceDirRejectsVibeOneDirectories` 通过,探针本体默认 `--- SKIP`。前端各 Task 只改前端,Batch 2 没有动前端,原文未变。所有命令都在本批 worktree 的根目录下执行(`cd "$(git rev-parse --show-toplevel)"`),不要切到主仓库。
- **核实情况(2026-10-09,Batch 3 合入后)**:Batch 3 合入的代码与计划逐字一致。在 feat/pricing-b3(478be61)的 `git archive` 副本里逐字落地 Batch 4 的 Go 部分(见 Batch 4 开头)后,Task 5.1 Step 1 的 11 条 grep 全部按预期:第 2 条输出 `1`,第 5 条打印的 `UnknownModel` 带 `json:"count"` 与 `json:"reason,omitempty"`,第 8 条两个文件各输出 `1`,第 11 条命中 `internal/app/usage_pricing_maintenance.go` 两处(`startupRepriceScope`、`catalogRepriceScope`)。Task 5.8 两个测试文件按原文落地后 `gofmt -l` 无输出、`go vet` 通过,`TestProbeSourceDirRejectsVibeOneDirectories` PASS,探针本体 `--- SKIP`,Step 4 的变异按预期变红后还原。核对时按 Batch 3 审查后对迁移 015 探针的同一修正,把 Task 5.8 的副本守护改成按整段、不区分大小写比对 `.vibeone`(macOS 默认的 APFS 上 `.VibeOne` 就是 live 目录,`EvalSymlinks` 不会把大小写规范化),守护测试补了 `.VibeOne`、`.VIBEONE` 必须拒绝与 `.vibeone-copy` 必须放行两类用例,Step 4 补了两条变异,均已在副本里跑过并被杀死。前端 Task 5.2–5.7 只改前端,Batch 3 没有动前端,原文未变。
- **核实情况(2026-10-09,Batch 4 合入后,基于 b5888b2)**:Batch 4 改过的前端文件(`usageApi.js`、`usageApi.test.mjs`、`usageBinding.test.mjs`、`netProxy.test.mjs`、`NetworkList.vue`、`NetworkProxySection.vue`、i18n)里,本批只在 `usageBinding.test.mjs` 末尾追加,其余文件本批不改;本批按行号或原文改的 `usageLocalModel.js`、`usageLocalModel.test.mjs`、`UsageLocal.vue`、`usageSettingsView.js`、`usageSettings.js`、`UsageSettingsSection.vue`、`usageSettingsSection.test.mjs` 在 Batch 4 里都没动过,行号与原文仍然命中。在 b5888b2 的 `git archive` 副本里不加任何桩,按本批原文逐字落地 Task 5.1–5.8:Task 5.1 Step 1 的 11 条 grep 全部按预期(第 2 条输出 `1`,第 8 条两个文件各 `1`,第 11 条命中 `startupRepriceScope`、`catalogRepriceScope` 两处);每处「原为 / 替换为 / 之后加」的原文都恰好命中一次;各 Task 的「运行,确认通过」全部 PASS,`usageLocalModel.js` 为 298 行、`usageSettings.js` 为 196 行且 `createServiceActions` 为 37 行;Task 5.5 Step 4 只有写明的那一条旧断言失败;Task 5.1、5.2、5.4(三条)、5.5、5.8(含两条脚本变异)的变异全部按写明的信息变红;Task 5.7 的 `diff.mjs` 输出 `added 36, removed 2`、`fill.mjs` 输出 `filled 36 sources`,再次构建五个文件 `shasum -c` 全部 `OK`;Task 5.8 两个文件 111 / 263 行,`gofmt -l` 无输出、`go vet` 通过,守护测试 PASS、探针默认 `--- SKIP`,另把环境变量指向只含一个空 `usage.db` 的临时目录跑过一次探针本体(不是真机库),日志打出「精选表 2026-10-09;社区价格表内置副本 litellm:47a6e582db37,135 个模型」并 PASS。Batch 5 verification:`go build ./...`、linux / windows 跨编译通过;`go test ./...` 只有 `internal/usage/collector/claude` 的 `TestFactsOnlyScanEmitsNoRawEvidence`、`TestRawEvidenceContainsSensitiveTextButStructuredFactsDoNot` 失败(在未改动的副本上同样失败,在 worktree 里通过,与本批无关);`npm run build` 后 `npm test` 514 条全部通过,`git status --short frontend/src/i18n` 无输出,`下次启动补齐` 已无残留,`git diff --check` 无输出。核对中只改了文字:Task 5.1 对 `usageApi.test.mjs` 标题行号(现为第 49 行)与 `usageBinding.test.mjs` 方法清单行号(第 5-27 行)的描述;Task 5.3 的 import 改放到 `usageDashboard.js` 那一行之前(原写「第 16 行之前…保持字母序」,实际不是字母序;改后同样在副本里通过测试与 `build:dev`);本批 Open items 第 2 条写明 Batch 4 哨兵的实际位置。代码块一字未改。副本已删除。

---

### Task 5.1: 前置核对、重新生成绑定、钉住生成的 model 字段

**Files:**
- Modify: `frontend/tests/usageBinding.test.mjs`(只在末尾追加两条守护;第 5-27 行的方法清单与第 29 行的计数标题已由 Batch 4 修改,本批不动)
- Generated(gitignored,不提交): `frontend/bindings/**`

**Interfaces:**
- Consumes: Batch 3/4 的 Go 字段与方法;Batch 4 已加的 `usageApi.updateCommunityPrices()`。
- Produces: 无新导出;两条生成 model 的守护测试。

- [ ] **Step 1: 核对 Batch 1–4 的 Go 字段、常量与 Batch 4 的前端改动都已存在**

```bash
cd "$(git rev-parse --show-toplevel)"
grep -n 'json:"approximateAttempts"\|json:"approximateCostMicroUsd"' internal/usage/query.go
grep -n 'approximateAttemptCondition = ' -A1 internal/usage/store/*.go | grep -c CostSourceCommunity
grep -n 'communityPriceAutoUpdate' internal/usage/types.go internal/usage/settings_update.go
grep -n 'json:"communityTable"\|json:"communityModels"\|json:"priceMismatches"\|json:"fetchedAt,omitempty"' internal/usage/pricing.go
sed -n '/^type UnknownModel struct/,/^}/p' internal/usage/pricing.go
grep -n 'func (service \*UsageService) UpdateUsageCommunityPrices() (usage.CommunityPriceUpdateResult, error)' internal/bridge/usage_community.go
grep -n 'updateCommunityPrices: () => invoke("UpdateUsageCommunityPrices")' frontend/src/services/usageApi.js
grep -c '"UpdateUsageCommunityPrices"' frontend/tests/usageBinding.test.mjs frontend/tests/usageApi.test.mjs
grep -rnE '(CommunityTableURL|UnknownReasonNoPublicPrice|UnknownReasonOther|communityUserAgent|communityRefreshInterval) *=' internal/usage/pricing/ --include='*.go' | grep -v _test.go
grep -rn '"无法连接社区价格表"\|"社区价格表未通过校验，已保留上次的副本"\|"社区价格表正在更新"' internal/usage/ --include='*.go' | grep -v _test.go
grep -rn 'RepriceScope{Corrections: true, Community: true}' internal/app/ --include='*.go' | grep -v _test.go
```

Expected:
- 第 1、3、4、6、7 条:每条至少命中一行。`settings_update.go` 的 `strictJSONObject(...)` 调用里含 `"communityPriceAutoUpdate"`。
- 第 2 条输出 `1`,说明近似只统计社区价行。
- 第 5 条打印的 `UnknownModel` 结构体里有 `json:"count"`(没有 omitempty)和 `json:"reason,omitempty"`。
- 第 8 条两个文件各输出 `1`(Batch 4 Task 4.10:`usageApi.test.mjs` 第 28 行之后多了用例,标题(现第 49 行)改成「19 个方法」;`usageBinding.test.mjs` 标题改成「21 个服务方法」)。
- 第 9 条五个常量都命中。
- 第 10 条三句文案都命中。
- 第 11 条至少两处:启动补价一处,「检查价格表」装上新表后的后台补价一处(Batch 4 owns)。

任一条不符合预期就停下,回到对应批次补齐。不要在前端绕过:严格解码会拒掉整个请求,文案也会和代码脱节。

- [ ] **Step 2: 重新生成绑定**

```bash
cd "$(git rev-parse --show-toplevel)" && wails3 generate bindings -f '' -clean=true
grep -c "export function UpdateUsageCommunityPrices" frontend/bindings/cursor/internal/bridge/usageservice.js
```

Expected: 最后一条输出 `1`。

- [ ] **Step 3: 写守护测试** — `frontend/tests/usageBinding.test.mjs` 末尾追加

```js
test("生成的 PriceCoverage model 带社区价近似的次数与金额", async () => {
  const { PriceCoverage } = await import("../bindings/cursor/internal/usage/models.js");
  const coverage = PriceCoverage.createFrom({});
  assert.equal(coverage.approximateAttempts, 0);
  assert.equal(coverage.approximateCostMicroUsd, 0);
});

test("生成的设置 model 带社区价自动更新开关,价格视图带社区表与三张清单,未定价条目带次数", async () => {
  const { PricingSettingsView, Settings, UnknownModel } = await import("../bindings/cursor/internal/usage/models.js");
  assert.equal("communityPriceAutoUpdate" in Settings.createFrom({}), true);
  const view = PricingSettingsView.createFrom({});
  for (const field of ["communityTable", "communityModels", "priceMismatches", "unknownModels"]) {
    assert.equal(field in view, true, `PricingSettingsView 缺 ${field}`);
  }
  assert.equal(UnknownModel.createFrom({ model: "m" }).count, 0);
});
```

- [ ] **Step 4: 运行**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageBinding.test.mjs tests/usageApi.test.mjs
```

Expected: 全部 PASS。两条新测试是守护:Step 2 已按 Batch 3/4 的 Go 字段生成了绑定,所以直接通过。它们只在 Go 字段改名或加上 `omitempty` 时变红(Wails v3 对带 omitempty 的字段不设默认值)。

- [ ] **Step 5: 变异检验(确认守护会红),然后恢复生成物**

```bash
cd "$(git rev-parse --show-toplevel)/frontend"
sed -i '' 's/this\["approximateAttempts"\] = 0;/void 0;/' bindings/cursor/internal/usage/models.js
node --test tests/usageBinding.test.mjs; echo "exit=$?"
cd .. && wails3 generate bindings -f '' -clean=true
cd frontend && node --test tests/usageBinding.test.mjs; echo "exit=$?"
```

Expected: 第一次运行时「生成的 PriceCoverage model…」FAIL,输出 `exit=1`。重新生成后再跑,`exit=0`。

- [ ] **Step 6: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/tests/usageBinding.test.mjs
git commit -m "test(usage-ui): 钉住生成绑定里的社区价近似与清单字段"
```

---

### Task 5.2: 费用卡片视图模型 `usageCostView.js`

**Files:**
- Create: `frontend/src/state/usageCostView.js`
- Modify: `frontend/src/state/usageLocalModel.js`。第 5 行之后加 import;删除第 93-107 行(`partialCostView` 及其后的空行);改写第 108-125 行(`localKpiRows`)。文件从 314 行降到 298 行。
- Create: `frontend/tests/usageCostView.test.mjs`
- Modify: `frontend/tests/usageLocalModel.test.mjs`。第 136-162 行的两条旧部分定价测试改用新字段。

**Interfaces:**
- Consumes: dashboard 载荷 `knownCostMicroUsd: number`、`priceCoverage: {pricedAttempts, totalAttempts, approximateAttempts, approximateCostMicroUsd}`;`formatMoney(value)`(usageFormat.js)。
- Produces:
  - `export const COST_STATES = { exact, approximate, partial, unpriced }`
  - `export function costCardView(kpi, pricing): null | { state, value, details: string[], detailTone, note }`
  - `export function kpiCostFields(view): { costState, details, detailTone, note }`
  - `export function kpiCostState(rows): string`
  - `export function scanCompletionMessage(costState): string`
  - `localKpiRows(kpis, pricing)` 的每一格改为 `{ key, label, value, tone, costState, details, detailTone, note }`,删去 `partial` 和 `detail`
- 口径:近似披露只覆盖快照价口径。`pricingMode=current` 时后端不带价格来源,`approximate*` 恒为 0,卡片会显示成精确值。界面目前没有任何入口切到 current:只有 `usageQuery.js` 的白名单认这个值,手写路由 query 才会走到。下面有一条测试钉住这一点。

- [ ] **Step 1: 写失败测试** — `frontend/tests/usageCostView.test.mjs`

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync, readdirSync } from "node:fs";
import { COST_STATES, costCardView, kpiCostFields, kpiCostState, scanCompletionMessage } from "../src/state/usageCostView.js";
import { localKpiRows } from "../src/state/usageLocalModel.js";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const SRC_DIR = new URL("../src/", import.meta.url);
const CHINESE_COMPARISON = /(?:===|!==|case)\s*["'`][^"'`\n]*[一-鿿]/;

function costRow(kpi, pricing) {
  return localKpiRows([{ key: "estimated_cost_micro_usd", ...kpi }], pricing)[0][0];
}

test("全部按内置价定价:精确值,无明细与说明", () => {
  const cost = costRow({ value: 1_234_000, known: true }, {
    knownCostMicroUsd: 1_234_000,
    priceCoverage: { pricedAttempts: 10, totalAttempts: 10, approximateAttempts: 0, approximateCostMicroUsd: 0 },
  });
  assert.equal(cost.costState, COST_STATES.exact);
  assert.equal(cost.value, "$1.23");
  assert.deepEqual(cost.details, []);
  assert.equal(cost.note, "");
});

test("全部已定价但含社区价:金额为精确+近似之和,明细写出近似部分,用费用色", () => {
  const cost = costRow({ value: 5_000_000, known: true }, {
    knownCostMicroUsd: 5_000_000,
    priceCoverage: { pricedAttempts: 10, totalAttempts: 10, approximateAttempts: 4, approximateCostMicroUsd: 1_250_000 },
  });
  assert.equal(cost.costState, COST_STATES.approximate);
  assert.equal(cost.value, "$5.00");
  assert.deepEqual(cost.details, ["其中 $1.25 按社区价估算"]);
  assert.equal(cost.detailTone, "text-cost-ink");
  assert.match(cost.note, /LiteLLM 社区价格表/);
  assert.doesNotMatch(cost.note, /下限/);
});

test("仍有未定价且含社区价:≥ 下限,明细先写近似再写未定价次数,用警示色", () => {
  const cost = costRow({ value: 0, known: false }, {
    knownCostMicroUsd: 4_630_000,
    priceCoverage: { pricedAttempts: 116, totalAttempts: 27_504, approximateAttempts: 40, approximateCostMicroUsd: 300_000 },
  });
  assert.equal(cost.costState, COST_STATES.partial);
  assert.equal(cost.value, "≥$4.63");
  assert.deepEqual(cost.details, ["其中 $0.30 按社区价估算", "未定价 27,388 次"]);
  assert.equal(cost.detailTone, "text-warn-ink");
  assert.match(cost.note, /下限/);
  assert.match(cost.note, /LiteLLM 社区价格表/);
});

test("仍有未定价、没有社区价:明细只写未定价次数,说明不提社区价", () => {
  const cost = costRow({ value: 0, known: false }, {
    knownCostMicroUsd: 16_931_440_000,
    priceCoverage: { pricedAttempts: 105_796, totalAttempts: 106_187 },
  });
  assert.deepEqual(cost.details, ["未定价 391 次"]);
  assert.match(cost.note, /完整费用的下限/);
  assert.doesNotMatch(cost.note, /LiteLLM/);
});

test("后端给的近似次数不是数字时按 0 处理,不凭空冒出近似明细", () => {
  const view = costCardView({ known: true }, { priceCoverage: { pricedAttempts: 3, totalAttempts: 3, approximateAttempts: "x" } });
  assert.equal(view.state, COST_STATES.exact);
  assert.deepEqual(view.details, []);
  assert.equal(costCardView(undefined, {}), null);
  assert.deepEqual(kpiCostFields(null), { costState: "", details: [], detailTone: "", note: "" });
});

test("非费用格不带费用字段", () => {
  const rows = localKpiRows([{ key: "tokens", value: 10, known: true }], {});
  const tokens = rows.flat().find((kpi) => kpi.key === "tokens");
  assert.deepEqual([tokens.costState, tokens.details, tokens.detailTone, tokens.note], ["", [], "", ""]);
});

test("完成横幅按状态码选文案:含近似时不说「精确值」", () => {
  const rows = (state) => [[{ key: "tokens" }, { key: "estimated_cost_micro_usd", costState: state }]];
  assert.equal(kpiCostState(rows(COST_STATES.approximate)), COST_STATES.approximate);
  assert.equal(kpiCostState([]), "");
  const exact = scanCompletionMessage(COST_STATES.exact);
  assert.match(exact, /精确值/);
  assert.doesNotMatch(scanCompletionMessage(COST_STATES.approximate), /精确值/);
  assert.match(scanCompletionMessage(COST_STATES.approximate), /社区价估算/);
  assert.match(scanCompletionMessage(COST_STATES.partial), /费用下限/);
  assert.match(scanCompletionMessage(COST_STATES.unpriced), /「—」/);
  assert.equal(scanCompletionMessage(""), exact);
  assert.equal(new Set(Object.values(COST_STATES).map(scanCompletionMessage)).size, 4);
});

test("费用视图只按数值与状态码分支,不拿中文文案做比较", () => {
  for (const path of ["../src/state/usageCostView.js", "../src/state/usageLocalModel.js"]) {
    assert.doesNotMatch(read(path), CHINESE_COMPARISON, path);
  }
});

// 近似披露只在快照价口径成立:current 口径下后端不带价格来源,approximate* 恒为 0。
// 界面目前没有任何入口把 pricingMode 设成 current(只有 usageQuery.js 的白名单认这个值);
// 谁要加入口,这条会红,提醒先给 current 口径补上价格来源。
test("界面没有切到 current 计价口径的入口", () => {
  const files = readdirSync(SRC_DIR, { recursive: true })
    .filter((file) => /\.(?:js|vue)$/.test(file) && !file.startsWith("i18n"))
    .filter((file) => /["'`]current["'`]/.test(readFileSync(new URL(file, SRC_DIR), "utf8")));
  assert.deepEqual(files, ["state/usageQuery.js"]);
});
```

`frontend/tests/usageLocalModel.test.mjs`:把第 136-162 行的两条测试(「部分定价时显示已知费用下限与覆盖率…」和「空区间或完全未定价时…」)整体替换为:

```js
test("部分定价时显示已知费用下限与未定价次数，不伪装成完整总价", () => {
  const rows = localKpiRows([
    { key: "estimated_cost_micro_usd", value: 16_931_440_000, known: false },
  ], {
    knownCostMicroUsd: 16_931_440_000,
    priceCoverage: { pricedAttempts: 105_796, totalAttempts: 106_187 },
  });
  const cost = rows[0][0];
  assert.equal(cost.costState, "partial");
  assert.match(cost.value, /^≥\$16,?931\.44$/);
  assert.deepEqual(cost.details, ["未定价 391 次"]);
  assert.match(cost.note, /完整费用的下限/);
});

test("空区间或完全未定价时保持费用未知，不显示虚假的零元下限", () => {
  for (const priceCoverage of [
    { pricedAttempts: 0, totalAttempts: 0 },
    { pricedAttempts: 0, totalAttempts: 12 },
  ]) {
    const cost = localKpiRows([
      { key: "estimated_cost_micro_usd", value: 0, known: false },
    ], { knownCostMicroUsd: 0, priceCoverage })[0][0];
    assert.equal(cost.value, "—");
    assert.equal(cost.costState, "unpriced");
    assert.deepEqual(cost.details, []);
  }
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCostView.test.mjs tests/usageLocalModel.test.mjs
```

Expected: `usageCostView.test.mjs` 报 `ERR_MODULE_NOT_FOUND ... src/state/usageCostView.js`;`usageLocalModel.test.mjs` 中改写过的两条失败,`cost.costState` 为 `undefined`。

- [ ] **Step 3: 最小实现** — 新建 `frontend/src/state/usageCostView.js`

```js
// 用量页「预估费用」卡片的视图模型:金额 = 内置价精确 + 社区价近似(两者都已计入 knownCostMicroUsd,
// approximate* 是其中按社区价定出的子集,只在快照价口径下由后端统计),仍有未定价调用时金额前加「≥」作下限。
// 口径限制:pricingMode=current 时后端不带价格来源,approximate* 恒为 0,本卡片会显示为精确值;
// 界面没有切到 current 的入口(usageCostView.test.mjs 钉住),新增入口前先给 current 口径补上来源。
// 分支只看数值与状态码,中文文案最后一步才取:打包后中文字面量是 i18n 对象,拿来比较在应用里不成立。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载。
import { formatMoney } from "./usageFormat.js";

export const COST_STATES = Object.freeze({
  exact: "exact",
  approximate: "approximate",
  partial: "partial",
  unpriced: "unpriced",
});

const COST_KPI_KEY = "estimated_cost_micro_usd";
const MICRO_USD_PER_USD = 1e6;
const COUNT_FORMAT = new Intl.NumberFormat("en-US");
const NOTE_PARTIAL = "部分自定义或未知模型尚未配置价格；当前金额只统计已定价调用，是完整费用的下限。";
const NOTE_APPROXIMATE = "内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。";
const NOTE_PARTIAL_APPROXIMATE =
  "部分模型还没有价格，当前金额是完整费用的下限；内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。";
const COMPLETION_MESSAGES = {
  [COST_STATES.exact]: "统计完成，数字已是精确值；之后每次启动只增量扫描变化的文件。",
  [COST_STATES.approximate]: "统计完成；部分费用按社区价估算，标为近似。之后每次启动只增量扫描变化的文件。",
  [COST_STATES.partial]: "扫描结果已刷新；未定价模型继续以费用下限标注。",
  [COST_STATES.unpriced]: "扫描结果已刷新；还没有价格的模型费用显示为「—」。",
};

function wholeCount(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : 0;
}

function money(microUsd) {
  return formatMoney(microUsd / MICRO_USD_PER_USD);
}

function coverageOf(pricing) {
  const coverage = pricing?.priceCoverage || {};
  const priced = wholeCount(coverage.pricedAttempts);
  return {
    known: Number(pricing?.knownCostMicroUsd),
    priced,
    unpriced: Math.max(0, wholeCount(coverage.totalAttempts) - priced),
    approximateAttempts: wholeCount(coverage.approximateAttempts),
    approximateCost: wholeCount(coverage.approximateCostMicroUsd),
  };
}

// 明细逐段返回,模板逐段渲染:拼成一个字符串会在切换语言时冻结译文。
function costDetails(coverage) {
  const details = [];
  if (coverage.approximateAttempts > 0) details.push(`其中 ${money(coverage.approximateCost)} 按社区价估算`);
  if (coverage.unpriced > 0) details.push(`未定价 ${COUNT_FORMAT.format(coverage.unpriced)} 次`);
  return details;
}

function plainView(state) {
  return { state, value: "", details: [], detailTone: "", note: "" };
}

// 一次都没定价或区间为空时不给下限:显示 $0.00 会被读成「没花钱」。
function partialView(coverage) {
  if (!Number.isFinite(coverage.known) || coverage.known < 0 || coverage.priced <= 0 || coverage.unpriced <= 0) {
    return plainView(COST_STATES.unpriced);
  }
  return {
    state: COST_STATES.partial,
    value: `≥${money(coverage.known)}`,
    details: costDetails(coverage),
    detailTone: "text-warn-ink",
    note: coverage.approximateAttempts > 0 ? NOTE_PARTIAL_APPROXIMATE : NOTE_PARTIAL,
  };
}

// costCardView:费用 KPI 的覆盖说明;value 为空串时沿用普通 KPI 文本(精确值或「—」)。
export function costCardView(kpi, pricing) {
  if (!kpi) return null;
  const coverage = coverageOf(pricing);
  if (kpi.known === false) return partialView(coverage);
  if (coverage.approximateAttempts <= 0) return plainView(COST_STATES.exact);
  return {
    state: COST_STATES.approximate,
    value: "",
    details: costDetails(coverage),
    detailTone: "text-cost-ink",
    note: NOTE_APPROXIMATE,
  };
}

// kpiCostFields:localKpiRows 每格都带的费用字段;非费用格传 null,得到全空的字段。
export function kpiCostFields(view) {
  return { costState: view?.state || "", details: view?.details || [], detailTone: view?.detailTone || "", note: view?.note || "" };
}

export function kpiCostState(rows) {
  for (const row of Array.isArray(rows) ? rows : []) {
    const cost = (Array.isArray(row) ? row : []).find((kpi) => kpi?.key === COST_KPI_KEY);
    if (cost) return cost.costState || "";
  }
  return "";
}

// 扫描完成横幅的说明:含近似费用时不能再说「数字已是精确值」。
export function scanCompletionMessage(costState) {
  return COMPLETION_MESSAGES[costState] || COMPLETION_MESSAGES[COST_STATES.exact];
}
```

`frontend/src/state/usageLocalModel.js`:在第 5 行 `import { formatDuration, formatMoney, formatTokens } from "./usageFormat.js";` 之后加一行:

```js
import { costCardView, kpiCostFields } from "./usageCostView.js";
```

删除第 93-107 行,也就是整段 `function partialCostView(kpi, pricing) { ... }` 和它后面的空行。再把 `localKpiRows`(原第 108-125 行)整体替换为:

```js
export function localKpiRows(kpis, pricing = {}) {
  const byKey = Object.create(null);
  for (const kpi of Array.isArray(kpis) ? kpis : []) {
    if (kpi && typeof kpi.key === "string") byKey[kpi.key] = kpi;
  }
  return KPI_ROWS.map((row) => row.map((key) => {
    const cost = key === "estimated_cost_micro_usd" ? costCardView(byKey[key], pricing) : null;
    return {
      key,
      label: KPI_LABELS[key],
      value: cost?.value || kpiText(key, byKey[key]),
      tone: KPI_TONES[key] || "text-ink",
      ...kpiCostFields(cost),
    };
  }));
}
```

- [ ] **Step 4: 运行,确认通过**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCostView.test.mjs tests/usageLocalModel.test.mjs tests/usageScanModel.test.mjs && wc -l src/state/usageLocalModel.js
```

Expected: 全部 PASS,`usageScanModel` 的 `scanSkeletonActive` 只读 `kpi.value`,不受影响。`wc` 输出 `298`。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/state/usageCostView.js frontend/src/state/usageLocalModel.js frontend/tests/usageCostView.test.mjs frontend/tests/usageLocalModel.test.mjs
git commit -m "feat(usage-ui): 费用卡片区分社区价近似与未定价"
```

- [ ] **Step 6: 变异检验(提交后进行,确认测试真在守护近似明细)**

```bash
cd "$(git rev-parse --show-toplevel)/frontend"
sed -i '' 's/if (coverage.approximateAttempts > 0) details.push/if (false) details.push/' src/state/usageCostView.js
node --test tests/usageCostView.test.mjs; echo "exit=$?"
git checkout -- src/state/usageCostView.js
```

Expected: 「全部已定价但含社区价」和「仍有未定价且含社区价」两条 FAIL,输出 `exit=1`。还原后 `git status --short frontend/src` 无输出。

---

### Task 5.3: 用量页渲染明细段与如实的完成文案

**Files:**
- Modify: `frontend/src/views/UsageLocal.vue`:第 15 行之前加 import,替换第 37-39 行(`scanCompletionText`)和第 250 行(明细行)
- Modify: `frontend/tests/usageCostView.test.mjs`(末尾追加一条静态守护)

**Interfaces:**
- Consumes: `kpiCostState(rows)`、`scanCompletionMessage(state)`;`localKpiRows` 的 `details` / `detailTone` / `note`。
- Produces: 无新导出。

- [ ] **Step 1: 写失败测试** — `frontend/tests/usageCostView.test.mjs` 末尾追加

```js
test("用量页按状态码选完成文案,明细逐段渲染,不再读已删除的 partial/detail 字段", () => {
  const source = read("../src/views/UsageLocal.vue");
  assert.match(source, /scanCompletionMessage\(kpiCostState\(kpiRows\.value\)\)/);
  assert.match(source, /v-for="\(part, index\) in kpi\.details"/);
  assert.match(source, /:class="kpi\.detailTone"/);
  assert.doesNotMatch(source, /kpi\.partial|kpi\.detail\b/);
  assert.doesNotMatch(source, /数字已是精确值/);
  assert.doesNotMatch(source, CHINESE_COMPARISON);
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCostView.test.mjs
```

Expected: 新测试 FAIL,报 `The input did not match the regular expression /scanCompletionMessage\(kpiCostState.../`。

- [ ] **Step 3: 最小实现** — `frontend/src/views/UsageLocal.vue`

在第 15 行 `import { scanRequest, transportFilter } from "@/state/usageDashboard.js";` 之前加一行,让 `@/state/` 下的三个 import 按路径字母序排列(`usageCostView` < `usageDashboard` < `usageLocalModel`):

```js
import { kpiCostState, scanCompletionMessage } from "@/state/usageCostView.js";
```

第 37-39 行原为:

```js
const scanCompletionText = computed(() => kpiRows.value.some((row) => row.some((kpi) => kpi.partial))
  ? "扫描结果已刷新；未定价模型继续以费用下限标注。"
  : "统计完成，数字已是精确值；之后每次启动只增量扫描变化的文件。");
```

替换为:

```js
// 完成横幅按费用卡片的状态码选文案:含社区价近似时不能再说「已是精确值」。
const scanCompletionText = computed(() => scanCompletionMessage(kpiCostState(kpiRows.value)));
```

第 250 行原为:

```vue
        <span v-if="kpi.partial" class="font-num text-[11px] text-warn-ink">{{ kpi.detail }}</span>
```

替换为:

```vue
        <span v-if="kpi.details.length" class="font-num text-[11px]" :class="kpi.detailTone">
          <template v-for="(part, index) in kpi.details" :key="index"><span v-if="index"> · </span>{{ part }}</template>
        </span>
```

- [ ] **Step 4: 运行,确认通过**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCostView.test.mjs && npm run build:dev && git checkout -- src/i18n
```

Expected: 测试 PASS;`build:dev` 成功,说明模板能编译。`build:dev` 带 `--scan`,会改写 `src/i18n`,本任务不提交这些改动,所以最后用 `git checkout` 还原。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/views/UsageLocal.vue frontend/tests/usageCostView.test.mjs
git commit -m "feat(usage-ui): 用量页按费用状态渲染明细与完成文案"
```

---

### Task 5.4: 社区价展示文案与三张清单 `usagePricingView.js`,改写价格表说明

**Files:**
- Create: `frontend/src/state/usagePricingView.js`
- Modify: `frontend/src/state/usageSettingsView.js`:第 24-26 行的注释与 `PRICE_CATALOG_NOTE`
- Create: `frontend/tests/usagePricingView.test.mjs`

**Interfaces:**
- Consumes: `settings.pricing.communityTable {sha256, fetchedAt?, entries}`(在用内置副本时没有 `fetchedAt`);`unknownModels [{provider, model, count, reason}]`,其中 reason 取 `no_public_price` | `other`;`communityModels [{provider, model, count}]`;`priceMismatches [{provider, model, catalogRates, communityRates}]`,rates 为 `usage.PriceRates` 形状;`usage.CommunityPriceUpdateResult` 只读 `updated`。会读 Go 源码的 `CommunityTableURL`、`UnknownReasonNoPublicPrice`、`UnknownReasonOther`、`communityRefreshInterval`、`communityUserAgent`、`netproxy.NewHTTPClient(`,以及 `tests/netProxy.test.mjs` 的 `COMMUNITY_FETCH_FREQUENCY`。
- Produces:
  - `export const COMMUNITY_AUTO_UPDATE_NOTE, UNKNOWN_MODELS_NOTE, COMMUNITY_MODELS_NOTE, PRICE_MISMATCH_NOTE`
  - `export function communityTableText(table): string`
  - `export function communityUpdateResultText(result): string`
  - `export function unknownModelRows(models): {key, model, countText, reasonText}[]`
  - `export function communityModelRows(models): {key, model, countText}[]`
  - `export function rateSummary(rates): string`
  - `export function priceMismatchRows(items): {key, model, catalogText, communityText}[]`
  - `usageSettingsView.PRICE_CATALOG_NOTE`(改写文案,名字不变)

- [ ] **Step 1: 写失败测试** — `frontend/tests/usagePricingView.test.mjs`

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync, readdirSync } from "node:fs";
import {
  COMMUNITY_AUTO_UPDATE_NOTE,
  COMMUNITY_MODELS_NOTE,
  communityModelRows,
  communityTableText,
  communityUpdateResultText,
  priceMismatchRows,
  rateSummary,
  unknownModelRows,
} from "../src/state/usagePricingView.js";
import { PRICE_CATALOG_NOTE } from "../src/state/usageSettingsView.js";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const PRICING_DIR = new URL("../../internal/usage/pricing/", import.meta.url);
const SHA = "0123456789abcdef".repeat(4);
const CHINESE_COMPARISON = /(?:===|!==|case)\s*["'`][^"'`\n]*[一-鿿]/;

// 从 Go 源码取事实,让文案与代码绑在一起(范式:onboardingCopy.test.mjs)。
function goPricingSource() {
  return readdirSync(PRICING_DIR)
    .filter((file) => file.endsWith(".go") && !file.endsWith("_test.go"))
    .map((file) => readFileSync(new URL(file, PRICING_DIR), "utf8"))
    .join("\n");
}

function goStringConstant(name) {
  return goPricingSource().match(new RegExp(`\\b${name}\\s*=\\s*"([^"]+)"`))?.[1] || "";
}

test("社区价格表状态:版本取 sha256 前 12 位,写条目数与上次成功时间", () => {
  const text = communityTableText({ sha256: SHA, fetchedAt: "2026-10-09T02:00:00Z", entries: 812 });
  assert.match(text, /^版本 0123456789ab · 812 个模型 · 上次成功更新 \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
});

test("没有 fetchedAt 即在用随应用附带的副本;读不到表时直说", () => {
  assert.equal(communityTableText({ sha256: SHA, entries: 640 }), "版本 0123456789ab · 640 个模型 · 尚未下载，使用随应用附带的副本");
  assert.equal(communityTableText(null), "还没有读到社区价格表");
  assert.equal(communityTableText({ sha256: "", entries: 3 }), "还没有读到社区价格表");
});

test("立即更新的结果:有变化说会在后台重算,没变化说已是最新", () => {
  assert.equal(communityUpdateResultText(null), "");
  assert.match(communityUpdateResultText({ updated: true, entries: 812 }), /已更新.*后台重算/);
  assert.equal(communityUpdateResultText({ updated: false }), "社区价格表已是最新");
});

test("未定价清单按调用次数从多到少;原因码与 Go 侧一致,意外代码原样带出", () => {
  assert.equal(goStringConstant("UnknownReasonNoPublicPrice"), "no_public_price");
  assert.equal(goStringConstant("UnknownReasonOther"), "other");
  const rows = unknownModelRows([
    { provider: "openai", model: "codex-auto-review", count: 2033, reason: "other" },
    { provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" },
    { provider: "openai", model: "legacy-model", count: 7, reason: "future_reason" },
    { model: "future-model" },
    { provider: "openai", model: "" },
  ]);
  assert.deepEqual(rows.map((row) => [row.model, row.countText, row.reasonText]), [
    ["gpt-5.3-codex-spark", "5,874 次调用", "无公开 API 价格"],
    ["codex-auto-review", "2,033 次调用", "其他"],
    ["legacy-model", "7 次调用", "其他：future_reason"],
    ["future-model", "", ""],
  ]);
  assert.equal(new Set(rows.map((row) => row.key)).size, rows.length);
});

test("社区价清单写调用次数;同名模型出现两次 key 也不重复", () => {
  const rows = communityModelRows([
    { provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 },
    { provider: "anthropic", model: "claude-sonnet-5-5", count: 3 },
  ]);
  assert.deepEqual(rows.map((row) => row.countText), ["1,020 次调用", "3 次调用"]);
  assert.equal(new Set(rows.map((row) => row.key)).size, 2);
});

test("不一致清单列出两边费率,缺的分量不写", () => {
  assert.equal(rateSummary({ input: "5", cacheRead: "0.5", cacheWrite: "6.25", cacheWrite5m: null, output: "30", tool: "10" }),
    "输入 $5 · 缓存读 $0.5 · 缓存写 $6.25 · 输出 $30");
  const [row] = priceMismatchRows([{
    provider: "openai", model: "gpt-5.6-sol",
    catalogRates: { input: "5", output: "30" },
    communityRates: { input: "4", cacheWrite1h: "8", output: "20" },
  }]);
  assert.equal(row.model, "gpt-5.6-sol");
  assert.equal(row.catalogText, "内置：输入 $5 · 输出 $30");
  assert.equal(row.communityText, "社区：输入 $4 · 1 小时缓存写 $8 · 输出 $20");
});

test("自动更新说明的域名与 Go 侧社区表地址一致,并写明频率与可关闭", () => {
  const url = goStringConstant("CommunityTableURL");
  assert.ok(url, "internal/usage/pricing 里找不到 CommunityTableURL");
  assert.ok(COMMUNITY_AUTO_UPDATE_NOTE.includes(new URL(url).host), "说明里的域名与实际下载地址不一致");
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /关闭后/);
  assert.match(COMMUNITY_MODELS_NOTE, /近似/);
});

// 拉取频率与联网清单同一说法:短语取自 netProxy.test.mjs,那里已按 Go 源码核对成功间隔、失败重试间隔与检查周期。
const COMMUNITY_FETCH_FREQUENCY = read("./netProxy.test.mjs").match(/const COMMUNITY_FETCH_FREQUENCY = "([^"]+)";/)?.[1];

test("自动更新说明的三条事实与 Go 侧拉取器一致:频率同联网清单、通用 UA、走出站代理", () => {
  const source = goPricingSource();
  assert.match(source, /communityRefreshInterval\s*=\s*24 \* time\.Hour/);
  assert.match(source, /communityUserAgent\s*=\s*"Go-http-client\/1\.1"/);
  assert.match(source, /netproxy\.NewHTTPClient\(/);
  assert.ok(COMMUNITY_FETCH_FREQUENCY, "netProxy.test.mjs 里找不到 COMMUNITY_FETCH_FREQUENCY");
  assert.ok(COMMUNITY_AUTO_UPDATE_NOTE.includes(COMMUNITY_FETCH_FREQUENCY), "设置页的拉取频率与联网清单不一致");
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /不带应用版本与设备信息/);
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /遵循出站代理设置/);
});

test("价格表说明不再承诺「下次启动补齐」,写明社区价、修正重算与「检查价格表」后的重算", () => {
  assert.doesNotMatch(PRICE_CATALOG_NOTE, /下次启动补齐/);
  assert.match(PRICE_CATALOG_NOTE, /LiteLLM 社区价格表/);
  assert.match(PRICE_CATALOG_NOTE, /点「检查价格表」装上新表/);
  assert.match(PRICE_CATALOG_NOTE, /内置价格被修正/);
  assert.match(PRICE_CATALOG_NOTE, /其余已算出的费用不变/);
});

test("价格视图只按原因码分支,不拿中文文案做比较", () => {
  for (const path of ["../src/state/usagePricingView.js", "../src/state/usageSettingsView.js"]) {
    assert.doesNotMatch(read(path), CHINESE_COMPARISON, path);
  }
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usagePricingView.test.mjs
```

Expected: `ERR_MODULE_NOT_FOUND ... src/state/usagePricingView.js`。

- [ ] **Step 3: 最小实现** — 新建 `frontend/src/state/usagePricingView.js`

```js
import dayjs from "dayjs";

// 设置 › 用量 › 价格里社区价那部分的展示文案与清单规整。数据形状对应 Go 侧
// usage.PricingSettingsView 的 communityTable / unknownModels / communityModels / priceMismatches。
// 分支只看原因码与数值,中文文案最后一步才取(打包后是 i18n 对象,不能拿来比较)。

const SHA_PREFIX_LENGTH = 12;
const DATE_TIME_FORMAT = "YYYY-MM-DD HH:mm";
const SEPARATOR = " · ";
const COUNT_FORMAT = new Intl.NumberFormat("en-US");
// 与 Go 侧 pricing.UnknownReasonNoPublicPrice / UnknownReasonOther 一一对应(usagePricingView.test.mjs 从 Go 源码核对)。
const REASON_NO_PUBLIC_PRICE = "no_public_price";
const REASON_OTHER = "other";
// 单位 USD/MTok,与 usage.PriceRates 字段一一对应;tool 按次计价,对照里不列。
const RATE_FIELDS = [
  ["input", "输入"],
  ["cacheRead", "缓存读"],
  ["cacheWrite", "缓存写"],
  ["cacheWrite5m", "5 分钟缓存写"],
  ["cacheWrite1h", "1 小时缓存写"],
  ["output", "输出"],
];

export const COMMUNITY_AUTO_UPDATE_NOTE =
  "每天最多一次，失败后每小时最多重试一次，从 raw.githubusercontent.com 下载 LiteLLM 社区价格表，是不带应用版本与设备信息的普通下载请求，遵循出站代理设置；关闭后只用已下载或随应用附带的副本。「立即更新」不受这个开关限制。";
export const UNKNOWN_MODELS_NOTE = "这些模型在内置价格表和社区价格表里都查不到价格，不计入费用合计，合计显示为下限。";
export const COMMUNITY_MODELS_NOTE = "这些模型不在内置价格表里，费用按 LiteLLM 社区价格表估算，标为近似。";
export const PRICE_MISMATCH_NOTE = "只用来发现内置价格表是否过时，不影响计价。单位：美元 / 百万 token。";

function text(value) {
  return typeof value === "string" ? value.trim() : "";
}

function list(value) {
  return Array.isArray(value) ? value : [];
}

function wholeCount(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : 0;
}

// 在用随应用附带的副本时后端不给 fetchedAt;零值时间同样当作「从未下载」。
function timestamp(value) {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}

function callsText(count) {
  return count > 0 ? `${COUNT_FORMAT.format(count)} 次调用` : "";
}

export function communityTableText(table) {
  const sha = text(table?.sha256).slice(0, SHA_PREFIX_LENGTH);
  if (!sha) return "还没有读到社区价格表";
  const fetched = timestamp(table.fetchedAt);
  return [
    `版本 ${sha}`,
    `${wholeCount(table.entries)} 个模型`,
    fetched ? `上次成功更新 ${dayjs(fetched).format(DATE_TIME_FORMAT)}` : "尚未下载，使用随应用附带的副本",
  ].join(SEPARATOR);
}

// 只读 updated:后端 usage.CommunityPriceUpdateResult 的其余字段不影响文案。
export function communityUpdateResultText(result) {
  if (!result) return "";
  return result.updated ? "社区价格表已更新；未定价和按社区价估算的调用会在后台重算。" : "社区价格表已是最新";
}

// 按调用次数从多到少;key 带序号,同一模型在不同计费面各出现一次也不撞 key。
function modelRows(items) {
  return list(items)
    .filter((item) => text(item?.model))
    .map((item) => ({ item, model: text(item.model), count: wholeCount(item.count) }))
    .sort((left, right) => right.count - left.count || left.model.localeCompare(right.model))
    .map((row, index) => ({ ...row, key: `${text(row.item.provider)}:${row.model}:${index}` }));
}

function reasonText(reason) {
  const code = text(reason);
  if (!code) return "";
  if (code === REASON_NO_PUBLIC_PRICE) return "无公开 API 价格";
  if (code === REASON_OTHER) return "其他";
  return `其他：${code}`;
}

export function unknownModelRows(models) {
  return modelRows(models).map(({ item, key, model, count }) => ({
    key,
    model,
    countText: callsText(count),
    reasonText: reasonText(item.reason),
  }));
}

export function communityModelRows(models) {
  return modelRows(models).map(({ key, model, count }) => ({ key, model, countText: callsText(count) }));
}

export function rateSummary(rates) {
  return RATE_FIELDS.filter(([field]) => text(rates?.[field]))
    .map(([field, label]) => `${label} $${text(rates[field])}`)
    .join(SEPARATOR);
}

export function priceMismatchRows(items) {
  return list(items)
    .filter((item) => text(item?.model))
    .map((item, index) => ({
      key: `${text(item.provider)}:${text(item.model)}:${index}`,
      model: text(item.model),
      catalogText: `内置：${rateSummary(item.catalogRates)}`,
      communityText: `社区：${rateSummary(item.communityRates)}`,
    }));
}
```

`frontend/src/state/usageSettingsView.js` 第 24-26 行原为:

```js
// 补价只在启动时跑一次,且只补「尚未定价」的行(internal/usage/runtime/reprice.go、internal/app/usage_agent.go repriceHook)。
export const PRICE_CATALOG_NOTE =
  "点「检查价格表」时会访问 GitHub 下载最新价格表。新价格只用于之后新算的费用和尚未定价的历史记录（下次启动补齐），已算出的费用不变。";
```

替换为:

```js
// 重算范围以 internal/app 的定价维护 hook 与 runtime.RepriceStored 为准:启动与社区价格表变化时重算未定价 +
// 社区价行;内置价格表升级(随应用发布,或「检查价格表」装上新表)后另重算条目费率被修正的时段(设计文档 §4.3)。
export const PRICE_CATALOG_NOTE =
  "内置价格表随应用版本更新；点「检查价格表」会访问 GitHub 查找单独发布的价格表。内置价格表不认识的模型按 LiteLLM 社区价格表估算，标为近似。每次启动时以及社区价格表更新后，后台会重算未定价的调用和按社区价估算的调用；内置价格表升级后（随应用更新，或点「检查价格表」装上新表），内置价格被修正的那段时间里的调用也会在后台重算。其余已算出的费用不变。";
```

- [ ] **Step 4: 运行,确认通过**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usagePricingView.test.mjs tests/usageSettingsSection.test.mjs
```

Expected: 全部 PASS。`usageSettingsSection` 里的 `/已算出的费用不变/` 仍能匹配新说明。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/state/usagePricingView.js frontend/src/state/usageSettingsView.js frontend/tests/usagePricingView.test.mjs
git commit -m "feat(usage-ui): 社区价表状态与三张模型清单的展示文案"
```

- [ ] **Step 6: 变异检验(提交后进行,确认域名守护、原因码映射与拉取频率守护都会红)**

```bash
cd "$(git rev-parse --show-toplevel)/frontend"
sed -i '' 's/从 raw\.githubusercontent\.com 下载/从 objects.githubusercontent.com 下载/' src/state/usagePricingView.js
node --test tests/usagePricingView.test.mjs; echo "exit=$?"
git checkout -- src/state/usagePricingView.js
sed -i '' 's/if (code === REASON_OTHER) return "其他";//' src/state/usagePricingView.js
node --test tests/usagePricingView.test.mjs; echo "exit=$?"
git checkout -- src/state/usagePricingView.js
sed -i '' 's/每天最多一次，失败后每小时最多重试一次，从/每天最多一次从/' src/state/usagePricingView.js
node --test tests/usagePricingView.test.mjs; echo "exit=$?"
git checkout -- src/state/usagePricingView.js
```

Expected: 第一次运行时「自动更新说明的域名…」FAIL,第二次运行时「未定价清单…原因码与 Go 侧一致…」FAIL,第三次运行时「自动更新说明的三条事实…」FAIL(`设置页的拉取频率与联网清单不一致`),三次都输出 `exit=1`。还原后工作区干净。

---

### Task 5.5: 设置 store:写回开关、自动更新开关、立即更新

**Files:**
- Modify: `frontend/src/state/usageSettings.js`:
  - 第 39 行:状态里加 `communityResult`。
  - 第 50 行:写回载荷。
  - 第 129-134 行:`setModelAlias` 之后加 `setCommunityAutoUpdate`。
  - 第 138 行前:新增 `createSettingsReloader`。
  - 第 139-142 行附近:`createServiceActions` 里建 `reloadSettings`。
  - 第 150-160 行:`checkPriceCatalogUpdate` 改为复用 reloader,并新增 `updateCommunityPrices`。
- Create: `frontend/tests/usageCommunityPriceStore.test.mjs`

**Interfaces:**
- Consumes: `api.saveSettings(payload)`、`api.settings()`、`api.updateCommunityPrices()`(Batch 4 Task 4.10)。
- Produces:
  - `store.setCommunityAutoUpdate(enabled: boolean): Promise<Settings|null>`
  - `store.updateCommunityPrices(): Promise<CommunityPriceUpdateResult|null>`
  - `store.communityResult: CommunityPriceUpdateResult|null`
  - 写回载荷新增 `communityPriceAutoUpdate: boolean`,缺省视为 `true`
  - 包内 `createSettingsReloader(store, context, api): (failureText) => Promise<boolean>`

- [ ] **Step 1: 写失败测试** — `frontend/tests/usageCommunityPriceStore.test.mjs`

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createUsageSettingsStore } from "../src/state/usageSettings.js";
import { readySettings } from "./usageSettingsFixture.mjs";

const HEALTH = { generatedAt: "2026-10-09T00:00:00Z", sources: [], gaps: [] };
const UPDATE_RESULT = { checkedAt: "2026-10-09T03:00:00Z", updated: true, version: "litellm:0123456789ab", entries: 812 };
// 与 Go 侧对外错误逐字一致(usageSettingsSection.test.mjs 从 Go 源码核对)。
const FAILURE = "无法连接社区价格表";

function fakeApi(overrides = {}) {
  const calls = [];
  const api = {
    settings: async () => { calls.push(["settings"]); return readySettings(); },
    health: async () => HEALTH,
    saveSettings: async (payload) => {
      calls.push(["saveSettings", payload]);
      return { ...readySettings(), communityPriceAutoUpdate: payload.communityPriceAutoUpdate };
    },
    updateCommunityPrices: async () => { calls.push(["updateCommunityPrices"]); return { ...UPDATE_RESULT }; },
    ...overrides,
  };
  return { api, calls };
}

async function loadedStore(overrides) {
  const { api, calls } = fakeApi(overrides);
  const store = createUsageSettingsStore(api);
  await store.load();
  return { store, calls };
}

const savedPayloads = (calls) => calls.filter(([name]) => name === "saveSettings").map(([, payload]) => payload);

test("写回设置总是带上社区价自动更新开关,后端没给时按开启处理", async () => {
  const { store, calls } = await loadedStore();
  await store.setSourceEnabled("codex", false);
  assert.equal(savedPayloads(calls)[0].communityPriceAutoUpdate, true);
});

test("关闭社区价自动更新只改这一项,其余设置原样回传", async () => {
  const { store, calls } = await loadedStore();
  await store.setCommunityAutoUpdate(false);
  assert.deepEqual(savedPayloads(calls)[0], {
    sources: { claudeCode: { enabled: true, roots: ["/history/claude"] }, codex: { enabled: true, roots: ["/history/codex"] } },
    modelAliases: { legacy: "claude-opus" }, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: false,
  });
  assert.equal(store.settings.communityPriceAutoUpdate, false);
  assert.equal(store.saving, false);
});

test("立即更新后重读设置并记下结果", async () => {
  const { store, calls } = await loadedStore();
  assert.deepEqual(await store.updateCommunityPrices(), UPDATE_RESULT);
  assert.deepEqual(calls.map(([name]) => name), ["settings", "updateCommunityPrices", "settings"]);
  assert.deepEqual(store.communityResult, UPDATE_RESULT);
  assert.equal(store.error, "");
  assert.equal(store.saving, false);
});

test("立即更新失败时如实显示后端给的原因,不重读设置也不记结果", async () => {
  const { store, calls } = await loadedStore({ updateCommunityPrices: async () => { throw new Error(FAILURE); } });
  assert.equal(await store.updateCommunityPrices(), null);
  assert.equal(store.error, FAILURE);
  assert.equal(calls.filter(([name]) => name === "settings").length, 1);
  assert.equal(store.communityResult, null);
});

test("更新成功但重读设置失败时说明仍显示旧数据", async () => {
  let reads = 0;
  const { store } = await loadedStore({
    settings: async () => {
      reads += 1;
      if (reads > 1) throw new Error("usage agent is unavailable");
      return readySettings();
    },
  });
  assert.equal(await store.updateCommunityPrices(), null);
  assert.match(store.error, /设置重载失败/);
  assert.equal(store.communityResult, null);
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCommunityPriceStore.test.mjs
```

Expected: 第 1 条报 `undefined !== true`;第 2 条报 `TypeError: store.setCommunityAutoUpdate is not a function`;后三条报 `TypeError: store.updateCommunityPrices is not a function`。

- [ ] **Step 3: 最小实现** — `frontend/src/state/usageSettings.js`

第 39 行替换为:

```js
  return reactive({ settings: { otelEnabled: true }, health: null, priceResult: null, communityResult: null, ready: false, loading: false, saving: false, error: "", lastAction: "", revision: 0 });
```

第 50 行替换为下面这行。社区价开关缺省视为开启:后端没给这个字段时如果写回 `false`,会悄悄关掉自动更新。

```js
  return { sources: { claudeCode: sourceUpdate(settings.sources.claudeCode), codex: sourceUpdate(settings.sources.codex) }, modelAliases: settings.pricing.modelAliases, scanIntervalMinutes: settings.scanIntervalMinutes, backfillDays: settings.backfillDays, communityPriceAutoUpdate: settings.communityPriceAutoUpdate !== false };
```

在 `createSourceActions` 的返回对象里,`setModelAlias(alias, value) { ... },`(第 129-134 行)之后加:

```js
    setCommunityAutoUpdate(enabled) { return enqueueMutation(store, context, api, "UpdateUsageSettings", (settings) => ({ ...settings, communityPriceAutoUpdate: Boolean(enabled) })); },
```

在 `function createServiceActions(store, context, api) {`(第 138 行)之前新增:

```js
// 价格表 / 社区价格表变化后整份重读设置,让版本、清单与开关一起刷新;失败时保留旧数据并说明。
function createSettingsReloader(store, context, api) {
  return async (failureText) => {
    const settings = await Promise.resolve(api.settings?.()).catch(() => null);
    if (!validSettings(settings)) { store.error = failureText; return false; }
    context.confirmed = normalizedSettings(settings);
    context.pending = [];
    store.settings = context.confirmed;
    return true;
  };
}

```

在 `createServiceActions` 里,`const refreshHealth = async () => {` 之前加一行:

```js
  const reloadSettings = createSettingsReloader(store, context, api);
```

把原 `checkPriceCatalogUpdate`(第 150-160 行)整段替换为:

```js
    async checkPriceCatalogUpdate() {
      const result = await run("CheckUsagePriceCatalogUpdate", () => api.checkPriceCatalogUpdate());
      if (result === null || !(await reloadSettings("价格表已更新，但设置重载失败；仍显示旧数据"))) return null;
      store.priceResult = result;
      return result;
    },
    async updateCommunityPrices() {
      const result = await run("UpdateUsageCommunityPrices", () => api.updateCommunityPrices());
      if (result === null || !(await reloadSettings("社区价格表检查完成，但设置重载失败；仍显示旧数据"))) return null;
      store.communityResult = result;
      return result;
    },
```

改完后 `createServiceActions` 共 37 行,文件 196 行。

- [ ] **Step 4: 运行,确认通过,同时回归旧的价格表检查**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usageCommunityPriceStore.test.mjs tests/usageSettingsHealth.test.mjs tests/usageExportButton.test.mjs tests/usageSettingsSection.test.mjs
```

Expected: `usageCommunityPriceStore`、`usageSettingsHealth`、`usageExportButton` 全部 PASS。`usageSettingsSection` 只有「关闭 Codex 历史扫描只改这一个来源…」FAIL,原因是载荷多了 `communityPriceAutoUpdate: true`;这条断言在 Task 5.6 Step 1 修改。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/state/usageSettings.js frontend/tests/usageCommunityPriceStore.test.mjs
git commit -m "feat(usage-ui): 设置 store 支持社区价自动更新与立即更新"
```

- [ ] **Step 6: 变异检验(提交后进行,确认「缺省开启」有测试守护)**

```bash
cd "$(git rev-parse --show-toplevel)/frontend"
sed -i '' 's/communityPriceAutoUpdate: settings.communityPriceAutoUpdate !== false/communityPriceAutoUpdate: settings.communityPriceAutoUpdate === true/' src/state/usageSettings.js
node --test tests/usageCommunityPriceStore.test.mjs; echo "exit=$?"
git checkout -- src/state/usageSettings.js
```

Expected: 「写回设置总是带上社区价自动更新开关…」FAIL,输出 `exit=1`。还原后工作区干净。

---

### Task 5.6: 价格面板组件与设置分区接线

**Files:**
- Create: `frontend/src/components/settings/UsagePricingPanel.vue`
- Modify: `frontend/src/components/settings/UsageSettingsSection.vue`:
  - 第 2 行之前加 import。
  - 第 29 行 `priceResultText` 之后加 computed。
  - 第 59-62 行 `handleCheckPrice` 之后加两个处理函数。
  - 模板第 109-111 行(`priceResultText` 段落)之后插入面板。
- Create: `frontend/tests/usagePricingPanel.test.mjs`
- Modify: `frontend/tests/usageSettingsSection.test.mjs`:
  - 第 3 行:import 加 `readdirSync`。
  - 第 52 行:fixture。
  - 第 121 行:载荷断言。
  - 末尾追加五条。

**Interfaces:**
- Consumes: `usagePricingView` 的全部导出;store 的 `setCommunityAutoUpdate`、`updateCommunityPrices`、`communityResult`、`settings.communityPriceAutoUpdate`、`settings.pricing`。
- Produces: `<UsagePricingPanel :pricing :auto-update :ready :busy :result @toggle-auto-update @update-now />`。开关的 label 与标题都是「自动更新社区价格」,按钮是「立即更新」,与 Batch 4 的 README / NetworkList 联网披露一致。

- [ ] **Step 1: 写失败测试**

`frontend/tests/usagePricingPanel.test.mjs`:

```js
import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";
import { readFileSync } from "node:fs";

// 加载钩子必须先于组件解析注册,所以用动态 import。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { default: UsagePricingPanel } = await import("../src/components/settings/UsagePricingPanel.vue");

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const render = (props) => renderToString(createSSRApp({ render: () => h(UsagePricingPanel, props) }));

test("没有社区表与清单时各自如实说明,不渲染空列表", async () => {
  const html = await render({ pricing: { unknownModels: [], communityModels: [], priceMismatches: [] }, ready: true });
  for (const fragment of ["还没有读到社区价格表", "目前没有未定价的模型", "目前没有按社区价估算的模型", "目前没有不一致的条目"]) {
    assert.ok(html.includes(fragment), `缺「${fragment}」`);
  }
  assert.equal(html.includes("<li"), false);
});

test("清单行写模型、次数与原因;不一致行写两边费率;更新结果显示在开关下方", async () => {
  const html = await render({
    ready: true,
    result: { updated: false },
    pricing: {
      communityTable: { sha256: "f".repeat(64), entries: 812 },
      unknownModels: [{ provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" }],
      communityModels: [{ provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 }],
      priceMismatches: [{
        provider: "openai", model: "gpt-5.6-sol",
        catalogRates: { input: "5", output: "30" }, communityRates: { input: "4", output: "20" },
      }],
    },
  });
  for (const fragment of ["ffffffffffff", "812 个模型", "尚未下载，使用随应用附带的副本", "gpt-5.3-codex-spark", "5,874 次调用",
    "无公开 API 价格", "claude-sonnet-5-5", "1,020 次调用", "内置：输入 $5 · 输出 $30", "社区：输入 $4 · 输出 $20", "社区价格表已是最新"]) {
    assert.ok(html.includes(fragment), `缺「${fragment}」`);
  }
  assert.equal((html.match(/<li/g) || []).length, 3);
});

test("开关与按钮的名字与联网披露一致:「自动更新社区价格」「立即更新」", () => {
  const source = read("../src/components/settings/UsagePricingPanel.vue");
  assert.match(source, /label="自动更新社区价格"/);
  assert.match(source, />立即更新<\/Button>/);
});

test("面板只用设计 token:无裸 hex、无任意圆角、无渐变、无 v-html,警示用 warn", () => {
  const source = read("../src/components/settings/UsagePricingPanel.vue");
  assert.doesNotMatch(source, /#[0-9a-fA-F]{3,8}\b/);
  assert.doesNotMatch(source, /rounded-\[/);
  assert.doesNotMatch(source, /gradient/);
  assert.doesNotMatch(source, /v-html/);
  assert.match(source, /text-warn-ink/);
});
```

`frontend/tests/usageSettingsSection.test.mjs`:

第 3 行 `import { readFileSync } from "node:fs";` 改为:

```js
import { readFileSync, readdirSync } from "node:fs";
```

第 52 行(在 `function settings(overrides = {}) {` 的返回对象里)原为:

```js
    otelEnabled: true, scanIntervalMinutes: 30, backfillDays: 90, updatedAt: "2026-10-08T00:00:00Z",
```

改为:

```js
    otelEnabled: true, communityPriceAutoUpdate: true, scanIntervalMinutes: 30, backfillDays: 90, updatedAt: "2026-10-08T00:00:00Z",
```

第 121 行(在「关闭 Codex 历史扫描只改这一个来源」测试里)原为:

```js
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90,
```

改为:

```js
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: true,
```

在文件末尾追加:

```js
const COMMUNITY_PRICING = {
  communityTable: { sha256: "0123456789abcdef".repeat(4), fetchedAt: "2026-10-09T02:00:00Z", entries: 812, autoUpdate: true },
  unknownModels: [
    { provider: "openai", model: "codex-auto-review", count: 2033, reason: "other" },
    { provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" },
  ],
  communityModels: [{ provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 }],
  priceMismatches: [{
    provider: "openai", model: "gpt-5.6-sol",
    catalogRates: { input: "5", cacheRead: "0.5", cacheWrite: "6.25", output: "30" },
    communityRates: { input: "4", cacheRead: "0.4", cacheWrite: "5", output: "20" },
  }],
};
// 「立即更新」的三种对外失败文案,与 Go 侧 publicError 放行的哨兵错误逐字一致(下面的测试从 Go 源码核对)。
const COMMUNITY_FAILURES = ["无法连接社区价格表", "社区价格表未通过校验，已保留上次的副本", "社区价格表正在更新"];
const USAGE_GO_DIR = new URL("../../internal/usage/", import.meta.url);

function communitySettings(overrides = {}) {
  const base = settings();
  return { ...base, pricing: { ...base.pricing, ...COMMUNITY_PRICING }, ...overrides };
}

function usageGoSource() {
  return readdirSync(USAGE_GO_DIR, { recursive: true })
    .filter((file) => file.endsWith(".go") && !file.endsWith("_test.go"))
    .map((file) => readFileSync(new URL(file, USAGE_GO_DIR), "utf8"))
    .join("\n");
}

test("价格分区列出社区价格表状态与三张清单,挂载时不联网更新", async () => {
  const { root, calls } = await mountSection({ GetUsageSettings: communitySettings() });
  assert.equal(calls.some((call) => call.name === "UpdateUsageCommunityPrices"), false);
  const text = textOf(root);
  for (const fragment of ["0123456789ab", "812 个模型", "上次成功更新", "gpt-5.3-codex-spark", "5,874 次调用", "无公开 API 价格",
    "codex-auto-review", "其他", "claude-sonnet-5-5", "1,020 次调用", "内置：输入 $5", "社区：输入 $4"]) {
    assert.ok(text.includes(fragment), `缺「${fragment}」`);
  }
  assert.ok(text.indexOf("gpt-5.3-codex-spark") < text.indexOf("codex-auto-review"), "未定价清单按调用次数从多到少");
  assert.equal(findSwitch(root, "自动更新社区价格")?.props["aria-checked"], true);
});

test("关闭社区价自动更新只改这一项,其余设置原样回传", async () => {
  const { root, calls } = await mountSection({
    GetUsageSettings: communitySettings(),
    UpdateUsageSettings: (payload) => communitySettings({ communityPriceAutoUpdate: payload.communityPriceAutoUpdate }),
  });
  findSwitch(root, "自动更新社区价格").props.onClick();
  await settle();
  assert.deepEqual(calls.find((call) => call.name === "UpdateUsageSettings").args[0], {
    sources: { claudeCode: { enabled: true, roots: [] }, codex: { enabled: true, roots: [] } },
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: false,
  });
  assert.equal(findSwitch(root, "自动更新社区价格").props["aria-checked"], false);
});

test("立即更新只在点击时联网,之后重读设置并显示结果", async () => {
  const { root, calls } = await mountSection({
    GetUsageSettings: communitySettings(),
    UpdateUsageCommunityPrices: { checkedAt: "2026-10-09T03:00:00Z", updated: true, version: "litellm:0123456789ab", entries: 812 },
  });
  findButton(root, "立即更新").props.onClick();
  await settle();
  const names = calls.map((call) => call.name);
  assert.ok(names.indexOf("UpdateUsageCommunityPrices") >= 0);
  assert.ok(names.lastIndexOf("GetUsageSettings") > names.indexOf("UpdateUsageCommunityPrices"), "更新后要重读设置");
  assert.match(textOf(root), /社区价格表已更新/);
});

test("立即更新的三种失败文案与 Go 侧对外错误逐字一致", () => {
  const source = usageGoSource();
  for (const reason of COMMUNITY_FAILURES) {
    assert.ok(source.includes(`"${reason}"`), `internal/usage 里找不到「${reason}」`);
  }
});

test("立即更新失败时显示后端给出的对外原因,不重读设置", async () => {
  for (const reason of COMMUNITY_FAILURES) {
    const { root, calls } = await mountSection({
      GetUsageSettings: communitySettings(),
      UpdateUsageCommunityPrices: () => {
        throw new Error(reason);
      },
    });
    findButton(root, "立即更新").props.onClick();
    await settle();
    assert.ok(textOf(root).includes(reason), `没显示「${reason}」`);
    assert.equal(calls.filter((call) => call.name === "GetUsageSettings").length, 1);
  }
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usagePricingPanel.test.mjs tests/usageSettingsSection.test.mjs
```

Expected:
- `usagePricingPanel.test.mjs` 报 `ERR_MODULE_NOT_FOUND ... UsagePricingPanel.vue`。
- `usageSettingsSection.test.mjs` 中,「三种失败文案与 Go 侧…」PASS(Task 5.1 Step 1 已核对 Go 侧);新增的另外四条 FAIL,比如找不到「0123456789ab」、`findSwitch(...)` 为 `null`;改过断言的旧测试 PASS。

- [ ] **Step 3: 最小实现**

新建 `frontend/src/components/settings/UsagePricingPanel.vue`:

```vue
<script setup>
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import {
  COMMUNITY_AUTO_UPDATE_NOTE,
  COMMUNITY_MODELS_NOTE,
  PRICE_MISMATCH_NOTE,
  UNKNOWN_MODELS_NOTE,
  communityModelRows,
  communityTableText,
  communityUpdateResultText,
  priceMismatchRows,
  unknownModelRows,
} from "@/state/usagePricingView";
import { computed } from "vue";

// 设置 › 用量 › 价格的社区价部分:表状态、立即更新、自动更新开关与三张模型清单。
// 只展示与转发事件,读写都在 UsageSettingsSection 的 store 里。开关与按钮的名字是联网披露的契约:
// README、指南 NetworkList 都写着「自动更新社区价格」「立即更新」,改名要同步那两处。
const props = defineProps({
  pricing: { type: Object, default: null },
  autoUpdate: { type: Boolean, default: true },
  ready: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  result: { type: Object, default: null },
});
const emit = defineEmits(["toggle-auto-update", "update-now"]);

const tableText = computed(() => communityTableText(props.pricing?.communityTable));
const resultText = computed(() => communityUpdateResultText(props.result));
const unknownRows = computed(() => unknownModelRows(props.pricing?.unknownModels));
const communityRows = computed(() => communityModelRows(props.pricing?.communityModels));
const mismatchRows = computed(() => priceMismatchRows(props.pricing?.priceMismatches));
</script>

<template>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">社区价格表</span>
      <span class="block font-num text-[12.5px] text-ink-2">{{ tableText }}</span>
    </span>
    <Button class="ml-auto" variant="secondary" size="sm" :disabled="!ready || busy" @click="emit('update-now')">立即更新</Button>
  </div>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">自动更新社区价格</span>
      <span class="block text-[12.5px] leading-[1.6] text-ink-2">{{ COMMUNITY_AUTO_UPDATE_NOTE }}</span>
    </span>
    <Switch
      bare
      class="ml-auto"
      label="自动更新社区价格"
      :enabled="autoUpdate"
      :disabled="!ready"
      :busy="busy"
      @change="(next) => emit('toggle-auto-update', next)"
    />
  </div>
  <p v-if="resultText" class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-1">{{ resultText }}</p>
  <div class="border-t border-hairline px-6 py-3">
    <div class="text-[13.5px]">未定价的模型</div>
    <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ UNKNOWN_MODELS_NOTE }}</p>
    <ul v-if="unknownRows.length" class="mt-1.5 flex flex-col gap-1">
      <li v-for="row in unknownRows" :key="row.key" class="flex items-baseline gap-3 text-[12.5px]">
        <span class="min-w-0 truncate font-num">{{ row.model }}</span>
        <span class="shrink-0 font-num text-ink-3">{{ row.countText }}</span>
        <span class="ml-auto shrink-0 text-warn-ink">{{ row.reasonText }}</span>
      </li>
    </ul>
    <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有未定价的模型</p>
  </div>
  <div class="border-t border-hairline px-6 py-3">
    <div class="text-[13.5px]">按社区价估算的模型</div>
    <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ COMMUNITY_MODELS_NOTE }}</p>
    <ul v-if="communityRows.length" class="mt-1.5 flex flex-col gap-1">
      <li v-for="row in communityRows" :key="row.key" class="flex items-baseline gap-3 text-[12.5px]">
        <span class="min-w-0 truncate font-num">{{ row.model }}</span>
        <span class="ml-auto shrink-0 font-num text-ink-3">{{ row.countText }}</span>
      </li>
    </ul>
    <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有按社区价估算的模型</p>
  </div>
  <div class="border-t border-hairline px-6 py-3">
    <div class="text-[13.5px]">内置价格与社区价格不一致</div>
    <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ PRICE_MISMATCH_NOTE }}</p>
    <ul v-if="mismatchRows.length" class="mt-1.5 flex flex-col gap-1.5">
      <li v-for="row in mismatchRows" :key="row.key" class="text-[12.5px]">
        <span class="block font-num text-warn-ink">{{ row.model }}</span>
        <span class="block font-num text-ink-2">{{ row.catalogText }}</span>
        <span class="block font-num text-ink-2">{{ row.communityText }}</span>
      </li>
    </ul>
    <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有不一致的条目</p>
  </div>
</template>
```

`frontend/src/components/settings/UsageSettingsSection.vue`:

在 `<script setup>` 下第 2 行 `import Button from "@/components/ui/Button.vue";` 之前加:

```js
import UsagePricingPanel from "@/components/settings/UsagePricingPanel.vue";
```

在第 29 行 `const priceResultText = computed(() => priceCheckResultText(store.priceResult));` 之后加:

```js
// 后端没给开关时按开启显示,与写回时的缺省一致(usageSettings.settingsUpdatePayload)。
const communityAutoUpdate = computed(() => store.settings?.communityPriceAutoUpdate !== false);
```

在 `async function handleCheckPrice() { ... }`(第 59-62 行)之后加:

```js
async function handleCommunityAutoUpdate(next) {
  otelError.value = "";
  await store.setCommunityAutoUpdate(next);
}

async function handleUpdateCommunity() {
  otelError.value = "";
  await store.updateCommunityPrices();
}
```

模板第 109-111 行:

```vue
    <p v-if="priceResultText" class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-1">
      {{ priceResultText }}
    </p>
```

在这段之后、`<p v-if="errorText" ...>` 之前插入下面的组件。失败原因经 `store.error`,沿用现有的 `errorText` 段落显示。

```vue
    <UsagePricingPanel
      :pricing="store.settings?.pricing"
      :auto-update="communityAutoUpdate"
      :ready="store.ready"
      :busy="store.saving"
      :result="store.communityResult"
      @toggle-auto-update="handleCommunityAutoUpdate"
      @update-now="handleUpdateCommunity"
    />
```

- [ ] **Step 4: 运行,确认通过**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usagePricingPanel.test.mjs tests/usageSettingsSection.test.mjs tests/usageCommunityPriceStore.test.mjs tests/selectAttrs.test.mjs
```

Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/components/settings/UsagePricingPanel.vue frontend/src/components/settings/UsageSettingsSection.vue frontend/tests/usagePricingPanel.test.mjs frontend/tests/usageSettingsSection.test.mjs
git commit -m "feat(usage-ui): 设置页价格分区展示社区价表与模型清单"
```

---

### Task 5.7: 重新生成 i18n catalog 并补英日俄翻译

**Files:**
- Modify(生成): `frontend/src/i18n/generated/catalog.json`、`frontend/src/i18n/locales/zh-CN.json`。这两个文件只由 `npm run build` 改写,不手改。
- Modify: `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json`(由下方脚本按源串哈希写入)
- Modify: `frontend/tests/usagePricingPanel.test.mjs`(末尾追加短词守护)
- Scratch(不提交): `/tmp/vibeone-batch5-i18n/{fill.mjs,diff.mjs,translations.json,catalog-before.json}`

**Interfaces:**
- Consumes: Task 5.2–5.6 的全部中文源串。
- Produces: 本批新增的 36 个源串在四个 locale 文件里都有非空译文;两条旧源串被移除。
- 复用、不新增译文的已有源串:「输入」「输出」「其他」(en Other / ja その他 / ru Прочее,与诊断页、环形图同义)、「版本 {0}」,以及三条原样搬到 `usageCostView.js` 的旧文案:「部分自定义或未知模型尚未配置价格…」「统计完成，数字已是精确值…」「扫描结果已刷新；未定价模型继续以费用下限标注。」。

- [ ] **Step 1: 写失败测试** — `frontend/tests/usagePricingPanel.test.mjs` 末尾追加

```js
// 「立即更新」是短词:catalog 按源串取 key,全仓只有一条译文。钉住它只属于价格面板,
// 将来别处的「立即更新」(例如应用更新)意思不同就要换源串(common-mistakes「同一个中文短词」)。
test("「立即更新」的 catalog 条目只属于价格面板,英文为 Update now", () => {
  const catalog = JSON.parse(read("../src/i18n/generated/catalog.json")).entries;
  const hits = Object.entries(catalog).filter(([, entry]) => entry.source === "立即更新");
  assert.equal(hits.length, 1, "catalog 里应有「立即更新」");
  const [[id, entry]] = hits;
  assert.deepEqual([...new Set(entry.refs.map((ref) => ref.file))], ["src/components/settings/UsagePricingPanel.vue"]);
  assert.equal(JSON.parse(read("../src/i18n/locales/en-US.json"))[id], "Update now");
});
```

- [ ] **Step 2: 运行,确认失败**

```bash
cd "$(git rev-parse --show-toplevel)/frontend" && node --test tests/usagePricingPanel.test.mjs
```

Expected: 新测试 FAIL,报 `catalog 里应有「立即更新」`。

- [ ] **Step 3: 留存构建前的 catalog,然后重新扫描**

```bash
mkdir -p /tmp/vibeone-batch5-i18n
cd "$(git rev-parse --show-toplevel)"
git show HEAD:frontend/src/i18n/generated/catalog.json > /tmp/vibeone-batch5-i18n/catalog-before.json
cd frontend && npm run build && node --test tests/i18nLocales.test.mjs; echo "exit=$?"
```

Expected: 构建成功。`i18nLocales` 的「没有空译文」FAIL,因为 en-US / ja-JP / ru-RU 里新 id 的译文是空串,输出 `exit=1`。

- [ ] **Step 4: 写比对脚本、填充脚本与译文表(scratch,不提交),先比对再填充**

```bash
cat > /tmp/vibeone-batch5-i18n/diff.mjs <<'EOF'
// 比对本批前后的 catalog 源串:新增必须恰好是 translations.json 的键,移除必须恰好是两条旧文案。
import { readFileSync } from "node:fs";

const [, , beforePath, afterPath, translationsPath] = process.argv;
const EXPECTED_REMOVED = [
  "已定价 {0} / {1} 次调用",
  "点「检查价格表」时会访问 GitHub 下载最新价格表。新价格只用于之后新算的费用和尚未定价的历史记录（下次启动补齐），已算出的费用不变。",
];
const sources = (path) => new Set(Object.values(JSON.parse(readFileSync(path, "utf8")).entries).map((entry) => entry.source));
const before = sources(beforePath);
const after = sources(afterPath);
const added = [...after].filter((source) => !before.has(source));
const removed = [...before].filter((source) => !after.has(source));
const expectedAdded = Object.keys(JSON.parse(readFileSync(translationsPath, "utf8")));
const problems = [
  ...added.filter((source) => !expectedAdded.includes(source)).map((source) => `unexpected added: ${source}`),
  ...expectedAdded.filter((source) => !added.includes(source)).map((source) => `missing added: ${source}`),
  ...removed.filter((source) => !EXPECTED_REMOVED.includes(source)).map((source) => `unexpected removed: ${source}`),
  ...EXPECTED_REMOVED.filter((source) => !removed.includes(source)).map((source) => `missing removed: ${source}`),
];
if (problems.length) { console.error(problems.join("\n")); process.exit(1); }
console.log(`added ${added.length}, removed ${removed.length}`);
EOF
cat > /tmp/vibeone-batch5-i18n/fill.mjs <<'EOF'
// 按 sha256(源串)[0:16] 把译文写进 en-US / ja-JP / ru-RU;源串对不上 catalog、占位符缺失、
// 或该 id 已有不同译文时整体失败,不写任何文件。
import { createHash } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";

const [, , localesDir, translationsPath] = process.argv;
const LOCALES = ["en-US", "ja-JP", "ru-RU"];
const translations = JSON.parse(readFileSync(translationsPath, "utf8"));
const catalog = JSON.parse(readFileSync(`${localesDir}/../generated/catalog.json`, "utf8")).entries;
const files = Object.fromEntries(LOCALES.map((locale) => [locale, JSON.parse(readFileSync(`${localesDir}/${locale}.json`, "utf8"))]));
const errors = [];
for (const [source, byLocale] of Object.entries(translations)) {
  const id = createHash("sha256").update(source).digest("hex").slice(0, 16);
  if (!catalog[id]) { errors.push(`not in catalog: ${source}`); continue; }
  const placeholders = source.match(/\{\d+\}/g) || [];
  for (const locale of LOCALES) {
    const value = byLocale[locale];
    if (!value || placeholders.some((placeholder) => !value.includes(placeholder))) errors.push(`bad ${locale}: ${source}`);
    else if (files[locale][id] && files[locale][id] !== value) errors.push(`exists ${locale}: ${source}`);
    else files[locale][id] = value;
  }
}
if (errors.length) { console.error(errors.join("\n")); process.exit(1); }
for (const locale of LOCALES) writeFileSync(`${localesDir}/${locale}.json`, `${JSON.stringify(files[locale], null, 2)}\n`);
console.log(`filled ${Object.keys(translations).length} sources`);
EOF
cat > /tmp/vibeone-batch5-i18n/translations.json <<'EOF'
{
  "其中 {0} 按社区价估算": { "en-US": "incl. {0} estimated at community prices", "ja-JP": "うち {0} はコミュニティ価格で推定", "ru-RU": "в т. ч. {0} по ценам сообщества (оценка)" },
  "未定价 {0} 次": { "en-US": "{0} calls unpriced", "ja-JP": "価格未設定 {0} 件", "ru-RU": "без цены: {0} вызовов" },
  "内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。": { "en-US": "Models the built-in pricing catalog doesn't know are estimated from the LiteLLM community pricing table and may differ from your actual bill.", "ja-JP": "内蔵の価格カタログにないモデルは LiteLLM コミュニティ価格表で推定しているため、実際の請求額と異なる場合があります。", "ru-RU": "Модели, которых нет во встроенном каталоге цен, оцениваются по таблице цен сообщества LiteLLM; сумма может отличаться от фактического счёта." },
  "部分模型还没有价格，当前金额是完整费用的下限；内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。": { "en-US": "Some models have no price yet, so the amount is a lower bound on the full cost. Models the built-in pricing catalog doesn't know are estimated from the LiteLLM community pricing table and may differ from your actual bill.", "ja-JP": "一部のモデルにはまだ価格がないため、この金額は全費用の下限です。内蔵の価格カタログにないモデルは LiteLLM コミュニティ価格表で推定しているため、実際の請求額と異なる場合があります。", "ru-RU": "Для некоторых моделей цены пока нет, поэтому сумма — нижняя граница полной стоимости. Модели, которых нет во встроенном каталоге цен, оцениваются по таблице цен сообщества LiteLLM; сумма может отличаться от фактического счёта." },
  "统计完成；部分费用按社区价估算，标为近似。之后每次启动只增量扫描变化的文件。": { "en-US": "Tally complete; part of the cost is estimated at community prices and marked approximate. After this, each launch only scans changed files incrementally.", "ja-JP": "集計が完了しました。費用の一部はコミュニティ価格による推定で、概算として表示します。以降は起動するたびに、変更されたファイルだけを差分スキャンします。", "ru-RU": "Подсчёт завершён; часть стоимости оценена по ценам сообщества и помечена как приблизительная. При следующих запусках сканируются только изменённые файлы." },
  "扫描结果已刷新；还没有价格的模型费用显示为「—」。": { "en-US": "Scan results refreshed; cost for models without a price is shown as “—”.", "ja-JP": "スキャン結果を更新しました。価格のないモデルの費用は「—」と表示されます。", "ru-RU": "Результаты сканирования обновлены; стоимость моделей без цены показана как «—»." },
  "内置价格表随应用版本更新；点「检查价格表」会访问 GitHub 查找单独发布的价格表。内置价格表不认识的模型按 LiteLLM 社区价格表估算，标为近似。每次启动时以及社区价格表更新后，后台会重算未定价的调用和按社区价估算的调用；内置价格表升级后（随应用更新，或点「检查价格表」装上新表），内置价格被修正的那段时间里的调用也会在后台重算。其余已算出的费用不变。": { "en-US": "The built-in pricing catalog is updated with the app; “Check pricing catalog” contacts GitHub to look for a separately published catalog. Models the built-in catalog doesn't know are estimated from the LiteLLM community pricing table and marked approximate. At each launch and after the community pricing table updates, unpriced calls and calls estimated at community prices are recalculated in the background. After the built-in catalog is upgraded (with an app update, or by installing a new catalog via “Check pricing catalog”), calls from periods whose built-in price was corrected are recalculated in the background too. All other costs already calculated stay the same.", "ja-JP": "内蔵の価格カタログはアプリのバージョンとともに更新されます。「価格カタログを確認」をクリックすると、GitHub にアクセスして別途公開された価格カタログを探します。内蔵カタログにないモデルは LiteLLM コミュニティ価格表で推定し、概算として表示します。起動するたびと、コミュニティ価格表が更新されたあとに、価格未設定の呼び出しとコミュニティ価格で推定した呼び出しをバックグラウンドで再計算します。内蔵カタログが更新されたあと（アプリの更新、または「価格カタログを確認」で新しいカタログを導入したとき）は、内蔵価格が修正された期間の呼び出しもバックグラウンドで再計算します。それ以外の計算済みの費用は変わりません。", "ru-RU": "Встроенный каталог цен обновляется вместе с приложением; при нажатии «Проверить каталог цен» VibeOne обращается к GitHub в поисках отдельно опубликованного каталога. Модели, которых нет во встроенном каталоге, оцениваются по таблице цен сообщества LiteLLM и помечаются как приблизительные. При каждом запуске и после обновления таблицы цен сообщества вызовы без цены и вызовы, оценённые по ценам сообщества, пересчитываются в фоне. После обновления встроенного каталога (вместе с приложением или через «Проверить каталог цен») в фоне пересчитываются и вызовы за периоды, в которых встроенная цена была исправлена. Остальная уже рассчитанная стоимость не меняется." },
  "还没有读到社区价格表": { "en-US": "Community pricing table not loaded yet", "ja-JP": "コミュニティ価格表をまだ読み込んでいません", "ru-RU": "Таблица цен сообщества ещё не загружена" },
  "{0} 个模型": { "en-US": "{0} models", "ja-JP": "{0} モデル", "ru-RU": "моделей: {0}" },
  "上次成功更新 {0}": { "en-US": "Last updated {0}", "ja-JP": "最終更新 {0}", "ru-RU": "Последнее обновление {0}" },
  "尚未下载，使用随应用附带的副本": { "en-US": "Not downloaded yet; using the copy bundled with the app", "ja-JP": "まだダウンロードしていません。アプリ同梱のコピーを使用中", "ru-RU": "Ещё не загружена; используется копия, поставляемая с приложением" },
  "每天最多一次，失败后每小时最多重试一次，从 raw.githubusercontent.com 下载 LiteLLM 社区价格表，是不带应用版本与设备信息的普通下载请求，遵循出站代理设置；关闭后只用已下载或随应用附带的副本。「立即更新」不受这个开关限制。": { "en-US": "Downloads the LiteLLM community pricing table from raw.githubusercontent.com at most once a day, retrying at most once an hour after a failure — a plain download request with no app version or device information that follows the outbound proxy setting. When off, only the downloaded or bundled copy is used. “Update now” works regardless of this switch.", "ja-JP": "1 日に最大 1 回（失敗した場合は 1 時間に最大 1 回再試行）、raw.githubusercontent.com から LiteLLM コミュニティ価格表をダウンロードします。アプリのバージョンやデバイス情報を含まない通常のダウンロード要求で、送信プロキシの設定に従います。オフにすると、ダウンロード済みまたはアプリ同梱のコピーだけを使います。「今すぐ更新」はこのスイッチに関係なく使えます。", "ru-RU": "Не чаще раза в день (после сбоя — повтор не чаще раза в час) загружает таблицу цен сообщества LiteLLM с raw.githubusercontent.com — обычный запрос на загрузку без версии приложения и сведений об устройстве, с учётом настройки исходящего прокси. Если выключено, используется только загруженная или поставляемая с приложением копия. «Обновить сейчас» работает независимо от этого переключателя." },
  "这些模型在内置价格表和社区价格表里都查不到价格，不计入费用合计，合计显示为下限。": { "en-US": "Neither the built-in catalog nor the community table has a price for these models; they are left out of the cost total, which is then shown as a lower bound.", "ja-JP": "これらのモデルは内蔵カタログにもコミュニティ価格表にも価格がありません。費用の合計には含まれず、合計は下限として表示されます。", "ru-RU": "Для этих моделей нет цены ни во встроенном каталоге, ни в таблице сообщества; они не входят в итоговую стоимость, которая поэтому показана как нижняя граница." },
  "这些模型不在内置价格表里，费用按 LiteLLM 社区价格表估算，标为近似。": { "en-US": "These models are not in the built-in catalog; their cost is estimated from the LiteLLM community pricing table and marked approximate.", "ja-JP": "これらのモデルは内蔵カタログにないため、費用は LiteLLM コミュニティ価格表で推定し、概算として表示します。", "ru-RU": "Этих моделей нет во встроенном каталоге; их стоимость оценивается по таблице цен сообщества LiteLLM и помечается как приблизительная." },
  "只用来发现内置价格表是否过时，不影响计价。单位：美元 / 百万 token。": { "en-US": "Only used to spot an outdated built-in catalog; it does not affect pricing. Unit: USD per million tokens.", "ja-JP": "内蔵カタログが古くなっていないかを確認するためだけのもので、費用計算には影響しません。単位：米ドル / 100 万 token。", "ru-RU": "Нужно только чтобы заметить устаревший встроенный каталог; на расчёт стоимости не влияет. Единица: доллары США за миллион токенов." },
  "社区价格表已更新；未定价和按社区价估算的调用会在后台重算。": { "en-US": "Community pricing table updated; unpriced calls and calls estimated at community prices will be recalculated in the background.", "ja-JP": "コミュニティ価格表を更新しました。価格未設定の呼び出しとコミュニティ価格で推定した呼び出しは、バックグラウンドで再計算されます。", "ru-RU": "Таблица цен сообщества обновлена; вызовы без цены и вызовы, оценённые по ценам сообщества, будут пересчитаны в фоне." },
  "社区价格表已是最新": { "en-US": "Community pricing table is up to date", "ja-JP": "コミュニティ価格表は最新です", "ru-RU": "Таблица цен сообщества актуальна" },
  "无公开 API 价格": { "en-US": "No public API price", "ja-JP": "公開 API 価格なし", "ru-RU": "Нет публичной цены API" },
  "其他：{0}": { "en-US": "Other: {0}", "ja-JP": "その他：{0}", "ru-RU": "Прочее: {0}" },
  "{0} 次调用": { "en-US": "{0} calls", "ja-JP": "{0} 件の呼び出し", "ru-RU": "вызовов: {0}" },
  "缓存读": { "en-US": "Cache read", "ja-JP": "キャッシュ読み取り", "ru-RU": "Чтение кэша" },
  "缓存写": { "en-US": "Cache write", "ja-JP": "キャッシュ書き込み", "ru-RU": "Запись в кэш" },
  "5 分钟缓存写": { "en-US": "5-min cache write", "ja-JP": "5 分キャッシュ書き込み", "ru-RU": "Запись в кэш (5 мин)" },
  "1 小时缓存写": { "en-US": "1-hour cache write", "ja-JP": "1 時間キャッシュ書き込み", "ru-RU": "Запись в кэш (1 ч)" },
  "内置：{0}": { "en-US": "Built-in: {0}", "ja-JP": "内蔵：{0}", "ru-RU": "Встроенная: {0}" },
  "社区：{0}": { "en-US": "Community: {0}", "ja-JP": "コミュニティ：{0}", "ru-RU": "Сообщество: {0}" },
  "社区价格表": { "en-US": "Community pricing table", "ja-JP": "コミュニティ価格表", "ru-RU": "Таблица цен сообщества" },
  "立即更新": { "en-US": "Update now", "ja-JP": "今すぐ更新", "ru-RU": "Обновить сейчас" },
  "自动更新社区价格": { "en-US": "Auto-update community prices", "ja-JP": "コミュニティ価格を自動更新", "ru-RU": "Автообновление цен сообщества" },
  "未定价的模型": { "en-US": "Unpriced models", "ja-JP": "価格未設定のモデル", "ru-RU": "Модели без цены" },
  "按社区价估算的模型": { "en-US": "Models estimated at community prices", "ja-JP": "コミュニティ価格で推定したモデル", "ru-RU": "Модели с оценкой по ценам сообщества" },
  "内置价格与社区价格不一致": { "en-US": "Built-in and community prices differ", "ja-JP": "内蔵価格とコミュニティ価格の不一致", "ru-RU": "Встроенные цены расходятся с ценами сообщества" },
  "目前没有未定价的模型": { "en-US": "No unpriced models right now", "ja-JP": "現在、価格未設定のモデルはありません", "ru-RU": "Сейчас нет моделей без цены" },
  "目前没有按社区价估算的模型": { "en-US": "No models are estimated at community prices right now", "ja-JP": "現在、コミュニティ価格で推定しているモデルはありません", "ru-RU": "Сейчас нет моделей с оценкой по ценам сообщества" },
  "目前没有不一致的条目": { "en-US": "No differences right now", "ja-JP": "現在、不一致はありません", "ru-RU": "Сейчас расхождений нет" },
  "社区价格表检查完成，但设置重载失败；仍显示旧数据": { "en-US": "Community pricing table check finished, but reloading settings failed; showing old data", "ja-JP": "コミュニティ価格表の確認は完了しましたが、設定の再読み込みに失敗しました。古いデータを表示しています", "ru-RU": "Проверка таблицы цен сообщества завершена, но перезагрузить настройки не удалось; показаны старые данные" }
}
EOF
cd "$(git rev-parse --show-toplevel)/frontend"
node /tmp/vibeone-batch5-i18n/diff.mjs /tmp/vibeone-batch5-i18n/catalog-before.json src/i18n/generated/catalog.json /tmp/vibeone-batch5-i18n/translations.json
node /tmp/vibeone-batch5-i18n/fill.mjs "$PWD/src/i18n/locales" /tmp/vibeone-batch5-i18n/translations.json
```

Expected: 第一条输出 `added 36, removed 2`,第二条输出 `filled 36 sources`。这 36 条就是 translations.json 的 36 个键,两条移除的是「已定价 {0} / {1} 次调用」和旧的价格表说明。规划时在仓库副本上照本批代码实跑过,结果相同。

如果比对输出 `unexpected added` / `missing added` / `unexpected removed` 中的任何一行,说明代码里的源串与 Task 5.2–5.6 写的不一致(常见原因是全角/半角标点或空格)。处理方式是以本计划为准改代码,然后从 Step 3 重跑;不要改 catalog,也不要改译文表。

- [ ] **Step 5: 再构建一次,确认译文齐全且构建幂等**

```bash
cd "$(git rev-parse --show-toplevel)/frontend"
node -e 'for (const l of ["en-US","ja-JP","ru-RU"]) { const m=require("./src/i18n/locales/"+l+".json"); const e=Object.entries(m).filter(([,v])=>v===""); if (e.length) { console.error(l, e.map(([k])=>k)); process.exitCode=1; } }'
shasum src/i18n/locales/*.json src/i18n/generated/catalog.json > /tmp/vibeone-batch5-i18n/after-fill.sha
npm run build && shasum -c /tmp/vibeone-batch5-i18n/after-fill.sha
node --test tests/i18nLocales.test.mjs tests/usagePricingPanel.test.mjs
```

Expected:
- 第一条没有输出。
- `shasum -c` 对五个文件都输出 `OK`,说明第二次构建不再改动 catalog 和译文。
- 两组测试 PASS,其中包括 i18nLocales 的四条和「「立即更新」的 catalog 条目只属于价格面板」。

- [ ] **Step 6: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add frontend/src/i18n/generated/catalog.json frontend/src/i18n/locales/zh-CN.json frontend/src/i18n/locales/en-US.json frontend/src/i18n/locales/ja-JP.json frontend/src/i18n/locales/ru-RU.json frontend/tests/usagePricingPanel.test.mjs
git commit -m "chore(i18n): 补社区价界面文案的英日俄翻译"
rm -rf /tmp/vibeone-batch5-i18n
```

---

### Task 5.8: 真机用量库副本:修复前后费用与计数对比探针(env 门控,默认跳过)

**Files:**
- Create: `internal/usage/runtime/pricing_probe_source_test.go`:副本目录守护和三件套拷贝,含一条默认运行的守护测试
- Create: `internal/usage/runtime/pricing_probe_test.go`:探针本体

**Interfaces:**
- Consumes:
  - `store.Open(ctx, path)`、`(*store.Store).AwaitStartupMaintenance()`、`(*store.Store).GetDashboard(ctx, usage.DashboardFilter, store.QueryOptions{})`、`(*store.Store).Close()`
  - `pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})`、`pricing.NewUpdater(pricing.UpdateConfig{CatalogPath, Community})`、`(*pricing.Updater).CurrentCatalog/CommunityStatus`(`CommunityStatus.Bundled/Version/Entries`)、`pricing.CostSourceCommunity`
  - `appdata.EnsureUsageSubdir`、`appdata.UsagePriceCatalogPath`
  - `NewPricing(updater)`、`(*Pricing).RepriceStored(ctx, repo RepriceStore, scope RepriceScope) (int, error)`、`RepriceScope{Corrections: true, Community: true}`
  - `usage.Dashboard.KnownCostMicroUSD`、`usage.PriceCoverage{PricedAttempts, TotalAttempts, ApproximateAttempts}`
- Produces: 只有测试。环境变量 `VIBEONE_PROBE_PRICING_DB=<副本目录>`,目录里放 `usage.db`,以及可选的 `usage.db-wal`、`usage.db-shm`。
- 安全约束(docs/spec/common-mistakes「用系统 sqlite3 直接打开应用正开着的 WAL 库」):
  - 探针从不碰 `~/.vibeone`:路径中任何一段是 `.vibeone`(不区分大小写,按整段比对)就直接失败,解开符号链接之后也照此判断。
  - 探针先把副本再拷进 `t.TempDir()` 才打开,用户给的副本保持不动,可以反复运行。
  - 定价用全新的临时 HOME:精选表取内置版本,社区价格表取随应用附带的子集,与新装用户一致,不联网。

- [ ] **Step 1: 写副本守护与拷贝** — `internal/usage/runtime/pricing_probe_source_test.go`

```go
package runtime

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	probeDatabaseName = "usage.db"
	probeVibeOneDir   = ".vibeone"
)

// probeCompanionFiles 是 WAL 模式下与主库一起拷的两个文件;已 checkpoint 时可以不存在。
var probeCompanionFiles = []string{"usage.db-wal", "usage.db-shm"}

func TestProbeSourceDirRejectsVibeOneDirectories(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, ".vibeone", "data", "usage")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	rejected := []string{live}
	if link := filepath.Join(root, "copy"); os.Symlink(live, link) == nil {
		rejected = append(rejected, link)
	}
	// macOS 默认的 APFS 不区分大小写:.VibeOne、.VIBEONE 就是 live 目录。
	for _, name := range []string{".VibeOne", ".VIBEONE"} {
		rejected = append(rejected, probeTempDir(t, name))
	}
	for _, dir := range rejected {
		if _, err := probeSourceDir(dir); err == nil {
			t.Fatalf("%s 指向 .vibeone,应被拒绝", dir)
		}
	}
	for _, dir := range []string{root, probeTempDir(t, ".vibeone-copy")} {
		if _, err := probeSourceDir(dir); err != nil {
			t.Fatalf("普通副本目录被拒: %v", err)
		}
	}
}

func probeTempDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// probeSourceDir 解开符号链接后拒绝任何 .vibeone 下的目录:外部连接打开 live 库会让应用 SIGBUS。
func probeSourceDir(sourceDir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(sourceDir)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(strings.Split(filepath.ToSlash(resolved), "/"), isProbeVibeOneSegment) {
		return "", fmt.Errorf("%s 位于 %s 目录下:只能指向用 cp 拷出来的副本目录", resolved, probeVibeOneDir)
	}
	return resolved, nil
}

// isProbeVibeOneSegment 按整段、不区分大小写比对:EvalSymlinks 不会把 .VibeOne 规范成 .vibeone。
func isProbeVibeOneSegment(segment string) bool {
	return strings.EqualFold(segment, probeVibeOneDir)
}

// copyProbeDatabase 把副本目录里的三件套再拷进测试临时目录,返回其中 usage.db 的路径。
func copyProbeDatabase(t *testing.T, sourceDir string) string {
	t.Helper()
	resolved, err := probeSourceDir(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, probeDatabaseName)
	if err := copyProbeFile(filepath.Join(resolved, probeDatabaseName), target); err != nil {
		t.Fatal(err)
	}
	for _, name := range probeCompanionFiles {
		err := copyProbeFile(filepath.Join(resolved, name), filepath.Join(targetDir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return target
}

func copyProbeFile(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}
```

- [ ] **Step 2: 写探针本体** — `internal/usage/runtime/pricing_probe_test.go`

```go
package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// pricingProbeEnv 指向一个目录,里面是按 live 库探测协议用 cp 拷出的 usage.db 三件套。
// 探针把它们再拷进自己的临时目录后才打开,原副本保持不动,可以反复运行。
const pricingProbeEnv = "VIBEONE_PROBE_PRICING_DB"

const (
	probeRecentWindow   = 24 * time.Hour
	probeWindowSlack    = time.Hour
	probeMicroUSDPerUSD = 1_000_000
	// 只读旁路连接:读事实表的成本列,不经 store 的桶缓存。busy_timeout 防后台写事务的瞬时锁。
	probeReaderQuery = "mode=ro&_pragma=busy_timeout(5000)"
)

// probeHistoryStart 早于任何用量记录,作「全部历史」的起点。
var probeHistoryStart = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

const probeCommunitySource = string(pricing.CostSourceCommunity)

const probeFactsSQL = `SELECT COUNT(*),
	COALESCE(SUM(CASE WHEN cost_covered=1 THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_micro_usd IS NOT NULL THEN cost_micro_usd ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_source='` + probeCommunitySource + `' THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_source='` + probeCommunitySource + `'
		AND cost_micro_usd IS NOT NULL THEN cost_micro_usd ELSE 0 END),0)
	FROM network_attempts WHERE started_at>=? AND started_at<?`

const probeUnpricedSQL = `SELECT model, COUNT(*) FROM network_attempts
	WHERE cost_covered=0 AND started_at>=? AND started_at<? GROUP BY model`

type probeWindow struct {
	name     string
	from, to time.Time
}

// probeFacts 直接读事实表的成本列;修复前的那次读数就是库里原样存着的值。
type probeFacts struct {
	total, priced, approximate        int64
	costMicroUSD, approximateMicroUSD int64
	unpricedByModel                   map[string]int64
}

// probeResult 是一个时间窗的一次读数:事实表一份,用量页同源的看板(桶缓存)一份。
type probeResult struct {
	window probeWindow
	facts  probeFacts
	board  usage.Dashboard
}

type probeTarget struct {
	db      *store.Store
	reader  *sql.DB
	windows []probeWindow
}

// 默认跳过;只能用 -run '^TestProbePricingBeforeAfterRealCopy$' 单独运行,需要用户同意拷贝用量库。
func TestProbePricingBeforeAfterRealCopy(t *testing.T) {
	source := os.Getenv(pricingProbeEnv)
	if source == "" {
		t.Skip("设置 " + pricingProbeEnv + "=<usage.db 三件套副本所在目录> 才运行")
	}
	ctx := context.Background()
	adapter := probePricing(ctx, t)
	target := openProbeTarget(ctx, t, copyProbeDatabase(t, source))
	before := measureProbe(ctx, t, target)
	started := time.Now()
	count, err := adapter.RepriceStored(ctx, target.db, RepriceScope{Corrections: true, Community: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("RepriceStored 写回 %d 行,用时 %s", count, time.Since(started).Round(time.Millisecond))
	after := measureProbe(ctx, t, target)
	for index := range before {
		logProbeComparison(t, before[index], after[index])
		checkProbeInvariants(t, before[index], after[index])
	}
}

// probePricing 换一个全新的临时 HOME:精选表取随应用内置的版本,社区价格表取随应用附带的子集,
// 与新装用户一致;生产拉取在测试进程里本来就被禁止,这里也不会联网。
func probePricing(ctx context.Context, t *testing.T) *Pricing {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	fetcher, err := pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	updater, err := pricing.NewUpdater(pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: fetcher})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := updater.CurrentCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status, err := updater.CommunityStatus(ctx)
	if err != nil || !status.Bundled {
		t.Fatalf("社区价格表应是随应用附带的副本: %#v, %v", status, err)
	}
	t.Logf("精选表 %s;社区价格表内置副本 %s,%d 个模型", catalog.Version, status.Version, status.Entries)
	adapter, err := NewPricing(updater)
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func openProbeTarget(ctx context.Context, t *testing.T, path string) probeTarget {
	t.Helper()
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// 启动对账在后台跑,读数前必须等它结束(common-mistakes「启动维护」)。
	db.AwaitStartupMaintenance()
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: probeReaderQuery}).String()
	reader, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	return probeTarget{db: db, reader: reader, windows: probeWindows(time.Now().UTC())}
}

func probeWindows(now time.Time) []probeWindow {
	end := now.Add(probeWindowSlack)
	return []probeWindow{
		{name: "最近 24 小时", from: now.Add(-probeRecentWindow), to: end},
		{name: "全部历史", from: probeHistoryStart, to: end},
	}
}

// measureProbe 第一次调用时看板会为 UTC 建桶缓存;之后补价的增量桶重建就作用在这份缓存上。
func measureProbe(ctx context.Context, t *testing.T, target probeTarget) []probeResult {
	t.Helper()
	results := make([]probeResult, 0, len(target.windows))
	for _, window := range target.windows {
		facts, err := readProbeFacts(ctx, target.reader, window)
		if err != nil {
			t.Fatal(err)
		}
		filter := usage.DashboardFilter{FromUTC: window.from, ToUTC: window.to,
			Timezone: "UTC", PricingMode: usage.PricingModeSnapshot}
		board, err := target.db.GetDashboard(ctx, filter, store.QueryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, probeResult{window: window, facts: facts, board: board})
	}
	return results
}

func readProbeFacts(ctx context.Context, reader *sql.DB, window probeWindow) (probeFacts, error) {
	from, to := window.from.UnixMicro(), window.to.UnixMicro()
	facts := probeFacts{unpricedByModel: map[string]int64{}}
	err := reader.QueryRowContext(ctx, probeFactsSQL, from, to).Scan(&facts.total, &facts.priced,
		&facts.costMicroUSD, &facts.approximate, &facts.approximateMicroUSD)
	if err != nil {
		return probeFacts{}, err
	}
	rows, err := reader.QueryContext(ctx, probeUnpricedSQL, from, to)
	if err != nil {
		return probeFacts{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var model string
		var count int64
		if err := rows.Scan(&model, &count); err != nil {
			return probeFacts{}, err
		}
		facts.unpricedByModel[model] = count
	}
	return facts, rows.Err()
}

func logProbeComparison(t *testing.T, before, after probeResult) {
	t.Helper()
	b, a := before.facts, after.facts
	t.Logf("[%s] 调用 %d 次", before.window.name, a.total)
	t.Logf("  费用合计       %s → %s", probeUSD(b.costMicroUSD), probeUSD(a.costMicroUSD))
	t.Logf("  已定价         %d → %d", b.priced, a.priced)
	t.Logf("  近似(社区价)   %d → %d,金额 %s → %s", b.approximate, a.approximate,
		probeUSD(b.approximateMicroUSD), probeUSD(a.approximateMicroUSD))
	t.Logf("  未定价         %d → %d", b.total-b.priced, a.total-a.priced)
	bc, ac := before.board.PriceCoverage, after.board.PriceCoverage
	t.Logf("  用量页看板     费用 %s → %s,已定价 %d/%d → %d/%d,近似 %d → %d",
		probeUSD(before.board.KnownCostMicroUSD), probeUSD(after.board.KnownCostMicroUSD),
		bc.PricedAttempts, bc.TotalAttempts, ac.PricedAttempts, ac.TotalAttempts,
		bc.ApproximateAttempts, ac.ApproximateAttempts)
	for _, model := range probeUnpricedModels(b, a) {
		label := model
		if label == "" {
			label = "(空模型名)"
		}
		t.Logf("  未定价 %-40s %d → %d", label, b.unpricedByModel[model], a.unpricedByModel[model])
	}
}

// probeUnpricedModels 按修复前的未定价次数从多到少,列出两次读数里出现过的模型。
func probeUnpricedModels(before, after probeFacts) []string {
	models := make([]string, 0, len(before.unpricedByModel)+len(after.unpricedByModel))
	for model := range before.unpricedByModel {
		models = append(models, model)
	}
	for model := range after.unpricedByModel {
		if _, seen := before.unpricedByModel[model]; !seen {
			models = append(models, model)
		}
	}
	slices.SortFunc(models, func(left, right string) int {
		return cmp.Or(cmp.Compare(before.unpricedByModel[right], before.unpricedByModel[left]), strings.Compare(left, right))
	})
	return models
}

// checkProbeInvariants:补价只改成本列,不增删调用;写回只认「新结果已定价」,所以已定价只增不减;
// 全部历史窗口里,看板(桶缓存,增量重建)与事实表的费用变化必须相同,否则增量桶重建漏了行。
func checkProbeInvariants(t *testing.T, before, after probeResult) {
	t.Helper()
	name := before.window.name
	if after.facts.total != before.facts.total {
		t.Errorf("[%s] 调用总数变了: %d → %d", name, before.facts.total, after.facts.total)
	}
	if after.facts.priced < before.facts.priced {
		t.Errorf("[%s] 已定价变少: %d → %d", name, before.facts.priced, after.facts.priced)
	}
	if !before.window.from.Equal(probeHistoryStart) {
		return
	}
	factsDelta := after.facts.costMicroUSD - before.facts.costMicroUSD
	boardDelta := after.board.KnownCostMicroUSD - before.board.KnownCostMicroUSD
	if factsDelta != boardDelta {
		t.Errorf("[%s] 看板费用变化 %s 与事实表 %s 不一致", name, probeUSD(boardDelta), probeUSD(factsDelta))
	}
}

func probeUSD(microUSD int64) string {
	return fmt.Sprintf("$%.2f", float64(microUSD)/probeMicroUSDPerUSD)
}
```

两个文件分别为 111 行和 263 行,每个函数都不超过 30 行。规划时用桩包按这些签名做过 `go vet`,并在临时目录跑过守护测试与默认跳过。

- [ ] **Step 3: 默认路径确认:守护测试通过,探针跳过**

```bash
cd "$(git rev-parse --show-toplevel)"
gofmt -l internal/usage/runtime/ && go vet ./internal/usage/runtime/
go test ./internal/usage/runtime/ -count=1 -run '^TestProbeSourceDirRejectsVibeOneDirectories$|^TestProbePricingBeforeAfterRealCopy$' -v
```

Expected: `gofmt -l` 没有输出,`go vet` 通过。`TestProbeSourceDirRejectsVibeOneDirectories` PASS,`TestProbePricingBeforeAfterRealCopy` 输出 `--- SKIP`,跳过原因为「设置 VIBEONE_PROBE_PRICING_DB=<usage.db 三件套副本所在目录> 才运行」。

- [ ] **Step 4: 变异检验(确认守护真在拦 .vibeone)**

```bash
cd "$(git rev-parse --show-toplevel)"
sed -i '' 's/probeVibeOneDir   = ".vibeone"/probeVibeOneDir   = ".vibeone-x"/' internal/usage/runtime/pricing_probe_source_test.go
go test ./internal/usage/runtime/ -count=1 -run '^TestProbeSourceDirRejectsVibeOneDirectories$'; echo "exit=$?"
git checkout -- internal/usage/runtime/pricing_probe_source_test.go 2>/dev/null || sed -i '' 's/probeVibeOneDir   = ".vibeone-x"/probeVibeOneDir   = ".vibeone"/' internal/usage/runtime/pricing_probe_source_test.go
go test ./internal/usage/runtime/ -count=1 -run '^TestProbeSourceDirRejectsVibeOneDirectories$'; echo "exit=$?"
/tmp/vibeone-mutate.sh internal/usage/runtime/pricing_probe_source_test.go 's/return strings.EqualFold(segment, probeVibeOneDir)/return segment == probeVibeOneDir/' ./internal/usage/runtime/ '^TestProbeSourceDirRejectsVibeOneDirectories$'
/tmp/vibeone-mutate.sh internal/usage/runtime/pricing_probe_source_test.go 's/return strings.EqualFold(segment, probeVibeOneDir)/return strings.Contains(strings.ToLower(segment), probeVibeOneDir)/' ./internal/usage/runtime/ '^TestProbeSourceDirRejectsVibeOneDirectories$'
```

Expected: 变异后 FAIL,报「…指向 .vibeone,应被拒绝」,输出 `exit=1`。还原后 `exit=0`。文件此时还没提交,`git checkout` 会失败,所以命令里用 `sed` 反向还原兜底。最后两条都输出「变异被杀死」:第一条证明守护不区分大小写(`.VibeOne`、`.VIBEONE` 必须被拒),第二条证明守护按整段比对(`.vibeone-copy` 这类目录不会被误拒)。`/tmp/vibeone-mutate.sh` 不存在时按 Batch 1「共用:变异检验脚本」重建。

- [ ] **Step 5: 提交**

```bash
cd "$(git rev-parse --show-toplevel)"
git add internal/usage/runtime/pricing_probe_source_test.go internal/usage/runtime/pricing_probe_test.go
git commit -m "test(usage): 增加定价修复前后对比的真机副本探针"
```

- [ ] **Step 6: 真机副本运行(必须先征得用户同意拷贝用量库;只用 cp,不用 sqlite3 CLI 碰 live 库)**

```bash
# 1. 拷三件套到临时目录。最好先退出 VibeOne 或等它空闲,拷贝期间若有写入,副本可能不一致
probe=$(mktemp -d /tmp/vibeone-pricing-probe.XXXXXX)
cp ~/.vibeone/data/usage/usage.db "$probe"/
cp ~/.vibeone/data/usage/usage.db-wal ~/.vibeone/data/usage/usage.db-shm "$probe"/ 2>/dev/null || true
ls -la "$probe"
# 2. 探针在 t.TempDir() 里再拷一份才打开,$probe 保持不动,可以反复运行
cd "$(git rev-parse --show-toplevel)"
VIBEONE_PROBE_PRICING_DB="$probe" go test ./internal/usage/runtime/ -count=1 -timeout 60m \
  -run '^TestProbePricingBeforeAfterRealCopy$' -v 2>&1 | tee /tmp/vibeone-pricing-probe.log
# 3. 收尾
rm -rf "$probe"
```

源路径以 `appdata.UsageDatabasePath()` 为准(`~/.vibeone` + `data/usage/usage.db`,见 `internal/appdata/paths.go:94`)。

Expected: `PASS`。日志依次包含:
- 「精选表 2026-10-09;社区价格表内置副本 litellm:…,N 个模型」;
- 「RepriceStored 写回 X 行」;
- `[最近 24 小时]` 与 `[全部历史]` 两段,每段有费用合计、已定价、近似(社区价)、未定价、用量页看板各一行,以及逐模型的未定价 `前 → 后`。

修复后应满足以下几点:
- 未定价只剩内置表和社区表都不认识的模型(例如 `gpt-5.3-codex-spark`、`codex-auto-review`)。
- `claude-opus-5-5` 等新模型从未定价中消失。
- 内置表不认识、社区表认识的模型计入「近似」。

把 `/tmp/vibeone-pricing-probe.log` 原样贴进 PR 描述,再删掉该文件。若 `checkProbeInvariants` 报「看板费用变化 … 与事实表 … 不一致」,按增量桶重建漏行处理,回到 Batch 1 Task 1.7 定位,不要放宽断言。

---

### Batch 5 verification

```bash
cd "$(git rev-parse --show-toplevel)"
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
wails3 generate bindings -f '' -clean=true
cd frontend && npm run build && npm test
cd .. && git status --short frontend/src/i18n   # 期望无输出:构建不再改写 catalog / locale
git diff --check main...HEAD
grep -rn "下次启动补齐" frontend/src || echo "ok: 旧说明已全部移除"
go test ./internal/usage/runtime/ -count=1 -run '^TestProbePricingBeforeAfterRealCopy$' -v   # 期望 --- SKIP
```

确认 Task 5.2、5.4、5.5、5.8 的变异检验各自重跑一遍都会变红。之后按 CLAUDE.md 走 `superpowers:requesting-code-review`(独立子代理)。最后经用户同意,跑一次 Task 5.8 Step 6 的真机副本探针,并把输出贴进 PR 描述。

### Open items for this batch

1. **current 计价口径不披露近似**(已决定,有记录):前端只按快照价口径显示「其中 $Y 按社区价估算」。`pricingMode=current` 时后端 `PriceProjector` 不带价格来源,`approximate*` 恒为 0,卡片会显示成精确值。界面没有切到 current 的入口,`usageCostView.test.mjs` 的「界面没有切到 current 计价口径的入口」把它钉住。要加入口,需要先另立一项,给 `PriceProjector` 加带来源的可选投影接口。
2. **三种失败文案的定义位置**(依赖 Batch 4):`usageSettingsSection.test.mjs` 只在 `internal/usage/**` 的非测试 Go 文件里找这三句文案。Batch 4 已把三个哨兵定义在 `internal/usage/service/community.go`(`ErrCommunityPricesUnreachable` / `ErrCommunityPricesRejected` / `ErrCommunityPricesBusy`),由 `service.go` 的 `publicError` 经 `communityPricePublicError` 放行,在搜索范围内。以后挪到 `internal/usage` 之外,需要同时调整该测试的搜索目录。
3. **视觉核对**(可选,不替代测试):在前端预览环境(见用户记忆「前端可脱离 Wails 预览」)分别用日光和夜幕主题,看费用卡片的四种状态和设置页三张清单。确认 warn / cost 色在两个主题下都可读,没有圆角,也没有阴影叠加。

### Interface notes(与其它批次的契约,已与 Batch 4 对齐)

- bridge 返回 `usage.CommunityPriceUpdateResult{checkedAt, updated, version?, entries}`,前端只读 `updated`。
- `communityTable.fetchedAt` 在用内置副本时缺省,前端据此显示「尚未下载，使用随应用附带的副本」;零值时间也按同样处理。前端不读 `communityTable.autoUpdate`,开关只认 `Settings.communityPriceAutoUpdate`(缺省按 true)。
- `unknownModels[].reason`:`no_public_price` 显示「无公开 API 价格」,`other` 显示「其他」,其余代码原样显示为「其他：<代码>」。前端测试从 Go 源码核对这两个常量。
- 开关名「自动更新社区价格」,按钮名「立即更新」。en / ja / ru 译文分别为:Auto-update community prices / Update now,コミュニティ価格を自動更新 / 今すぐ更新,Автообновление цен сообщества / Обновить сейчас。
- 立即更新失败时,界面原样显示后端的三种对外文案:「无法连接社区价格表」「社区价格表未通过校验，已保留上次的副本」「社区价格表正在更新」。
