import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync } from "node:fs";
import {
  ONBOARDING_TOOLS, matchingProviderCount, toolSteps, toolChanges, stepStatus, toolConnected,
  CHECKLIST_STORAGE_KEY, readChecklistPrefs, writeChecklistPrefs, checklistVisible, checklistToolDone,
  enabledModelCount, onboardingSnapshot, otelWriteNotes,
} from "../src/state/onboarding.js";

const anth = { type: "anthropic", credentialSource: "", models: [{ enabled: true }] };
const oai = { type: "openai", credentialSource: "", models: [{ enabled: true }] };
const off = { type: "openai", credentialSource: "", models: [{ enabled: false }] };
const base = { providers: [], serviceRunning: true, routingMode: "local", caState: "untrusted", clients: {}, cursorConfirmed: false };

test("三条路径与 UI 客户端 id 一致", () => {
  assert.deepEqual(ONBOARDING_TOOLS, ["cursor", "claude-code", "codex"]);
});

test("按协议数匹配渠道,没有启用模型的不算", () => {
  assert.equal(matchingProviderCount("cursor", [anth, oai, off]), 2);
  assert.equal(matchingProviderCount("claude-code", [anth, oai]), 1);
  assert.equal(matchingProviderCount("codex", [anth, off]), 0);
});

test("Grok Build 步骤含装证书与完全重开,按平台分句", () => {
  const mac = toolSteps("cursor", { isWindows: false });
  const win = toolSteps("cursor", { isWindows: true });
  assert.deepEqual(mac.map((s) => s.key), ["provider", "cert", "restart", "pick"]);
  assert.ok(mac.find((s) => s.key === "cert").title.includes("安装本机根证书"));
  assert.ok(mac.find((s) => s.key === "restart").title.includes("完全退出并重开 Grok Build"));
  assert.ok(mac.find((s) => s.key === "restart").body.includes("⌘Q"));
  assert.ok(!win.find((s) => s.key === "restart").body.includes("⌘Q"));
});

test("Grok Build 最后一步只认用户手动确认,不因证书已装自动打勾", () => {
  const s = stepStatus("cursor", { ...base, providers: [oai], caState: "ok" });
  assert.equal(s.provider, "done");
  assert.equal(s.cert, "done");
  assert.equal(s.pick, "todo");
  assert.equal(stepStatus("cursor", { ...base, providers: [oai], caState: "ok", cursorConfirmed: true }).pick, "done");
});

// 「已接入」与侧栏、中继页同一口径:链路通了就算,不等用户在清单里手动确认。
test("Grok Build 接通不需要手动确认:服务运行、未旁路、证书已信任即可", () => {
  assert.equal(toolConnected("cursor", { ...base, providers: [oai], caState: "ok" }), true);
  assert.equal(toolConnected("cursor", { ...base, caState: "ok", routingMode: "upstream" }), false);
  assert.equal(toolConnected("cursor", { ...base, caState: "ok", serviceRunning: false }), false);
  assert.equal(toolConnected("cursor", { ...base, caState: "untrusted", cursorConfirmed: true }), false);
  assert.equal(toolConnected("cursor", { ...base, caState: "" }), false);
});

test("证书有残留(needs_attention)时链路仍通,算接通", () => {
  assert.equal(toolConnected("cursor", { ...base, caState: "needs_attention" }), true);
});

test("CLI 接入以接管开关 + 服务运行为准", () => {
  const snap = { ...base, providers: [anth], clients: { "claude-code": { enabled: true } } };
  assert.equal(stepStatus("claude-code", snap).apply, "done");
  assert.equal(toolConnected("claude-code", snap), true);
  assert.equal(toolConnected("claude-code", { ...snap, serviceRunning: false }), false);
  assert.equal(toolConnected("codex", snap), false);
});

test("改动清单如实披露恢复语义与 Codex 失效项", () => {
  const cc = toolChanges("claude-code", { isWindows: false }).map((c) => c.body).join("");
  assert.ok(cc.includes("本次接管前") && cc.includes("其它修改会保留"));
  assert.ok(!cc.includes("第一次接管前"));
  const cx = toolChanges("codex", { isWindows: false }).map((c) => c.body).join("");
  assert.ok(cx.includes("MCP") && cx.includes("ChatGPT 登录"));
  assert.ok(cx.includes("照常生效") && !cx.includes("暂时不生效"), "config.toml 已是定向合并,MCP 等接管期间照常生效");
  assert.ok(cx.includes("其它修改会保留") && cx.includes("auth.json 整份恢复成本次接管前") && !cx.includes("第一次接管前"));
  const cu = toolChanges("cursor", { isWindows: false }).map((c) => c.title + c.body).join("");
  assert.ok(cu.includes("NODE_EXTRA_CA_CERTS"));
  assert.ok(!toolChanges("cursor", { isWindows: true }).map((c) => c.title).join("").includes("NODE_EXTRA_CA_CERTS"));
  assert.ok(!cu.includes("一键还原"));
});

