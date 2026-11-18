<script setup>
// 次要设置:接管顺带能做的联动开关。中继地址与推理强度分别挪到了中继页与台阶 ②，
// 这里只留「除了改模型之外还能顺手打开什么」。
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_CLAUDE_CODE } from "@/state/clientBindings";

defineProps({
  clientId: { type: String, required: true },
  integrations: { type: Object, required: true },
  saving: { type: Boolean, default: false },
});
const emit = defineEmits(["integration-change"]);
</script>

<template>
  <section v-if="clientId === CLIENT_CLAUDE_CODE" class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="border-b border-hairline bg-well/40 px-6 py-3.5">
      <h3 class="text-[13.5px] font-semibold text-ink">顺带打开</h3>
    </div>
    <div class="divide-y divide-hairline px-6">
      <Switch compact :enabled="integrations.desktopApp" :busy="saving" label="Claude 桌面 App" description="接管启用且服务运行时，把桌面 App 也切到本机中继；需重启桌面 App 生效。" @change="(next) => emit('integration-change', 'desktopApp', next)" />
      <Switch compact :enabled="integrations.vscodeExtension" :busy="saving" label="VS Code 扩展" description="接管启用且服务运行时写入扩展标记；关闭只移除本应用写入的标记。" @change="(next) => emit('integration-change', 'vscodeExtension', next)" />
      <Switch compact :enabled="integrations.skipOnboarding" :busy="saving" label="跳过首次引导" description="写入引导完成标记，跳过 Claude Code 的首次引导；关闭不回收标记。" @change="(next) => emit('integration-change', 'skipOnboarding', next)" />
    </div>
  </section>
</template>
