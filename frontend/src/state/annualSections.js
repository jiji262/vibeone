// 年度报告有哪几节,PDF 里每页放哪几节,每种格式多大。

// width、height 是页面上排版的大小,与 annualReport.css 一致,长图的高随内容;存成图时放大 scale 倍,
// 要正好等于 Go 侧核对的像素数。
export const SHEETS = { image: { width: 540, scale: 2 }, pdf: { width: 794, height: 1123, scale: 2.5 } };

// 时段图至少要有一周的记录才看得出规律。
const HOURS_MIN_DAYS = 7;

const usedMonths = (review) => review.months.filter((month) => month.tokens > 0).length;

// monthlyBars:工具和模型表里画不画十二个月的小柱子。长图太窄放不下;只用过一个月时没有可比的。
export const monthlyBars = (review, format) => format === "pdf" && usedMonths(review) > 1;

// reportSections 按顺序列出这份回顾要写的节;画不出名堂的图不写。
export function reportSections(review) {
  return [
    "lead",
    usedMonths(review) > 1 && "months",
    review.days.length > 1 && "calendar",
    Boolean(review.hours) && review.days.length >= HOURS_MIN_DAYS && "hours",
    "tools", "models", "parts", "notes",
  ].filter(Boolean);
}

// paginate 把几节依次排进高度为 room 的页里,一节不拆开;gap 是两节之间最少要留的空。
// 返回每页的 { items: 第几节, gap }:剩下的高度匀到节与节之间,最多匀到 most。
export function paginate(heights, { room, gap, most }) {
  const pages = [];
  let left = 0;
  heights.forEach((height, index) => {
    if (pages.length === 0 || height + gap > left) {
      pages.push({ items: [], used: 0 });
      left = room + gap;
    }
    const page = pages[pages.length - 1];
    page.items.push(index);
    page.used += height;
    left -= height + gap;
  });
  return pages.map(({ items, used }) => ({ items, gap: items.length > 1 ? Math.min(most, (room - used) / (items.length - 1)) : gap }));
}
