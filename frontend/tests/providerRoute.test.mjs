import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "../src/state/clientBindings.js";
import { drawerTypeFromQuery, providerCreateRoute } from "../src/state/providerRoute.js";

// 接管页空态「新增渠道」→ 模型页抽屉：Anthropic 协议的工具直接打开 Anthropic 类型的抽屉，其余跳转保持原样。
const stepChannelPath = fileURLToPath(new URL("../src/components/clients/steps/StepChannel.vue", import.meta.url));
const modelsPagePath = fileURLToPath(new URL("../src/views/Models.vue", import.meta.url));

function functionBlock(source, signature) {
  const start = source.indexOf(signature);
  assert.ok(start >= 0, `未找到 ${signature}`);
  const end = source.indexOf("\n}\n", start);
  assert.ok(end > start, `${signature} 未正常闭合`);
  return source.slice(start, end);
}

test("OpenAI 协议的工具与未知工具仍跳 /models?edit=-1（旧行为）", () => {
  assert.deepEqual(providerCreateRoute(CLIENT_CODEX), { path: "/models", query: { edit: "-1" } });
  assert.deepEqual(providerCreateRoute("unknown-client"), { path: "/models", query: { edit: "-1" } });
});

test("Anthropic 协议的工具跳转时带 type=anthropic", () => {
  assert.deepEqual(providerCreateRoute(CLIENT_CLAUDE_CODE), {
    path: "/models",
    query: { edit: "-1", type: "anthropic" },
  });
});

test("drawerTypeFromQuery 只认两种协议，其余当没传", () => {
  assert.equal(drawerTypeFromQuery("anthropic"), "anthropic");
  assert.equal(drawerTypeFromQuery("openai"), "openai");
  for (const value of [undefined, null, "", "all", "ANTHROPIC", "custom"]) {
    assert.equal(drawerTypeFromQuery(value), "", String(value));
  }
});

test("StepChannel 经 providerCreateRoute 跳转，空态原文案不变、Anthropic 才多一句说明", () => {
  const source = readFileSync(stepChannelPath, "utf8");
  assert.match(functionBlock(source, "function goCreateProvider("), /router\.push\(providerCreateRoute\(props\.clientId\)\)/);
  assert.match(source, /`还没有 \$\{protocolLabel\.value\}的渠道。可以用 AiHubMix、New API 等中转站，或自建网关。`/);
  assert.match(source, /v-if="isAnthropic"[^>]*>国内 DeepSeek、智谱、Kimi 等也提供 Anthropic 协议地址/);
});

test("模型页抽屉默认协议：query.type 优先，没有时沿用原来的筛选页签推断", () => {
  const source = readFileSync(modelsPagePath, "utf8");
  assert.match(source, /:default-type="drawerDefaultType"/);
  assert.match(
    source,
    /drawerTypeOverride\.value \|\| \(activeType\.value === "all" \? "openai" : activeType\.value\)/,
  );
  const mounted = source.slice(source.indexOf("onMounted("));
  assert.match(mounted, /drawerTypeOverride\.value = drawerTypeFromQuery\(route\.query\.type\);\s+openDrawer\(/);
  assert.match(functionBlock(source, "function closeDrawer("), /drawerTypeOverride\.value = "";/);
  assert.doesNotMatch(source, /activeType\.value = drawerTypeFromQuery/, "query.type 不改列表的协议筛选");
});
