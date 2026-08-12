import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createUsageSettingsStore } from "../src/state/usageSettings.js";

async function waitForLength(items, length) {
  while (items.length < length) await new Promise((resolve) => queueMicrotask(resolve));
}

test("倒序 OTel health refresh 不回退快照，且所有 refresh 完成前保持 busy", async () => {
  const resolvers = [];
  const store = createUsageSettingsStore({
    setOTelEnabled: async (enabled) => ({ enabled }),
    health: () => new Promise((resolve) => resolvers.push(resolve)),
  });
  const first = store.setOTelEnabled(false);
  await waitForLength(resolvers, 1);
  assert.equal(store.saving, true);
  const second = store.setOTelEnabled(true);
  await waitForLength(resolvers, 2);
  resolvers[1]({ marker: "new", generatedAt: "2026-08-09T10:00:00Z" });
  await second;
  assert.equal(store.saving, true);
  resolvers[0]({ marker: "old", generatedAt: "2026-08-09T09:00:00Z" });
  await first;
  assert.equal(store.saving, false);
  assert.equal(store.health.marker, "new");
});
