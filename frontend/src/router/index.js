import { createRouter, createWebHashHistory } from "vue-router";
import Relay from "@/views/Relay.vue";
import Models from "@/views/Models.vue";
import Usage from "@/views/Usage.vue";
import Guide from "@/views/Guide.vue";
import Settings from "@/views/Settings.vue";
import ClientConfig from "@/views/ClientConfig.vue";
import Activation from "@/views/Activation.vue";
import { resolveLegacyClientEditorRedirect } from "@/router/clientRedirect";
import { appState, ensureLicenseChecked } from "@/state/appState";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/activate", component: Activation },
    { path: "/relay", component: Relay },
    { path: "/models", component: Models },
    { path: "/usage", component: Usage },
    { path: "/clients", component: ClientConfig },
    { path: "/guide", component: Guide },
    { path: "/settings", component: Settings },
    // 旧路由保留重定向：托盘菜单、Go 侧独立窗口与历史书签仍在用这些地址。
    { path: "/", redirect: "/relay" },
    { path: "/model-config", redirect: "/models" },
    // Provider 编辑从整页跳转改为右侧抽屉，index 透传成 /models?edit=N。
    {
      path: "/model-editor",
      redirect: (to) => ({ path: "/models", query: { edit: String(to.query.index ?? "-1") } }),
    },
    { path: "/client-config", redirect: "/clients" },
    { path: "/client-editor", redirect: (to) => resolveLegacyClientEditorRedirect(to.query) },
    { path: "/about", redirect: "/guide" },
    { path: "/:pathMatch(.*)*", redirect: "/relay" },
  ],
});

// 未激活时强制停留在激活页；已激活时不允许再回到激活页。
router.beforeEach(async (to) => {
  await ensureLicenseChecked();
  const activated = appState.licenseState === "active";
  if (activated) {
    return to.path === "/activate" ? "/relay" : true;
  }
  return to.path === "/activate" ? true : "/activate";
});

export default router;
