import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { normalizeRestorePoints, restorePointDetail } from "../src/state/configBackup.js";

function source(relativePath) {
  return readFileSync(new URL(relativePath, import.meta.url), "utf8");
}

test("恢复点列表规整:丢掉没有 ID 的条目,按时间从新到旧", () => {
  const points = normalizeRestorePoints([
    { id: "1000000000000000001", createdAtUnixMs: 1000, providerCount: 2, loadable: true },
    { id: "", createdAtUnixMs: 3000, providerCount: 1, loadable: true },
    { id: "1000000000000000002", createdAtUnixMs: 2000, providerCount: "x", loadable: "yes" },
    null,
  ]);
  assert.deepEqual(points, [
    { id: "1000000000000000002", createdAtUnixMs: 2000, providerCount: 0, loadable: false },
    { id: "1000000000000000001", createdAtUnixMs: 1000, providerCount: 2, loadable: true },
  ]);
  assert.deepEqual(normalizeRestorePoints(undefined), []);
});

test("恢复点说明:能恢复的写渠道数,读不了的说明原因", () => {
  assert.equal(restorePointDetail({ loadable: true, providerCount: 3 }), "3 个渠道");
  assert.match(restorePointDetail({ loadable: false, providerCount: 0 }), /无法读取/);
});

// 上限与触发条件以 Go 侧为真源(internal/backend/server/config/restore_points.go),界面文案写错就是对用户的错误承诺。
test("恢复点文案里的份数与触发条件与 Go 侧一致", () => {
  const goSource = source("../../internal/backend/server/config/restore_points.go");
  const limit = goSource.match(/maxRestorePoints\s*=\s*(\d+)/)[1];
  const section = source("../src/components/settings/ConfigBackupSection.vue");
  assert.ok(section.includes(`最多 ${limit} 份`), `界面没写对恢复点上限 ${limit}`);
  for (const field of ["APIKey", "BaseURL", "CredentialSource", "CustomHeadersJSON"]) {
    assert.ok(goSource.includes(`before.${field} != after.${field}`), `Go 侧触发条件缺 ${field},文案要同步改`);
  }
  for (const phrase of ["删除渠道", "Key", "接口地址", "凭据来源", "自定义请求头"]) {
    assert.ok(section.includes(phrase), `界面没写出触发条件「${phrase}」`);
  }
});

// 恢复点含 Key 明文:卸载说明必须写出来(README 与指南页脚同步)。
test("卸载说明写出恢复点含 Key 明文", () => {
  const readme = source("../../README.md");
  const uninstall = readme.slice(readme.indexOf("## 完全卸载"), readme.indexOf("## 声明"));
  assert.ok(uninstall.includes("config.yaml.bak-"), "README 卸载步骤没提恢复点");
  assert.ok(source("../src/components/guide/GuideFooter.vue").includes("config.yaml.bak-"), "指南卸载步骤没提恢复点");
});
