import test from "node:test";
import assert from "node:assert/strict";
import { resolveLegacyClientEditorRedirect } from "../src/router/clientRedirect.js";

test("合法 id 透传,非法 id 丢弃", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "codex" }), {
    path: "/client-config",
    query: { id: "codex" },
  });
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "grok" }), {
    path: "/client-config",
    query: {},
  });
});

test("wizard=1 透传,其余值丢弃", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "claude-code", wizard: "1" }), {
    path: "/client-config",
    query: { id: "claude-code", wizard: "1" },
  });
  assert.deepEqual(resolveLegacyClientEditorRedirect({ id: "claude-code", wizard: "true" }), {
    path: "/client-config",
    query: { id: "claude-code" },
  });
});

test("空 query / undefined 均返回空 query 对象,不抛错", () => {
  assert.deepEqual(resolveLegacyClientEditorRedirect({}), { path: "/client-config", query: {} });
  assert.deepEqual(resolveLegacyClientEditorRedirect(undefined), { path: "/client-config", query: {} });
});
