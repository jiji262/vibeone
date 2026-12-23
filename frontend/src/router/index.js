import { createRouter, createWebHashHistory } from "vue-router";
import Relay from "@/views/Relay.vue";
import Models from "@/views/Models.vue";
import CursorClient from "@/views/CursorClient.vue";
import TakeoverClient from "@/views/TakeoverClient.vue";
import Guide from "@/views/Guide.vue";
import UsageLocal from "@/views/UsageLocal.vue";
import AnnualReview from "@/views/AnnualReview.vue";
import Settings from "@/views/Settings.vue";
import Activation from "@/views/Activation.vue";
import { resolveClientRoute } from "@/router/clientRedirect";
import { appState, ensureLicenseChecked } from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/activate", component: Activation },
    { path: "/relay", component: Relay },
    { path: "/models", component: Models },
    // Cursor 的用量是子路径而非 query,深链稳定,且后端补上客户端维度后能原地翻转成 /usage?client=cursor。
    { path: "/clients/cursor", component: CursorClient },
    { path: "/clients/cursor/usage", component: CursorClient },
    {
      path: "/clients/:clientId",
      component: TakeoverClient,
      beforeEnter: (to) => (CLIENT_IDS.includes(String(to.params.clientId)) ? true : resolveClientRoute({})),
    },
    { path: "/guide", component: Guide },
    { path: "/settings", component: Settings },
    // 旧路由保留重定向:托盘菜单、Go 侧独立窗口与历史书签仍在用这些地址。
    { path: "/", redirect: "/relay" },
    { path: "/model-config", redirect: "/models" },
    // Provider 编辑从整页跳转改为右侧抽屉,index 透传成 /models?edit=N。
    {
      path: "/model-editor",
      redirect: (to) => ({ path: "/models", query: { edit: String(to.query.index ?? "-1") } }),
    },
    // 本机用量总览:本地 Claude/Codex 历史 + Relay 捕获,多维筛选。
    // Cursor 页内的用量标签只看 Cursor(MITM)流量,与本页数据源不同,两者并存。
    { path: "/usage", component: UsageLocal },
    { path: "/usage/annual", component: AnnualReview },
    { path: "/clients", redirect: (to) => resolveClientRoute(to.query) },
    { path: "/client-config", redirect: (to) => resolveClientRoute(to.query) },
    { path: "/client-editor", redirect: (to) => resolveClientRoute(to.query) },
    { path: "/about", redirect: "/guide" },
    { path: "/:pathMatch(.*)*", redirect: "/relay" },
  ],
});

// 未激活时强制停留在激活页;已激活时不允许再回到激活页。
router.beforeEach(async (to) => {
  await ensureLicenseChecked();
  const activated = appState.licenseState === "active";
  if (activated) {
    return to.path === "/activate" ? "/relay" : true;
  }
  return to.path === "/activate" ? true : "/activate";
});

export default router;
