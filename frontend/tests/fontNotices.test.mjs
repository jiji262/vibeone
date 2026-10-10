import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// SIL OFL 1.1 条款 2:随软件分发的每份字体副本都要带版权声明与许可正文,且用户能方便地看到。
// 打包进来的 woff2 只在 name 表里留了 OFL 链接,所以许可原文另放在 fonts/ 并在设置 › 关于里展示。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { default: FontLicenses } = await import("../src/components/settings/FontLicenses.vue");

const srcDir = fileURLToPath(new URL("../src/", import.meta.url));
const fontsDir = `${srcDir}style/fonts/`;
const OFL_HEADER = "SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007";
// 版权方取自 woff2 的 name 表第 0 号记录,与官方仓库 LICENSE 的首行一致。
const COPYRIGHT_HOLDERS = { SourceSans3: "Adobe", IBMPlexMono: "IBM Corp." };

const fontFamilies = () => [...new Set(readdirSync(fontsDir)
  .filter((file) => file.endsWith(".woff2"))
  .map((file) => file.replace(/-\d{3}\.woff2$/, "")))];
const licenseText = (family) => readFileSync(`${fontsDir}OFL-${family}.txt`, "utf8");
const oflBody = (text) => text.slice(text.indexOf(OFL_HEADER));

test("每款打包字体都有带版权声明的 OFL 1.1 全文", () => {
  const families = fontFamilies();
  assert.deepEqual(families.sort(), Object.keys(COPYRIGHT_HOLDERS).sort());
  const bodies = families.map((family) => {
    const text = licenseText(family);
    const firstLine = text.split("\n")[0];
    assert.match(firstLine, /Copyright/, `${family} 的许可文件首行不是版权声明`);
    assert.ok(firstLine.includes(COPYRIGHT_HOLDERS[family]), `${family} 的版权方不对: ${firstLine}`);
    assert.ok(text.includes(OFL_HEADER), `${family} 缺 OFL 1.1 标题`);
    for (const section of ["PREAMBLE", "DEFINITIONS", "PERMISSION & CONDITIONS", "TERMINATION", "DISCLAIMER"]) {
      assert.ok(text.includes(section), `${family} 的许可缺 ${section} 一节`);
    }
    return oflBody(text);
  });
  assert.equal(new Set(bodies).size, 1, "两份 OFL 正文应逐字相同");
});

test("设置 › 关于展示每款字体的完整许可", async () => {
  const html = await renderToString(createSSRApp({ render: () => h(FontLicenses) }));
  for (const family of fontFamilies()) {
    const firstLine = licenseText(family).split("\n")[0];
    assert.ok(html.includes(firstLine.replaceAll("'", "&#39;").replaceAll('"', "&quot;")), `界面缺 ${family} 的版权声明`);
  }
  assert.ok(html.includes("NONINFRINGEMENT"), "界面没有展示许可正文的结尾");
  const settings = readFileSync(`${srcDir}views/Settings.vue`, "utf8");
  assert.match(settings, /<FontLicenses\s*\/>/, "设置页没有接入字体许可");
});
