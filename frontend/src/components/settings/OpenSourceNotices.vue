<script setup>
import { Browser } from "@wailsio/runtime";
import { useMessage } from "@/composables/useMessage";
import { toUserError } from "@/state/appState";
import licenseText from "../../../../LICENSE?raw";
import notices from "../../../../THIRD_PARTY_NOTICES.md?raw";
import dependencies from "../../../../THIRD_PARTY_LICENSES.txt?raw";

const project = "https://github.com/jiji262/vibeone";
const upstream = "https://github.com/leookun/cursor-byok";
const message = useMessage();

async function openProjectLink(url) {
  try {
    await Browser.OpenURL(url);
  } catch (error) {
    message.error(toUserError(error));
  }
}
</script>

<template>
  <div class="space-y-3 border-t border-hairline px-6 py-4 text-[13px] leading-relaxed text-ink-2">
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
      <span class="mr-auto font-medium text-ink">VibeOne · MIT License</span>
      <button type="button" class="rounded-sm text-info-ink hover:underline focus-visible:shadow-ring" @click="openProjectLink(project)">
        GitHub ↗
      </button>
      <button type="button" class="rounded-sm text-info-ink hover:underline focus-visible:shadow-ring" @click="openProjectLink(project + '/issues/new')">
        提交问题 ↗
      </button>
    </div>
    <div class="flex flex-wrap items-center gap-x-1">
      <span>感谢上游项目</span>
      <button type="button" class="rounded-sm text-info-ink hover:underline focus-visible:shadow-ring" @click="openProjectLink(upstream)">
        leookun/cursor-byok ↗
      </button>
    </div>
    <details>
      <summary class="cursor-pointer rounded-sm focus-visible:shadow-ring">开源协议与第三方许可</summary>
      <pre class="mt-2 max-h-64 overflow-y-auto whitespace-pre-wrap break-words rounded-lg bg-well p-3 font-num text-[12px]" tabindex="0">{{ licenseText }}{{ notices }}{{ dependencies }}</pre>
    </details>
  </div>
</template>
