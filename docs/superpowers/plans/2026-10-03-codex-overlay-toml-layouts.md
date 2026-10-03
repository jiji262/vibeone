# Codex overlay TOML 写法边界 Implementation Plan

> 主代理逐项 TDD 实现(每项先红后绿、跑全包),再用 Workflow 做独立评审 + 对抗式测试,最后全量基线。

**Goal:** Codex OTel overlay 对用户 config.toml 的各种合法写法都能启用、都能停用,停用后绝不留下本机 exporter 与 token。

**Spec / 依据:** `docs/spec/common-mistakes.md`「根级点号键 + 冲突恢复生成非法 TOML(已修,2026-10-01)」的「仍存在的既有限制」三条。2026-10-03 已用探针在当前代码上全部复现。

**外部事实(真机 codex 0.154,临时 CODEX_HOME,不碰 ~/.codex):** 接受 `otel.x = …` + `[otel.y.z]` 子表、接受 `[otel] # 注释`;拒绝重复 `[otel]`、拒绝 `otel.x = …` 之后再写 `[otel]` 表头。与 TOML 1.0 一致。

## 根因与修法

| # | 现象 | 根因 | 修法 |
|---|---|---|---|
| 1a | 生效期间表头改成 `[otel] # mine` → 停用「成功」、token 留下 | `exactCodexRoot` 拿整行重新走严格的 `canonicalTOMLHeader`,行尾注释让它认不出表 | 直接用 `collectTOMLHeaders` 已解析好的 `header.canonical` / `header.array`(`parseCollectedHeader` 本就容忍行尾注释) |
| 1b | 生效期间把 `[otel]` 表改写成根级 `otel.x = …` → 停用「成功」、token 留下 | 恢复只从 `[otel]` 表读当前接管值;根级点号写法的当前值被当成「缺失」,全记冲突,冲突清洗只处理「存在」的字段 | 恢复前把当前文件根部的 `otel.*` 赋值规整进 `[otel]` 表(表内相对键),再走原有合并 |
| 2 | 原文件 `otel.x` + `[otel.y]` 子表 → 启用被拒 | `makeTOMLHeaderPrefix` 不接受点号键建的表作表头前缀,比 TOML 1.0 严 | 允许 `tomlDottedTable` 作前缀;表头目标本身仍不能是点号键建的表(重复定义照旧拒绝) |
| 3 | 原文件 `otel.environment` + `otel.exporter` → 启用被拒 | apply 只把**接管**键从根部收走,非接管 `otel.*` 留在根部,随后追加的 `[otel]` 表重复定义 | apply 先把根部的非接管 `otel.*` 规整进 `[otel]` 表 |
| — | 上一轮的「只剩子表时新建 `[otel]` 表」分支 | 只为绕开第 2 条的校验器限制 | 第 2 条修好后删掉,还原为插回根部(保持原写法) |

## 不变式

- `codexOwnedFields` 键集合不变;fast path(文件逐字节等于上次输出)仍逐字节还原原文件。
- 恢复结果必须通过 `validateCodex`,且不含本机 token / `127.0.0.1:18082`。
- 规整只在「必须」时发生(有根级 `otel.*` 且需要与表共存);没有冲突、没有被改动的原文件不改写法。

## 步骤

- [ ] 1a:测试(生效期间改表头注释 → 停用无 token;原文件带表头注释 → 可启用、停用逐字节还原;更新钉住「拒绝」的旧对抗用例)→ 改 `exactCodexRoot` → 全包绿。
- [ ] 2:校验器表驱动测试(TOML 1.0 规范示例 + 真机探针结论)→ 改 `makeTOMLHeaderPrefix` → 去掉 5a/5b 两个 skip → 全包绿;删掉新建表分支,改相应测试。
- [ ] 3:测试(混写原文件可启用、停用还原语义、无 token)→ apply 规整非接管根级 `otel.*` → 去掉「非接管兄弟键」skip → 全包绿。
- [ ] 1b:测试(生效期间改写成点号键 → 停用无 token、还原原值;用户改了值 → 记冲突、清洗 token)→ 恢复前规整当前文件 → 全包绿。
- [ ] 变异检验(每项);独立评审 + 对抗式测试;全量基线;更新 `common-mistakes.md`。
