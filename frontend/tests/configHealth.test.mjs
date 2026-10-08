import test from "node:test";
import assert from "node:assert/strict";
import { configHealthFromState } from "../src/state/configHealth.js";

test("旧后端不下发字段时视为健康", () => {
  assert.deepEqual(configHealthFromState({ running: true }), {
    degraded: false,
    error: "",
    backupPath: "",
    archivedPath: "",
  });
});

test("降级态带出原因与副本路径", () => {
  const view = configHealthFromState({ configDegraded: true, configError: "解析失败", configBackupPath: "/tmp/c.corrupt-1" });
  assert.deepEqual(view, { degraded: true, error: "解析失败", backupPath: "/tmp/c.corrupt-1", archivedPath: "" });
});

test("保存覆盖了无法加载的原文后带出副本路径", () => {
  const view = configHealthFromState({ configArchivedPath: "/tmp/c.corrupt-2" });
  assert.deepEqual(view, { degraded: false, error: "", backupPath: "", archivedPath: "/tmp/c.corrupt-2" });
});
