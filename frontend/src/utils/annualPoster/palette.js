// 年度回顾的配色,分享图与报告共用。一个颜色代表一个模型,每天用哪个由调用方给出的 tone 决定:
// 0 到 4 是五个彩色,从早到晚依次给换上来的主力;5 是灰色。
export const TONE_COUNT = 5;
export const OTHER_TONE = TONE_COUNT;

// background 与 global.css 的 --atr-canvas 相同,分享图和报告正文因此连成一片。
// 二维码一律深点浅底:反过来有的扫码软件认不出,所以深色底上要垫一块浅色的 plate。
export const POSTER_THEMES = {
  day: { background: "#F5F7FA", ink: "#0F172A", soft: "#566275", accent: "#0E8759", accentSoft: "rgba(14, 135, 89, 0.5)", shaft: "#1E293B", code: "#0F172A", plate: "" },
  night: { background: "#0B101B", ink: "#F1F5F9", soft: "#94A3B8", accent: "#34D399", accentSoft: "rgba(52, 211, 153, 0.5)", shaft: "#E6ECF3", code: "#0B101B", plate: "#F1F5F9" },
};

// 每个色两档 [用得少, 用得多]:深色底上越用越亮,浅色底上越用越深。两种图案各有一套,报告跟着所选的图案走。
const TONES = {
  rings: {
    day: [["#DDB0B4", "#66202F"], ["#EDC2A2", "#BE4E14"], ["#F2DEA6", "#DCA22E"], ["#BFE3C6", "#3FA872"], ["#A3D3BF", "#03503A"], ["#D5DCE6", "#64748B"]],
    night: [["#57283C", "#AE5B76"], ["#6B3A22", "#F0853F"], ["#7A5A24", "#FBDC85"], ["#1F5444", "#54C99B"], ["#1C7A5E", "#D2FAE8"], ["#2C384C", "#A3B0C2"]],
  },
  feather: {
    day: [["#F2C3D6", "#C93E78"], ["#F5D5A8", "#C67812"], ["#CFC3F8", "#6A47DB"], ["#B9D2FB", "#2468DC"], ["#A6DCC6", "#0E8759"], ["#D5DCE6", "#64748B"]],
    night: [["#7A2F57", "#F9A8D0"], ["#7E5A18", "#FDD974"], ["#4C3A92", "#CDBDFF"], ["#23508F", "#A3CBFF"], ["#12664F", "#7BF0C4"], ["#2C384C", "#A3B0C2"]],
  },
};

// 羽枝从羽轴到枝尖的渐变 [羽轴, 枝尖]。
const BARBS = {
  day: [["#C93E78", "#E77BA8"], ["#C67812", "#EBA545"], ["#6A47DB", "#A58EF6"], ["#2468DC", "#6BA2F8"], ["#0E8759", "#3DBB88"], ["#64748B", "#A3AEBF"]],
  night: [["#D9468F", "#F9A8D0"], ["#D9930F", "#FDD974"], ["#7A56E8", "#CDBDFF"], ["#2F74E0", "#A3CBFF"], ["#0F9F72", "#7BF0C4"], ["#64748B", "#B6C2D2"]],
};

// 用得最少的日子也从这个深浅起步:再淡就看不出是哪个颜色,相邻两段会混在一起。
const FAINTEST = 0.15;

export const barbColors = (theme, tone) => BARBS[theme][tone];

function channels(hex) {
  return [1, 3, 5].map((start) => parseInt(hex.slice(start, start + 2), 16));
}

// toneColor 给一天上色。look 是 { figure, theme };level 从 0 到 1,是这天相对最忙那天的深浅。
export function toneColor({ figure, theme }, tone, level) {
  const [faint, strong] = TONES[figure][theme][tone].map(channels);
  const ratio = FAINTEST + (1 - FAINTEST) * level;
  return `rgb(${faint.map((value, index) => Math.round(value + (strong[index] - value) * ratio)).join(",")})`;
}
