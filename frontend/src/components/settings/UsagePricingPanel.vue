<script setup>
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import {
  COMMUNITY_AUTO_UPDATE_NOTE,
  COMMUNITY_MODELS_NOTE,
  PRICE_MISMATCH_NOTE,
  UNKNOWN_MODELS_NOTE,
  communityModelRows,
  communityTableText,
  communityUpdateResultText,
  priceMismatchRows,
  unknownModelRows,
} from "@/state/usagePricingView";
import { computed } from "vue";

// 设置 › 用量 › 价格的社区价部分:表状态、立即更新、自动更新开关、三张模型清单与内置副本的许可声明。
// 只展示与转发事件,读写都在 UsageSettingsSection 的 store 里。开关与按钮的名字是联网披露的契约:
// README、指南 NetworkList 都写着「自动更新社区价格」「立即更新」,改名要同步那两处。
const props = defineProps({
  pricing: { type: Object, default: null },
  autoUpdate: { type: Boolean, default: true },
  ready: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  result: { type: Object, default: null },
  // 内置社区价副本的 MIT 声明原文(Go 侧嵌进二进制的 community/NOTICE),与设置读没读到无关。
  notice: { type: String, default: "" },
});
const emit = defineEmits(["toggle-auto-update", "update-now"]);

const tableText = computed(() => communityTableText(props.pricing?.communityTable));
const resultText = computed(() => communityUpdateResultText(props.result));
const unknownRows = computed(() => unknownModelRows(props.pricing?.unknownModels));
const communityRows = computed(() => communityModelRows(props.pricing?.communityModels));
const mismatchRows = computed(() => priceMismatchRows(props.pricing?.priceMismatches));
// 设置没读到(首次读取未返回或读取失败)时清单是未知,不是空:三张清单整块不渲染,
// 只有读到了才按数组说「有哪些」或「目前没有」。原因由分区的错误行显示。
const listsKnown = computed(() => props.ready && Boolean(props.pricing));
</script>

<template>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">社区价格表</span>
      <span class="block font-num text-[12.5px] text-ink-2">{{ tableText }}</span>
    </span>
    <Button class="ml-auto" variant="secondary" size="sm" :disabled="!ready || busy" @click="emit('update-now')">立即更新</Button>
  </div>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">自动更新社区价格</span>
      <span class="block text-[12.5px] leading-[1.6] text-ink-2">{{ COMMUNITY_AUTO_UPDATE_NOTE }}</span>
    </span>
    <Switch
      bare
      class="ml-auto"
      label="自动更新社区价格"
      :enabled="autoUpdate"
      :disabled="!ready"
      :busy="busy"
      @change="(next) => emit('toggle-auto-update', next)"
    />
  </div>
  <p v-if="resultText" class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-1">{{ resultText }}</p>
  <template v-if="listsKnown">
    <div class="border-t border-hairline px-6 py-3">
      <div class="text-[13.5px]">未定价的模型</div>
      <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ UNKNOWN_MODELS_NOTE }}</p>
      <ul v-if="unknownRows.length" class="mt-1.5 flex flex-col gap-1">
        <li v-for="row in unknownRows" :key="row.key" class="flex items-baseline gap-3 text-[12.5px]">
          <span class="min-w-0 truncate font-num">{{ row.model }}</span>
          <span class="shrink-0 font-num text-ink-3">{{ row.countText }}</span>
          <span class="ml-auto shrink-0 text-warn-ink">{{ row.reasonText }}</span>
        </li>
      </ul>
      <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有未定价的模型</p>
    </div>
    <div class="border-t border-hairline px-6 py-3">
      <div class="text-[13.5px]">按社区价估算的模型</div>
      <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ COMMUNITY_MODELS_NOTE }}</p>
      <ul v-if="communityRows.length" class="mt-1.5 flex flex-col gap-1">
        <li v-for="row in communityRows" :key="row.key" class="flex items-baseline gap-3 text-[12.5px]">
          <span class="min-w-0 truncate font-num">{{ row.model }}</span>
          <span class="ml-auto shrink-0 font-num text-ink-3">{{ row.countText }}</span>
        </li>
      </ul>
      <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有按社区价估算的模型</p>
    </div>
    <div class="border-t border-hairline px-6 py-3">
      <div class="text-[13.5px]">内置价格与社区价格不一致</div>
      <p class="text-[12.5px] leading-[1.6] text-ink-2">{{ PRICE_MISMATCH_NOTE }}</p>
      <ul v-if="mismatchRows.length" class="mt-1.5 flex flex-col gap-1.5">
        <li v-for="row in mismatchRows" :key="row.key" class="text-[12.5px]">
          <span class="block font-num text-warn-ink">{{ row.model }}</span>
          <span class="block font-num text-ink-2">{{ row.catalogText }}</span>
          <span class="block font-num text-ink-2">{{ row.communityText }}</span>
        </li>
      </ul>
      <p v-else class="mt-1 text-[12.5px] text-ink-3">目前没有不一致的条目</p>
    </div>
  </template>
  <details v-if="notice" class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-2">
    <summary class="cursor-pointer">随应用附带的社区价格副本取自 BerriAI/litellm，按 MIT 许可分发 · 查看许可声明</summary>
    <pre class="mt-2 whitespace-pre-wrap break-words font-num text-[12px] text-ink-2">{{ notice }}</pre>
  </details>
</template>
