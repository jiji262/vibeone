import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  certRow,
  footprintRows,
  otelRows,
  removeCertModal,
  residueBanner,
  restoreAllModal,
} from "../src/state/managedFootprint.js";

const CLEAN = {
  clients: [
    { clientId: "claude-code", managed: false, snapshotCaptured: false, snapshotBroken: false },
    { clientId: "codex", managed: false, snapshotCaptured: false, snapshotBroken: false },
  ],
  cursorProxy: "off",
  cursorAuthBackup: false,
  claudeVSCode: false,
  claudeDesktop: false,
  dataDir: "/Users/me/.vibeone",
  pending: false,
};

function rowByID(rows, id) {
  return rows.find((row) => row.id === id);
}

test("干净的主目录:每一项都是「未改动」,色调为 idle", () => {
  const rows = footprintRows(CLEAN);
  assert.deepEqual(rows.map((row) => row.id), ["claude-code", "codex", "cursor-proxy", "cursor-auth", "claude-vscode", "claude-desktop"]);
  for (const row of rows) {
    assert.equal(row.tone, "idle", `${row.id} 应为 idle`);
    assert.equal(row.text, "未改动");
  }
});

test("接管中、快照损坏、只留快照三种客户端状态分开说", () => {
  const rows = footprintRows({
    ...CLEAN,
    clients: [
      { clientId: "claude-code", managed: true, snapshotCaptured: true },
      { clientId: "codex", managed: false, snapshotCaptured: false, snapshotBroken: true },
    ],
  });
  assert.equal(rowByID(rows, "claude-code").text, "指向本机中继");
  assert.equal(rowByID(rows, "claude-code").tone, "ok");
  assert.equal(rowByID(rows, "codex").tone, "danger");
  const captured = footprintRows({ ...CLEAN, clients: [{ clientId: "codex", managed: false, snapshotCaptured: true }] });
  assert.equal(rowByID(captured, "codex").text, "留有本次接管前的快照");
});

// 陈旧条目(旧版本停用接管不删条目,live 已不含我方值)不是本次接管的快照,也不是待还原项。
test("陈旧的快照条目按「未改动」展示", () => {
  const rows = footprintRows({ ...CLEAN, clients: [{ clientId: "codex", managed: false, snapshotCaptured: true, snapshotStale: true }] });
  assert.equal(rowByID(rows, "codex").text, "未改动");
  assert.equal(rowByID(rows, "codex").tone, "idle");
});

// Cursor 设置读不了时 Go 侧报 unknown:要说「未知」,不能说「未改动」(探测类状态的默认值)。
test("Cursor 代理设置的 on / unknown / off 与登录缓存、Claude 联动", () => {
  const rows = footprintRows({ ...CLEAN, cursorProxy: "unknown", cursorAuthBackup: true, claudeVSCode: true, claudeDesktop: true });
  assert.equal(rowByID(rows, "cursor-proxy").tone, "warn");
  assert.notEqual(rowByID(rows, "cursor-proxy").text, "未改动");
  assert.equal(rowByID(rows, "cursor-auth").tone, "ok");
  assert.equal(rowByID(rows, "claude-vscode").tone, "ok");
  assert.equal(rowByID(rows, "claude-desktop").tone, "ok");
  assert.equal(rowByID(footprintRows({ ...CLEAN, cursorProxy: "on" }), "cursor-proxy").tone, "ok");
});

// 还没读到清单(null)是「未知」,不能列成一排「未改动」(common-mistakes:探测类状态的默认值)。
test("还没读到清单时不列任何行;读到但缺字段时不抛错", () => {
  for (const footprint of [null, undefined]) {
    assert.deepEqual(footprintRows(footprint), []);
    assert.deepEqual(otelRows(footprint), []);
  }
  const rows = footprintRows({});
  assert.equal(rowByID(rows, "claude-code").text, "未改动");
  assert.equal(rowByID(rows, "codex").text, "未改动");
});

// 导出设置由用量统计自己管理:usage 组件没就绪时(空串)不列,读坏时说未知。
test("用量统计导出设置只在有状态时列出", () => {
  assert.deepEqual(otelRows(CLEAN), []);
  const rows = otelRows({ ...CLEAN, claudeOTel: "on", codexOTel: "unknown" });
  assert.deepEqual(rows.map((row) => row.id), ["claude-otel", "codex-otel"]);
  assert.equal(rows[0].tone, "ok");
  assert.equal(rows[1].tone, "warn");
  assert.equal(otelRows({ ...CLEAN, codexOTel: "off" })[0].tone, "idle");
});

// 证书只能由用户单独移除:有证书才给移除按钮,状态没探测过时说「未检测」。
test("证书行:已安装才可移除,未检测与不支持分开说", () => {
  assert.equal(certRow("ok").canRemove, true);
  assert.equal(certRow("needs_attention").canRemove, true);
  for (const state of ["untrusted", "unsupported", "error", ""]) {
    assert.equal(certRow(state).canRemove, false, `${state} 不应可移除`);
  }
  assert.equal(certRow("").text, "未检测");
  assert.notEqual(certRow("unsupported").text, certRow("").text);
});

