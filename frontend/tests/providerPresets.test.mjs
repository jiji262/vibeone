import test from "node:test";
import assert from "node:assert/strict";
import { findPresetByBaseURL, presetHasPlaceholder, PROVIDER_PRESETS } from "../src/data/providerPresets.js";
import { LEGACY_PRESETS } from "./providerPresetsLegacy.mjs";

function normalizedURL(value) {
  return value.replace(/\/+$/, "").toLowerCase();
}

test("预设目录数据完整性：58 条、id 唯一、字段枚举合法", () => {
  assert.equal(PROVIDER_PRESETS.length, 58);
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
