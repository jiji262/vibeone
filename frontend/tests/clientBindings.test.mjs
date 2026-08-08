import test from "node:test";
import assert from "node:assert/strict";
import {
  CLIENT_CLAUDE_CODE,
  CLIENT_CODEX,
  CLIENT_IDS,
  matchTierModel,
  normalizeClients,
  resolveTierTarget,
  tierAlias,
  validateClients,
} from "../src/state/clientBindings.js";

function anthropicProvider() {
  return {
    id: "p1",
    type: "anthropic",
    displayName: "Sora",
    baseURL: "https://code.sora.locker",
    models: [
      { modelID: "claude-sonnet-4-6", enabled: true },
      { modelID: "claude-haiku-4-5", enabled: true },
      { modelID: "claude-opus-4-x", enabled: false },
    ],
  };
}

test("normalizeClients 恒返回两个固定客户端并丢弃未知 key", () => {
  const clients = normalizeClients({ grok: { enabled: true }, [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: " p1 " } });
  assert.deepEqual(Object.keys(clients).sort(), [...CLIENT_IDS].sort());
  assert.equal(clients[CLIENT_CLAUDE_CODE].enabled, true);
  assert.equal(clients[CLIENT_CLAUDE_CODE].primaryProviderId, "p1");
  assert.equal(clients[CLIENT_CODEX].enabled, false);
  assert.equal(clients[CLIENT_CODEX].reasoningEffort, "medium");
});

test("normalizeClients 丢弃空覆写并归一 codex reasoningEffort", () => {
  const clients = normalizeClients({
    [CLIENT_CLAUDE_CODE]: { tierOverrides: { haiku: { providerId: "", modelId: "" }, sonnet: { providerId: "p1", modelId: "m" }, main: { providerId: "x", modelId: "y" } } },
    [CLIENT_CODEX]: { reasoningEffort: "TURBO" },
  });
  assert.deepEqual(clients[CLIENT_CLAUDE_CODE].tierOverrides, { sonnet: { providerId: "p1", modelId: "m" } });
  assert.equal(clients[CLIENT_CODEX].reasoningEffort, "medium");
  // claude-code 之外的客户端 integrations 恒为全 false(镜像 Go 清空语义)
  assert.deepEqual(clients[CLIENT_CODEX].integrations, { vscodeExtension: false, desktopApp: false, skipOnboarding: false });
});

test("validateClients 仅在启用态校验引用与类型", () => {
  const providers = [anthropicProvider()];
  // 禁用绑定允许悬空引用
  assert.equal(validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: false, primaryProviderId: "gone" } }, providers), "");
  // 启用 + 主 Provider 不存在
  assert.match(validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "gone" } }, providers), /不存在/);
  // codex 绑定 anthropic 型
  assert.match(validateClients({ [CLIENT_CODEX]: { enabled: true, primaryProviderId: "p1" } }, providers), /openai/);
  // 覆写指向未启用模型
  assert.match(
    validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "p1", tierOverrides: { opus: { providerId: "p1", modelId: "claude-opus-4-x" } } } }, providers),
    /未启用或不存在/,
  );
  // 合法组合通过
  assert.equal(
    validateClients({ [CLIENT_CLAUDE_CODE]: { enabled: true, primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "claude-haiku-4-5" } } } }, providers),
    "",
  );
});

test("matchTierModel 关键词命中、跳过未启用、无命中回退首个启用", () => {
  const provider = anthropicProvider();
  assert.equal(matchTierModel(provider, "haiku").modelID, "claude-haiku-4-5");
  // opus 模型未启用 → 回退首个启用模型
  assert.equal(matchTierModel(provider, "opus").modelID, "claude-sonnet-4-6");
  assert.equal(matchTierModel(provider, "main").modelID, "claude-sonnet-4-6");
  assert.equal(matchTierModel({ models: [] }, "sonnet"), null);
});

test("resolveTierTarget 覆写优先且标记 overridden", () => {
  const providers = [anthropicProvider()];
  const binding = { primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "claude-sonnet-4-6" } } };
  const overridden = resolveTierTarget(providers, binding, "haiku");
  assert.equal(overridden.model.modelID, "claude-sonnet-4-6");
  assert.equal(overridden.overridden, true);
  const followed = resolveTierTarget(providers, binding, "sonnet");
  assert.equal(followed.model.modelID, "claude-sonnet-4-6");
  assert.equal(followed.overridden, false);
  // 覆写指向不可用模型 → null(不静默降级)
  assert.equal(resolveTierTarget(providers, { primaryProviderId: "p1", tierOverrides: { haiku: { providerId: "p1", modelId: "gone" } } }, "haiku"), null);
  assert.equal(resolveTierTarget(providers, { primaryProviderId: "" }, "sonnet"), null);
});

test("tierAlias 拼接稳定别名前缀", () => {
  assert.equal(tierAlias("sonnet"), "cursorhub-sonnet");
  assert.equal(tierAlias("main"), "cursorhub-main");
});
