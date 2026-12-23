import { ref, watch } from "vue";
import { posterContent } from "@/state/annualPoster.js";
import { drawPoster, POSTER_FIGURES, POSTER_SIZE } from "@/utils/annualPoster/poster.js";
import { POSTER_FONTS } from "@/utils/annualPoster/text.js";

// 数字用应用自带的字体画;没载完就画会落到系统字体上,而画布不会自己重画。
// 有一款载入失败也照样画:换成系统字体的图能存,空白的不能。
function loadFonts() {
  return Promise.allSettled(POSTER_FONTS.map((font) => document.fonts.load(font)));
}

function drawScaled(target, source, width) {
  const height = Math.round((width * POSTER_SIZE.height) / POSTER_SIZE.width);
  Object.assign(target, { width, height });
  target.getContext("2d").drawImage(source, 0, 0, width, height);
  return target;
}

// copySheet 把原图缩到屏幕上的实际像素。每次最多缩一半:一次缩太多,浏览器会跳过一部分像素,
// 密的圈起摩尔纹,羽枝有锯齿(WebKit 的 imageSmoothingQuality 不管用)。
export function copySheet(target, sheet, displayWidth) {
  const width = Math.min(POSTER_SIZE.width, Math.round(displayWidth * (window.devicePixelRatio || 1)));
  let source = sheet;
  while (source.width > width * 2) source = drawScaled(document.createElement("canvas"), source, Math.ceil(source.width / 2));
  drawScaled(target, source, width);
}

// usePosterSheets 把每种图各画一张原尺寸的,预览、缩略图和保存都从这里取,看到的就是存下的。
// options 返回 { review, theme, showCost, locale };version 每画完一次加一。
export function usePosterSheets(options) {
  const sheets = Object.fromEntries(POSTER_FIGURES.map((figure) => [figure, document.createElement("canvas")]));
  const version = ref(0);
  const fonts = loadFonts();
  watch(options, async () => {
    await fonts;
    const { review, ...look } = options();
    for (const figure of POSTER_FIGURES) drawPoster(sheets[figure], posterContent(review, { figure, ...look }));
    version.value += 1;
  }, { immediate: true });
  return { sheets, version };
}
