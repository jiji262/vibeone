<script setup>
// 某个编程工具的接入步骤。指南页用 full(正文 + 配图),中继页「开始使用」清单用 compact
// (标题 + 一行说明 + 按钮)。只做导航:按钮跳到对应页面去做,本组件不写任何配置。
// 步骤文案与完成判定都在 state/onboarding.js,三处共用同一份,不在这里另写。
import Button from "@/components/ui/Button.vue";
import quitReopenArt from "@/assets/illustrations/quit-reopen.png";
import pickModelArt from "@/assets/illustrations/pick-model.png";
import { matchingProviderCount, stepStatus, toolSteps } from "@/state/onboarding";
import { computed } from "vue";
import { useRouter } from "vue-router";

const props = defineProps({
  tool: { type: String, required: true },
  snapshot: { type: Object, default: () => ({}) },
  variant: {
    type: String,
    default: "full",
    validator: (value) => ["full", "compact"].includes(value),
  },
  isWindows: { type: Boolean, default: false },
  // 调用方已单独呈现的步骤(如清单自带「添加渠道」一行),按 key 隐藏;编号按可见顺序重排。
  hideSteps: { type: Array, default: () => [] },
});

const router = useRouter();

const compact = computed(() => props.variant === "compact");
const hasProvider = computed(() => matchingProviderCount(props.tool, props.snapshot?.providers) > 0);
const steps = computed(() =>
  toolSteps(props.tool, { isWindows: props.isWindows, hasProvider: hasProvider.value })
    .filter((step) => !props.hideSteps.includes(step.key)),
);
const status = computed(() => stepStatus(props.tool, props.snapshot));

function isDone(step) {
  return status.value[step.key] === "done";
}

// 配图只给两步「只能在 Cursor 里做」的动作;按 120px 显示,线宽才约 1.5px。
// alt 是惰性本地化文本,模板里 String() 求值时才按当前界面语言取译文。
const STEP_ART = {
  restart: { src: quitReopenArt, alt: "编辑器窗口外绕着一圈回旋箭头，旁边是一个电源键" },
  pick: { src: pickModelArt, alt: "模型下拉列表里有一行被勾选" },
};

function go(step) {
  router.push(step.action.to);
}
</script>

<template>
  <ol class="divide-y divide-hairline">
    <li
      v-for="(step, index) in steps"
      :key="step.key"
      class="flex first:pt-0 last:pb-0"
      :class="compact ? 'items-center gap-3 py-3' : 'gap-4 py-5'"
    >
      <!-- 状态格:待办是发丝线方格,完成后换成 ✓ 并描 accent 边。
           full 变体在格里编号;compact 嵌在清单第 3 行里,外层已有 1/2/3,内层再编号会撞成两套序号,只留 ✓ / 空方格 -->
      <span
        class="grid shrink-0 place-items-center rounded-md border font-num font-semibold"
        :class="[
          compact ? 'size-6 text-[12px]' : 'size-7 text-[12.5px]',
          isDone(step) ? 'border-accent bg-accent-tint text-accent-ink' : 'border-hairline-strong bg-card text-ink-2',
        ]"
      >
        <template v-if="isDone(step)">
          <span class="icon-[mdi--check] text-[15px]" aria-hidden="true"></span>
          <span class="sr-only">已完成</span>
        </template>
        <template v-else-if="!compact">{{ index + 1 }}</template>
      </span>

      <template v-if="compact">
        <div class="min-w-0 flex-1">
          <div class="text-[14px] font-semibold leading-[1.45]">{{ step.title }}</div>
          <p class="mt-0.5 line-clamp-2 text-[12.5px] text-ink-2 [text-wrap:pretty]" :title="String(step.body)">{{ step.body }}</p>
        </div>
        <Button v-if="step.action" variant="secondary" size="sm" @click="go(step)">{{ step.action.label }}</Button>
        <slot name="extra" :step="step" :done="isDone(step)" />
      </template>

      <div v-else class="flex min-w-0 flex-1 flex-wrap gap-x-5 gap-y-3">
        <div class="min-w-[220px] flex-1">
          <h3 class="mt-0.5 text-[15px] font-semibold leading-[1.45]">{{ step.title }}</h3>
          <p class="mt-1 text-[13.5px] leading-[1.65] text-ink-2 [text-wrap:pretty]">{{ step.body }}</p>
          <div v-if="step.action || $slots.extra" class="mt-3 flex flex-wrap items-center gap-x-3.5 gap-y-2">
            <Button v-if="step.action" variant="secondary" size="sm" @click="go(step)">{{ step.action.label }}</Button>
            <slot name="extra" :step="step" :done="isDone(step)" />
          </div>
        </div>
        <!-- 与指南「会改动什么」面板同一个 well 色,同屏不出现两种凹槽底 -->
        <div v-if="STEP_ART[step.key]" class="shrink-0 self-start rounded-xl border border-hairline bg-well p-2.5">
          <img :src="STEP_ART[step.key].src" :alt="String(STEP_ART[step.key].alt)" class="atr-art block w-[120px]" />
        </div>
      </div>
    </li>
  </ol>
</template>
