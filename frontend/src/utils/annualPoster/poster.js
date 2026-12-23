import { drawFeather } from "./feather.js";
import { POSTER_THEMES } from "./palette.js";
import { drawRings, RINGS } from "./rings.js";
import { drawHeavy, drawLabel } from "./text.js";

// 年度分享图。画面上的每个字都由调用方传进来,这个模块不认识任何业务数据。

export const POSTER_SIZE = { width: 1080, height: 1440 };

const MARGIN = 60;
const YEAR = { y: 100, size: 46 };
const NOTE = { size: 24, lines: [1360, 1394] };
const BRAND = { text: "VibeOne", size: 26, gap: 58, bottom: 66 };
const BRAND_CLEARANCE = 24;
// 品牌标志是一段脉冲:五个矩形,坐标取自 688 宽的图标原稿。
const PULSE = {
  left: 168, top: 364, scale: 44 / 688,
  sides: [[168, 564, 200, 56], [656, 564, 200, 56]],
  beat: [[368, 364, 56, 256], [368, 364, 288, 56], [600, 364, 56, 256]],
};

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

const FIGURES = {
  rings: { drawFigure: drawRings, drawText: drawRingsText },
  feather: { drawFigure: drawFeather, drawText: drawFeatherText },
};

export const POSTER_FIGURES = Object.keys(FIGURES);

// drawBrand 画右下角的标志与名字,返回它占掉的左边界。
function drawBrand(context, colors) {
  const { width, height } = POSTER_SIZE;
  const text = drawLabel(context, BRAND.text, {
    x: width - MARGIN, y: NOTE.lines[1], size: BRAND.size, color: colors.soft, align: "right", weight: 500,
  });
  const [left, top] = [width - MARGIN - text - BRAND.gap, height - BRAND.bottom];
  const { scale } = PULSE;
  const fillBars = (bars, color) => {
    context.fillStyle = color;
    bars.forEach(([x, y, w, h]) =>
      context.fillRect(left + (x - PULSE.left) * scale, top + (y - PULSE.top) * scale, w * scale, h * scale));
  };
  fillBars(PULSE.sides, colors.soft);
  fillBars(PULSE.beat, colors.pulse);
  return left;
}

// drawPoster 把一张 1080×1440 的分享图画到 canvas 上。
// poster:{ figure, theme, year, days: [{ date, tokens, tone }] 升序且非空, tokens: [数字, 单位], tokenWord, cost, notes: [两行说明] }
// cost 是已排好的金额文字,空串表示不显示费用。
export function drawPoster(canvas, poster) {
  Object.assign(canvas, POSTER_SIZE);
  const context = canvas.getContext("2d");
  const colors = POSTER_THEMES[poster.theme];
  const { drawFigure, drawText } = FIGURES[poster.figure];
  context.fillStyle = colors.background;
  context.fillRect(0, 0, POSTER_SIZE.width, POSTER_SIZE.height);
  drawFigure(context, poster.days, poster.theme);
  drawText(context, poster, colors);
  drawLabel(context, String(poster.year), { x: MARGIN, ...YEAR, color: colors.ink, weight: 600 });
  const brandLeft = drawBrand(context, colors);
  const limits = [POSTER_SIZE.width - 2 * MARGIN, brandLeft - BRAND_CLEARANCE - MARGIN];
  poster.notes.forEach((note, index) => drawLabel(context, note, {
    x: MARGIN, y: NOTE.lines[index], size: NOTE.size, color: colors.soft, max: limits[index],
  }));
}
