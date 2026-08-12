<script setup>
import { computed, ref } from "vue";
import Button from "@/components/ui/Button.vue";

const props = defineProps({ settings: { type: Object, default: () => ({}) }, result: { type: Object, default: null }, busy: { type: Boolean, default: false } });
const emit = defineEmits(["check", "set-alias"]);
const alias = ref("");
const selectedModel = ref("");
const pricing = computed(() => props.settings?.pricing || {});
const officialModels = computed(() => pricing.value.officialModels || []);
function modelID(model) { return model?.value || ""; }
function modelLabel(model) { return [model?.provider, model?.billingSurface, model?.region, model?.tier, model?.model].filter(Boolean).join(" · "); }
function sourceURL(price) { return price?.sourceUrl || ""; }
function rateRows(price) {
  const rates = price?.rates || {};
  return [
    ["输入", rates.input], ["缓存读", rates.cacheRead], ["缓存写（通用）", rates.cacheWrite],
    ["缓存写（5m）", rates.cacheWrite5m], ["缓存写（1h）", rates.cacheWrite1h], ["输出", rates.output],
  ];
}
function addAlias() {
  if (!alias.value.trim() || !selectedModel.value) return;
  emit("set-alias", alias.value.trim(), selectedModel.value);
  alias.value = "";
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <header class="flex items-start justify-between gap-4 border-b border-edge-soft px-4 py-3"><div><p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">03 · PRICING</p><h2 class="mt-1 text-sm font-bold text-ink">模型价格</h2><p class="mt-1 text-xs leading-5 text-ink-mute">仅映射到 pinned catalog 的官方模型；当前/快照视图仍由 Dashboard 筛选决定。</p></div><Button variant="primary" :disabled="busy" @click="$emit('check')">检查价格表更新</Button></header>
    <div class="grid gap-3 px-4 py-3 text-xs">
      <div class="flex justify-between gap-3"><span class="text-ink-mute">Catalog 版本</span><span class="font-num text-ink">{{ settings?.pricing?.catalogVersion || '内置版本' }}</span></div>
      <div class="flex justify-between gap-3"><span class="text-ink-mute">生效时间</span><span class="font-num text-ink">{{ settings?.pricing?.effectiveAt || '—' }}</span></div>
      <p v-if="result?.message" class="border-l border-brand bg-brand-tint px-3 py-2 text-ink-mute">{{ result.message }}</p>
      <div class="border-t border-edge-soft pt-3"><p class="mb-1 text-ink-mute">当前官方价格</p><article v-for="price in settings?.pricing?.currentPrices || []" :key="`${price.provider}:${price.model}`" class="mt-2 border-l border-edge pl-3"><div class="flex flex-wrap items-center gap-x-2"><span class="font-num text-[11px] text-ink">{{ price.provider }} · {{ price.model }} · {{ price.effectiveAt || '—' }}</span><a v-if="sourceURL(price)" class="text-brand underline" :href="sourceURL(price)" target="_blank" rel="noreferrer">官方来源</a></div><dl class="mt-1 grid grid-cols-2 gap-x-3 gap-y-1 font-num text-[10px] text-ink-mute"><div v-for="[label, rate] in rateRows(price)" :key="label" class="flex justify-between gap-2"><dt>{{ label }}</dt><dd>{{ rate ?? '—' }} USD/MTok</dd></div></dl></article></div>
      <div class="border-t border-edge-soft pt-3"><p class="mb-1 text-ink-mute">模型 alias</p><p v-for="(model, name) in settings?.pricing?.modelAliases || {}" :key="name" class="font-num text-[11px] text-ink">{{ name }} → {{ model }}</p><div class="mt-2 grid gap-2 sm:grid-cols-3"><input v-model="alias" aria-label="本地模型 alias" class="border border-edge bg-surface-sunken px-2 py-1.5 text-xs text-ink outline-none focus:border-brand" placeholder="本地 alias" /><select v-model="selectedModel" aria-label="官方模型路由" class="border border-edge bg-surface-sunken px-2 py-1.5 text-xs text-ink outline-none focus:border-brand"><option disabled value="">选择官方模型</option><option v-for="model in officialModels" :key="`${model.provider}:${modelID(model)}`" :value="modelID(model)">{{ modelLabel(model) }}</option></select><Button :disabled="busy" @click="addAlias">保存 alias</Button></div></div>
      <p v-if="settings?.pricing?.unknownModels?.length" class="border border-warn-edge bg-warn-tint px-3 py-2 text-warn">待定价模型：{{ settings.pricing.unknownModels.map((item) => item.model).join('、') }}</p>
    </div>
  </section>
</template>
