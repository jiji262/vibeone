<script setup>
// 台阶 ①:选一个渠道当主渠道。点卡即切、即存、热生效。
import Button from "@/components/ui/Button.vue";
import AdoptExistingBar from "@/components/clients/AdoptExistingBar.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { hostOf } from "@/state/tierMapping";
import { computed } from "vue";
import { useRouter } from "vue-router";

const props = defineProps({
  clientId: { type: String, required: true },
  providers: { type: Array, required: true },
  primaryProviderId: { type: String, default: "" },
  saving: { type: Boolean, default: false },
});
const emit = defineEmits(["select"]);

const router = useRouter();

const meta = computed(() => CLIENT_META[props.clientId] || { name: "" });
const protocolLabel = computed(() => (CLIENT_PROVIDER_TYPE[props.clientId] === "anthropic" ? "Anthropic 协议" : "OpenAI 兼容协议"));
const hintText = computed(
  () => `只列出${protocolLabel.value}的渠道 —— 协议对不上的连不通，这里不会列出来`,
);
const emptyText = computed(() => `渠道池里还没有${protocolLabel.value}的渠道。`);

function goCreateProvider() {
  router.push({ path: "/models", query: { edit: "-1" } });
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <AdoptExistingBar :client-id="clientId" @adopted="(id) => emit('select', id)" />

    <p class="text-[13px] leading-[1.6] text-ink-2">{{ hintText }}</p>

    <div v-if="providers.length === 0" class="flex flex-col items-start gap-3 rounded-xl border border-dashed border-hairline-strong bg-canvas p-4">
      <span class="text-[13px] text-ink-2">{{ emptyText }}</span>
      <Button variant="primary" @click="goCreateProvider">去新增渠道</Button>
    </div>

    <div v-else class="grid grid-cols-1 gap-2">
      <button
        v-for="provider in providers"
        :key="provider.id"
        type="button"
        class="flex items-center gap-3 rounded-xl border px-4 py-3 text-left transition-colors disabled:opacity-60"
        :class="provider.id === primaryProviderId
          ? 'border-accent bg-accent-tint shadow-card'
          : 'border-hairline-strong bg-canvas hover:border-ink'"
        :disabled="saving"
        @click="emit('select', provider.id)"
      >
        <span class="grid size-[30px] shrink-0 place-items-center rounded-lg border border-hairline bg-card">
          <span :class="meta.icon" class="text-[14px]"></span>
        </span>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-[13.5px] font-semibold">{{ provider.displayName }}</span>
          <span class="block truncate font-num text-[11.5px] text-ink-3">{{ hostOf(provider.baseURL) }}</span>
        </span>
        <span v-if="provider.id === primaryProviderId" class="icon-[mdi--check-circle] shrink-0 text-[16px] text-accent-ink"></span>
      </button>
    </div>
  </div>
</template>
