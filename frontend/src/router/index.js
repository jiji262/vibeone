import { createRouter, createWebHashHistory } from "vue-router";
import Home from "@/views/Home.vue";
import ModelConfig from "@/views/ModelConfig.vue";
import ModelEditor from "@/views/ModelEditor.vue";
import ClientConfig from "@/views/ClientConfig.vue";
import ClientEditor from "@/views/ClientEditor.vue";
import Activation from "@/views/Activation.vue";
import { appState, ensureLicenseChecked } from "@/state/appState";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/activate", component: Activation },
    { path: "/", component: Home },
    { path: "/model-config", component: ModelConfig },
    { path: "/model-editor", component: ModelEditor },
    { path: "/client-config", component: ClientConfig },
    { path: "/client-editor", component: ClientEditor },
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
