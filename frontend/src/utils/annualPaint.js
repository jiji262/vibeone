// 把页面上排好版的一页报告照样画到画布上。排版和字的位置都问浏览器,这里只认得报告用到的几样东西:
// 底色、圆角、边框、文字、内嵌的画布和 svg 路径。阴影、渐变、伪元素画不出来,报告的样式里不要靠它们。

const CORNERS = ["TopLeft", "TopRight", "BottomRight", "BottomLeft"];
// 只看透明度那一位:rgb(10, 20, 0) 末尾的 0 是蓝色分量。
const TRANSPARENT = /^transparent$|^rgba\(.*,\s*0\)$|\/\s*0\)$/;

function radiiOf(style, { width, height }) {
  const half = Math.min(width, height) / 2;
  return CORNERS.map((corner) => {
    const value = style[`border${corner}Radius`];
    const amount = parseFloat(value) || 0;
    return Math.min(half, value.includes("%") ? (amount / 100) * 2 * half : amount);
  });
}

function traceBox(context, { x, y, width, height }, [topLeft, topRight, bottomRight, bottomLeft]) {
  const [right, bottom] = [x + width, y + height];
  context.beginPath();
  context.moveTo(x + topLeft, y);
  context.arcTo(right, y, right, bottom, topRight);
  context.arcTo(right, bottom, x, bottom, bottomRight);
  context.arcTo(x, bottom, x, y, bottomLeft);
  context.arcTo(x, y, right, y, topLeft);
  context.closePath();
}

const EDGES = {
  Top: ({ x, y, width }, size) => [x, y, width, size],
  Right: ({ x, y, width, height }, size) => [x + width - size, y, size, height],
  Bottom: ({ x, y, width, height }, size) => [x, y + height - size, width, size],
  Left: ({ x, y, height }, size) => [x, y, size, height],
};

function paintBox(context, box, style) {
  if (!TRANSPARENT.test(style.backgroundColor)) {
    traceBox(context, box, radiiOf(style, box));
    context.fillStyle = style.backgroundColor;
    context.fill();
  }
  for (const [edge, rectOf] of Object.entries(EDGES)) {
    const size = parseFloat(style[`border${edge}Width`]) || 0;
    const color = style[`border${edge}Color`];
    if (!size || TRANSPARENT.test(color)) continue;
    context.fillStyle = color;
    context.fillRect(...rectOf(box, size));
  }
}

// 换到新一行的第一个字会报两个位置:先是上一行末尾一个没有宽度的,然后才是它真正在的地方。
const placeOf = (rects) => [...rects].find((rect) => rect.width > 0);

// 逐字问位置再画:换行、字距、等宽数字、两端对齐都由浏览器算好了。
function paintText(context, node, { style, place }) {
  if (!node.data.trim()) return;
  Object.assign(context, {
    font: `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`, fillStyle: style.color,
    textAlign: "left", textBaseline: "alphabetic",
  });
  const { fontBoundingBoxAscent: ascent, fontBoundingBoxDescent: descent } = context.measureText("x");
  const range = document.createRange();
  let at = 0;
  for (const glyph of node.data) {
    range.setStart(node, at);
    at += glyph.length;
    range.setEnd(node, at);
    const rect = glyph.trim() && placeOf(range.getClientRects());
    if (!rect) continue;
    const { x, y, height } = place(rect);
    context.fillText(glyph, x, y + (height + ascent - descent) / 2);
  }
}

function paintSvg(context, svg, box) {
  const { x, y, width, height } = svg.viewBox.baseVal;
  context.save();
  context.translate(box.x, box.y);
  context.scale(box.width / width, box.height / height);
  context.translate(-x, -y);
  for (const path of svg.querySelectorAll("path")) {
    context.fillStyle = getComputedStyle(path).fill;
    context.fill(new Path2D(path.getAttribute("d")));
  }
  context.restore();
}

function paintElement(context, element, spots) {
  const style = getComputedStyle(element);
  if (style.display === "none" || style.visibility === "hidden") return;
  const box = spots.place(element.getBoundingClientRect());
  if (element.tagName === "CANVAS") {
    const { x, y } = spots.snap(box);
    // 页面上那张可能是缩小过的,画布上挂着 original 就用原尺寸的
    context.drawImage(element.original ?? element, x, y, box.width, box.height);
    return;
  }
  paintBox(context, box, style);
  if (element.tagName === "svg") {
    paintSvg(context, element, { ...box, ...spots.snap(box) });
    return;
  }
  for (const child of element.childNodes) {
    if (child.nodeType === Node.TEXT_NODE) paintText(context, child, { style, place: spots.place });
    else if (child.nodeType === Node.ELEMENT_NODE) paintElement(context, child, spots);
  }
}

// paintSheet 按 scale 倍画出一页,返回画布。snap 把图和二维码对到整像素上,边缘才不糊。
export function paintSheet(sheet, scale) {
  const frame = sheet.getBoundingClientRect();
  const place = ({ left, top, width, height }) => ({ x: left - frame.left, y: top - frame.top, width, height });
  const snap = ({ x, y }) => ({ x: Math.round(x * scale) / scale, y: Math.round(y * scale) / scale });
  const canvas = document.createElement("canvas");
  Object.assign(canvas, { width: Math.round(frame.width * scale), height: Math.round(frame.height * scale) });
  const context = canvas.getContext("2d");
  // 先铺满底色:高度取整后多出的半行、页面预览的圆角都不会露出透明。
  context.fillStyle = getComputedStyle(sheet).backgroundColor;
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.scale(scale, scale);
  paintElement(context, sheet, { place, snap });
  return canvas;
}

// repoLinks 返回一页里标了 data-repo 的区域,位置和大小是占整页的比例。
export function repoLinks(sheet) {
  const frame = sheet.getBoundingClientRect();
  return [...sheet.querySelectorAll("[data-repo]")].map((node) => {
    const { left, top, width, height } = node.getBoundingClientRect();
    return {
      left: (left - frame.left) / frame.width, top: (top - frame.top) / frame.height,
      width: width / frame.width, height: height / frame.height,
    };
  });
}
