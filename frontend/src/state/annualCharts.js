// 年度报告里几张图的几何:只算比例与位置,不碰 DOM,也不带文字。

const DAY_MS = 86_400_000;
const WEEKDAYS = 7;

const monthOf = (date) => Number(date.slice(5, 7)) - 1;
const sum = (values) => values.reduce((total, value) => total + value, 0);
const indexOfMax = (values) => values.indexOf(Math.max(...values));

// levelOf 是一天的深浅:相对最忙那天的平方根。直接用比例的话,一个特别忙的日子会让其余日子全都看不见。
const levelOf = (tokens, review) => Math.sqrt(tokens / (review.peak?.tokens || 1));

// monthColumns 把每个月摞成一根柱子,一格是一天,早的在下;柱高按用得最多的月份归一。
export function monthColumns(review) {
  const tallest = Math.max(1, ...review.months.map((month) => month.tokens));
  return review.months.map((month) => ({
    ...month,
    height: month.tokens / tallest,
    days: review.days.filter((day) => monthOf(day.date) === month.month)
      .map((day) => ({ ...day, share: day.tokens / month.tokens, level: levelOf(day.tokens, review) })),
  }));
}

const WHOLE_YEAR = [["01-01", "12-31"]];
const HALVES = [["01-01", "06-30"], ["07-01", "12-31"]];

function calendarPart(review, [from, to]) {
  const first = Date.parse(`${review.year}-${from}`);
  const last = Date.parse(`${review.year}-${to}`);
  const offset = (new Date(first).getUTCDay() + WEEKDAYS - 1) % WEEKDAYS;
  const used = new Map(review.days.map((day) => [day.date, day]));
  const cells = [];
  for (let time = first; time <= Math.min(last, Date.parse(review.until)); time += DAY_MS) {
    const date = new Date(time).toISOString().slice(0, 10);
    const day = used.get(date) ?? null;
    cells.push({ date, day, level: day ? levelOf(day.tokens, review) : 0 });
  }
  const months = cells.map(({ date }, index) => ({ date, month: monthOf(date), week: Math.floor((index + offset) / WEEKDAYS) }))
    .filter((item) => item.date.endsWith("-01")).map(({ month, week }) => ({ month, week }));
  return { offset, weeks: Math.ceil(((last - first) / DAY_MS + 1 + offset) / WEEKDAYS), cells, months };
}

// calendarParts 给出日历格:每列一周、周一在最上;split 时拆成上下半年两块。review.until 之后的日子还没到,
// 不画,下半年还没开始就没有第二块;没有用量的日子 day 是 null。weeks 各块相同,上下的格子才一样大。
export function calendarParts(review, split) {
  const parts = (split ? HALVES : WHOLE_YEAR).map((range) => calendarPart(review, range));
  const weeks = Math.max(...parts.map((part) => part.weeks));
  return parts.filter((part) => part.cells.length > 0).map((part) => ({ ...part, weeks }));
}

// punchCard 把 7×24 的 token 数换成圆的直径比例,圆的面积与用量成正比。
export function punchCard(hours) {
  const most = Math.max(1, ...hours.flat());
  return {
    rows: hours.map((row) => row.map((tokens) => ({ tokens, size: Math.sqrt(tokens / most) }))),
    busiestHour: indexOfMax(hours[0].map((_, hour) => sum(hours.map((row) => row[hour])))),
    busiestWeekday: indexOfMax(hours.map(sum)),
  };
}
