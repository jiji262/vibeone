import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// SIL OFL 1.1 条款 2:随软件分发的每份字体副本都要带版权声明与许可正文,且用户能方便地看到。
// 打包进来的 woff2 只在 name 表里留了 OFL 链接,所以许可原文另放在 fonts/,
// 在设置 › 关于与激活页展示(未激活、授权到期的用户进不了设置页)。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { parse } = await import("vue/compiler-sfc");
const { default: FontLicenses } = await import("../src/components/settings/FontLicenses.vue");

const srcDir = fileURLToPath(new URL("../src/", import.meta.url));
const fontsDir = `${srcDir}style/fonts/`;
const OFL_HEADER = "SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007";
// OFL 1.1 正文(从标题到结尾,空白归一化后)的 sha256;正文是固定文本,删改任何条款都会对不上。
const OFL_BODY_SHA256 = "0339f4642e8741dea4841c236d258f360ffbe6e2cd3d032fbd0c10d1de8f58d1";
// 版权方取自 woff2 的 name 表第 0 号记录,与官方仓库 LICENSE 的首行一致。
const COPYRIGHT_HOLDERS = { SourceSans3: "Adobe", IBMPlexMono: "IBM Corp." };
const FONT_LICENSES_IMPORT = "@/components/settings/FontLicenses.vue";
const HIDING_DIRECTIVES = new Set(["if", "else", "else-if", "show"]);
const ELEMENT_NODE = 1;
const DIRECTIVE_PROP = 7;

const fontFamilies = () => [...new Set(readdirSync(fontsDir)
  .filter((file) => file.endsWith(".woff2"))
  .map((file) => file.replace(/-\d{3}\.woff2$/, "")))];
const licenseText = (family) => readFileSync(`${fontsDir}OFL-${family}.txt`, "utf8");
const oflBodyDigest = (text) => {
  const start = text.indexOf(OFL_HEADER);
  const body = start < 0 ? "" : text.slice(start).split(/\s+/).filter(Boolean).join(" ");
  return createHash("sha256").update(body).digest("hex");
};

// 在模板 AST 里找 <FontLicenses>,并确认它和所有祖先节点都没有条件渲染。
function findUnconditional(nodes, ancestorsHidden) {
  for (const node of nodes || []) {
    if (node.type !== ELEMENT_NODE) continue;
    const hidden = ancestorsHidden || node.props.some((prop) => prop.type === DIRECTIVE_PROP && HIDING_DIRECTIVES.has(prop.name));
    if (node.tag === "FontLicenses") return { found: true, hidden };
    const nested = findUnconditional(node.children, hidden);
    if (nested.found) return nested;
  }
  return { found: false, hidden: false };
}

test("每款打包字体都有带版权声明的 OFL 1.1 全文", () => {
  const families = fontFamilies();
  assert.deepEqual(families.sort(), Object.keys(COPYRIGHT_HOLDERS).sort());
  for (const family of families) {
    const text = licenseText(family);
    const firstLine = text.split("\n")[0];
    assert.match(firstLine, /Copyright/, `${family} 的许可文件首行不是版权声明`);
    assert.ok(firstLine.includes(COPYRIGHT_HOLDERS[family]), `${family} 的版权方不对: ${firstLine}`);
    assert.equal(oflBodyDigest(text), OFL_BODY_SHA256, `${family} 的 OFL 正文与 1.1 原文不一致`);
  }
});

test("许可组件渲染出每款字体的版权声明与正文", async () => {
  const html = await renderToString(createSSRApp({ render: () => h(FontLicenses) }));
  for (const family of fontFamilies()) {
    const firstLine = licenseText(family).split("\n")[0];
    assert.ok(html.includes(firstLine.replaceAll("'", "&#39;").replaceAll('"', "&quot;")), `界面缺 ${family} 的版权声明`);
  }
  assert.ok(html.includes("NONINFRINGEMENT"), "界面没有展示许可正文的结尾");
});

for (const view of ["Settings.vue", "Activation.vue"]) {
  test(`${view} 无条件接入字体许可`, () => {
    const filename = `${srcDir}views/${view}`;
    const { descriptor } = parse(readFileSync(filename, "utf8"), { filename });
    assert.match(descriptor.scriptSetup.content, new RegExp(`import FontLicenses from "${FONT_LICENSES_IMPORT}";`));
    const { found, hidden } = findUnconditional(descriptor.template.ast.children, false);
    assert.ok(found, `${view} 模板里没有 <FontLicenses>`);
    assert.equal(hidden, false, `${view} 的 <FontLicenses> 处在 v-if / v-show 之下`);
  });
}
