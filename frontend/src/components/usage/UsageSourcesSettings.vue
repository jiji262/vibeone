<script setup>
import { computed, ref } from "vue";
import Switch from "@/components/ui/Switch.vue";
import Button from "@/components/ui/Button.vue";

const props = defineProps({ settings: { type: Object, default: () => ({}) }, health: { type: Object, default: () => ({ sources: [] }) }, busy: { type: Boolean, default: false } });
const emit = defineEmits(["source-enabled", "add-root", "remove-root"]);
const roots = ref({ claude: "", codex: "" });

const sourceRows = computed(() => [sourceRow("relay", "Relay", true), sourceRow("claude", "Claude Code"), sourceRow("codex", "Codex")]);
function sourceRow(id, label, readOnly = false) {
  const key = id === "claude" ? "claudeCode" : id;
  const source = props.settings?.sources?.[key] || {};
  return { id, label, readOnly, enabled: readOnly || Boolean(source.enabled), autoRoots: Array.isArray(source.autoRoots) ? source.autoRoots : [], roots: Array.isArray(source.roots) ? source.roots : [], health: sourceHealth(id) };
}
function sourceHealth(id) {
  const sourceID = id === "claude" ? "claude-code" : id;
  return (props.health?.sources || []).find((item) => item.sourceID === sourceID) || null;
}
function stat(value) { return Number.isFinite(value) ? value : "—"; }
function submitRoot(id) {
  const root = roots.value[id]?.trim();
  if (!root) return;
  emit("add-root", id, root);
  roots.value[id] = "";
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <header class="border-b border-edge-soft px-4 py-3"><p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">01 · SOURCES</p><h2 class="mt-1 text-sm font-bold text-ink">来源</h2><p class="mt-1 text-xs leading-5 text-ink-mute">停用 Claude Code 或 Codex 只会停止后续采集，已导入历史会保留。</p></header>
    <div class="divide-y divide-edge-soft">
      <article v-for="source in sourceRows" :key="source.id" class="px-4 py-3">
        <div v-if="source.readOnly" class="flex items-center justify-between gap-4">
          <div><p class="text-sm font-medium text-ink">{{ source.label }}</p><p class="mt-1 text-xs text-ink-mute">Relay 流量始终采集；此状态不提供开关。</p></div>
          <span class="font-num text-xs text-brand">只读 · {{ source.health?.status || '等待状态' }}</span>
        </div>
        <Switch v-else :label="source.label" :enabled="source.enabled" :disabled="busy" description="自动发现默认目录，也可添加本地自定义 root。" @change="emit('source-enabled', source.id, $event)" />
        <p v-if="source.health" class="mt-2 font-num text-[10px] text-ink-faint">上次成功 {{ source.health.lastSuccessAt || '—' }} · 发现 {{ stat(source.health.discovered) }} · 导入 {{ stat(source.health.imported) }} · 去重 {{ stat(source.health.deduplicated) }} · 跳过 {{ stat(source.health.skipped) }}</p>
        <div v-if="!source.readOnly" class="mt-3 border-l border-edge pl-3">
          <p class="text-[11px] font-semibold text-ink-mute">自动发现 roots</p>
          <p v-for="root in source.autoRoots" :key="root" class="mt-1 truncate font-num text-[11px] text-ink-faint">{{ root }}</p>
          <p v-if="!source.autoRoots.length" class="mt-1 text-[11px] text-ink-faint">等待自动发现</p>
          <p class="mt-3 text-[11px] font-semibold text-ink-mute">自定义 roots</p>
          <div v-for="root in source.roots" :key="root" class="mt-1 flex items-center justify-between gap-3 font-num text-[11px] text-ink-mute"><span class="min-w-0 truncate">{{ root }}</span><Button variant="text" :disabled="busy" @click="emit('remove-root', source.id, root)">移除</Button></div>
          <form class="mt-2 flex gap-2" @submit.prevent="submitRoot(source.id)"><input v-model="roots[source.id]" :aria-label="`${source.label} 自定义 root`" class="min-w-0 flex-1 border border-edge bg-surface-sunken px-2 py-1.5 text-xs text-ink outline-none focus:border-brand" placeholder="/本地/历史目录" /><Button :disabled="busy" @click="submitRoot(source.id)">添加</Button></form>
        </div>
      </article>
    </div>
  </section>
</template>
