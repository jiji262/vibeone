// 全局代理设置(设置页「网络」小节)与代理提示的判据,与后端 internal/netproxy 的模式闭集一致:
// system 跟随系统(默认,行为与没有这项设置时相同)/ manual 手动 / direct 直连。
export const NET_PROXY_MODE_SYSTEM = "system";
export const NET_PROXY_MODE_MANUAL = "manual";
export const NET_PROXY_MODE_DIRECT = "direct";

const NET_PROXY_MODES = [NET_PROXY_MODE_SYSTEM, NET_PROXY_MODE_MANUAL, NET_PROXY_MODE_DIRECT];

export function normalizeNetworkProxySettings(raw) {
  const mode = String(raw?.mode ?? "").trim().toLowerCase();
  return {
    mode: NET_PROXY_MODES.includes(mode) ? mode : NET_PROXY_MODE_SYSTEM,
    url: typeof raw?.url === "string" ? raw.url.trim() : "",
  };
}

// 中继页、Cursor 页的代理提示:系统代理照旧显示,手动代理生效时多一档;环境变量与直连不显示(与之前一致)。
export function netProxyHint(state) {
  if (state?.netProxyUsingSystem) return "system";
  if (state?.netProxySource === NET_PROXY_MODE_MANUAL && state?.netProxyActive) return "manual";
  return "";
}

// 跟随系统而系统用了自动代理配置(PAC)时,VibeOne 不解析 PAC、按直连处理,提示可以改用手动。
export function shouldSuggestManualForPac(mode, state) {
  return mode === NET_PROXY_MODE_SYSTEM && Boolean(state?.netProxyPacIgnored);
}

// 只有选路会变时才算有改动:跟随系统与直连下填过的地址不参与选路。
export function networkProxySettingsChanged(saved, draft) {
  const before = normalizeNetworkProxySettings(saved);
  const after = normalizeNetworkProxySettings(draft);
  if (before.mode !== after.mode) return true;
  return after.mode === NET_PROXY_MODE_MANUAL && before.url !== after.url;
}
