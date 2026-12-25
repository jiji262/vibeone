import { BRAND_BOX, BRAND_PATHS } from "../brandMark.js";
import { drawFeather } from "./feather.js";
import { POSTER_THEMES } from "./palette.js";
import { CODE_MODULES, CODE_QUIET, CODE_RUNS, REPO_LABEL } from "./repoCode.js";
import { drawRings, RINGS } from "./rings.js";
import { drawHeavy, drawLabel, labelWidth } from "./text.js";

// 年度分享图。画面上的每个字都由调用方传进来,这个模块不认识任何业务数据;右下角的仓库链接是固定的。

export const POSTER_SIZE = { width: 1080, height: 1440 };

const MARGIN = 60;
const YEAR = { y: 100, size: 46 };
const NOTE = { size: 24, lines: [1360, 1394], gap: 30 };
const CODE = { size: 148, bottom: 1404, radius: 14, gap: 24 };
// rise 是标志顶边高出文字基线多少,让它和名字的大写字母上下居中。
const BRAND = { text: "VibeOne", size: 26, height: 28, gap: 11, rise: 23 };
// 右下角写着仓库的那一块,占整张图的比例;PDF 封面上点这里会打开仓库。
export const REPO_AREA = { left: 560 / 1080, top: 1256 / 1440, width: 460 / 1080, height: 148 / 1440 };

function drawRingsText(context, { tokens, tokenWord, cost }, colors) {
  const inner = RINGS.hole * RINGS.radius * 2 - 84;
  const center = { x: RINGS.x, align: "center" };
  drawHeavy(context, tokens, {
    ...center, y: RINGS.y + (cost ? -14 : 40), size: cost ? 176 : 190, color: colors.ink, stroke: 8, max: inner,
  });
  drawLabel(context, tokenWord, { ...center, y: RINGS.y + (cost ? 42 : 102), size: 38, color: colors.soft, weight: 500 });
  if (cost) drawHeavy(context, [cost], { ...center, y: RINGS.y + 152, size: 100, color: colors.ink, stroke: 5, max: inner * 0.86 });
}

function drawFeatherText(context, { tokens, tokenWord, cost }, colors) {
  const baseline = cost ? 1092 : 1180;
  const width = drawHeavy(context, tokens, {
    x: MARGIN - 4, y: baseline, size: cost ? 204 : 228, color: colors.ink, stroke: 9, max: 800,
  });
  const after = MARGIN + width + 18;
  drawLabel(context, tokenWord, {
    x: after, y: baseline, size: 44, color: colors.soft, weight: 500, max: POSTER_SIZE.width - MARGIN - after,
  });
  if (cost) drawHeavy(context, [cost], { x: MARGIN - 2, y: baseline + 144, size: 114, color: colors.ink, stroke: 5, max: 760 });
}

// heroHeight 是只要图案和数字、不要页脚时画到哪里:图案和最下面一行数字都已经画完。
const FIGURES = {
  rings: { drawFigure: drawRings, drawText: drawRingsText, heroHeight: 1350 },
  feather: { drawFigure: drawFeather, drawText: drawFeatherText, heroHeight: 1290 },
};

export const POSTER_FIGURES = Object.keys(FIGURES);
export const heroHeight = (figure) => FIGURES[figure].heroHeight;

function fillPlate(context, { left, top, size, radius }) {
  const [right, bottom] = [left + size, top + size];
  context.beginPath();
  context.moveTo(left + radius, top);
  context.arcTo(right, top, right, bottom, radius);
  context.arcTo(right, bottom, left, bottom, radius);
  context.arcTo(left, bottom, left, top, radius);
  context.arcTo(left, top, right, top, radius);
  context.closePath();
  context.fill();
}

// drawCode 在右下角画二维码,点的边长取整像素,边缘才清楚。返回它左边界的位置。
function drawCode(context, colors) {
  const left = POSTER_SIZE.width - MARGIN - CODE.size;
  const top = CODE.bottom - CODE.size;
  if (colors.plate) {
    context.fillStyle = colors.plate;
    fillPlate(context, { left, top, size: CODE.size, radius: CODE.radius });
  }
  const module = Math.floor(CODE.size / (CODE_MODULES + (colors.plate ? 2 * CODE_QUIET : 0)));
  const inset = colors.plate ? CODE_QUIET * module : CODE.size - CODE_MODULES * module;
  context.fillStyle = colors.code;
  CODE_RUNS.forEach(([x, y, length]) =>
    context.fillRect(left + inset + x * module, top + inset + y * module, length * module, module));
  return left;
}

