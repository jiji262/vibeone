import test from "node:test";
import assert from "node:assert/strict";
import {
  provenanceLabel,
  resolveTierRows,
  summaryText,
  worstRow,
} from "../src/state/tierMapping.js";

function provider(id, name, models) {
  return {
    id,
    displayName: name,
    type: "anthropic",
    baseURL: "https://api.example.com/v1",
    models: models.map((modelID) => ({ modelID, enabled: true })),
  };
}

const FULL = [provider("p1", "我的中转站", ["claude-haiku-4-5", "claude-sonnet-4-6", "claude-opus-4-7"])];

test("按模型名对上的档位是 matched，没对上的是 fallback", () => {
  const rows = resolveTierRows(FULL, { primaryProviderId: "p1", tierOverrides: {} }, "claude-code");
  const byTier = Object.fromEntries(rows.map((row) => [row.tier, row.provenance]));
  assert.equal(byTier.haiku, "matched");
  assert.equal(byTier.sonnet, "matched");
  assert.equal(byTier.opus, "matched");
  // 渠道里没有 fable，回退到第一个可用模型
  assert.equal(byTier.fable, "fallback");
});

test("单独指定的档位是 override，而且不随主渠道匹配走", () => {
  const binding = {
    primaryProviderId: "p1",
    tierOverrides: { opus: { providerId: "p1", modelId: "claude-haiku-4-5" } },
  };
  const rows = resolveTierRows(FULL, binding, "claude-code");
  const opus = rows.find((row) => row.tier === "opus");
  assert.equal(opus.provenance, "override");
  assert.equal(opus.modelId, "claude-haiku-4-5");
});

test("Codex 的 main 档用主渠道模型算正常，不算回退", () => {
  const openai = { ...provider("p2", "OpenAI 官方", ["gpt-5.2"]), type: "openai" };
  const rows = resolveTierRows([openai], { primaryProviderId: "p2", tierOverrides: {} }, "codex");
  assert.equal(rows.length, 1);
  assert.equal(rows[0].provenance, "matched");
  assert.equal(provenanceLabel(rows[0].provenance, "main"), "主渠道模型");
});

test("解析不出来的档位是 missing", () => {
  const rows = resolveTierRows([], { primaryProviderId: "gone", tierOverrides: {} }, "claude-code");
  assert.ok(rows.every((row) => row.provenance === "missing"));
  assert.equal(worstRow(rows).provenance, "missing");
});

test("摘要句优先说最该被看见的那一档", () => {
  const rows = resolveTierRows(FULL, { primaryProviderId: "p1", tierOverrides: {} }, "claude-code");
  const text = summaryText(rows, "claude-code");
  assert.match(text, /fable/);
  assert.match(text, /Fable 档退到了/);
});

test("全部对上时摘要句报渠道名，不报警", () => {
  const all = [provider("p1", "我的中转站", ["claude-haiku-4-5", "claude-sonnet-4-6", "claude-opus-4-7", "claude-fable-5"])];
  const rows = resolveTierRows(all, { primaryProviderId: "p1", tierOverrides: {} }, "claude-code");
  assert.equal(summaryText(rows, "claude-code"), "4 个档位都按模型名对上了我的中转站");
});
