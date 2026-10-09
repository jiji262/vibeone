import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// 随应用分发的字体只能是允许再分发的:Source Sans 3 与 IBM Plex Mono 都是 SIL OFL 1.1。
// 曾经 vendor 过 macOS 系统里的 PingFang-Medium.ttf,它的 name 表写着
// 「Apple Inc internal use only. Do not distribute.」——中文改为回退到各平台自带字体。
const srcDir = fileURLToPath(new URL("../src/", import.meta.url));
const fontsDir = `${srcDir}style/fonts/`;
const globalCss = readFileSync(`${srcDir}style/global.css`, "utf8");
const tailwindConfig = readFileSync(fileURLToPath(new URL("../tailwind.config.cjs", import.meta.url)), "utf8");

const REDISTRIBUTABLE_FONT = /^(SourceSans3|IBMPlexMono)-\d{3}\.woff2$/;
// 中文按平台回退到系统字体:macOS、Windows、Linux 各一个。
const CJK_SYSTEM_FONTS = ["PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC"];

test("fonts 目录只放允许再分发的字体", () => {
  const files = readdirSync(fontsDir);
  assert.ok(files.length > 0);
  for (const file of files) {
    assert.match(file, REDISTRIBUTABLE_FONT, `${file} 不在允许再分发的字体清单里`);
  }
});

test("@font-face 只引用允许再分发的字体文件", () => {
  const sources = [...globalCss.matchAll(/url\("\.\/fonts\/([^"]+)"\)/g)].map(([, file]) => file);
  assert.ok(sources.length > 0);
  for (const file of sources) {
    assert.match(file, REDISTRIBUTABLE_FONT, `global.css 引用了 ${file}`);
  }
});

test("正文字体栈给每个平台都留了中文系统字体,且不再引用打包的 PingFang", () => {
  const bodyStack = globalCss.match(/#root \{[^}]*font-family: ([^;]+);/)?.[1] || "";
  const sansStack = tailwindConfig.match(/sans: \[([^\]]+)\]/)?.[1] || "";
  for (const [name, stack] of [["global.css", bodyStack], ["tailwind sans", sansStack]]) {
    assert.ok(stack.startsWith('"Source Sans 3"') || stack.startsWith('"\\"Source Sans 3\\""'), `${name} 首选仍是 Source Sans 3`);
    for (const font of CJK_SYSTEM_FONTS) assert.ok(stack.includes(font), `${name} 缺 ${font}`);
    assert.equal(stack.includes("PingFang-Medium"), false, `${name} 仍引用打包的 PingFang-Medium`);
  }
});
