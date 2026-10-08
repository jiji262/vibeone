import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync } from "node:fs";
import { toolChanges } from "../src/state/onboarding.js";

// 这几条文案在模板/常量里，拿不到运行时值，只能对源文钉住。
// 钉的都是「说错了就直接害用户」的句子：给错的手工恢复路径、不存在的安全承诺、
// 以及漏掉就「装完什么也没发生」的重开步骤。
function source(relativePath) {
  return readFileSync(new URL(`../${relativePath}`, import.meta.url), "utf8");
}

// 备份与快照都挂在 appdata.UsageDataRootPath() 下(internal/appdata/usage_client_paths.go),
// 即 ~/.vibeone/data/usage/clients/。这段文案只在自动恢复失败时出现，路径错了就等于没有出路。
test("快照损坏的手工恢复路径与 Go 侧一致", () => {
  const text = source("src/components/clients/TakeoverControls.vue");
  assert.ok(text.includes("~/.vibeone/data/usage/clients/backups/"), "备份目录路径不对");
  assert.ok(text.includes("~/.vibeone/data/usage/clients/original/manifest.json"), "manifest 路径不对");
  assert.equal(/~\/\.vibeone\/clients\//.test(text), false, "还留着旧的 ~/.vibeone/clients/ 路径");
});

// Key 就是 ~/.vibeone/config.yaml 里的明文 YAML，没有任何钥匙串加密。
test("指南不承诺钥匙串加密", () => {
  const text = source("src/views/Guide.vue");
  assert.equal(text.includes("钥匙串加密"), false, "又出现了不存在的钥匙串加密承诺");
  assert.ok(text.includes("~/.vibeone/config.yaml"), "没如实说出 Key 落在哪个文件");
});

// 装证书与重开 Cursor 都是硬门槛：前者不做后端会把 Cursor 踢回官方直连，
// 后者不做已开着的 Cursor 读不到新写的配置。两步缺一，用户就会卡在「什么都没发生」。
// 步骤已从激活页移到指南与中继页共用的 state/onboarding.js，这里对真源钉住。
test("Cursor 接入步骤包含装证书与完全重开 Cursor", () => {
  const text = source("src/state/onboarding.js");
  assert.ok(text.includes("安装本机根证书"), "Cursor 路径缺「安装本机根证书」这一步");
  assert.ok(text.includes("完全退出并重开 Cursor"), "Cursor 路径缺「完全退出并重开 Cursor」这一步");
  for (const path of ["src/views/Guide.vue", "src/components/onboarding/StartChecklist.vue"]) {
    assert.ok(source(path).includes("ToolPathSteps"), `${path} 没接共用的步骤组件，文案会各自走样`);
  }
});

// 下面几条都是审计里查出的「与代码相反」的承诺（docs/research/2026-09-30-pm-positioning-copy-visual-audit.md §3.2）。
// 它们一旦回来，就会被一次抓包或一次打开配置文件戳穿。
test("指南不再承诺没有服务端、不过第三方、一键还原", () => {
  const text = ["src/views/Guide.vue", "src/components/guide/NetworkList.vue", "src/components/guide/GuideFooter.vue"]
    .map(source).join("\n");
  for (const phrase of ["没有服务端", "请求不过任何第三方", "一键还原", "只改用户级配置"]) {
    assert.equal(text.includes(phrase), false, `指南又出现了「${phrase}」`);
  }
  assert.ok(text.includes('id="network"'), "联网清单锚点丢了");
});

// 快照按会话刷新(internal/client/clients_snapshot_session.go 恢复成功即丢弃,下次接管重拍),
// Claude 按字段恢复(internal/clients/claude_restore.go),Codex 仍整份恢复。
test("接管的恢复语义如实写成「本次接管前」，Claude 只还原接管写入的几项", () => {
  const files = [
    "src/components/clients/steps/StepApply.vue",
    "src/state/onboarding.js",
    "src/components/clients/TakeoverControls.vue",
    "src/components/clients/ClientDetailPanel.vue",
    "src/views/TakeoverClient.vue",
    "../README.md",
  ];
  for (const path of files) {
    assert.equal(source(path).includes("第一次接管前"), false, `${path} 还在说恢复成第一次接管前`);
  }
  const step = source("src/components/clients/steps/StepApply.vue");
  assert.ok(step.includes("本次接管前"), "StepApply 没说恢复成本次接管前");
  assert.ok(step.includes("其它修改会保留"), "StepApply 没说 Claude 接管期间的其它修改会保留");
  assert.ok(source("src/state/onboarding.js").includes("本次接管前"), "指南的改动清单没说恢复成本次接管前");
  assert.equal(step.includes("原样还原"), false, "又出现了「原样还原」");
  const readme = source("../README.md");
  assert.ok(readme.includes("本次接管前") && readme.includes("其它修改会保留"), "README 的接管恢复语义没跟上字段级与本次接管前");
});

// Codex 的 config.toml 改为定向合并写入、按字段恢复(internal/clients/codex_merge.go、codex_restore_fields.go),
// auth.json 仍整份替换与恢复。文案点名的「暂时移走」项必须真在 Go 的中和清单里。
test("Codex 接管文案按定向合并与字段级恢复如实写", () => {
  const step = source("src/components/clients/steps/StepApply.vue");
  assert.ok(step.includes("config.toml 只把接管改写和暂时移走的几项恢复成本次接管前的值"), "StepApply 没写 Codex 的字段级恢复");
  assert.ok(step.includes("auth.json 整份恢复成本次接管前的版本"), "StepApply 没写 auth.json 仍整份恢复");
  assert.equal(step.includes("这些文件会整份恢复"), false, "StepApply 还在说 Codex 两个文件整份恢复");
  assert.equal(source("src/views/TakeoverClient.vue").includes("Codex 整份恢复"), false, "Codex 页底部还在说整份恢复");
  assert.ok(source("../README.md").includes("只把接管改写和暂时移走的几项"), "README 的 Codex 恢复语义没跟上");
  const caveat = toolChanges("codex", { isWindows: false }).find((item) => item.title === "~/.codex/config.toml").body;
  assert.ok(source("src/components/clients/clientMeta.js").includes(`body: "${caveat}"`),
    "Codex 页与指南的 config.toml 条目应逐字一致,共用同一翻译单元");
  const merge = source("../internal/clients/codex_merge.go");
  const goList = (name) => [...merge.slice(merge.indexOf(`var ${name} =`)).split("}")[0].matchAll(/"([a-z_]+)"/g)].map((m) => m[1]);
  const rootKeys = goList("codexNeutralizedRootKeys");
  for (const key of ["profile", "web_search", "service_tier", "model_reasoning_summary", "forced_login_method"]) {
    assert.ok(caveat.includes(key), `文案没点名 ${key}`);
    assert.ok(rootKeys.includes(key), `文案点名的 ${key} 不在 Go 的中和清单里`);
  }
  const tables = goList("codexNeutralizedTables");
  for (const table of ["features", "tools"]) {
    assert.ok(caveat.includes(`[${table}]`) && tables.includes(table), `[${table}] 文案与 Go 清单不一致`);
  }
});

// 停服后快照已丢弃、或条目陈旧只归档,这时停用接管什么也没恢复,不能报「已恢复」。
// 停用前有快照不等于这次恢复了:完成提示按返回的 lastRestore 判定(disableDoneText)。
test("停用接管的完成提示在没有恢复时不说已恢复", () => {
  const text = source("src/components/clients/TakeoverControls.vue");
  assert.ok(text.includes("本次接管前快照"), "快照行没改成本次接管前快照");
  assert.equal(text.includes("原始快照"), false, "还在说原始快照");
  assert.ok(/:\s*"已停用接管"/.test(text), "没有快照时间时的完成提示应为「已停用接管」");
  assert.ok(text.includes("disableDoneText("), "完成提示没有按这次是否真的恢复了区分");
});

// 详情页摘要条的停用开关与 TakeoverControls 同一口径。
test("详情页停用接管的完成提示在没有恢复时不说已还原", () => {
  const text = source("src/components/clients/ClientDetailPanel.vue");
  const body = text.slice(text.indexOf("async function handleDisable()"), text.indexOf("async function handleStartService()"));
  assert.ok(body.includes("disableDoneText("), "完成提示没有按这次是否真的恢复了区分");
  assert.equal(body.includes("snapshotCaptured"), false, "停用前有快照不代表这次恢复了(陈旧条目只归档)");
});

test("证书卡不再说设置与登录都会自动还原，也不说回到官方直连", () => {
  const text = source("src/components/cursor/CursorCertificateCard.vue");
  assert.equal(text.includes("两者都在停止服务或移除证书时自动还原"), false, "证书卡又承诺了自动还原");
  const visible = text.replace(/^\s*\/\/.*$/gm, "");
  assert.equal(/直连官方/.test(visible), false, "证书卡可见文案里又出现了未经真机验证的「直连官方」");
});

// 续期页还没上线（internal/license/keys.go 注释），按钮指过去就是死路。
test("到期态不再跳转未上线的续期页", () => {
  for (const path of ["src/views/Activation.vue", "src/views/Settings.vue"]) {
    assert.equal(source(path).includes("openLicenseRenewalPage"), false, `${path} 又指向了未上线的续期页`);
  }
});

// 首屏 H1 必须是单个翻译单元：用 <br /> 拆句，ja / ru 就没法调语序。
test("激活页 H1 讲三个工具且不拆句", () => {
  const text = source("src/views/Activation.vue");
  assert.ok(text.includes("接入 Cursor、Claude"), "激活页 H1 不再讲三个工具");
  assert.equal(/<h1[^>]*>[^<]*<br/.test(text), false, "激活页 H1 又被 <br /> 拆成两句");
});

test("装完证书弹窗提醒重开 Cursor,而不是只发一条 toast", () => {
  const text = source("src/components/cursor/CursorCertificateCard.vue");
  assert.ok(text.includes("证书已安装，还差最后一步"), "安装成功后没有重开提示弹窗");
});

test("接管客户端提醒重开终端会话", () => {
  assert.ok(
    source("src/components/clients/steps/StepApply.vue").includes("重开一个终端会话"),
    "StepApply 没说旧会话读不到新配置",
  );
  assert.ok(
    source("src/components/clients/ClientDetailPanel.vue").includes("重开一个终端会话"),
    "接管成功提示没说要重开会话",
  );
});

// 证书名以 Go 常量为真源(internal/certs/fingerprint.go 的 CASubjectCommonName)。
// 手动删除说明写错名字,用户在钥匙串 / certlm.msc 里就找不到它。
test("前端与 README 里的证书名与 Go 常量一致,且不再出现 certmgr.msc", () => {
  const goSource = readFileSync(new URL("../../internal/certs/fingerprint.go", import.meta.url), "utf8");
  const commonName = goSource.match(/CASubjectCommonName\s*=\s*"([^"]+)"/)[1];
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [
    ["GuideFooter", source("src/components/guide/GuideFooter.vue")],
    ["CursorCertificateCard", source("src/components/cursor/CursorCertificateCard.vue")],
    ["README", readme],
  ]) {
    assert.ok(text.includes(commonName), `${name} 里的证书名与 ${commonName} 不一致`);
    // 证书装在 Cert:\LocalMachine\Root(windows_cert.go),certmgr.msc 只看当前用户存储,按它删不掉。
    assert.equal(/certmgr\.msc/.test(text.replace(/^\s*\/\/.*$/gm, "")), false, `${name} 又指向了 certmgr.msc`);
  }
});

