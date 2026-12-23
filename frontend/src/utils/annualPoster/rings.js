import { POSTER_THEMES, toneColor } from "./palette.js";

// 年轮:每个有用量的日子一圈,最早的在最里面;圈的宽度 = 很小的底宽 + 与 token 数成正比的部分。
export const RINGS = { x: 540, y: 684, radius: 668, hole: 0.44 };

const TRACE_STEPS = 360;
const MIN_WIDTH = 0.8;
const MAX_BASE_SHARE = 0.3;
// 圈与圈之间刻一道底色的细槽:宽圈的槽清楚,窄圈的又细又淡,缩小后才不会起摩尔纹。
const GROOVE = { share: 0.34, thinnest: 0.6, thickest: 2, faintest: 0.34, clearFrom: 6 };
const WOBBLE = { amount: 0.05, inner: 0.5, twist: 0.8 };

function ringWidths(days) {
  const band = RINGS.radius * (1 - RINGS.hole);
  const base = Math.min(MIN_WIDTH, (MAX_BASE_SHARE * band) / days.length);
  const total = days.reduce((sum, day) => sum + day.tokens, 0);
  const perToken = (band - base * days.length) / total;
  return days.map((day) => base + day.tokens * perToken);
}

// waveAt 让圆微微起伏,越靠外越明显,看上去是木纹而不是同心圆。
function waveAt(angle, depth) {
  const twist = depth * WOBBLE.twist;
  const strength = WOBBLE.amount * (WOBBLE.inner + (1 - WOBBLE.inner) * depth);
  return 1 + strength * (0.62 * Math.sin(2 * angle + 0.9 + twist)
    + 0.34 * Math.sin(3 * angle + 2.2 - twist) + 0.16 * Math.sin(5 * angle + 0.6 + 1.5 * twist));
}

function traceRing(context, radius) {
  const depth = radius / RINGS.radius;
  context.beginPath();
  for (let step = 0; step <= TRACE_STEPS; step += 1) {
    const angle = (step / TRACE_STEPS) * 2 * Math.PI;
    const distance = radius * waveAt(angle, depth);
    const point = [RINGS.x + Math.cos(angle) * distance, RINGS.y + Math.sin(angle) * distance];
    if (step) context.lineTo(...point);
    else context.moveTo(...point);
  }
  context.closePath();
}

function carveGroove(context, width, background) {
  context.globalAlpha = GROOVE.faintest + (1 - GROOVE.faintest) * Math.min(1, width / GROOVE.clearFrom);
  context.strokeStyle = background;
  context.lineWidth = Math.min(GROOVE.thickest, Math.max(GROOVE.thinnest, width * GROOVE.share));
  context.stroke();
  context.globalAlpha = 1;
}

// drawRings 从最外圈画到最里圈,后画的盖住先画的,最后用底色留出放数字的圆孔。
export function drawRings(context, days, theme) {
  const { background } = POSTER_THEMES[theme];
  const widths = ringWidths(days);
  const widest = Math.max(...widths);
  const edges = [];
  widths.reduce((radius, width, index) => (edges[index] = radius + width), RINGS.hole * RINGS.radius);
  for (let index = days.length - 1; index >= 0; index -= 1) {
    traceRing(context, edges[index]);
    context.fillStyle = toneColor({ figure: "rings", theme }, days[index].tone, Math.sqrt(widths[index] / widest));
    context.fill();
    carveGroove(context, widths[index], background);
  }
  traceRing(context, RINGS.hole * RINGS.radius);
  context.fillStyle = background;
  context.fill();
}
