import test from "node:test";
import assert from "node:assert/strict";
import {
  findPresetByBaseURL,
  findURLPlaceholder,
  presetHasPlaceholder,
  presetKeyPlaceholder,
  PROVIDER_PRESETS,
} from "../src/data/providerPresets.js";
import { LEGACY_PRESETS } from "./providerPresetsLegacy.mjs";

const CN_ANTHROPIC_IDS = [
  "deepseek-anthropic",
  "zhipu-anthropic",
  "moonshot-anthropic",
  "minimax-anthropic",
  "dashscope-anthropic",
];

function normalizedURL(value) {
  return value.replace(/\/+$/, "").toLowerCase();
}

test("预设目录数据完整性：63 条、id 唯一、字段枚举合法", () => {
  assert.equal(PROVIDER_PRESETS.length, 63);
  const ids = new Set();
  for (const preset of PROVIDER_PRESETS) {
    assert.ok(preset.id && !ids.has(preset.id), `id 重复或为空: ${preset.id}`);
    ids.add(preset.id);
    assert.ok(["openai", "anthropic"].includes(preset.type), `type 非法: ${preset.id}`);
    assert.ok(["global", "cn", "relay"].includes(preset.region), `region 非法: ${preset.id}`);
    assert.ok(preset.baseURL.startsWith("https://"), `baseURL 非 https: ${preset.id}`);
  }
});

test("findPresetByBaseURL 忽略大小写与尾斜杠", () => {
  assert.equal(findPresetByBaseURL("https://api.openai.com/v1/").id, "openai");
  assert.equal(findPresetByBaseURL("HTTPS://API.OPENAI.COM/v1").id, "openai");
  assert.equal(findPresetByBaseURL("https://unknown.example.com"), null);
  assert.equal(findPresetByBaseURL(""), null);
});

test("presetHasPlaceholder 识别厂商占位符", () => {
  assert.equal(presetHasPlaceholder(findPresetByBaseURL("https://openrouter.ai/api/v1")), false);
  const azure = PROVIDER_PRESETS.find((preset) => preset.id === "azure-openai");
  assert.equal(presetHasPlaceholder(azure), true);
});

test("既有 58 条预设的字段与相对顺序不变（只允许追加）", () => {
  const legacyIDs = new Set(LEGACY_PRESETS.map(([id]) => id));
  const kept = PROVIDER_PRESETS
    .filter((preset) => legacyIDs.has(preset.id))
    .map((preset) => [preset.id, preset.name, preset.type, preset.baseURL, preset.region]);
  assert.deepEqual(kept, LEGACY_PRESETS);
});

test("findPresetByBaseURL 不传类型时沿用「按地址取第一条」", () => {
  for (const [, , , baseURL] of LEGACY_PRESETS) {
    const first = LEGACY_PRESETS.find(([, , , url]) => normalizedURL(url) === normalizedURL(baseURL));
    assert.equal(findPresetByBaseURL(baseURL).id, first[0], baseURL);
  }
  assert.equal(findPresetByBaseURL("https://aihubmix.com/v1").id, "aihubmix-openai");
  assert.equal(findPresetByBaseURL("https://{host}/v1").id, "newapi-openai");
});

test("国内 Anthropic 预设：类型 anthropic、地区 cn、地址唯一且带官方 Key 链接", () => {
  for (const id of CN_ANTHROPIC_IDS) {
    const preset = PROVIDER_PRESETS.find((item) => item.id === id);
    assert.ok(preset, `缺少预设: ${id}`);
    assert.equal(preset.type, "anthropic", id);
    assert.equal(preset.region, "cn", id);
    assert.ok(preset.keyURL, `缺少 keyURL: ${id}`);
    const sameURL = PROVIDER_PRESETS.filter((item) => normalizedURL(item.baseURL) === normalizedURL(preset.baseURL));
    assert.equal(sameURL.length, 1, `地址重复: ${preset.baseURL}`);
  }
});

