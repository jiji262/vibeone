import { ref, watch } from "vue";
import { posterContent } from "@/state/annualPoster.js";
import { drawPoster, POSTER_FIGURES } from "@/utils/annualPoster/poster.js";
import { POSTER_FONTS } from "@/utils/annualPoster/text.js";

// 数字用应用自带的字体画;没载完就画会落到系统字体上,而画布不会自己重画。
// 有一款载入失败也照样画:换成系统字体的图能存,空白的不能。
export function posterFonts() {
  return Promise.allSettled(POSTER_FONTS.map((font) => document.fonts.load(font)));
}

function drawScaled(target, source, width) {
  const height = Math.round((width * source.height) / source.width);
  Object.assign(target, { width, height });
  target.getContext("2d").drawImage(source, 0, 0, width, height);
  return target;
}

// copySheet 把原图缩到屏幕上的实际像素。每次最多缩一半:一次缩太多,浏览器会跳过一部分像素,
// 羽枝有锯齿(WebKit 的 imageSmoothingQuality 不管用)。零头先缩掉,后面每次正好一半:
// 反过来的话,密的圈会和像素格错开,起摩尔纹。
export function copySheet(target, sheet, displayWidth) {
  const wanted = Math.round(displayWidth * (window.devicePixelRatio || 1));
  const width = Math.max(1, Math.min(sheet.width, wanted));
  let source = sheet;
  for (let left = Math.floor(Math.log2(sheet.width / width)); left > 0; left -= 1) {
    source = drawScaled(document.createElement("canvas"), source, width * 2 ** left);
  }
  drawScaled(target, source, width);
}

// usePosterSheets 把每种图各画一张原尺寸的,预览、缩略图和保存都从这里取,看到的就是存下的。
// options 返回 { review, theme, showCost, locale };version 每画完一次加一。
export function usePosterSheets(options) {
  const sheets = Object.fromEntries(POSTER_FIGURES.map((figure) => [figure, document.createElement("canvas")]));
  const version = ref(0);
  watch(options, async () => {
    await posterFonts();
    const { review, ...look } = options();
    for (const figure of POSTER_FIGURES) drawPoster(sheets[figure], posterContent(review, { figure, ...look }));
    version.value += 1;
  }, { immediate: true });
  return { sheets, version };
}
