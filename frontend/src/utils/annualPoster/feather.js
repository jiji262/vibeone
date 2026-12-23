import { barbColors, POSTER_THEMES } from "./palette.js";

// 羽毛:每个有用量的日子一对羽枝,从羽根排到羽尖;羽枝长度与 token 数的平方根成正比。
const RADIANS = Math.PI / 180;
const FRAME = { left: 36, top: 56, right: 1044, bottom: 936 };
const MAX_SCALE = 1.5;
// 羽轴是一条三次贝塞尔曲线,从左下羽根到右上羽尖。
const SHAFT_POINTS = [[0, 0.93], [0.3, 0.86], [0.8, 0.72], [1, 0]];
const SHAFT_STEPS = 700;
const SPINE_STEPS = 140;
const SPINE_MARGIN = 6;
const VANE = 1200;
const MAX_PITCH = 66;
const MIN_VANE = 560;
// 日子一多羽枝就密,这时让每根靠近羽轴的一半略宽,叠起来不露底。
const DENSE_PITCH = 12;

function shaftPoint(t) {
  const u = 1 - t;
  const [a, b, c, d] = SHAFT_POINTS;
  return [0, 1].map((axis) => u ** 3 * a[axis] + 3 * u * u * t * b[axis] + 3 * u * t * t * c[axis] + t ** 3 * d[axis]);
}

function shaftTable() {
  const table = [];
  let walked = 0;
  for (let step = 0; step <= SHAFT_STEPS; step += 1) {
    const [x, y] = shaftPoint(step / SHAFT_STEPS);
    const last = table[step - 1];
    if (last) walked += Math.hypot(x - last.x, y - last.y);
    table.push({ x, y, walked });
  }
  return { table, length: walked };
}

// createShaft 返回按弧长取点的函数:羽枝要沿羽轴等距排开。
function createShaft(length) {
  const { table, length: unitLength } = shaftTable();
  const scale = length / unitLength;
  return (distance) => {
    const target = Math.max(0, Math.min(length, distance)) / scale;
    let low = 0;
    let high = SHAFT_STEPS;
    while (high - low > 1) {
      const middle = (low + high) >> 1;
      if (table[middle].walked > target) high = middle;
      else low = middle;
    }
    const [from, to] = [table[low], table[high]];
    const ratio = (target - from.walked) / (to.walked - from.walked || 1);
    return {
      x: (from.x + (to.x - from.x) * ratio) * scale,
      y: (from.y + (to.y - from.y) * ratio) * scale,
      angle: Math.atan2(to.y - from.y, to.x - from.x),
    };
  };
}

function featherLayout(days) {
  const pitch = Math.min(MAX_PITCH, VANE / days.length);
  const vane = pitch * days.length;
  const quill = Math.max(110, Math.min(230, vane * 0.16));
  const roots = days.map((day) => Math.sqrt(day.tokens));
  const sorted = [...roots].sort((left, right) => left - right);
  const reach = Math.max(vane, MIN_VANE);
  const typical = sorted[Math.floor((days.length - 1) * 0.9)];
  const perRoot = Math.min((0.26 * reach) / typical, (0.46 * reach) / sorted[sorted.length - 1]);
  const shortest = Math.max(9, pitch * 0.9);
  return { pitch, vane, quill, length: vane + quill, barbs: roots.map((root) => Math.max(shortest, perRoot * root)) };
}

// barbPath 从羽轴上一点向一侧长出一根微弯的羽枝;越靠近羽尖张得越窄。
function barbPath(layout, shaft, { position, length, side }) {
  const start = shaft(position);
  const along = (position - layout.quill) / layout.vane;
  const tail = Math.max(0, 1 - (layout.length - position) / (0.36 * layout.vane)) ** 1.15;
  const open = (56 - 8 * along - 36 * tail) * RADIANS;
  const step = Math.max(3, Math.min(8, length / 22));
  const points = [{ x: start.x, y: start.y, angle: start.angle + side * open }];
  let { x, y } = start;
  for (let walked = 0; walked < length - 1e-6;) {
    const stride = Math.min(step, length - walked);
    const angle = start.angle + side * (open - (walked + stride / 2) * 0.00095);
    x += Math.cos(angle) * stride;
    y += Math.sin(angle) * stride;
    walked += stride;
    points.push({ x, y, angle });
  }
  return { points, width: layout.pitch * Math.sin(open) };
}

