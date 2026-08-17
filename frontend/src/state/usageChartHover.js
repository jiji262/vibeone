// 用量图表 hover 交互的纯计算:环形扇区弧长、浮层贴边方向、中心区文案。
// 与 Vue/DOM 无关——组件只负责把结果贴到 class/attr 上,这里能被 node --test 直接跑。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载,别名只在 vite 里解析。

// 环形图从 conic-gradient 换成 SVG 圆弧:conic 是一整块背景,鼠标落在哪个扇区
// 浏览器无从判断;每段独立成一条描边圆弧才能各自命中、各自高亮。
export const DONUT_GEOMETRY = {
  box: 100,
  center: 50,
  radius: 38,
  width: 15,
  activeWidth: 20,
};
export const DONUT_CIRCUMFERENCE = 2 * Math.PI * DONUT_GEOMETRY.radius;

function positive(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : 0;
}

function round(value) {
  const rounded = Math.round(value * 1000) / 1000;
  // 首段 offset 会算出 -0:SVG 不在乎,但断言和调试面板里读起来像 bug。
  return rounded === 0 ? 0 : rounded;
}

// dasharray 给出「画多长、空多长」,dashoffset 取负把弧起点推到累计位置。
// 用真实周长而不是 pathLength:WebKit 对 <circle> 的 pathLength 支持不稳,
// 而这个应用只跑在 WKWebView 里。
export function donutArcs(segments) {
  const list = Array.isArray(segments) ? segments : [];
  const total = list.reduce((sum, segment) => sum + positive(segment?.value), 0);
  let cursor = 0;
  return list.map((segment) => {
    const length = total > 0 ? round((positive(segment?.value) / total) * DONUT_CIRCUMFERENCE) : 0;
    const offset = total > 0 ? round(-(cursor / total) * DONUT_CIRCUMFERENCE) : 0;
    cursor += positive(segment?.value);
    return {
      ...segment,
      dashArray: `${length} ${round(DONUT_CIRCUMFERENCE - length)}`,
      dashOffset: offset,
    };
  });
}

// 中心区:没命中扇区时回落到总量,命中时换成该项的名称/数值/占比。
export function donutCenter(segments, activeIndex, fallback) {
  const segment = Array.isArray(segments) ? segments[activeIndex] : null;
  if (!segment) {
    return { caption: fallback?.caption || "", value: fallback?.value || "—", share: "", active: false };
  }
  return { caption: segment.key, value: segment.valueText, share: segment.shareText, active: true };
}

// 浮层贴边:靠左的锚点向右展开、靠右的向左展开,中段居中——否则最边上的柱子/
// 格子会把浮层顶出卡片。15% 是经验阈值,够宽的浮层在两端都不会溢出。
const EDGE_RATIO = 0.15;

export function tipSideClass(index, count) {
  if (!Number.isFinite(count) || count <= 1) return "left-1/2 -translate-x-1/2";
  const ratio = index / (count - 1);
  if (ratio <= EDGE_RATIO) return "left-0";
  if (ratio >= 1 - EDGE_RATIO) return "right-0";
  return "left-1/2 -translate-x-1/2";
}

// 纵向:最上面几行朝下展开,否则浮层会飞出卡片顶部盖住标题。
export function tipVerticalClass(rowIndex, topRows = 2) {
  return rowIndex < topRows ? "top-full mt-1.5" : "bottom-full mb-1.5";
}
