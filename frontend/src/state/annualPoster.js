import { compactParts, compactText, costText, tokenWord } from "./annualFormat.js";

// 分享图上的文字。画面留给图形,所以只有年份、token、费用和两行小字:一行教人看图,一行交代口径。

const HOW_TO_READ = {
  rings: { plain: "一圈是一天，越宽用得越多", colored: "一圈是一天，颜色是当月用得最多的模型" },
  feather: { plain: "一根羽枝是一天，越长用得越多", colored: "一根羽枝是一天，颜色是当月用得最多的模型" },
};
const BASIS = "token 含缓存读取";
const BASIS_WITH_COST = "token 含缓存读取，金额按公开价折算";

// manyTones:全年只有一种颜色时,不必解释颜色。
export const manyTones = ({ days }) => new Set(days.map((day) => day.tone)).size > 1;

// posterLabel 是分享图给读屏软件的名字:合计只画在画布上,不写进名字就听不到。
export function posterLabel({ year, totals }, { showCost, locale }) {
  const total = `${compactText(totals.tokens, locale)} ${tokenWord(locale)}`;
  const cost = showCost ? costText(totals.cost) : "";
  return cost ? `${year} 年度回顾分享图：${total}，${cost}` : `${year} 年度回顾分享图：${total}`;
}

// posterContent 给出 drawPoster 要的全部内容。画布只认普通字符串,译文对象在这里转成当前语言的文字。
export function posterContent(review, { figure, theme, showCost, locale }) {
  const cost = showCost ? costText(review.totals.cost) : "";
  const reading = HOW_TO_READ[figure][manyTones(review) ? "colored" : "plain"];
  return {
    figure, theme, year: review.year, days: review.days,
    tokens: compactParts(review.totals.tokens, locale), tokenWord: tokenWord(locale), cost,
    notes: [String(reading), String(cost ? BASIS_WITH_COST : BASIS)],
  };
}
