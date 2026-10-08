<script setup>
import { showModal } from "@/composables/useModal";
import { appState, openConfigWindow, toUserError } from "@/state/appState";

// config.yaml 无法加载时的常驻提示:后端保留原文件并沿用内存配置,这里只负责告知与引导修正。
// 显式保存覆盖了无法加载的原文后不再降级,但仍提示副本位置,直到应用重启。
async function handleOpenConfigDir() {
  try {
    await openConfigWindow();
  } catch (error) {
    await showModal({
      title: "打开失败",
      content: String(toUserError(error) || "服务错误").trim() || "服务错误",
      showCancel: false,
    });
  }
}
</script>

<template>
  <div
    v-if="appState.configHealth.degraded || appState.configHealth.archivedPath"
    :role="appState.configHealth.degraded ? 'alert' : 'status'"
    class="mx-6 mt-[26px] shrink-0 rounded-lg border border-warn bg-warn-tint px-4 py-3 text-[13.5px] text-warn-ink xl:mx-10"
  >
    <template v-if="appState.configHealth.degraded">
      <div class="font-semibold">config.yaml 无法加载，正沿用上次可用的配置运行</div>
      <div class="mt-1">
        <span>原文件没有改动，修正后会自动生效；启动时就无法加载的，暂按默认配置运行。</span>
        <span class="ml-1">在界面上保存会覆盖原文件（覆盖前会先另存副本）。</span>
        <span v-if="appState.configHealth.backupPath" class="ml-1">
          <span>副本：</span>
          <span class="ml-1 break-all font-num text-[12.5px]">{{ appState.configHealth.backupPath }}</span>
        </span>
      </div>
      <div v-if="appState.configHealth.error" class="mt-1 break-all font-num text-[12.5px]">
        {{ appState.configHealth.error }}
      </div>
    </template>
    <template v-else>
      <div class="font-semibold">无法加载的 config.yaml 已被本次保存覆盖</div>
      <div class="mt-1">
        <span>原内容副本：</span>
        <span class="ml-1 break-all font-num text-[12.5px]">{{ appState.configHealth.archivedPath }}</span>
      </div>
    </template>
    <button
      type="button"
      class="mt-2 cursor-pointer text-[13px] font-semibold underline underline-offset-2"
      @click="handleOpenConfigDir"
    >
      打开设置目录
    </button>
  </div>
</template>