// OTel 覆盖与接管无关:usage.DefaultSettings 默认关闭,overlay 对两份配置都写(internal/usage/overlay)。
test("Claude Code 改动清单如实披露 OTel 导出设置", () => {
  const items = toolChanges("claude-code", { isWindows: false });
  const otel = items.find((c) => c.title === "用量导出设置（与接管无关）");
  assert.ok(otel, "Claude Code 没披露 OTel 导出设置");
  assert.ok(otel.body.includes("~/.claude/settings.json") && otel.body.includes("127.0.0.1:18082"));
  // 设置页「用量」已有「实时用量统计」开关(UsageSettingsSection.vue),文案要指过去。
  assert.ok(otel.body.includes("「设置 › 用量」"), "没指向设置页的开关");
  assert.equal(otel.body.includes("界面上还没有开关"), false, "开关已上线,不能再说没有");
  assert.ok(otel.body.includes("原来的地址"), "没说配置过自己的导出地址时会被转发过去");
  // overlay/claude.go applyClaude:不注入的内容型开关会从 env 里删掉,包括用户自己设的;restore 还原原值。
  assert.ok(otel.body.includes("暂时移除你在这个文件里自己设置的 OTEL_LOG_USER_PROMPTS"), "没说生效期间会移除用户自设的内容记录开关");
  assert.ok(otel.body.includes("撤下这段设置时恢复你原来的值"), "没说撤下后恢复用户原来的开关");
  // overlay 只动 ~/.claude/settings.json;环境变量、项目设置里自己打开的不受影响,要与 Codex 那句对称地说清。
  assert.ok(otel.body.includes("在别处（例如环境变量或项目设置）自己打开的不受影响"), "没说在别处自己打开的情形");
});

// overlay/codex.go 生效期间强制 log_user_prompt = false,撤下时还原用户原值;
// 用户用命令行 -c 或 profile 自己打开时,Codex 仍会记录并由 VibeOne 转发,不能说成「不含」。
test("Codex 改动清单披露 [otel] 段关闭提示词记录,且放在结语之前", () => {
  const items = toolChanges("codex", { isWindows: false });
  const index = items.findIndex((c) => c.title === "~/.codex/config.toml 的 [otel] 段（与接管无关）");
  assert.ok(index >= 0, "Codex 没披露 [otel] 段");
  const body = items[index].body;
  assert.ok(body.includes("log_user_prompt = false"), "没说生效期间关闭提示词记录");
  assert.equal(body.includes("log_user_prompt = true"), false, "还在说会写 log_user_prompt = true");
  assert.ok(body.includes("恢复你原来的"), "没说撤下后还原用户原来的设置");
  assert.equal(/(包括|连同)你?的?提示词原文/.test(body), false, "还在说提示词原文会被发送或转发");
  assert.equal(body.includes("不含提示词原文"), false, "「不含提示词原文」说得太绝对,用户可以自己打开");
  assert.ok(body.includes("VibeOne 写入的设置不会让 Codex 记录提示词原文"), "没限定是 VibeOne 写入的设置不记录");
  assert.ok(body.includes("用其他方式（例如命令行 -c 参数）自己打开了 log_user_prompt"), "没说用户自己打开的情形");
  assert.equal(body.includes("profile"), false, "profile 能否设置 otel 未经核实,不要点名");
  assert.ok(body.includes("被记录并转发"), "没说用户自己打开后提示词会被转发");
  assert.ok(body.includes("127.0.0.1:18082"));
  assert.ok(body.includes("原来的地址"), "没说配置过自己的导出地址时会被转发过去");
  assert.ok(body.includes("「设置 › 用量」"), "没指向设置页的开关");
  assert.equal(body.includes("界面上还没有开关"), false, "开关已上线,不能再说没有");
  assert.equal(index, items.length - 2, "OTel 披露应紧挨在结语之前");
  assert.equal(items[items.length - 1].title, "", "结语项仍在末尾");
});

