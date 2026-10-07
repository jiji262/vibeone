import test from "node:test";
import assert from "node:assert/strict";
import {
  MODAL_EXTRA,
  RESTORE_POLICY_SNAPSHOT,
  chooseRestorePolicy,
  restoreNeedsChoice,
  restoreSummaryText,
  runRestore,
  withRestoreSummary,
} from "../src/state/restoreChoice.js";

const BASE = { title: "停用接管", content: "将撤下接管配置。", confirmText: "停用并恢复", cancelText: "取消" };

function fakeConfirm(answer) {
  const calls = [];
  return { calls, confirm: async (options) => { calls.push(options); return answer; } };
}

test("restoreNeedsChoice 只在默认策略会保留外部修改时为真", () => {
  assert.equal(restoreNeedsChoice(["env.ANTHROPIC_BASE_URL"]), true);
  assert.equal(restoreNeedsChoice([]), false);
  assert.equal(restoreNeedsChoice(null), false);
  assert.equal(restoreNeedsChoice(undefined), false);
});

test("没有外部修改时沿用原来的确认框,确认即默认策略(旧行为)", async () => {
  for (const kept of [[], null]) {
    const { calls, confirm } = fakeConfirm(true);
    assert.equal(await chooseRestorePolicy({ preview: async () => kept, confirm }, BASE), "");
    assert.deepEqual(calls, [BASE]);
  }
  const { confirm } = fakeConfirm(false);
  assert.equal(await chooseRestorePolicy({ preview: async () => [], confirm }, BASE), null);
});

test("预演失败时同样沿用原来的确认框", async () => {
  const { calls, confirm } = fakeConfirm(true);
  const policy = await chooseRestorePolicy({ preview: async () => { throw new Error("boom"); }, confirm }, BASE);
  assert.equal(policy, "");
  assert.deepEqual(calls, [BASE]);
});

test("有外部修改时给三选一:保留(默认)/恢复接管前的值/取消", async () => {
  const kept = ["env.ANTHROPIC_BASE_URL"];
  const answers = [[true, ""], [MODAL_EXTRA, RESTORE_POLICY_SNAPSHOT], [false, null]];
  for (const [answer, want] of answers) {
    const { calls, confirm } = fakeConfirm(answer);
    assert.equal(await chooseRestorePolicy({ preview: async () => kept, confirm }, BASE), want);
    assert.equal(calls.length, 1);
    assert.equal(calls[0].title, BASE.title);
    assert.ok(calls[0].extraText, "三选一必须有第三个按钮");
    assert.ok(calls[0].content.includes("env.ANTHROPIC_BASE_URL"), "确认框要列出被外部改过的项");
  }
});

test("runRestore 默认策略走原有接口,只有选了恢复接管前的值才带策略", async () => {
  const calls = [];
  const api = {
    restore: async (clientId) => { calls.push(["restore", clientId]); return {}; },
    restoreWithPolicy: async (clientId, policy) => { calls.push(["withPolicy", clientId, policy]); return {}; },
  };
  await runRestore(api, "claude-code", "");
  await runRestore(api, "codex", RESTORE_POLICY_SNAPSHOT);
  assert.deepEqual(calls, [["restore", "claude-code"], ["withPolicy", "codex", RESTORE_POLICY_SNAPSHOT]]);
});

test("普通的字段级恢复不追加摘要,停用提示保持原样", () => {
  for (const summary of [null, undefined, { mode: "field" }, { mode: "field", restoredKeys: ["env.ANTHROPIC_MODEL"], backupFiles: ["/b"] }]) {
    assert.equal(restoreSummaryText(summary), "");
    assert.equal(withRestoreSummary("已停用接管", summary), "已停用接管");
  }
});

test("整份恢复、保留外部修改与其它修改时如实追加", () => {
  assert.match(restoreSummaryText({ mode: "whole-file", backupFiles: ["/b"] }), /整份恢复/);
  assert.match(restoreSummaryText({ mode: "whole-file", backupFiles: ["/b"] }), /已备份/);
  assert.doesNotMatch(restoreSummaryText({ mode: "whole-file" }), /已备份/);
  const text = restoreSummaryText({ mode: "field", keptExternalKeys: ["env.ANTHROPIC_BASE_URL"], preservedEdits: ["hooks"] });
  assert.match(text, /env\.ANTHROPIC_BASE_URL/);
  assert.match(text, /hooks/);
  const many = restoreSummaryText({ mode: "field", preservedEdits: ["a", "b", "c", "d", "e", "f"] });
  assert.match(many, /6/);
  assert.doesNotMatch(many, /\bf\b/);
  assert.ok(withRestoreSummary("已停用接管", { mode: "whole-file" }).startsWith("已停用接管"));
});
