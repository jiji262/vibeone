import { createApp } from "vue";
import ResizeObserver from "resize-observer-polyfill";
import App from "@/App.vue";
import { installI18nRuntime } from "@/i18n/runtime";
import { createAppRouter } from "@/router";
import { installErrorReporting } from "@/services/errorReport";
import { bootstrapAppState } from "@/state/appState";
import { initTheme } from "@/state/theme";
import "@/style/global.css";
import "@/style/tailwind.css";

initTheme();

if (typeof window !== "undefined" && typeof window.ResizeObserver === "undefined") {
  window.ResizeObserver = ResizeObserver;
}

function updateFlexGapSupportClass() {
  if (typeof document === "undefined" || !document.body) {
    return;
  }
  const flex = document.createElement("div");
  flex.style.position = "absolute";
  flex.style.visibility = "hidden";
  flex.style.display = "flex";
  flex.style.flexDirection = "column";
  flex.style.rowGap = "1px";
  flex.appendChild(document.createElement("div"));
  flex.appendChild(document.createElement("div"));
  document.body.appendChild(flex);
  document.documentElement.classList.toggle("no-flex-gap", flex.scrollHeight !== 1);
  flex.parentNode?.removeChild(flex);
}

updateFlexGapSupportClass();

const router = createAppRouter();
const app = createApp(App);
installErrorReporting(app, { currentPath: () => router.currentRoute.value.path });
installI18nRuntime(app);
app.use(router);
app.mount("#root");

bootstrapAppState().catch(() => {
  // 启动阶段失败时保持界面可用，错误在业务交互中再提示。
});
