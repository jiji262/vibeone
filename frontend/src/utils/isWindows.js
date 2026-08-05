import { IsWindows } from "@bindings/cursor/internal/bridge/proxyservice.js";
import { ref } from "vue";

export const isWindows = ref(false);
try {
  isWindows.value = Boolean(await IsWindows());
} catch {
  // 非 wails 环境（浏览器直开调试）没有运行时桥，按非 Windows 处理，不阻断挂载。
}
