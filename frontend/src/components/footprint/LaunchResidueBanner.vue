<script setup>
// 中继页的启动残留提示条:上次异常退出留下的改动,后端在自启之前拍下(internal/client/launch_residue.go)。
// 自启成功时残留已被重新接管覆盖,只给可关闭的信息条;服务没跑时提示去还原。
import FootprintDrawer from "./FootprintDrawer.vue";
import Button from "@/components/ui/Button.vue";
import { appState } from "@/state/appState";
import { footprintStore } from "@/state/footprintStore";
import { residueBanner } from "@/state/managedFootprint";
import { computed, onMounted, ref } from "vue";

const open = ref(false);
const store = footprintStore.state;
const banner = computed(() => residueBanner(store.residue, {
  running: appState.serviceRunning,
  busy: appState.serviceBusy,
  dismissed: store.residueDismissed,
}));
const warn = computed(() => banner.value?.kind === "warn");

onMounted(() => {
  void footprintStore.loadResidue();
});
</script>

<template>
  <div
    v-if="banner"
    class="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border px-5 py-3.5 text-[13.5px] leading-[1.6] shadow-soft"
    :class="warn ? 'border-warn/40 bg-warn-tint text-warn-ink' : 'border-hairline bg-well text-ink-2'"
    :role="warn ? 'alert' : 'status'"
  >
    <span v-if="warn" class="icon-[mdi--alert-outline] shrink-0 text-[15px]" aria-hidden="true"></span>
    <span class="min-w-0 flex-1 [text-wrap:pretty]">{{ banner.text }}</span>
    <Button variant="secondary" size="sm" @click="open = true">{{ warn ? "查看并还原" : "查看" }}</Button>
    <button
      v-if="!warn"
      type="button"
      class="grid size-[26px] place-items-center rounded-md text-ink-2 outline-none hover:bg-card/60 hover:text-ink focus-visible:shadow-ring"
      aria-label="关闭"
      @click="footprintStore.dismissResidue()"
    >
      <span class="icon-[ic--round-close] text-[15px]"></span>
    </button>
  </div>
  <FootprintDrawer :visible="open" @close="open = false" />
</template>
