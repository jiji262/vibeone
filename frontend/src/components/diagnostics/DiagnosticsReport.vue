<script setup>
// 诊断抽屉下半部分:先在抽屉里预览全文,看过之后才能复制或另存。内容由 Go 侧生成并逐行脱敏
// (internal/client/diagnostics_report.go);另存只写最近一次预览的那一份,改了选项就要重新预览。
// 不自动发送,也不新增任何出站请求。结果提示内联显示:全局提示条压在抽屉下面。
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import { buildDiagnosticReport, saveDiagnosticReport } from "@/services/diagnosticsApi";
import { toUserError } from "@/state/appState";
import copyTextToClipboard from "copy-text-to-clipboard";
import { ref } from "vue";

const SECTION_TITLE = "font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-2";

const hideHosts = ref(true);
const report = ref(null);
const busy = ref(false);
// notice:上一次动作的结果 { danger, text }。
const notice = ref(null);

function setHideHosts(value) {
  hideHosts.value = value;
  report.value = null;
  notice.value = null;
}

async function generate() {
  busy.value = true;
  notice.value = null;
  try {
    report.value = await buildDiagnosticReport({ showHosts: !hideHosts.value });
  } catch (error) {
    report.value = null;
    notice.value = { danger: true, text: toUserError(error) };
  } finally {
    busy.value = false;
  }
}

function copyReport() {
  if (!report.value) return;
  const copied = copyTextToClipboard(report.value.text);
  notice.value = copied
    ? { danger: false, text: "已复制。发出去之前，请再检查一遍里面的路径和模型名。" }
    : { danger: true, text: "复制失败，请改用另存为。" };
}

async function saveReport() {
  if (!report.value) return;
  busy.value = true;
  notice.value = null;
  try {
    const path = await saveDiagnosticReport(report.value.id);
    if (path) notice.value = { danger: false, text: `已保存到 ${path}` };
  } catch (error) {
    notice.value = { danger: true, text: toUserError(error) };
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section>
    <h3 :class="SECTION_TITLE">诊断信息</h3>
    <p class="mt-2 text-[13px] leading-[1.65] text-ink-2 [text-wrap:pretty]">包含版本、运行状态、配置形态（不含 Key）、最近失败摘要和 app.log 最后 300 行，只在本机生成，VibeOne 不会自动发送。</p>
    <p class="mt-1.5 text-[13px] leading-[1.65] text-ink-2 [text-wrap:pretty]">已尽量遮住 Key 和令牌，但不能保证一个不漏；内容可能含项目路径和模型名，请看完预览、检查后再发给别人。</p>
    <div class="mt-3 flex items-center gap-3">
      <Switch bare compact label="隐藏上游地址" :enabled="hideHosts" :disabled="busy" @change="setHideHosts" />
      <span class="min-w-0 text-[13px]">
        <span class="block">隐藏上游地址</span>
        <span class="block text-[12px] text-ink-2">已配置渠道和最近失败请求的 host 在全文（含日志）都换成 [host]；127.0.0.1、localhost 等本机地址和其他地址不受影响</span>
      </span>
    </div>
    <div class="mt-4 flex flex-wrap gap-2">
      <Button variant="primary" size="sm" :disabled="busy" @click="generate">{{ report ? "重新生成预览" : "生成预览" }}</Button>
      <Button variant="secondary" size="sm" :disabled="busy || !report" @click="copyReport">复制全文</Button>
      <Button variant="secondary" size="sm" :disabled="busy || !report" @click="saveReport">另存为…</Button>
    </div>
    <div
      v-if="notice"
      class="mt-3 rounded-xl border px-4 py-3 text-[13px] leading-[1.6] [text-wrap:pretty]"
      :class="notice.danger ? 'border-danger-edge bg-danger-surface text-danger-ink' : 'border-hairline bg-well text-ink-1'"
      :role="notice.danger ? 'alert' : 'status'"
    >{{ notice.text }}</div>
    <pre
      v-if="report"
      class="mt-3 max-h-[360px] overflow-auto whitespace-pre-wrap break-all rounded-xl border border-hairline bg-well px-4 py-3 font-num text-[11.5px] leading-[1.55] text-ink-1"
      aria-label="诊断信息预览"
    >{{ report.text }}</pre>
  </section>
</template>
