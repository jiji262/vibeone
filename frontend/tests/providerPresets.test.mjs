import test from "node:test";
import assert from "node:assert/strict";
import { findPresetByBaseURL, presetHasPlaceholder, PROVIDER_PRESETS } from "../src/data/providerPresets.js";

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
