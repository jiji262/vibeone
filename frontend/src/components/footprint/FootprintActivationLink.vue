<script setup>
// 激活页底栏的文字链接:未激活或授权失效时进不了设置页,这里是「全部还原」的入口,不改路由守卫。
// 上次异常退出留下改动时(internal/client/launch_residue.go)改成告警色并直说;此页服务必然没在运行。
import FootprintDrawer from "./FootprintDrawer.vue";
import { footprintStore } from "@/state/footprintStore";
import { residueBanner } from "@/state/managedFootprint";
import { computed, onMounted, ref } from "vue";

const open = ref(false);
const store = footprintStore.state;
const residueFound = computed(() => Boolean(residueBanner(store.residue, { running: false, dismissed: store.residueDismissed })));

onMounted(() => {
  void footprintStore.loadResidue();
});
</script>

<template>
  <button
    type="button"
    class="text-left text-[13.5px] underline decoration-hairline-strong underline-offset-[3px] outline-none focus-visible:shadow-ring"
    :class="residueFound ? 'font-medium text-warn-ink' : 'text-ink-2 hover:text-ink'"
    @click="open = true"
  >{{ residueFound ? "上次没有正常退出，查看并还原改动" : "VibeOne 改过的地方" }}</button>
  <FootprintDrawer :visible="open" @close="open = false" />
</template>
