// 更新弹窗的宿主判定。纯函数，不依赖 Wails 运行时，便于 node --test 直接单测。

const ACTIVATION_PATH = "/activate";

// 更新弹窗只挂在主窗口（secondary 取自 utils/bootRoute.js 的 isSecondaryWindow），
// 且路由已解析到真实页面、不在激活页。激活页上弹窗状态照常保留，离开后再出现，不挡激活输入。
export function canHostUpdatePrompt(route, secondary) {
  if (secondary) {
    return false;
  }
  if (!Array.isArray(route?.matched) || route.matched.length === 0) {
    return false;
  }
  return route.path !== ACTIVATION_PATH;
}
