import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { CODE_MODULES, CODE_RUNS, REPO_LABEL, REPO_URL } from "../src/utils/annualPoster/repoCode.js";

// 按 ISO/IEC 18004 解一个版本 3、纠错 M 的二维码:只解内容,不做纠错。
const DATA_CODEWORDS = 44;
const FORMAT_MASK = 0b101010000010010;
const LEVEL_M = 0b00;
const BYTE_MODE = 0b0100;
const MASKS = [
  (x, y) => (x + y) % 2 === 0, (x, y) => y % 2 === 0, (x) => x % 3 === 0, (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(y / 2) + Math.floor(x / 3)) % 2 === 0, (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0, (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
];

const dark = new Set(CODE_RUNS.flatMap(([left, top, length]) => Array.from({ length }, (_, step) => `${left + step},${top}`)));
const at = (x, y) => (dark.has(`${x},${y}`) ? 1 : 0);
const number = (bits) => parseInt(bits.join(""), 2);

// 三个定位角(含分隔带和格式信息)、两条时序线、右下的校正图形不放数据。
function reserved(x, y) {
  const last = CODE_MODULES - 1;
  const corner = (x <= 8 && y <= 8) || (x >= last - 7 && y <= 8) || (x <= 8 && y >= last - 7);
  const alignment = Math.abs(x - (last - 6)) <= 2 && Math.abs(y - (last - 6)) <= 2;
  return corner || x === 6 || y === 6 || alignment;
}

function formatInfo() {
  const bits = [0, 1, 2, 3, 4, 5, 7, 8].map((x) => at(x, 8)).concat([7, 5, 4, 3, 2, 1, 0].map((y) => at(8, y)));
  const value = (number(bits) ^ FORMAT_MASK) >> 10;
  return { level: value >> 3, mask: value & 0b111 };
}

// 从右下角起,两列一组,一组往上一组往下。
function dataBits(mask) {
  const bits = [];
  let upward = true;
  for (let right = CODE_MODULES - 1; right > 0; right -= 2) {
    if (right === 6) right -= 1;
    for (let step = 0; step < CODE_MODULES; step += 1) {
      const y = upward ? CODE_MODULES - 1 - step : step;
      for (const x of [right, right - 1]) if (!reserved(x, y)) bits.push(at(x, y) ^ (MASKS[mask](x, y) ? 1 : 0));
    }
    upward = !upward;
  }
  return bits;
}

function decode() {
  const { level, mask } = formatInfo();
  assert.equal(level, LEVEL_M);
  const bits = dataBits(mask).slice(0, DATA_CODEWORDS * 8);
  assert.equal(number(bits.slice(0, 4)), BYTE_MODE);
  const length = number(bits.slice(4, 12));
  return String.fromCharCode(...Array.from({ length }, (_, index) => number(bits.slice(12 + index * 8, 20 + index * 8))));
}

test("二维码扫出来就是旁边写的那个链接", () => {
  assert.equal(decode(), REPO_URL);
  assert.equal(`https://${REPO_LABEL}`, REPO_URL);
});

test("链接指向应用发布用的同一个仓库", () => {
  const buildinfo = readFileSync(new URL("../../internal/buildinfo/buildinfo.go", import.meta.url), "utf8");
  const [, repo] = /ReleaseRepo\s*=\s*"([^"]+)"/.exec(buildinfo);
  assert.equal(REPO_URL, `https://github.com/${repo}`);
});
