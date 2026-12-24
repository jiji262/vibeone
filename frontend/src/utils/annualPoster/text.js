// 分享图上的文字。数字逐字排布并描一圈同色边:内置字体最粗只有 600,描边补足分量。

const FONT_STACK = '"Source Sans 3","PingFang SC","Microsoft YaHei UI","Noto Sans CJK SC",sans-serif';
const HEAVY_WEIGHT = 600;
const LETTER_GAP = 1;
const UNIT_SCALE = 0.78;
const UNIT_GAP = 0.03;
const UNIT_STROKE = 0.86;

// 画之前要先载入的字重;没载完就画,数字会落到系统字体上。
export const POSTER_FONTS = [400, 500, HEAVY_WEIGHT].map((weight) => `${weight} 20px "Source Sans 3"`);

function setFont(context, weight, size) {
  context.font = `${weight} ${size}px ${FONT_STACK}`;
}

function measureGlyphs(context, glyphs, scaledSize) {
  return glyphs.map((glyph) => {
    setFont(context, HEAVY_WEIGHT, scaledSize.size * scaledSize.scale * glyph.scale);
    return context.measureText(glyph.text).width + LETTER_GAP * scaledSize.scale;
  });
}

function totalWidth(widths, gap, scale) {
  return widths.reduce((sum, width) => sum + width, 0) - LETTER_GAP * scale + gap * scale;
}

// drawHeavy 画 [数字, 单位];超过 max 就整体等比缩小。返回实际宽度。
export function drawHeavy(context, [digits, unit = ""], { x, y, size, color, stroke, max, align = "left" }) {
  const glyphs = [
    ...[...digits].map((text) => ({ text, scale: 1 })),
    ...[...unit].map((text) => ({ text, scale: UNIT_SCALE })),
  ];
  const gap = unit ? size * UNIT_GAP : 0;
  let scale = 1;
  let widths = measureGlyphs(context, glyphs, { size, scale });
  let width = totalWidth(widths, gap, scale);
  if (width > max) {
    scale = max / width;
    widths = measureGlyphs(context, glyphs, { size, scale });
    width = totalWidth(widths, gap, scale);
  }
  let left = align === "center" ? x - width / 2 : x;
  Object.assign(context, {
    textAlign: "left", textBaseline: "alphabetic", lineJoin: "round", fillStyle: color, strokeStyle: color,
  });
  glyphs.forEach((glyph, index) => {
    if (index === digits.length) left += gap * scale;
    setFont(context, HEAVY_WEIGHT, size * scale * glyph.scale);
    context.lineWidth = stroke * scale * (glyph.scale === 1 ? 1 : UNIT_STROKE);
    context.strokeText(glyph.text, left, y);
    context.fillText(glyph.text, left, y);
    left += widths[index];
  });
  return width;
}

export function labelWidth(context, text, { size, weight = 400 }) {
  setFont(context, weight, size);
  return context.measureText(text).width;
}

// drawLabel 画一行小字;给了 max 且放不下时缩小字号。返回实际宽度。
export function drawLabel(context, text, { x, y, size, color, align = "left", weight = 400, max = Infinity }) {
  let width = labelWidth(context, text, { size, weight });
  if (width > max) {
    setFont(context, weight, (size * max) / width);
    width = max;
  }
  Object.assign(context, { fillStyle: color, textAlign: align, textBaseline: "alphabetic" });
  context.fillText(text, x, y);
  return width;
}
