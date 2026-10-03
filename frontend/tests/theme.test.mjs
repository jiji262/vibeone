import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";

const STORAGE_KEY = "vibeone.theme";

const store = new Map();
window.localStorage = {
  getItem: (key) => (store.has(key) ? store.get(key) : null),
  setItem: (key, value) => { store.set(key, String(value)); },
  removeItem: (key) => { store.delete(key); },
};

const { currentTheme, initTheme, setTheme } = await import("../src/state/theme.js");

test("存量主题取值被直接采用", () => {
  store.clear();
  store.set(STORAGE_KEY, "night");
  initTheme();
  assert.equal(currentTheme.value, "night");
});

test("认不得的存量取值回落到跟随系统", () => {
  store.clear();
  store.set(STORAGE_KEY, "ink");
  initTheme();
  assert.equal(currentTheme.value, "day");
});

test("setTheme 写入本机存储", () => {
  store.clear();
  setTheme("night");
  assert.equal(store.get(STORAGE_KEY), "night");
});

test("没有存量取值时不写入,回落到跟随系统", () => {
  store.clear();
  initTheme();
  assert.equal(currentTheme.value, "day");
  assert.equal(store.has(STORAGE_KEY), false);
});