// macOS 上证书写在 admin 域信任设置里(darwin_cert.go 的 add-trusted-cert -d),
// 只在钥匙串里删证书会留下一条删不掉的孤儿信任设置,必须先 remove-trusted-cert -d。
test("macOS 手动删除证书的说明都先撤信任设置", () => {
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [
    ["GuideFooter", source("src/components/guide/GuideFooter.vue")],
    ["CursorCertificateCard", source("src/components/cursor/CursorCertificateCard.vue")],
    ["README", readme],
  ]) {
    assert.ok(text.includes("remove-trusted-cert -d"), `${name} 的 macOS 删除步骤缺 remove-trusted-cert -d`);
  }
});

// 设备被停用时后端会清掉本机凭据,前端落回首次态;不显示原因,用户只看到一张空白激活页。
test("激活页在首次态也会说出授权为何没通过", () => {
  const text = source("src/views/Activation.vue");
  assert.ok(text.includes("授权没有通过校验"), "首次态缺授权未通过的说明框");
  assert.equal(text.includes("弹出的列表"), false, "设备列表是内嵌的,不是弹窗");
});

// 「服务停了但接管开关开着」在侧栏、中继页、客户端页必须是同一个结论,只认 takeoverPaused 一个判据。
test("停服暂停态三处共用 takeoverPaused", () => {
  for (const path of [
    "src/layouts/MainLayout.vue",
    "src/views/Relay.vue",
    "src/components/clients/ClientSummaryBar.vue",
  ]) {
    assert.ok(source(path).includes("takeoverPaused"), `${path} 没走 takeoverPaused,暂停态会各说各话`);
  }
});

