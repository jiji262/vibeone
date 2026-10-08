<script setup>
// 台阶 ①:选一个渠道当主渠道。点卡即切、即存、热生效。
import Button from "@/components/ui/Button.vue";
import AdoptExistingBar from "@/components/clients/AdoptExistingBar.vue";
import { CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { providerCreateRoute } from "@/state/providerRoute";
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

const isAnthropic = computed(() => CLIENT_PROVIDER_TYPE[props.clientId] === "anthropic");
const protocolLabel = computed(() => (isAnthropic.value ? "Anthropic 协议" : "OpenAI 兼容"));
const hintText = computed(
  () => `只列出 ${protocolLabel.value}的渠道 —— 协议对不上的连不通，这里不会列出来。`,
);
const emptyText = computed(() => `还没有 ${protocolLabel.value}的渠道。可以用 AiHubMix、New API 等中转站，或自建网关。`);
const createText = computed(() => `新增一个 ${protocolLabel.value}渠道`);

// Anthropic 协议的工具带上 type,模型页直接打开 Anthropic 类型的抽屉;抽屉不认返回路径,保存后留在模型页。
function goCreateProvider() {
  router.push(providerCreateRoute(props.clientId));
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <AdoptExistingBar :client-id="clientId" @adopted="(id) => emit('select', id)" />

    <p class="text-[13px] leading-[1.6] text-ink-2">{{ hintText }}</p>

    <div v-if="providers.length === 0" class="flex flex-col items-start gap-3 rounded-xl border border-dashed border-hairline-strong bg-canvas p-4">
      <span class="text-[13px] text-ink-2">{{ emptyText }}</span>
      <span v-if="isAnthropic" class="text-[13px] text-ink-2">国内 DeepSeek、智谱、Kimi 等也提供 Anthropic 协议地址，新增时可以直接选预设。</span>
      <Button variant="primary" @click="goCreateProvider">{{ createText }}</Button>
    </div>

    <div v-else class="grid grid-cols-1 gap-2">
      <button
        v-for="provider in providers"
        :key="provider.id"
        type="button"
        class="flex items-center gap-3 rounded-xl border px-4 py-3 text-left transition-colors disabled:opacity-60"
        :class="provider.id === primaryProviderId
          ? 'border-accent bg-accent-tint'
          : 'border-hairline-strong bg-canvas hover:border-ink'"
        :disabled="saving"
        @click="emit('select', provider.id)"
      >
        <span class="grid size-[30px] shrink-0 place-items-center rounded-lg border border-hairline bg-card">
          <span class="icon-[mdi--server-outline] text-[14px] text-ink-2"></span>
        </span>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-[13.5px] font-semibold">{{ provider.displayName }}</span>
          <span class="block truncate font-num text-[11.5px] text-ink-3">{{ hostOf(provider.baseURL) }}</span>
        </span>
        <span v-if="provider.id === primaryProviderId" class="icon-[mdi--check-circle] shrink-0 text-[16px] text-accent-ink"></span>
      </button>
      <p class="text-[12.5px] leading-[1.6] text-ink-2">以后也可以在托盘菜单里直接换渠道，下一条请求就生效。</p>
    </div>
  </div>
</template>
