<script setup>
import Button from "@/components/ui/Button.vue";
import { appState } from "@/state/appState";
import {
  MANY_ENABLED_MODELS,
  modelsExcept,
  setModelsEnabled,
  tierReferencedModels,
  tierReferenceLabel,
} from "@/state/providerDraft";
import { computed, ref, watch } from "vue";

// 批量启停：只作用于抽屉当前列出的模型（搜索与差异筛选之后的结果）。
// 停用前查启用中的档位覆写：被引用的模型停用后保存会被拒，先列出来让用户决定。
const props = defineProps({
  models: { type: Array, required: true },
  providerId: { type: String, default: "" },
  enabledCount: { type: Number, default: 0 },
});

const emit = defineEmits(["disabled"]);

const pendingRefs = ref([]);
const enabledByBatch = ref(false);
const showManyHint = computed(() => enabledByBatch.value && props.enabledCount > MANY_ENABLED_MODELS);
const scopeText = computed(() => `只作用于下面列出的 ${props.models.length} 个模型`);
const manyHintText = computed(() => `已启用 ${props.enabledCount} 个模型，Grok Build 的模型列表会跟着变长。`);

// 当前列表变了（换搜索词、换筛选、重新拉取），待确认的停用就不再对应用户看到的列表。
watch(() => props.models, () => {
  pendingRefs.value = [];
});

function enableAll() {
  pendingRefs.value = [];
  setModelsEnabled(props.models, true);
  enabledByBatch.value = true;
}

function disableAll() {
  enabledByBatch.value = false;
  const refs = tierReferencedModels(appState.clients, props.providerId, props.models);
  if (refs.length) {
    pendingRefs.value = refs;
    return;
  }
  disableModels(props.models);
}

function disableRest() {
  const kept = pendingRefs.value;
  pendingRefs.value = [];
  disableModels(modelsExcept(props.models, kept));
}

function cancelPending() {
  pendingRefs.value = [];
}

function disableModels(models) {
  setModelsEnabled(models, false);
  emit("disabled");
}
</script>

<template>
  <div v-if="models.length" class="flex flex-col gap-2">
    <div class="flex flex-wrap items-center gap-2">
      <Button variant="secondary" size="sm" @click="enableAll">启用当前列表</Button>
      <Button variant="secondary" size="sm" @click="disableAll">停用当前列表</Button>
      <span class="text-[12.5px] text-ink-3">{{ scopeText }}</span>
    </div>
    <div v-if="pendingRefs.length" class="flex flex-col gap-1.5 rounded-xl border border-warn/30 bg-warn-tint px-3.5 py-3 text-[13px] leading-[1.6] text-warn-ink">
      <span>这些模型正被工具的档位使用，停用后无法保存，需要先到对应工具页换掉档位：</span>
      <span v-for="item in pendingRefs" :key="`${item.clientID}-${item.tier}`" class="font-num text-[12.5px]">
        {{ tierReferenceLabel(item) }}
      </span>
      <div class="mt-1 flex gap-2">
        <Button variant="secondary" size="sm" @click="disableRest">保留这些，停用其余</Button>
        <Button variant="ghost" size="sm" @click="cancelPending">取消</Button>
      </div>
    </div>
    <span v-if="showManyHint" class="text-[12.5px] leading-[1.55] text-ink-3">{{ manyHintText }}</span>
  </div>
</template>
