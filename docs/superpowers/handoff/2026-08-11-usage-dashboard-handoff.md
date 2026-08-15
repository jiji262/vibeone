# Usage Dashboard 任务交接

> 接替 Codex session `019fe48f`(2026-08-09 11:27 → 08-11 11:38)。该 session 已终止,不要 resume
> (起点 212k 上下文 + 34 个子代理仍在 world_state 注册,详见文末「为什么不 resume」)。

## ⚠️ 先做这件事:产出全部未提交

**所有代码躺在 worktree 的工作区里,一次 `git checkout` 或 worktree 清理就没了。**

```bash
cd ~/.config/superpowers/worktrees/cursorhub/usage-dashboard
git status --short | wc -l    # 179:135 个未追踪 + 44 个已修改
```

接手第一步是提交它们,再谈别的。

## 现状(2026-08-11 实测)

| 项 | 值 |
|---|---|
| worktree | `~/.config/superpowers/worktrees/cursorhub/usage-dashboard` |
| 分支 | `codex/usage-dashboard` @ `f0b69ec` |
| `internal/usage/` | 388 实现 + 279 测试 = **667 个 .go,92,687 行** |
| 前端 | `UsageDashboard.vue` / `UsageSettings.vue` / `UsageRequestDetail.vue` + 5 个 state 模块 + `usageApi.js` + `components/usage/` |
| 未提交 | 135 未追踪 + 44 修改 |
| **`go build ./...`** | **❌ exit=1** |

### 编译错误(唯一失败的包)

```
# cursor/internal/usage/collector/claude
internal/usage/collector/claude/discovery.go:121:16: undefined: usagecollector
internal/usage/collector/claude/roots.go:98:16:  undefined: metadataCandidates
internal/usage/collector/claude/roots.go:99:22:  collector.prunePersistentIndex undefined
```

其余所有包编译通过。看错误形态(引用了不存在的包别名、常量、方法),像是并行子代理各改各的、最后没人做整合验证。

## 两个坑,接手前必须知道

**1. 分支名骗人。** `codex/usage-dashboard` 相对 main 有 76 个 commit、138 文件、+28,538 行,但里面**零个 usage 相关文件** —— 那些 commit 全是「多客户端接入」(`feat/multi-client-relay-plan1` 的内容,两个分支指向同一个 commit)。usage dashboard 的产出**一行都没进 commit**。

**2. 计划勾选完全没回写。** 三份 phase 计划共 133 个待办项,勾选数为 0,但代码实打实写了 9 万行。**不要按计划文件判断进度,以代码和测试为准。**

## 相关文档

| 文件 | 说明 |
|---|---|
| `docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md` | 设计(290 行),main 和 worktree 各有一份 |
| `docs/superpowers/plans/2026-08-09-usage-dashboard-master.md` | 总计划:固定契约 / 串并行顺序 / 分段质量门禁 / 完成定义 |
| `docs/superpowers/plans/2026-08-09-usage-phase{1-data,2-ui,3-realtime}.md` | 三阶段拆解(63 / 25 / 45 项) |

main 分支上另有少量相关改动:`internal/usage/integration/testdata/`(12 个 fixture)、`scripts/usagefixture/`(4 个 .go)、`frontend/src/views/About.vue`、router 与 MainLayout 各几行。

## 建议的接手顺序

1. **提交现状** —— 在 worktree 里 `git add -A && git commit`,先把 9 万行落袋。哪怕是 WIP commit。
2. **修 3 个编译错误** —— 只有一个包,`internal/usage/collector/claude/`。
3. **跑 `go test ./internal/usage/...`** —— 279 个测试文件,这才是真实进度的第一份证据。
4. **拿测试结果回填三份 phase 计划的勾选** —— 之后才谈得上"还剩什么"。
5. 再决定后续:合并回 main,还是继续在 worktree 里推进。

## 为什么不 resume 那个 session

| 事实 | 数据 |
|---|---|
| resume 起点上下文 | 211,906 token(窗口 258,400),立刻触发第 15 次 compaction |
| world_state 仍注册的子代理 | 34 个(`audit_app_wiring`、`fix_blob_cache_lock`…) |
| transcript 内嵌的旧版 AGENTS.md | 30 份,全部不含子代理禁令 |
| header 内嵌 `base_instructions` | 7,060 字符的旧「无限制」基座指令,已从磁盘删除但 transcript 里还在 |

新开会话起点约 30k。同样的活,fork 基数差 7 倍。

## 该 session 的成本(留作教训)

19,881 次请求 / 27.8 亿 token / 184 个子代理,92% 消耗在子代理上。根因是
`superpowers:subagent-driven-development` 假设子代理有干净上下文,而 Codex 的 `spawn_agent`
是 fork 父 transcript。已在 `~/.codex/AGENTS.md` 加了四条硬规则,详见那里的「Codex 子代理硬规则」。