// WebView2 下裸 <button> 的默认焦点框是蓝色圆角,既破坏 radius 0,又让蓝色兼职;键盘用户也需要看得见焦点。
test("激活页所有裸 button 都有可见焦点", () => {
  const text = source("src/views/Activation.vue");
  const big = text.match(/const BIG_BUTTON = "([^"]*)"/)?.[1] || "";
  assert.ok(big.includes("focus-visible:shadow-ring"), "大按钮缺焦点样式");
  for (const [tag] of text.matchAll(/<button\b[\s\S]*?>/g)) {
    assert.ok(tag.includes("BIG_BUTTON") || tag.includes("focus-visible:shadow-ring"), `缺焦点样式: ${tag.slice(0, 80)}`);
  }
});

// 卸载第 2 步指向「卸载前清理」(internal/client/restore_all.go,DisableBindings):按快照条目还原、不看开关、
// 不经授权闸门,授权失效时也能从激活页打开。README 与指南页脚是同一步,两处逐字一致。
test("卸载第 2 步指向卸载前清理,README 与指南页脚逐字一致", () => {
  const footer = source("src/components/guide/GuideFooter.vue");
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  const step = footer.match(/\{ text: "([^"]*卸载前清理[^"]*)" \}/)?.[1];
  assert.ok(step, "指南页脚的卸载步骤没有指向「卸载前清理」");
  assert.ok(readme.includes(`2. ${step}\n`), "README 的卸载第 2 步与指南页脚不一致");
  for (const [name, text] of [["GuideFooter", footer], ["README", readme]]) {
    assert.equal(text.includes("页停用接管。"), false, `${name} 还在让用户逐个页面停用接管`);
  }
  // 步骤里点名的入口必须真实存在:抽屉标题与按钮、激活页的链接。
  const drawer = source("src/components/footprint/FootprintDrawer.vue");
  assert.ok(drawer.includes('title="VibeOne 改过的地方"') && drawer.includes("卸载前清理"), "抽屉里没有步骤点名的入口");
  assert.ok(source("src/components/footprint/FootprintSettingsRow.vue").includes("VibeOne 改过的地方"), "设置页没有步骤点名的入口");
  assert.ok(source("src/views/Activation.vue").includes("<FootprintActivationLink />"), "激活页没有挂还原入口");
});