test("启动残留提示条:未知、干净、已关闭、服务处理中都不显示", () => {
  const found = { state: "found" };
  assert.equal(residueBanner({ state: "" }, { running: false }), null);
  assert.equal(residueBanner({ state: "clean" }, { running: false }), null);
  assert.equal(residueBanner(null, { running: false }), null);
  assert.equal(residueBanner(found, { running: false, dismissed: true }), null);
  assert.equal(residueBanner(found, { running: false, busy: true }), null);
});

// 自启成功时残留已被重新接管覆盖,只给信息条;服务没跑时才提示去还原。
test("启动残留提示条:服务在跑给信息条,没跑给告警", () => {
  const found = { state: "found" };
  assert.equal(residueBanner(found, { running: true }).kind, "info");
  assert.equal(residueBanner(found, { running: false }).kind, "warn");
  assert.notEqual(residueBanner(found, { running: true }).text, residueBanner(found, { running: false }).text);
});

test("全部还原确认框:运行中先说停止服务;两种都声明证书不移除、开关保持", () => {
  const running = restoreAllModal({ disableBindings: false, running: true });
  const stopped = restoreAllModal({ disableBindings: false, running: false });
  assert.ok(running.content.includes("会先停止服务"));
  assert.equal(stopped.content.includes("会先停止服务"), false);
  for (const modal of [running, stopped]) {
    assert.ok(modal.content.includes("接管开关保持不变"));
    assert.ok(modal.content.includes("本机根证书不会移除"));
    assert.equal(modal.danger, false);
  }
});

// 全部还原 / 卸载前清理与停止服务是同一套恢复:Codex 的 auth.json 整份换回接管前的版本,接管期间
// 重新登录的凭据不会保留(internal/clients/snapshot.go restoreCodex);没有快照条目时只剥我方值
// (snapshot_session.go RestoreWithoutSnapshot)。接管页 StepApply 早就这样说,确认框不能笼统地说「只还原接管改写的几项」。
test("确认框如实说出 auth.json 整份恢复、备份目录与无快照时的做法", () => {
  const stepApply = readFileSync(new URL("../src/components/clients/steps/StepApply.vue", import.meta.url), "utf8");
  for (const disableBindings of [false, true]) {
    for (const running of [false, true]) {
      for (const isWindows of [false, true]) {
        const { content } = restoreAllModal({ disableBindings, running, isWindows });
        assert.ok(content.includes("auth.json 整份换回接管前的版本"), "没说 auth.json 整份恢复");
        assert.ok(content.includes("接管期间重新登录"), "没说重新登录的凭据不会保留");
        assert.equal(content.includes("（只还原接管改写的几项）"), false, "又笼统地说只还原接管改写的几项");
        assert.ok(content.includes("找不到接管前的快照"), "没说无快照时只移除 VibeOne 写入的值");
        const dir = isWindows ? "%USERPROFILE%\\\\.vibeone\\\\data\\\\usage\\\\clients\\\\backups\\\\" : "~/.vibeone/data/usage/clients/backups/";
        assert.ok(stepApply.includes(dir), "备份目录与接管页不是同一个");
        assert.ok(content.includes(dir.replaceAll("\\\\", "\\")), `${isWindows ? "Windows" : "macOS"} 备份目录不对`);
      }
    }
  }
});

test("卸载前清理确认框:说明会关掉接管开关,证书与目录要单独处理", () => {
  const modal = restoreAllModal({ disableBindings: true, running: false });
  assert.equal(modal.title, "卸载前清理");
  assert.equal(modal.danger, true);
  assert.ok(modal.content.includes("接管开关"));
  assert.ok(modal.content.includes("本机根证书不会自动移除"));
  assert.ok(modal.content.includes("数据目录"));
});

// 抽屉里的证书移除与 Cursor 页证书卡是同一个动作,确认文案必须逐字一致(也就共用同一翻译单元)。
test("证书移除确认与 Cursor 页证书卡逐字一致,且需要单独确认", () => {
  const card = readFileSync(new URL("../src/components/cursor/CursorCertificateCard.vue", import.meta.url), "utf8");
  for (const windows of [false, true]) {
    const modal = removeCertModal(windows);
    assert.ok(card.includes(JSON.stringify(modal.content)), `windows=${windows} 的确认文案与证书卡不一致`);
    assert.equal(modal.danger, true);
  }
  assert.ok(removeCertModal(true).content.includes("UAC"));
});

// macOS 上全部还原与停止服务一样会清掉 NODE_EXTRA_CA_CERTS(internal/client/restore_all.go 的
// restoreCursorFootprint),包括用户自己设置的值——确认框要说出来;Windows 不碰环境变量。
test("确认框在 macOS 上说明会清除 NODE_EXTRA_CA_CERTS,Windows 上不说", () => {
  for (const disableBindings of [false, true]) {
    for (const running of [false, true]) {
      const mac = restoreAllModal({ disableBindings, running, isWindows: false });
      const windows = restoreAllModal({ disableBindings, running, isWindows: true });
      assert.ok(mac.content.includes("NODE_EXTRA_CA_CERTS"), "macOS 确认框没说清除环境变量");
      assert.ok(mac.content.includes("包括你原来自己设置的值"));
      assert.equal(windows.content.includes("NODE_EXTRA_CA_CERTS"), false);
    }
  }
});
