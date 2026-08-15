import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// finding:lastRelayRequestUnix 按客户端粒度记录且 503 也会触发,不能用来断言
// 「新渠道已生效」(docs/superpowers/specs/2026-08-09-client-access-ux-redesign.md
// Phase 1 第 3 条)。这里对源码做定向静态断言,确认「测试连通」复用
// resolveTierTarget + runModelAdapterTest,且绝不出现 lastRelayRequestUnix。
const composablePath = fileURLToPath(new URL("../src/composables/useClientVerification.js", import.meta.url));
const composableSource = readFileSync(composablePath, "utf8");
const panelPath = fileURLToPath(new URL("../src/components/clients/ClientDetailPanel.vue", import.meta.url));
const panelSource = readFileSync(panelPath, "utf8");

test("buildVerificationAdapter 复用 resolveTierTarget 解析默认档", () => {
  const anchor = composableSource.indexOf("function buildVerificationAdapter");
  assert.ok(anchor >= 0, "未找到 buildVerificationAdapter,useClientVerification.js 结构可能已变化");
  const body = composableSource.slice(anchor, composableSource.indexOf("\n  }", anchor));
  assert.match(body, /resolveTierTarget\(/);
});

test("verify 调用真实的 runModelAdapterTest", () => {
  assert.match(composableSource, /runModelAdapterTest\(adapter\)/);
});

test("生效确认不依赖 lastRelayRequestUnix", () => {
  assert.doesNotMatch(composableSource, /lastRelayRequestUnix/);
  assert.doesNotMatch(panelSource, /lastRelayRequestUnix/);
});

// 「测试连通」按钮已并入台阶 ③ 的验收清单(「渠道能回包」那一条),
// 入口从独立按钮改为 StepApply 的 verify 事件,但仍是同一条 useClientVerification 链路。
const applyPath = fileURLToPath(new URL("../src/components/clients/steps/StepApply.vue", import.meta.url));
const applySource = readFileSync(applyPath, "utf8");

test("ClientDetailPanel 把验证接到验收清单，仍走 useClientVerification", () => {
  assert.match(panelSource, /useClientVerification\(/);
  assert.match(panelSource, /@verify="verification\.verify"/);
  assert.match(applySource, /渠道能回包/);
  assert.match(applySource, /emit\("verify"\)/);
});

// finding:handleOverrideChange(档位覆写)与 handleToggleEnabled 的关闭分支
// 都会改变默认档实际指向的渠道,若不重置验证结果,已展示的「链路验证通过」
// 横幅会在验证从未针对新目标运行过的情况下继续显示(对 codex 客户端尤其明显,
// 其唯一档位 "main" 恰好等于 CLIENT_DEFAULT_TIER.codex)。这里做定向计数断言:
// 切主 Provider(Step 4 已有)/ 档位覆写 / 关闭接管,三处都应调用 verification.reset()。
test("verification.reset 覆盖切换主 Provider / 档位覆写 / 关闭接管三个入口", () => {
  const matches = panelSource.match(/verification\.reset\(\)/g) || [];
  assert.ok(matches.length >= 3, `期望至少 3 处 verification.reset() 调用,实际 ${matches.length}`);
});
