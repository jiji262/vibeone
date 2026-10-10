import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// 随应用分发的字体只能是允许再分发的:Source Sans 3 与 IBM Plex Mono 都是 SIL OFL 1.1。
// 曾经 vendor 过 macOS 系统里的 PingFang-Medium.ttf,它的 name 表写着
// 「Apple Inc internal use only. Do not distribute.」——中文改为回退到各平台自带字体。
const frontendDir = fileURLToPath(new URL("../", import.meta.url));
const srcDir = `${frontendDir}src/`;
const FONTS_DIR = "src/style/fonts/";
const globalCss = readFileSync(`${srcDir}style/global.css`, "utf8");
const tailwindConfig = readFileSync(`${frontendDir}tailwind.config.cjs`, "utf8");

const REDISTRIBUTABLE_FONT = /^(SourceSans3|IBMPlexMono)-\d{3}\.woff2$/;
const FONT_FILE = /\.(ttf|otf|ttc|woff2?|eot)$/i;
// src 与 public 都会进 dist,而 main.go 用 go:embed 把整个 dist 打进二进制。
const SHIPPED_ROOTS = ["src", "public"];

function shippedFiles(extensions) {
  return SHIPPED_ROOTS.flatMap((root) => {
    try {
      return readdirSync(`${frontendDir}${root}`, { recursive: true }).map((file) => `${root}/${file}`);
    } catch (error) {
      if (error.code === "ENOENT") return [];
      throw error;
    }
  }).filter((file) => extensions.test(file));
}
// 中文按平台回退到系统字体:macOS、Windows、Linux 各一个。
const CJK_SYSTEM_FONTS = ["PingFang SC", "Microsoft YaHei UI", "Noto Sans CJK SC"];

test("随包分发的字体文件只在 fonts 目录,且都允许再分发", () => {
  const fonts = shippedFiles(FONT_FILE);
  assert.ok(fonts.length > 0);
  for (const file of fonts) {
    const name = file.split("/").pop();
    assert.ok(file.startsWith(FONTS_DIR), `${file} 不在 ${FONTS_DIR}`);
    assert.match(name, REDISTRIBUTABLE_FONT, `${file} 不在允许再分发的字体清单里`);
  }
});

test("样式里引用的字体文件都允许再分发", () => {
  const references = shippedFiles(/\.(css|vue)$/).flatMap((file) =>
    [...readFileSync(`${frontendDir}${file}`, "utf8").matchAll(/url\(\s*['"]?([^'")]+)/g)]
      .map(([, target]) => ({ file, target }))
      .filter(({ target }) => FONT_FILE.test(target)));
  assert.ok(references.length > 0);
  for (const { file, target } of references) {
    assert.match(target.split("/").pop(), REDISTRIBUTABLE_FONT, `${file} 引用了 ${target}`);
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
