<script setup>
import Button from "@/components/ui/Button.vue";
import { useCursorAccount } from "@/composables/useCursorAccount";

const account = useCursorAccount();
</script>

<template>
  <section class="flex flex-col rounded-2xl bg-card px-6 py-[22px] shadow-card">
    <h3 class="text-[15px] font-semibold">Cursor 账号</h3>
    <p class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2">
      登录后 Cursor 里的插件市场、Skills 与 MCP 才能经本机中继正常加载。不影响模型转发，也不会改变 Cursor 客户端当前登录的账号。
    </p>

    <div class="mt-4 flex items-center gap-3">
      <span
        class="grid size-[34px] shrink-0 place-items-center rounded-full text-[13px] font-semibold"
        :class="account.signedIn.value ? 'bg-info text-info-on' : 'bg-chip text-ink-3'"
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
