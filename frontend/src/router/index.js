import { createRouter, createWebHashHistory } from "vue-router";
import Home from "@/views/Home.vue";
import ModelConfig from "@/views/ModelConfig.vue";
import ModelEditor from "@/views/ModelEditor.vue";
import ClientConfig from "@/views/ClientConfig.vue";
import Activation from "@/views/Activation.vue";
import UsageDashboard from "@/views/UsageDashboard.vue";
import UsageRequestDetail from "@/views/UsageRequestDetail.vue";
import UsageSettings from "@/views/UsageSettings.vue";
import { resolveLegacyClientEditorRedirect } from "@/router/clientRedirect";
import { appState, ensureLicenseChecked } from "@/state/appState";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/activate", component: Activation },
    { path: "/", component: Home },
    { path: "/model-config", component: ModelConfig },
    { path: "/model-editor", component: ModelEditor },
    { path: "/client-config", component: ClientConfig },
    { path: "/usage", component: UsageDashboard },
    { path: "/usage/settings", component: UsageSettings },
    { path: "/usage/requests/:id", component: UsageRequestDetail },
    // /client-editor 已并入 /client-config 的主从分栏,保留兼容重定向,
    // 避免托盘菜单/历史书签等既有跳转失效。
    { path: "/client-editor", redirect: (to) => resolveLegacyClientEditorRedirect(to.query) },
  ],
});

// 未激活时强制停留在激活页；已激活时不允许再回到激活页。
router.beforeEach(async (to) => {
  await ensureLicenseChecked();
  const activated = appState.licenseState === "active";
  if (activated) {
    return to.path === "/activate" ? "/" : true;
  }
  return to.path === "/activate" ? true : "/activate";
});

export default router;
