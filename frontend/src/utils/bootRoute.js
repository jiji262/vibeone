// 启动时的原始 hash:Go 侧「模型配置」独立窗口用 /#/model-config 打开(internal/bridge/window.go:109),
// 路由重定向后 route.path 会变成 /models,与主窗口无法区分。这里在任何导航发生前把原始 hash 存下来,
// 让侧栏这类常驻轮询只在主窗口跑一份,避免第二个 webview 把后端探测成本翻倍。
const bootHash = typeof window === "undefined" ? "" : String(window.location.hash || "");

const SECONDARY_PREFIXES = ["#/model-config", "#/model-editor"];

export const isSecondaryWindow = SECONDARY_PREFIXES.some((prefix) => bootHash.startsWith(prefix));
