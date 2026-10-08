import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  MODAL_EXTRA,
  RESTORE_POLICY_SNAPSHOT,
  chooseRestorePolicy,
  disableDoneText,
  restoreNeedsChoice,
  restoreSummaryText,
  runRestore,
  withRestoreSummary,
} from "../src/state/restoreChoice.js";
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "../src/state/clientBindings.js";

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

async function choiceContent(clientId) {
  const { calls, confirm } = fakeConfirm(true);
  await chooseRestorePolicy({ clientId, preview: async () => ["model"], confirm }, BASE);
  return calls[0].content;
}

// 两种策略都会撤掉仍是我方值的受管项,区别只在列出的这几项上;不能写成「都只换这几项」。
test("三选一文案只说两种方式在列出的项上不同", async () => {
  for (const clientId of [CLIENT_CLAUDE_CODE, CLIENT_CODEX]) {
    const content = await choiceContent(clientId);
    assert.match(content, /两种方式只在这几项上不同/);
    assert.doesNotMatch(content, /都只换这几项/);
  }
});

// Codex 的 auth.json 两种策略下都整份换回接管前的状态(internal/clients/snapshot.go 的 restoreCodex),
// 「接管期间的其它修改照样保留」只对 config.toml 成立;Claude 只管 settings.json。
test("Codex 的确认框如实说明 auth.json 总是换回接管前的状态", async () => {
  const codex = await choiceContent(CLIENT_CODEX);
  assert.match(codex, /config\.toml 里接管期间的其它修改照样保留/);
  assert.match(codex, /auth\.json 两种方式下都整份换回接管前的状态/);
  const claude = await choiceContent(CLIENT_CLAUDE_CODE);
  assert.match(claude, /settings\.json 里接管期间的其它修改照样保留/);
  assert.doesNotMatch(claude, /auth\.json/);
});

test("文案依据的后端事实:Codex 恢复时 auth.json 整份写回快照", () => {
  const snapshot = readFileSync(new URL("../../internal/clients/snapshot.go", import.meta.url), "utf8");
  const start = snapshot.indexOf("func restoreCodex(");
  assert.ok(start >= 0, "未找到 restoreCodex,snapshot.go 结构可能已变化");
  const body = snapshot.slice(start, snapshot.indexOf("\n}\n", start));
  assert.match(body, /restoreFile\(files\[0\], entry\)/, "auth.json 不再整份恢复时要同步改确认框文案");
  const paths = readFileSync(new URL("../../internal/clients/paths.go", import.meta.url), "utf8");
  const codexFiles = paths.slice(paths.indexOf("case serverconfig.ClientCodex:"));
  assert.match(codexFiles, /return \[\]managedFile\{\s*\{tag: "codex-auth", snapshotName: "codex-auth\.json"/);
});

test("停用接管把客户端传给三选一,确认框才能按客户端说明", () => {
  const composable = readFileSync(new URL("../src/composables/useTakeoverDisable.js", import.meta.url), "utf8");
  assert.match(composable, /chooseRestorePolicy\(\{ clientId, preview:/);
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

// 「已还原」只看这次停用是否真的按快照恢复了(返回里带 lastRestore),不看停用前有没有快照:
// 陈旧条目(旧版留下、live 已不含我方值)只归档、文件一个字节没动,同样没有摘要
// (internal/client/clients_snapshot_session.go 的 retireStaleSnapshotLocked)。
test("停用接管的完成提示只在这次真的恢复了时才说已还原", () => {
  const restored = "已停用接管，原配置已还原";
  for (const state of [null, undefined, {}, { lastRestore: null }, { snapshotCaptured: true }]) {
    assert.equal(disableDoneText(restored, state), "已停用接管");
  }
  assert.equal(disableDoneText(restored, { lastRestore: { mode: "field" } }), restored);
  const whole = disableDoneText(restored, { lastRestore: { mode: "whole-file", backupFiles: ["/b"] } });
  assert.ok(whole.startsWith(`${restored} · `) && whole.includes("整份恢复"), whole);
});
