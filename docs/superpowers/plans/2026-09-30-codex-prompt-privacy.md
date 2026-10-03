# Codex 提示词不外流 Implementation Plan

> **For agentic workers:** 由主代理用 Workflow 编排:Go 修复(TDD)与前端文案并行 → 独立评审 + 对抗式迁移验证 → 修复 → 翻译与全量验证。

**Goal:** VibeOne 不再让 Codex 的提示词原文离开这台电脑,也不再在本机采集它。

**Architecture:** Codex 的 OTel overlay 把 `log_user_prompt` 从强制 `true` 改为强制 `false`(字段仍由 overlay 接管,生效期间暂停提示词记录,恢复时还原用户原值)。恢复路径把旧版本写入的 `true` 认作「我们的旧值」,整份还原用户原值,而不是当作用户改动保留下来。

**Tech Stack:** Go(`internal/usage/overlay`)、Vue 前端文案、static-i18n。

**Spec / 依据:**
- 问题:`internal/usage/overlay/codex.go:80` 写 `log_user_prompt = true`;OTel 默认开启(`internal/usage/types.go:177`)且与接管开关无关;用户原来配置的导出地址会被原样转发(`internal/usage/runtime/exporter_snapshot*.go`、`internal/usage/otel/fanout_*`),不过滤提示词。
- Codex 官方语义:`log_user_prompt` 默认 `false`,此时 `codex.user_prompt` 事件带 `prompt="[REDACTED]"`,token 与用量字段照常上报(OpenAI Codex advanced config 文档)。用量统计不读提示词(全仓 Go 代码没有消费 Codex 提示词字段;搜索索引已随 facts-only 停用)。
- Claude 侧已是同一策略:`OTEL_LOG_USER_PROMPTS` 等内容型键留在 `claudeOwnedKeys` 里,apply 时清掉(`overlay/claude.go` facts-only 注释)。

## Global Constraints

- 工作区在 main 上有大量别人未提交的改动,另一个会话可能在改 `internal/backend`:禁止任何 git 写操作(add/commit/stash/checkout/reset/restore),不格式化没改的代码。
- 仓库 `CLAUDE.md` 验证基线、`docs/spec/common-mistakes.md`(尤其「默认 go test 写进真实 ~/.vibeone」「fake 命令测不出入参约束」)全部适用;overlay 包测试已有 `main_test.go`,新增测试沿用 `newTestManager` 等现有夹具,不触碰真实 `~/.codex`。
- 不改变 overlay 的不变式:`codexOwnedFields` 的键集合不变(旧 manifest 的 `LastAppliedOwned` 按键集合比对,删键会让所有已生效用户在下次启动时报 `DriftError`)。
- 前端改中文文案后不跑 `npm run build`(集成阶段统一扫描翻译)。任何产物不出现「z-switch」。

## 行为矩阵(测试必须覆盖)

| 场景 | 期望 |
|---|---|
| 新装:config.toml 没有 `[otel]` | apply 写 `log_user_prompt = false`;restore 回到原文件逐字节一致 |
| 用户原来 `log_user_prompt = true`(自有 collector) | 生效期间为 `false`;restore 还原成 `true` |
| 用户原来是根级点号键 `otel.log_user_prompt = true` | 同上(走 `RootOwnedAssignments` 路径) |
| **升级**:旧版本已生效,文件里是旧写入的 `true`,manifest 的 `LastAppliedOwned` 记的是 `true` 的指纹 | 下次 Enable 不报 `DriftError`,写成 `false` 并刷新 `LastAppliedOwned`;之后 Disable 还原用户原值,无 conflict |
| **升级后直接 Disable**(旧版本生效期间强退,新版本启动后先停用) | 旧 `true` 被认作我们的旧值,还原用户原值,无 conflict、不留下 `true` |
| 生效期间用户把 `log_user_prompt` 改成既不是 `false` 也不是旧值 `true` 的值(或改了 exporter) | 仍按原逻辑记 conflict、保留用户改动 |
| 生效期间用户手动改成 `true` | 已知取舍:与旧值不可区分,restore 还原成用户原值(偏向隐私);Enable/Compose 的漂移检测照常报 `DriftError` |

## Task A:overlay 修复(Go,TDD)

**Files:** `internal/usage/overlay/codex.go`、`internal/usage/overlay/codexrestore.go`(必要时 `codexfields.go`)、相关 `*_test.go`(`codex_test.go`、`manager_test.go`、`restore_conflict_test.go`、`codex_phase3_regression_test.go` 或新建 `codex_prompt_privacy_test.go`)。

- [ ] 先写行为矩阵的失败测试(新建 `codex_prompt_privacy_test.go`),跑 `go test ./internal/usage/overlay/ -run 'PromptPrivacy'` 看它们红。
- [ ] `codexOverlayTable` 改写 `log_user_prompt = false`,旁注依据(Codex 默认 redacted、用量不需要、与 Claude 侧 facts-only 一致)。
- [ ] 旧值识别:在 `mergeCodexRoot` 判定「当前值是不是我们的」时,除了与本二进制 applied 值比较,再接受一张**只含 `log_user_prompt → true`** 的旧写入值表(命名如 `legacyCodexAppliedValues`,注释写明来源版本与为什么只能收窄到这一个字段)。
- [ ] 现有测试里用「`true` 改成 `false`」模拟用户改动的用例(`restore_conflict_test.go:62`、`:212` 等)改成用不与 applied/旧值重合的改动,保持它们原本守护的语义;断言 applied 输出含 `log_user_prompt = true` 的用例改为 `false`;`codex_test.go` 里代表「旧版已生效文件」的夹具保留 `true` 作为升级用例输入。
- [ ] `go test ./internal/usage/overlay/ ./internal/usage/runtime/` 全绿;做一次变异检验:把旧值识别那行删掉,升级用例必须变红。

## Task B:前端与 README 文案(改成修复后的如实版)

**Files:** `frontend/src/state/onboarding.js`(codex 的 `[otel]` 项)、`frontend/src/components/guide/NetworkList.vue`(18082 行与「你原来配置的 OTel 导出地址」行)、`README.md`「联网清单」、`frontend/tests/onboarding.test.mjs`(对应断言)。

- Codex 项:VibeOne 还会写入一段 OTel 导出设置,让 Codex 把用量日志发到本机 127.0.0.1:18082;生效期间关闭提示词原文记录(`log_user_prompt = false`,即使你原来开过),停用后恢复你原来的设置。你原来配置过导出地址的话,VibeOne 会把收到的用量数据转发过去,其中不含提示词原文。目前默认写入,界面上还没有开关。
- 联网清单:18082 行去掉「Codex 的日志里还有你的提示词原文」;转发行去掉「Codex 的数据含提示词原文」。README 同步。
- 测试:`onboarding.test.mjs` 断言 codex 披露含 `log_user_prompt = false`、不再出现「提示词原文」被发送/转发的说法。

## 集成

- [ ] 独立代码评审(`superpowers:requesting-code-review` 模板)+ 对抗式验证者专门尝试打破「升级」与「根级点号键」两类迁移场景。
- [ ] 修复评审发现;`cd frontend && npm run build` 扫描,补 en/ja/ru 空条目;全量基线(CLAUDE.md「验证基线」五行)。
- [ ] `docs/spec/common-mistakes.md` 回写:改 overlay 接管字段的写入值时,旧版本写进用户文件的值必须被恢复路径认作「我们的」,且接管键集合不能变(否则全体老用户 DriftError)。
