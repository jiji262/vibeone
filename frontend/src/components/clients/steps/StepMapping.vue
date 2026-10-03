<script setup>
// 台阶 ②:模型对应关系。先用翻译器条讲清「映射是什么」，再逐档给一句人话，
// 最后才是编辑入口——顺序刻意是「先懂、再看、后改」。
import Button from "@/components/ui/Button.vue";
import Select from "@/components/ui/Select.vue";
import AliasTranslatorStrip from "@/components/clients/AliasTranslatorStrip.vue";
import TierMappingTable from "@/components/clients/TierMappingTable.vue";
import { CLIENT_META, REASONING_EFFORT_OPTIONS } from "@/components/clients/clientMeta";
import { CLIENT_CODEX } from "@/state/clientBindings";
import { PROVENANCE_TONE, summaryText, worstRow } from "@/state/tierMapping";
import { computed } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  binding: { type: Object, required: true },
  providers: { type: Array, required: true },
  rows: { type: Array, required: true },
  live: { type: Boolean, default: false },
  saving: { type: Boolean, default: false },
  acked: { type: Boolean, default: false },
});
const emit = defineEmits(["change", "reasoning-change", "ack"]);

const TONE_DOT = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger" };
const TONE_TEXT = { ok: "text-ink-2", warn: "text-warn-ink", danger: "text-danger-ink" };

const meta = computed(() => CLIENT_META[props.clientId] || { name: "" });
const isCodex = computed(() => props.clientId === CLIENT_CODEX);

// 这一段回答「为什么会有好几档」——不解释这件事，逐档编辑就是无源之水。
const introText = computed(() => (isCodex.value
  ? `Codex 只发一种请求，所以只有一条对应关系：它发出的每个请求实际打到哪个渠道的哪个模型。`
  : `${meta.value.name} 的请求里只写档位名（Haiku / Sonnet / Opus / Fable）。下表决定每个档位实际发往你的哪个模型；你在 ${meta.value.name} 里用 /model 切换档位，这里的对应关系照样生效。`));

const tone = computed(() => {
  const worst = worstRow(props.rows);
  return worst ? PROVENANCE_TONE[worst.provenance] : "danger";
});
const summary = computed(() => summaryText(props.rows, props.clientId));
</script>

<template>
  <div class="flex flex-col gap-4">
    <p class="text-[13.5px] leading-[1.7] text-ink-2">{{ introText }}</p>

    <AliasTranslatorStrip :client-id="clientId" :rows="rows" :live="live" />

    <div class="flex items-center gap-2.5">
      <span class="size-[7px] shrink-0 rounded-full" :class="TONE_DOT[tone]"></span>
      <span class="text-[13px]" :class="TONE_TEXT[tone]">{{ summary }}</span>
    </div>

    <TierMappingTable
      :client-id="clientId"
      :binding="binding"
      :providers="providers"
      :rows="rows"
      :saving="saving"
      @change="(payload) => emit('change', payload)"
    />

    <Button v-if="!acked" class="self-start" variant="primary" @click="emit('ack')">
      这些对应关系没问题，下一步
    </Button>

    <label v-if="isCodex" class="flex flex-col gap-1.5 border-t border-hairline pt-4">
      <span class="text-[13px] font-semibold">推理强度</span>
      <span class="text-[12.5px] text-ink-3">写进 Codex 配置，决定它每次思考多久。</span>
      <Select
        class="mt-1 max-w-[220px]"
        :model-value="binding.reasoningEffort"
        :options="REASONING_EFFORT_OPTIONS"
        aria-label="推理强度"
        @update:model-value="(effort) => emit('reasoning-change', effort)"
      />
    </label>
  </div>
</template>