test("keyURL 只用 https 官方地址，不带返利、邀请或追踪参数", () => {
  const withKeyURL = PROVIDER_PRESETS.filter((preset) => preset.keyURL !== undefined);
  assert.ok(withKeyURL.length >= CN_ANTHROPIC_IDS.length);
  for (const preset of withKeyURL) {
    const url = new URL(preset.keyURL);
    assert.equal(url.protocol, "https:", preset.id);
    assert.equal(url.username + url.password, "", preset.id);
    assert.equal(url.search, "", `keyURL 不应带查询串: ${preset.id}`);
    assert.doesNotMatch(preset.keyURL, /[?&#](aff|ref|invite|utm)/i, preset.id);
  }
});

test("每个不含占位符的 (baseURL, type) 都能反查回自身", () => {
  for (const preset of PROVIDER_PRESETS.filter((item) => !presetHasPlaceholder(item))) {
    assert.equal(findPresetByBaseURL(preset.baseURL, preset.type).id, preset.id, preset.id);
  }
  // 同地址没有该类型时退回按地址匹配，编辑已有渠道时的回显不会变成「无预设」。
  assert.equal(findPresetByBaseURL("https://api.openai.com/v1", "anthropic").id, "openai");
});

test("findURLPlaceholder 只认花括号占位符", () => {
  assert.equal(findURLPlaceholder(""), "");
  assert.equal(findURLPlaceholder(undefined), "");
  assert.equal(findURLPlaceholder("https://api.openai.com/v1"), "");
  assert.equal(findURLPlaceholder("https://{host}/v1"), "{host}");
  assert.equal(
    findURLPlaceholder("https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1"),
    "{account_id}",
  );
  for (const preset of PROVIDER_PRESETS) {
    assert.equal(Boolean(findURLPlaceholder(preset.baseURL)), presetHasPlaceholder(preset), preset.id);
  }
});

test("Key 占位：没有专属占位的预设与未选预设保持 sk-...", () => {
  assert.equal(presetKeyPlaceholder(null), "sk-...");
  assert.equal(presetKeyPlaceholder(undefined), "sk-...");
  for (const preset of PROVIDER_PRESETS.filter((item) => !item.keyPlaceholder)) {
    assert.equal(presetKeyPlaceholder(preset), "sk-...", preset.id);
  }
  const anthropic = PROVIDER_PRESETS.find((preset) => preset.id === "anthropic");
  assert.equal(presetKeyPlaceholder(anthropic), "sk-ant-...");
});

test("Key 占位：预设协议与当前协议一致才用专属占位，未选预设两种协议都是 sk-...", () => {
  const anthropic = PROVIDER_PRESETS.find((preset) => preset.id === "anthropic");
  assert.equal(presetKeyPlaceholder(anthropic, "anthropic"), "sk-ant-...");
  // 选了 Anthropic 预设后又手动切到 OpenAI 兼容，占位不该还是 sk-ant-...
  assert.equal(presetKeyPlaceholder(anthropic, "openai"), "sk-...");
  assert.equal(presetKeyPlaceholder(null, "openai"), "sk-...");
  assert.equal(presetKeyPlaceholder(null, "anthropic"), "sk-...");
});

test("noModelList 只给官方文档确认不提供模型列表的 Anthropic 地址", () => {
  const flagged = PROVIDER_PRESETS.filter((preset) => preset.noModelList !== undefined);
  // 百炼文档写明不提供 /v1/models；Kimi 官方端点表的 Anthropic 协议下只有 /v1/messages。
  assert.deepEqual(flagged.map((preset) => preset.id), ["moonshot-anthropic", "dashscope-anthropic"]);
  for (const preset of flagged) {
    assert.equal(preset.noModelList, true, preset.id);
    assert.equal(preset.type, "anthropic", preset.id);
  }
});
