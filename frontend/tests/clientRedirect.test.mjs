import test from "node:test";
import assert from "node:assert/strict";
import { resolveClientRoute, resolveLegacyClientEditorRedirect } from "../src/router/clientRedirect.js";

test("合法 id 落到该客户端自己的路径", () => {
  assert.deepEqual(resolveClientRoute({ id: "codex" }), { path: "/clients/codex", query: {} });
  assert.deepEqual(resolveClientRoute({ id: "claude-code" }), { path: "/clients/claude-code", query: {} });
});

test("非法 / 缺省 id 回退 claude-code,不回退 cursor", () => {
  // 这些旧地址历史上只指向接管客户端管理页,回退 Cursor 会让老书签语义漂移。
  assert.deepEqual(resolveClientRoute({ id: "grok" }), { path: "/clients/claude-code", query: {} });
  assert.deepEqual(resolveClientRoute({}), { path: "/clients/claude-code", query: {} });
  assert.deepEqual(resolveClientRoute(undefined), { path: "/clients/claude-code", query: {} });
});

test("wizard=1 透传,其余值丢弃", () => {
  assert.deepEqual(resolveClientRoute({ id: "claude-code", wizard: "1" }), {
    path: "/clients/claude-code",
    query: { wizard: "1" },
  });
  assert.deepEqual(resolveClientRoute({ id: "claude-code", wizard: "true" }), {
    path: "/clients/claude-code",
    query: {},
  });
});

test("旧导出名与新函数同一实现", () => {
  assert.equal(resolveLegacyClientEditorRedirect, resolveClientRoute);
});
