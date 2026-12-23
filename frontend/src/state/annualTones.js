import { OTHER_TONE, TONE_COUNT } from "../utils/annualPoster/palette.js";

// 年度回顾里颜色代表模型:一个月用什么颜色,看这个月用得最多的是哪个模型。同一个模型全年一个颜色。

const LATEST_TONE = TONE_COUNT - 1;

// monthLeaders 给出每个月用得最多的那个模型的公开名字:没有公开名字的是空串,没有用量的月份是 undefined。
// groups 里没有公开名字的模型要各算各的,免得几个小模型合起来挤掉真正的主力。
function monthLeaders(groups, publicName) {
  return groups[0].monthly.map((_, month) => {
    const leader = groups.reduce((best, group) => (group.monthly[month] > best.monthly[month] ? group : best));
    return leader.monthly[month] > 0 ? publicName(leader.key) : undefined;
  });
}

// assignTones 给主力定颜色:按第一次当主力的先后排,不到五个时从后往前取;超过五个时只给最近的五个,更早的是灰色。
// groups 是每个模型全年的用量。返回 { ofModel(公开名字), ofMonth(月份) }。
export function assignTones(groups, publicName) {
  const leaders = groups.length ? monthLeaders(groups, publicName) : [];
  const recent = [...new Set([...leaders].reverse())].filter(Boolean).slice(0, TONE_COUNT);
  const inOrder = [...new Set(leaders)].filter((name) => recent.includes(name));
  // 没有一个月认得出模型时不用灰色,整年都用最后一色。
  const tones = new Map(inOrder.length
    ? inOrder.map((name, index) => [name, LATEST_TONE + 1 - inOrder.length + index])
    : [["", LATEST_TONE]]);
  const ofModel = (name) => tones.get(name) ?? OTHER_TONE;
  return { ofModel, ofMonth: (month) => ofModel(leaders[month]) };
}
