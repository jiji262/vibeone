// 年度报告临时链接的状态说明。状态码、原因码来自 Go 侧 internal/sharelink,这里只管怎么说给人听。

export const SHARE_STARTING = "starting";
export const SHARE_OPEN = "open";
export const REACH_OK = "ok";
export const REACH_FAILED = "failed";
export const PROBLEM_MISSING = "missing";

const PROBLEM_TEXT = {
  [PROBLEM_MISSING]: "这台电脑还没有 cloudflared，它是 Cloudflare 的免费工具。装好后再点「生成链接」。",
  limited: "Cloudflare 限制了这个网络开新链接的次数。过几分钟再试，久的要一小时左右。",
  unreachable: "没连上 Cloudflare。检查网络后再试，详细原因在日志里。",
  broken: "链接断开了。可以重新生成，地址会变。",
  expired: "满 24 小时，链接已经自动停止。",
};

// problemText 说明上一次为什么没开成或者断了;没有原因时返回空串。
export function problemText(problem) {
  return PROBLEM_TEXT[problem] ?? "";
}

export const INSTALL_PAGE = "https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/downloads/";
export const TERMS_PAGE = "https://www.cloudflare.com/website-terms/";

// installCommand 给出装 cloudflared 的命令;Linux 各发行版不一样,返回空串,界面只给下载页。
export function installCommand({ windows, platform }) {
  if (windows) return "winget install --id Cloudflare.cloudflared";
  return /mac/i.test(platform) ? "brew install cloudflared" : "";
}

export function expiryTime(expiresAt, locale) {
  return new Intl.DateTimeFormat(locale, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }).format(new Date(expiresAt));
}
