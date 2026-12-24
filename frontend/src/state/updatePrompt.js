// 更新弹窗的宿主判定。纯函数，不依赖 Wails 运行时，便于 node --test 直接单测。

// 仅在主窗口路由就绪后展示手动更新结果。
export function canHostUpdatePrompt(route, secondary) {
  return !secondary && Array.isArray(route?.matched) && route.matched.length > 0;
}
