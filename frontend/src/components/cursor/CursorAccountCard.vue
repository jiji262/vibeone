<script setup>
import Button from "@/components/ui/Button.vue";
import { useCursorAccount } from "@/composables/useCursorAccount";

const account = useCursorAccount();
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="icon-[mdi--account-circle-outline] text-[18px] text-accent-ink" aria-hidden="true"></span>
      <h3 class="text-[15.5px] font-semibold">Grok Build 账号（可选）</h3>
    </div>

    <div class="flex flex-1 flex-col justify-between gap-4 px-6 py-5">
      <!-- 中继期间 Cursor 用的是本机占位身份（internal/backend/host.go），这里的登录只给插件市场等功能用；关联风险要写明 -->
      <p class="text-[13px] leading-[1.65] text-ink-2">
        中继期间 Grok Build 显示的是本机占位账号；插件市场、Skills 与 MCP 需要一个真实的 Grok Build 账号，只在这里单独登录。这次登录不会改变 Grok Build 窗口里显示的账号，也不影响模型转发。注意：同一台电脑会同时发出占位身份和真实账号的请求，Grok Build 可以把两者关联起来。
      </p>

      <div class="flex items-center gap-3 rounded-xl border border-hairline bg-well/45 px-4 py-3">
        <span
          class="grid size-[36px] shrink-0 place-items-center rounded-full border font-num text-[13px] font-semibold"
          :class="account.signedIn.value ? 'border-accent/40 bg-accent-tint text-accent-ink' : 'border-hairline bg-card text-ink-3'"
        >{{ account.initial.value }}</span>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-[13.5px] font-semibold">{{ account.name.value }}</span>
          <span class="block truncate text-[12.5px] text-ink-3">
            {{ account.signedIn.value ? "插件市场与 MCP 可用" : (account.waiting.value ? "在浏览器完成后点右侧刷新" : "未登录不影响模型转发") }}
          </span>
        </span>
        <Button variant="secondary" size="sm" :disabled="account.busy.value" @click="account.toggle">
          {{ account.signedIn.value ? "退出登录" : (account.waiting.value ? "刷新状态" : "登录") }}
        </Button>
      </div>
    </div>
  </section>
</template>