// drawBrand 画标志与名字,右边对齐到 right。返回左边界的位置。
function drawBrand(context, right, colors) {
  const baseline = NOTE.lines[0];
  const text = drawLabel(context, BRAND.text, { x: right, y: baseline, size: BRAND.size, color: colors.ink, align: "right", weight: 600 });
  const scale = BRAND.height / BRAND_BOX.height;
  const left = right - text - BRAND.gap - BRAND_BOX.width * scale;
  context.save();
  context.translate(left, baseline - BRAND.rise);
  context.scale(scale, scale);
  context.translate(-BRAND_BOX.x, -BRAND_BOX.y);
  for (const [part, color] of Object.entries({ one: colors.ink, near: colors.accent, far: colors.accentSoft })) {
    context.fillStyle = color;
    context.fill(new Path2D(BRAND_PATHS[part]));
  }
  context.restore();
  return left;
}

// 页脚:左边两行说明,右边是名字、仓库链接和二维码。两行说明用同样的字号,放不下时一起缩小。
function drawFooter(context, notes, colors) {
  const right = drawCode(context, colors) - CODE.gap;
  const label = { x: right, y: NOTE.lines[1], size: NOTE.size, color: colors.soft, align: "right" };
  const starts = [drawBrand(context, right, colors), right - drawLabel(context, REPO_LABEL, label)];
  const ratios = notes.map((note, line) => (starts[line] - NOTE.gap - MARGIN) / labelWidth(context, note, NOTE));
  const size = NOTE.size * Math.min(1, ...ratios);
  notes.forEach((note, line) => drawLabel(context, note, { x: MARGIN, y: NOTE.lines[line], size, color: colors.soft }));
}

// 年轮正中的一条,给用量页的横幅用。宽度容得下最外圈的起伏,高度比横幅多一些,缩小显示时上下才不露底。
export const BAND_SIZE = { width: 1432, height: 560 };
// 圆孔里的几行字整体比圆心低一点,往上提这么多才在条里居中。
const BAND_RISE = 16;

// drawBand 从年轮正中横着切下一条:中间是圆孔和合计,两边是一圈一圈。poster 与 drawPoster 的相同。
export function drawBand(canvas, poster) {
  const { width, height } = Object.assign(canvas, BAND_SIZE);
  const context = canvas.getContext("2d");
  const colors = POSTER_THEMES[poster.theme];
  context.fillStyle = colors.background;
  context.fillRect(0, 0, width, height);
  context.translate(width / 2 - RINGS.x, height / 2 - RINGS.y - BAND_RISE);
  drawRings(context, poster.days, poster.theme);
  drawRingsText(context, poster, colors);
}

// drawPoster 把分享图画到 canvas 上,原尺寸 1080×1440,scale 是放大倍数。
// poster:{ figure, theme, year, days: [{ date, tokens, tone }] 升序且非空, tokens: [数字, 单位], tokenWord, cost, notes: [两行说明] }
// cost 是已排好的金额文字,空串表示不显示费用。footer 为 false 时只画图案和数字,给报告开头用。
export function drawPoster(canvas, poster, { scale = 1, footer = true } = {}) {
  const { drawFigure, drawText } = FIGURES[poster.figure];
  const height = footer ? POSTER_SIZE.height : heroHeight(poster.figure);
  Object.assign(canvas, { width: POSTER_SIZE.width * scale, height: height * scale });
  const context = canvas.getContext("2d");
  context.scale(scale, scale);
  const colors = POSTER_THEMES[poster.theme];
  context.fillStyle = colors.background;
  context.fillRect(0, 0, POSTER_SIZE.width, height);
  drawFigure(context, poster.days, poster.theme);
  drawText(context, poster, colors);
  drawLabel(context, String(poster.year), { x: MARGIN, ...YEAR, color: colors.ink, weight: 600 });
  if (footer) drawFooter(context, poster.notes, colors);
}
