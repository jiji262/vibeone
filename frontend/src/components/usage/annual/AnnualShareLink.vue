<script setup>
import { computed } from "vue";
import { Browser } from "@wailsio/runtime";
import copyTextToClipboard from "copy-text-to-clipboard";
import Button from "@/components/ui/Button.vue";
import { useAnnualShare } from "@/composables/useAnnualShare";
import { useMessage } from "@/composables/useMessage";
import { useLocale } from "@/i18n/runtime";
import {
  expiryTime, INSTALL_PAGE, installCommand, PROBLEM_MISSING, problemText, REACH_FAILED, REACH_OK, SHARE_OPEN, SHARE_STARTING, TERMS_PAGE,
} from "@/state/annualShare.js";
import { toUserError } from "@/state/appState";
import { isWindows } from "@/utils/isWindows";

// 完整报告下面的「临时链接」:点了才把长图放到网上,停止、退出应用或满一天就没了。
const props = defineProps({
  look: { type: String, required: true }, // 代表页面上这份报告现在的样子,变了就提示链接里还是旧的
  title: { type: String, required: true }, // 网页标题
  makeImage: { type: Function, required: true }, // 画出长图,返回 PNG 的 base64
  disabled: { type: Boolean, default: false },
});

const message = useMessage();
const { locale } = useLocale();
const { status, busy, outdated, publish, stop } = useAnnualShare(() => props.look);

const starting = computed(() => status.value.state === SHARE_STARTING);
const open = computed(() => status.value.state === SHARE_OPEN);
const blocked = computed(() => busy.value || props.disabled);
const problem = computed(() => problemText(status.value.problem));
const command = computed(() => (status.value.problem === PROBLEM_MISSING
  ? installCommand({ windows: isWindows.value, platform: navigator.platform })
  : ""));
const until = computed(() => `最晚到 ${expiryTime(status.value.expiresAt, locale.value)}`);
const reach = computed(() => ({
  // 只说得准这台电脑:它可能走了代理,对方的网络不一定一样
  [REACH_OK]: { dot: "bg-accent", text: "从这台电脑能打开" },
  [REACH_FAILED]: { dot: "bg-warn", text: "从这台电脑打不开，对方也可能打不开" },
}[status.value.reach] ?? { dot: "bg-warn", text: "还没确认能打开，过一两分钟再发" }));

const share = () => publish({ title: props.title, makeImage: props.makeImage });

function copy(text, done) {
  if (copyTextToClipboard(text)) message.success(done);
}

async function visit(address) {
  try {
    await Browser.OpenURL(address);
  } catch (error) {
    message.error(toUserError(error));
  }
}
</script>

<template>
  <div class="mb-9 rounded-xl border border-hairline bg-card px-5 py-4 shadow-soft">
    <div class="flex flex-wrap items-center justify-between gap-x-8 gap-y-3">
      <div class="min-w-0 flex-1 basis-[280px] text-[13.5px] leading-[1.6] text-ink-2">
        <h3 class="text-[15px] font-semibold text-ink">临时链接</h3>
        <p class="mt-0.5 [text-wrap:pretty]">把长图放到网上，拿到链接的人都能看。VibeOne 要开着，电脑不能睡眠，最多 24 小时。</p>
        <button type="button" class="cursor-pointer rounded text-left text-info-ink outline-none hover:underline focus-visible:shadow-ring" @click="visit(TERMS_PAGE)">由 Cloudflare 转发，适用它的服务条款 ↗</button>
      </div>
      <Button v-if="!status.state" size="lg" :disabled="blocked" @click="share">{{ busy ? "正在画图…" : "生成链接" }}</Button>
      <Button v-else size="lg" :disabled="busy" @click="stop">{{ starting ? "取消" : "停止分享" }}</Button>
    </div>

    <div role="status" class="text-[13.5px] leading-[1.6] empty:hidden">
      <p v-if="starting" class="center-row mt-3 gap-2 text-ink-2">
        <span class="icon-[mingcute--loading-fill] animate-spin text-[16px] motion-reduce:animate-none" aria-hidden="true"></span>
        <span>正在生成链接，一般不到一分钟</span>
      </p>
      <p v-else-if="problem" class="mt-3 text-ink">{{ problem }}</p>
      <div v-else-if="open" class="mt-3 border-t border-hairline pt-3.5">
        <div class="flex flex-wrap items-center gap-3">
          <span class="min-w-0 flex-1 basis-[260px] select-text break-all font-num text-[13px] text-ink">{{ status.url }}</span>
          <Button variant="primary" @click="copy(status.url, '链接已复制')">复制链接</Button>
          <Button @click="visit(status.url)">打开看看 ↗</Button>
        </div>
        <p class="mt-2.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-ink-2">
          <span class="center-row gap-2"><span class="size-[7px] shrink-0 rounded-full" :class="reach.dot"></span>{{ reach.text }}</span>
          <span>{{ until }}</span>
        </p>
      </div>
    </div>

    <div v-if="!status.state && status.problem === PROBLEM_MISSING" class="mt-3 flex flex-wrap items-center gap-3">
      <template v-if="command">
        <code class="rounded-md border border-hairline bg-well px-3 py-1.5 font-num text-[13px] text-ink">{{ command }}</code>
        <Button size="sm" @click="copy(command, '命令已复制')">复制命令</Button>
      </template>
      <Button size="sm" @click="visit(INSTALL_PAGE)">下载页 ↗</Button>
    </div>
    <div v-if="open && outdated" class="mt-3 flex flex-wrap items-center gap-3 rounded-lg bg-warn-tint px-4 py-2.5 text-[13.5px] text-warn-ink">
      <span class="min-w-0 flex-1">这一页的报告变了，链接里还是之前的。</span>
      <Button size="sm" :disabled="blocked" @click="share">{{ busy ? "正在画图…" : "更新链接里的内容" }}</Button>
    </div>
  </div>
</template>
