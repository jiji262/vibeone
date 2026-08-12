<script setup>
import { computed } from "vue";
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";

const props = defineProps({ health: { type: Object, default: () => ({ sources: [], gaps: [] }) }, busy: { type: Boolean, default: false } });
defineEmits(["scan", "agent-change"]);
const sources = computed(() => props.health?.sources || []);
const gaps = computed(() => props.health?.gaps || []);
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <header class="flex items-start justify-between gap-4 border-b border-edge-soft px-4 py-3">
      <div><p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">05 · DIAGNOSTICS</p><h2 class="mt-1 text-sm font-bold text-ink">诊断</h2><p class="mt-1 text-xs leading-5 text-ink-mute">显示 parser、partial/unparsed、健康度和不可恢复数据缺口。</p></div>
      <Button :disabled="busy" @click="$emit('scan')">增量扫描</Button>
    </header>
    <div class="grid gap-3 px-4 py-3 text-xs">
      <div class="border border-edge px-3 py-2"><Switch :enabled="Boolean(health?.agent?.running)" :busy="busy" label="Usage agent" description="停用后停止后台采集；重新开启会执行本地重装。" @change="$emit('agent-change', $event)" /><p class="mt-1 font-num text-[11px] text-ink-mute">{{ health?.agent?.lastError || '无错误' }}</p></div>
      <div v-for="source in sources" :key="source.sourceID" class="border-l border-edge px-3 py-2"><p class="font-medium text-ink">{{ source.sourceID }} · {{ source.status || '未知' }}</p><p class="mt-1 font-num text-[11px] text-ink-mute">最后成功 {{ source.lastSuccessAt || '—' }} · {{ source.lastError || '无错误' }}</p></div>
      <div v-if="gaps.length" class="border border-warn-edge bg-warn-tint px-3 py-2"><p class="font-semibold text-warn">数据缺口 {{ gaps.length }}</p><p v-for="gap in gaps" :key="gap.id" class="mt-1 font-num text-[11px] text-warn">{{ gap.sourceID }} · {{ gap.reason }} · {{ gap.exact ? '精确范围' : '保守范围' }} · {{ gap.recoverable ? '可恢复' : '不可恢复' }}</p></div>
      <p v-else class="border border-edge px-3 py-2 text-ink-mute">未报告数据缺口。</p>
    </div>
  </section>
</template>