function collectBarbs(days, layout, shaft) {
  return days.flatMap(({ tone }, index) => [-1, 1].map((side) => ({
    ...barbPath(layout, shaft, { position: layout.quill + (index + 0.5) * layout.pitch, length: layout.barbs[index], side }), tone,
  })));
}

function boundsOf(barbs, spine) {
  const box = { left: Infinity, top: Infinity, right: -Infinity, bottom: -Infinity };
  const include = (points, margin) => points.forEach(({ x, y }) => {
    box.left = Math.min(box.left, x - margin);
    box.top = Math.min(box.top, y - margin);
    box.right = Math.max(box.right, x + margin);
    box.bottom = Math.max(box.bottom, y + margin);
  });
  barbs.forEach((barb) => include(barb.points, barb.width / 2));
  include(spine, SPINE_MARGIN);
  return box;
}

function fitIntoFrame(context, box) {
  const [width, height] = [box.right - box.left, box.bottom - box.top];
  const [frameWidth, frameHeight] = [FRAME.right - FRAME.left, FRAME.bottom - FRAME.top];
  const scale = Math.min(frameWidth / width, frameHeight / height, MAX_SCALE);
  context.translate(
    FRAME.left + (frameWidth - width * scale) / 2 - box.left * scale,
    FRAME.top + (frameHeight - height * scale) / 2 - box.top * scale,
  );
  context.scale(scale, scale);
  return scale;
}

// fillTapered 沿一串点填一条宽度渐变的带子,widthAt 收 0 到 1 的位置。
function fillTapered(context, points, widthAt) {
  const last = points.length - 1;
  const edge = (side) => points.map(({ x, y, angle }, index) => {
    const half = (widthAt(index / last) / 2) * side;
    return [x + Math.sin(angle) * half, y - Math.cos(angle) * half];
  });
  context.beginPath();
  [...edge(1), ...edge(-1).reverse()].forEach((point, index) => {
    if (index) context.lineTo(...point);
    else context.moveTo(...point);
  });
  context.closePath();
  context.fill();
}

function drawBarb(context, barb, { root, tip, dense }) {
  const [from, to] = [barb.points[0], barb.points[barb.points.length - 1]];
  const gradient = context.createLinearGradient(from.x, from.y, to.x, to.y);
  gradient.addColorStop(0, root);
  gradient.addColorStop(1, tip);
  context.fillStyle = gradient;
  const base = barb.width * (dense ? 1.02 : 0.88);
  const extra = dense ? 0.3 : 0;
  fillTapered(context, barb.points, (t) =>
    base * (1 + extra * Math.max(0, 1 - t / 0.45)) * Math.sqrt(1 - 0.95 * t ** 3.4));
}

export function drawFeather(context, days, themeName) {
  const layout = featherLayout(days);
  const shaft = createShaft(layout.length);
  const barbs = collectBarbs(days, layout, shaft);
  const spine = Array.from({ length: SPINE_STEPS + 1 }, (_, step) => shaft((layout.length * step) / SPINE_STEPS));
  context.save();
  const scale = fitIntoFrame(context, boundsOf(barbs, spine));
  barbs.forEach((barb) => {
    const [root, tip] = barbColors(themeName, barb.tone);
    drawBarb(context, barb, { root, tip, dense: layout.pitch <= DENSE_PITCH });
  });
  context.fillStyle = POSTER_THEMES[themeName].shaft;
  const thickness = Math.min(1.6, 1 / scale);
  fillTapered(context, spine, (t) => (t < 0.05 ? 3 + t * 170 : 11.5 - 8.5 * t) * thickness);
  context.restore();
}