// 联网清单在指南与 README 各一份,逐行同义;两处都不能无条件说提示词原文会发到 18082 或被转发,
// 也不能说成绝对不含——只有用户自己打开 log_user_prompt 时才会有。
test("联网清单如实说明 18082 收什么、转发行只在用户自己打开时带提示词", () => {
  const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8").replace(/^\s*\/\/.*$/gm, "");
  const readme = read("../../README.md");
  const network = readme.slice(readme.indexOf("## 联网清单"), readme.indexOf("## 完全卸载"));
  const phrases = [
    "可能含工具参数（例如命令和文件路径），Codex 还可能带上工具输出片段",
    "上一行收到的数据，原样转发",
    "VibeOne 写入的设置不会让 Claude Code 或 Codex 记录提示词原文；如果你在别处（例如环境变量、项目设置或命令行参数）自己打开了提示词记录，提示词原文也会被接收并转发",
  ];
  for (const [name, text] of [["NetworkList", read("../src/components/guide/NetworkList.vue")], ["README", network]]) {
    assert.ok(text.includes("127.0.0.1:18082"), `${name} 的 18082 行丢了`);
    assert.ok(text.includes("你原来配置的 OTel 导出地址"), `${name} 的转发行丢了`);
    for (const phrase of phrases) assert.ok(text.includes(phrase), `${name} 缺「${phrase}」`);
    assert.equal(text.includes("不含提示词原文"), false, `${name} 把提示词说成绝对不含`);
    assert.equal(/(日志里还有|数据含)你?的?提示词原文/.test(text), false, `${name} 还在无条件说提示词原文会被发送或转发`);
  }
});

// 设置页「实时用量统计」开启前的写入说明与改动清单同源:逐段出现在对应工具的改动清单里。
test("OTel 写入说明与 Claude Code / Codex 改动清单同源", () => {
  const notes = otelWriteNotes();
  assert.equal(notes.length, 2);
  const [claude, codex] = notes;
  assert.ok(claude.title.includes("~/.claude/settings.json") && codex.title.includes("~/.codex/config.toml"));
  const claudeBody = toolChanges("claude-code").find((c) => c.title === "用量导出设置（与接管无关）").body;
  const codexBody = toolChanges("codex").find((c) => c.title === "~/.codex/config.toml 的 [otel] 段（与接管无关）").body;
  assert.ok(claudeBody.startsWith(claude.body), "Claude Code 的写入说明与改动清单不同源");
  assert.ok(codexBody.startsWith(codex.body), "Codex 的写入说明与改动清单不同源");
  for (const note of notes) {
    assert.ok(note.body.includes("127.0.0.1:18082"));
    assert.ok(note.body.includes("原来的地址"), "写入说明没说会转发到用户原来的导出地址");
    assert.equal(note.body.includes("设置 › 用量"), false, "写入说明本身就显示在设置页,不再指路");
  }
});

// 联网清单的「能否关闭」与 GitHub 行要跟着设置页「用量」分区一起改,两处(指南与 README)同步。
test("联网清单指向设置页的实时用量统计开关,GitHub 行包含检查价格表", () => {
  const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8").replace(/^\s*\/\/.*$/gm, "");
  const readme = read("../../README.md");
  const readmeNetwork = readme.slice(readme.indexOf("## 联网清单"), readme.indexOf("## 完全卸载"));
  const vue = read("../src/components/guide/NetworkList.vue");
  for (const [name, text] of [["NetworkList", vue], ["README", readmeNetwork]]) {
    assert.ok(text.includes("系统浏览器") && text.includes("项目或反馈链接"), `${name} 未说明项目链接的打开方式`);
    assert.equal(text.includes("界面上还没有开关"), false, `${name} 还说界面上没有开关`);
    assert.equal(text.split("在「设置 › 用量」关闭「实时用量统计」").length - 1, 2, `${name} 的两行 OTel 没指向设置页`);
  }
  const githubRow = readmeNetwork.split("\n").find((line) => line.startsWith("| GitHub |"));
  assert.ok(githubRow?.includes("检查价格表"), "README 的 GitHub 行没写检查价格表");
  const githubEntry = vue.match(/key: "github",[\s\S]*?\}/)?.[0] ?? "";
  assert.ok(githubEntry.includes("检查价格表"), "NetworkList 的 GitHub 行没写检查价格表");
});

function memStorage() { const m = new Map(); return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, String(v)) }; }

test("清单偏好读写往返,坏数据回落默认", () => {
  const s = memStorage();
  assert.deepEqual(readChecklistPrefs(s), { tool: "", collapsed: false, cursorConfirmed: false });
  writeChecklistPrefs(s, { tool: "codex", collapsed: true, cursorConfirmed: true });
  assert.deepEqual(readChecklistPrefs(s), { tool: "codex", collapsed: true, cursorConfirmed: true });
  s.setItem(CHECKLIST_STORAGE_KEY, "{oops");
  assert.deepEqual(readChecklistPrefs(s), { tool: "", collapsed: false, cursorConfirmed: false });
  s.setItem(CHECKLIST_STORAGE_KEY, JSON.stringify({ tool: "vim" }));
  assert.equal(readChecklistPrefs(s).tool, "");
});

