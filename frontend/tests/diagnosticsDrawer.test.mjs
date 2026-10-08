import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync } from "node:fs";
import { buttonsByText, clickButton, mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { default: DiagnosticsReport } = await import("../src/components/diagnostics/DiagnosticsReport.vue");
const { default: DiagnosticsFailures } = await import("../src/components/diagnostics/DiagnosticsFailures.vue");
const { summaryDetailRows } = await import("../src/state/diagnosticsView.js");

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const methodNames = new Map(
  [...read("../bindings/cursor/internal/bridge/proxyservice.js").matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
    ([, name, id]) => [Number(id), name],
  ),
);

// responses 的值为函数时调用它(可抛错模拟后端拒绝)。
function recordBindingCalls(responses) {
  const calls = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methodNames.get(args?.methodID) ?? String(args?.methodID);
      calls.push({ name, args: args?.args ?? [] });
      const response = responses[name];
      return structuredClone((typeof response === "function" ? await response(...(args?.args ?? [])) : response) ?? null);
    },
  });
  return calls;
}

const settle = async () => {
  for (let index = 0; index < 4; index += 1) await new Promise((resolve) => setTimeout(resolve, 0));
};

// copy-text-to-clipboard 走 textarea + execCommand;这里把它接到一个变量上,看实际复制了什么。
let copiedText = null;
globalThis.document.createElement = () => ({ style: {}, value: "", setAttribute() {}, select() {}, remove() {} });
globalThis.document.body = { append(element) { copiedText = element.value; } };
globalThis.document.getSelection = () => ({ rangeCount: 0 });
globalThis.document.execCommand = () => true;

function findAll(node, predicate, found = []) {
  if (predicate(node)) found.push(node);
  for (const child of node.children || []) findAll(child, predicate, found);
  return found;
}

function button(root, label) {
  const hits = buttonsByText(root, label);
  assert.equal(hits.length, 1, `按钮「${label}」应恰好一个`);
  return hits[0];
}

// 复制到剪贴板的按钮。catalog 按中文源串取 key,裸「复制」已是 Models.vue「复制渠道」的条目(英文 Duplicate),
// 所以这里必须用独立源串,见文件末尾的守护测试。
const COPY_LABEL = "复制全文";

const REPORT = { id: "report-1", text: "VibeOne diagnostic report\n\n[app]\nversion: 1.2.3\n", generatedAt: "2026-10-08T06:00:00Z" };

test("预览之前复制与另存都不可点;生成预览后整段展示,复制的正是预览的全文", async () => {
  const calls = recordBindingCalls({ BuildDiagnosticReport: REPORT, SaveDiagnosticReport: "/tmp/vibeone-diagnostics.txt" });
  copiedText = null;
  const { root, unmount } = mount(DiagnosticsReport);
  assert.equal(button(root, COPY_LABEL).props.disabled, true);
  assert.equal(button(root, "另存为…").props.disabled, true);
  assert.deepEqual(calls, [], "打开抽屉不应自动生成或发送任何东西");

  clickButton(root, "生成预览");
  await settle();
  assert.deepEqual(calls.map((call) => [call.name, call.args]), [["BuildDiagnosticReport", [{ showHosts: false }]]]);
  assert.match(textOf(root), /VibeOne diagnostic report/);
  assert.match(textOf(root), /version: 1\.2\.3/);

  clickButton(root, COPY_LABEL);
  await settle();
  assert.equal(copiedText, REPORT.text);
  assert.match(textOf(root), /已复制/);

  clickButton(root, "另存为…");
  await settle();
  assert.deepEqual(calls.at(-1), { name: "SaveDiagnosticReport", args: [{ reportId: "report-1" }] });
  assert.match(textOf(root), /已保存到 \/tmp\/vibeone-diagnostics\.txt/);
  unmount();
});

test("默认隐藏上游地址;切换后旧预览作废,必须重新生成才能复制或另存", async () => {
  const calls = recordBindingCalls({ BuildDiagnosticReport: REPORT });
  const { root, unmount } = mount(DiagnosticsReport);
  clickButton(root, "生成预览");
  await settle();
  const toggle = findAll(root, (node) => node.props?.role === "switch");
  assert.equal(toggle.length, 1);
  assert.equal(toggle[0].props["aria-checked"], true, "默认勾选「隐藏上游地址」");
  toggle[0].props.onClick();
  await settle();
  assert.equal(button(root, COPY_LABEL).props.disabled, true, "改了选项后不能复制没预览过的内容");
  assert.doesNotMatch(textOf(root), /VibeOne diagnostic report/);
  clickButton(root, "生成预览");
  await settle();
  assert.deepEqual(calls.at(-1).args, [{ showHosts: true }]);
  unmount();
});

test("另存时用户取消不提示;生成失败如实显示原因,复制与另存保持不可点", async () => {
  recordBindingCalls({ BuildDiagnosticReport: REPORT, SaveDiagnosticReport: "" });
  const first = mount(DiagnosticsReport);
  clickButton(first.root, "生成预览");
  await settle();
  clickButton(first.root, "另存为…");
  await settle();
  assert.doesNotMatch(textOf(first.root), /已保存/);
  first.unmount();

  recordBindingCalls({ BuildDiagnosticReport: () => { throw new Error("读取配置失败"); } });
  const second = mount(DiagnosticsReport);
  clickButton(second.root, "生成预览");
  await settle();
  assert.match(textOf(second.root), /读取配置失败/);
  assert.equal(button(second.root, COPY_LABEL).props.disabled, true);
  second.unmount();
});

