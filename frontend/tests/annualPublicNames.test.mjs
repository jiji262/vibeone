import test from "node:test";
import assert from "node:assert/strict";
import { isPublicModelName } from "../src/state/annualPublicNames.js";
import { createModelCatalog } from "../src/state/annualModels.js";

const { publicName } = createModelCatalog({});

test("价格表里没有的厂商,公开模型名照样认得", () => {
  const names = [
    "deepseek-v4-pro", "deepseek-reasoner", "deepseek-chat-v3-0324", "glm-5.3", "glm-4.6v", "kimi-k3.1-pro", "kimi-for-coding",
    "qwen3-coder-next", "qwen3-235b-a22b", "qwen2.5-vl-72b-instruct", "minimax-m2.5-highspeed", "doubao-seed-1-6-250615", "step-3.7-flash",
    "hy4-flash", "mimo-v2.6-pro", "gemini-3.1-pro-preview", "grok-4-fast", "llama-3.3-70b-instruct", "codestral-2508", "o3", "o4-mini",
    "gpt-5.3-codex-spark", "claude-opus-5.5", "qwen3:8b", "deepseek-v3p1",
    "command-r", "command-r-plus", "command-a-03-2025", "mixtral-8x7b-32768", "mixtral-8x22b-instruct", "llama3-70b-8192",
    "llama-3.3-70b-versatile", "llama-4-maverick-17b-128e-instruct", "qwen-long", "qwen3-coder:480b-cloud", "gemma-3n-e4b-it",
    "claude-opus-4-5", "claude-3-5-sonnet", "doubao-seed-1-8-251228", "gemini-2.5-flash-preview-09-2025", "gemini-2.5-pro-preview-05-06",
    "gemini-2.0-flash-001", "glm-4-32b-0414-128k", "mistral-large-2411", "gpt-4-1106-preview",
  ];
  assert.deepEqual(names.filter((name) => !isPublicModelName(name)), []);
});

test("有一个不认识的词就不算公开:内部代号、客户名、渠道名都显示不出来", () => {
  const names = [
    "", "acme", "acme-70b", "gpt-5.4-acme", "acme-gpt-5.4", "deepseek-v4-客户甲", "qwen3-zhangsan", "glm-5.3-prod-east", "my-qwen3",
    "gpt-5.4 internal", "5.4", "v4-pro", "gpt--5",
  ];
  assert.deepEqual(names.filter(isPublicModelName), []);
});

test("数字只认版本号、参数量和日期:电话、内网地址、端口、编号,拆开写也不算", () => {
  const names = [
    "qwen3-13800138000", "gpt-4o-138-0013-8000", "gpt-4o-1380-0138", "gpt-4o-13-80-01", "gpt-4o-0571-8888",
    "qwen-192.168.1.5", "gpt-5.4-10.0.0.8", "qwen-192-168-1-20", "qwen-10-0-0-5", "llama3:11434", "llama3:80", "qwen3:1230",
    "glm-ab12cd34", "claude-w12345", "claude-w123", "gpt-5.4-123456", "gpt-5.4-251301", "gpt-5.4-251299",
  ];
  assert.deepEqual(names.filter(isPublicModelName), []);
});

test("路径前缀可能是渠道名,只留最后一段;大小写与日期不影响", () => {
  assert.equal(publicName("my-relay/deepseek-ai/DeepSeek-V4-Pro"), "deepseek-v4-pro");
  assert.equal(publicName("客户甲/glm-5.3"), "glm-5.3");
  assert.equal(publicName("qwen3.5-plus-20260420"), "qwen3.5-plus");
  assert.equal(publicName("claude-opus-4-5@20251101"), "claude-opus-4-5");
  assert.equal(publicName("claude-sonnet-4-5-20250929-thinking"), "claude-sonnet-4-5-thinking", "中转站爱在日期后面再加后缀");
  assert.equal(publicName("deepseek/deepseek-r1:free"), "deepseek-r1:free");
  assert.equal(publicName("deepseek-v4-pro/acme-tuned"), "");
});