test("没有渠道或没有任何工具接通时显示清单", () => {
  assert.equal(checklistVisible(base), true);
  assert.equal(checklistVisible({ ...base, providers: [oai] }), true);
  assert.equal(checklistVisible({ ...base, providers: [oai], clients: { codex: { enabled: true } } }), false);
  // 证书装好不等于用上了:重开与选模型探测不到,清单要等用户手动确认才收起。
  assert.equal(checklistVisible({ ...base, providers: [oai], caState: "ok" }), true);
  assert.equal(checklistVisible({ ...base, providers: [oai], caState: "ok", cursorConfirmed: true }), false);
  assert.equal(checklistVisible({ ...base, providers: [oai], caState: "untrusted", cursorConfirmed: true }), true,
    "证书没装时,手动确认不算数");
});

// 有过中继流量的老用户不再被清单打扰:只隐藏,不替他打勾。
test("有过中继流量就不显示清单", () => {
  assert.equal(checklistVisible({ ...base, providers: [oai], hasTraffic: true }), false);
  assert.equal(checklistVisible({ ...base, providers: [], hasTraffic: true }), true, "一个可用渠道都没有时仍要显示");
});

// 证书状态还没探测回来时先不显示,免得启动瞬间闪出清单又消失。
test("证书状态未知且没有 CLI 接管时先不显示清单", () => {
  assert.equal(checklistVisible({ ...base, providers: [oai], caState: "" }), false);
  assert.equal(checklistVisible({ ...base, providers: [oai], caState: undefined }), false);
  assert.equal(checklistVisible({ ...base, caState: "" }), true, "没有可用渠道时照样显示");
  assert.equal(
    checklistVisible({ ...base, providers: [oai], caState: "", clients: { codex: { enabled: true } } }),
    false,
  );
  assert.equal(
    checklistVisible({ ...base, providers: [oai], caState: "", clients: { codex: { enabled: false } } }),
    false,
  );
});

test("enabledModelCount 数所有渠道里的启用模型", () => {
  const mixed = { type: "openai", models: [{ enabled: true }, { enabled: false }, { enabled: true }] };
  assert.equal(enabledModelCount([anth, mixed, off]), 3);
  assert.equal(enabledModelCount([{ type: "openai" }, null]), 0);
  assert.equal(enabledModelCount(undefined), 0);
});

test("onboardingSnapshot 从 appState 与清单偏好拼出统一快照", () => {
  const state = {
    providers: [oai],
    serviceRunning: true,
    routingMode: "local",
    cursorCAStatus: { state: "needs_attention" },
    clients: { codex: { enabled: true } },
    homeMetrics: { providerCallsTotal: 12 },
  };
  assert.deepEqual(onboardingSnapshot(state, { cursorConfirmed: true }), {
    providers: [oai],
    serviceRunning: true,
    routingMode: "local",
    caState: "needs_attention",
    clients: { codex: { enabled: true } },
    cursorConfirmed: true,
    hasTraffic: true,
  });
});

test("onboardingSnapshot 缺字段时回落到「未知 / 未配置」", () => {
  assert.deepEqual(onboardingSnapshot({ serviceRunning: "yes", homeMetrics: { providerCallsTotal: 0 } }, null), {
    providers: [],
    serviceRunning: false,
    routingMode: undefined,
    caState: "",
    clients: {},
    cursorConfirmed: false,
    hasTraffic: false,
  });
  assert.equal(onboardingSnapshot({}, undefined).caState, "", "证书状态没探测回来时是空串");
});

test("服务停止不会让已配好的用户重新看到清单", () => {
  const configured = { ...base, providers: [oai], clients: { codex: { enabled: true } }, serviceRunning: false };
  assert.equal(checklistVisible(configured), false);
  assert.equal(toolConnected("codex", configured), false);
});

test("清单口径比「已接入」多一步确认:Grok Build 装好证书、服务在跑,清单里仍未完成", () => {
  const snap = { ...base, providers: [oai], caState: "ok" };
  assert.equal(toolConnected("cursor", snap), true, "中继页按技术状态算已接入");
  assert.equal(checklistToolDone("cursor", snap), false, "清单要等用户确认");
  assert.equal(checklistToolDone("cursor", { ...snap, cursorConfirmed: true }), true);
  assert.equal(checklistToolDone("codex", { ...snap, clients: { codex: { enabled: true } }, serviceRunning: false }), true,
    "CLI 按接管开关算,停服不影响清单口径");
});