test("说明不承诺彻底脱敏,并提醒可能含项目路径和模型名", () => {
  const source = read("../src/components/diagnostics/DiagnosticsReport.vue");
  assert.match(source, /可能含项目路径和模型名/);
  assert.match(source, /不能保证一个不漏/);
  assert.match(source, /不会自动发送/);
  // 「隐藏上游地址」只换名单里的 host(internal/client/diagnostics_hosts.go),文案不能说成全部地址;
  // 本机地址不进名单(isLocalHostName),渠道在 127.0.0.1 上也不换,文案要写明。
  assert.match(source, /其他地址不受影响/);
  assert.match(source, /127\.0\.0\.1、localhost 等本机地址/);
  assert.doesNotMatch(source, /已彻底|完全脱敏|绝对安全/);
});

const ROWS = [
  { at: "2026-10-08T06:00:00Z", client: "codex", status: 502, class: "upstream_error", origin: "upstream",
    requestId: "req-502", model: "gpt-diag", error: "upstream said no", totalMs: 120 },
];

test("状态码筛选交给后端:切换后带着条件重新查询,返回什么就显示什么", async () => {
  const calls = recordBindingCalls({ ListRecentRequestSummaries: (query) => (query.status === "5xx" ? ROWS : []) });
  const { root, unmount } = mount(DiagnosticsFailures, { initialClientId: "codex" });
  await settle();
  assert.deepEqual(calls.map((call) => call.args), [[{ clientId: "codex", status: "" }]]);
  assert.match(textOf(root), /没有符合条件的失败请求/);

  clickButton(root, "5xx");
  await settle();
  assert.deepEqual(calls.at(-1).args, [{ clientId: "codex", status: "5xx" }]);
  assert.match(textOf(root), /上游出错/);

  clickButton(root, "全部工具");
  await settle();
  assert.deepEqual(calls.at(-1).args, [{ clientId: "", status: "5xx" }]);
  unmount();
});

test("点一行展开详情:请求 ID、状态码、分类、来源、错误", async () => {
  recordBindingCalls({ ListRecentRequestSummaries: ROWS });
  const { root, unmount } = mount(DiagnosticsFailures, { initialClientId: "" });
  await settle();
  const rows = findAll(root, (node) => node.tag === "button" && /上游出错/.test(textOf(node)));
  assert.equal(rows.length, 1);
  rows[0].props.onClick();
  await settle();
  const text = textOf(root);
  for (const want of ["请求 ID", "req-502", "状态码", "502", "来源", "上游", "upstream said no", "120 ms"]) {
    assert.ok(text.includes(want), `详情缺少 ${want}`);
  }
  unmount();
});

test("详情只列有值的字段;v-for 的 key 用字段名(label 经 i18n 转换后是对象,不是字符串)", () => {
  const rows = summaryDetailRows({ client: "cursor", status: 0, class: "connect_failed", channelId: "ch-1" });
  assert.deepEqual(rows.map((row) => row.label), ["工具", "分类", "渠道"]);
  assert.deepEqual(rows.map((row) => row.key), ["client", "class", "channel"]);
  assert.match(read("../src/components/diagnostics/DiagnosticsFailures.vue"), /v-for="item in detailRows" :key="item\.key"/);
});

test("入口:接管页与 Cursor 页的最近失败区块、设置页「本机文件」都能打开诊断抽屉", () => {
  const recent = read("../src/components/diagnostics/RecentFailures.vue");
  assert.match(recent, /<DiagnosticsDrawer :visible="diagnosticsOpen" :client-id="clientId"/);
  assert.match(recent, /@click="diagnosticsOpen = true"/);
  assert.match(read("../src/views/TakeoverClient.vue"), /<RecentFailures [^>]*:client-id="clientId"/);
  assert.match(read("../src/views/CursorClient.vue"), /<RecentFailures client-id="cursor" \/>/);
  const settings = read("../src/views/Settings.vue");
  const localFiles = settings.slice(settings.indexOf("<!-- 本机文件 -->"), settings.indexOf("</section>", settings.indexOf("<!-- 本机文件 -->")));
  assert.match(localFiles, /<DiagnosticsSettingsRow \/>/);
  const drawer = read("../src/components/diagnostics/DiagnosticsDrawer.vue");
  assert.match(drawer, /<DiagnosticsFailures :initial-client-id="clientId" \/>/);
  assert.match(drawer, /<DiagnosticsReport /);
});

test("诊断抽屉不发任何出站请求:只调用本机后端绑定", () => {
  for (const path of [
    "../src/components/diagnostics/DiagnosticsDrawer.vue", "../src/components/diagnostics/DiagnosticsFailures.vue",
    "../src/components/diagnostics/DiagnosticsReport.vue", "../src/services/diagnosticsApi.js",
  ]) {
    assert.doesNotMatch(read(path), /\bfetch\(|XMLHttpRequest|sendBeacon|https?:\/\//, path);
  }
});

test("复制按钮用独立源串:catalog 条目只属于诊断抽屉,各语言译文是拷贝到剪贴板而不是复制一份", () => {
  const catalog = JSON.parse(read("../src/i18n/generated/catalog.json")).entries;
  const hits = Object.entries(catalog).filter(([, entry]) => entry.source === COPY_LABEL);
  assert.equal(hits.length, 1, `catalog 里应有「${COPY_LABEL}」`);
  const [id, entry] = hits[0];
  assert.deepEqual([...new Set(entry.refs.map((ref) => ref.file))], ["src/components/diagnostics/DiagnosticsReport.vue"]);
  const locale = (name) => JSON.parse(read(`../src/i18n/locales/${name}.json`))[id];
  assert.match(locale("en-US"), /copy/i);
  assert.doesNotMatch(locale("en-US"), /duplicate/i);
  assert.match(locale("ja-JP"), /コピー/);
  assert.match(locale("ru-RU"), /Копировать/);
});
