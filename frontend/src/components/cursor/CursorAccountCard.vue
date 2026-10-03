<script setup>
import Button from "@/components/ui/Button.vue";
import { useCursorAccount } from "@/composables/useCursorAccount";

const account = useCursorAccount();
</script>

<template>
  <section class="flex flex-col rounded-2xl bg-card px-6 py-[22px] shadow-card">
    <h3 class="text-[15px] font-semibold">Cursor 账号（可选）</h3>
    <!-- 中继期间 Cursor 用的是本机占位身份（internal/backend/host.go），这里的登录只给插件市场等功能用；关联风险要写明 -->
    <p class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2">
      中继期间 Cursor 显示的是本机占位账号；插件市场、Skills 与 MCP 需要一个真实的 Cursor 账号，只在这里单独登录。这次登录不会改变 Cursor 窗口里显示的账号，也不影响模型转发。注意：同一台电脑会同时发出占位身份和真实账号的请求，Cursor 可以把两者关联起来。
    </p>

    <div class="mt-4 flex items-center gap-3">
      <span
        class="grid size-[34px] shrink-0 place-items-center rounded-full text-[13px] font-semibold"
        :class="account.signedIn.value ? 'bg-track text-ink' : 'bg-chip text-ink-3'"
      >{{ account.initial.value }}</span>
      <span class="min-w-0 flex-1">
        <span class="block truncate text-[14px] font-semibold">{{ account.name.value }}</span>
        <span class="block truncate text-[13px] text-ink-3">
          {{ account.signedIn.value ? "插件市场与 MCP 可用" : (account.waiting.value ? "在浏览器完成后点右侧刷新" : "未登录不影响模型转发") }}
        </span>
      </span>
      <Button variant="secondary" size="sm" :disabled="account.busy.value" @click="account.toggle">
        {{ account.signedIn.value ? "退出登录" : (account.waiting.value ? "刷新状态" : "登录") }}
      </Button>
    </div>
  </section>
</template>
