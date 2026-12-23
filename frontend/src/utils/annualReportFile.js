// 把页面上的年度报告存成一个独立网页:样式、颜色、分享图全部内嵌,没有脚本,也不联网。

const TOKEN_NAME = /--atr-[a-z0-9-]+/g;
const HTML_COMMENT = /<!--[\s\S]*?-->/g;
const POLICY = "default-src 'none'; img-src data:; style-src 'unsafe-inline'";
const FONT_STACK = '"Source Sans 3","PingFang SC","Microsoft YaHei UI","Noto Sans CJK SC",system-ui,sans-serif';
// 网页里报告以外的部分只有底色和居中。
const PAGE_CSS = [
  "*{box-sizing:border-box}",
  `body{margin:0;background:rgb(var(--atr-canvas));font-family:${FONT_STACK};-webkit-font-smoothing:antialiased}`,
  ".ar{max-width:1140px;margin:32px auto;border-radius:16px;background:rgb(var(--atr-card))}",
  "@media (max-width:1140px){.ar{margin:0 auto;border-radius:0}}",
].join("");

const ENTITIES = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" };
const escapeHtml = (text) => String(text).replace(/[&<>"]/g, (character) => ENTITIES[character]);

// themeTokens 取出样式里用到的颜色变量的当前值。resolve(变量名) 返回它在当前主题下的值。
export function themeTokens(css, resolve) {
  return [...new Set(css.match(TOKEN_NAME))].map((name) => `${name}:${resolve(name).trim()};`).join("");
}

export function reportDocument({ title, lang, css, tokens, body, dark }) {
  return [
    `<!doctype html><html lang="${escapeHtml(lang)}"><head><meta charset="utf-8">`,
    `<meta http-equiv="Content-Security-Policy" content="${POLICY}">`,
    '<meta name="viewport" content="width=device-width, initial-scale=1">',
    `<title>${escapeHtml(title)}</title>`,
    `<style>:root{color-scheme:${dark ? "dark" : "light"};${tokens}}${PAGE_CSS}${css}</style></head>`,
    `<body>${body.replace(HTML_COMMENT, "")}</body></html>`,
  ].join("");
}

// saveableReport 读取页面上的报告与分享图,返回要存的整个网页。
export function saveableReport({ report, poster, css, title, lang, dark }) {
  const copy = report.cloneNode(true);
  const picture = document.createElement("img");
  picture.src = poster;
  picture.alt = "";
  copy.querySelector("[data-poster]").append(picture);
  const styles = getComputedStyle(document.documentElement);
  const tokens = themeTokens(PAGE_CSS + css, (name) => styles.getPropertyValue(name));
  return reportDocument({ title, lang, css, tokens, body: copy.outerHTML, dark });
}
