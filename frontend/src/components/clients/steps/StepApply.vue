<script setup>
// 台阶 ③:接管并验证。把「成功了吗」拆成三条可分别看懂、分别修的验收项，
// 而不是一个成功/失败的黑箱按钮。
import Button from "@/components/ui/Button.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_CODEX } from "@/state/clientBindings";
import { isWindows } from "@/utils/isWindows";
import { computed } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  enabled: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  applyError: { type: String, default: "" },
  verifying: { type: Boolean, default: false },
  verifySummary: { type: String, default: "" },
  verifyError: { type: String, default: "" },
  codexLoginMaterial: { type: Boolean, default: false },
});
const emit = defineEmits(["apply", "verify", "start-service"]);

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", configFiles: [], extraNote: "" });

// 如实说出会动哪几个文件:这是用户在按下「开始接管」前唯一真正想知道的事。
// 恢复语义照代码说:快照在每次接管开始时拍、恢复成功后丢弃(clients_snapshot_session.go),
// Claude 只还原接管写入的键(claude_restore.go),Codex 的 config.toml 按字段恢复(codex_restore_fields.go,
// 不支持合并的写法整份恢复)、auth.json 整份覆盖;恢复前的 live 另存进 backups
// (Restore → backupFile)。整句一个模板字面量,不拆翻译单元;两个客户端的恢复语义不同,写成两条完整模板字面量。
// 备份目录在 appdata.UsageDataRootPath() 下(internal/appdata/usage_client_paths.go),路径本身不翻译,按平台插值。
const backupDir = computed(() => (isWindows.value
  ? "%USERPROFILE%\\.vibeone\\data\\usage\\clients\\backups\\"
  : "~/.vibeone/data/usage/clients/backups/"));
const promiseText = computed(() => {
  const configFiles = meta.value.configFiles || [];
  const files = configFiles.join("、");
  const name = meta.value.name;
  const dir = backupDir.value;
  return props.clientId === CLIENT_CODEX
    ? `接管会改写 ${files}，把 ${name} 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，config.toml 只把接管改写和暂时移走的几项恢复成本次接管前的值，你在接管期间对它的其它修改会保留；这几项在接管期间被改过的话，保留改过的值；文件写法不支持定向合并时整份恢复。auth.json 整份恢复成本次接管前的版本（恢复前的版本另存在 ${dir}）。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。`
    : `接管会改写 ${files}，把 ${name} 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，只有接管写入的几项（请求地址、密钥与模型别名）恢复成本次接管前的值，你在接管期间对这个文件的其它修改会保留；这几项在接管期间被别的工具改过的话，保留改过的值（恢复前的版本另存在 ${dir}）。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。`;
});
// 配置只在进程启动时读一次：不说这句，用户会在旧会话里试、以为接管没生效。
const reopenText = computed(() => `已打开的 ${meta.value.name} 会话还在用旧配置，重开一个终端会话后生效。`);

// 三条验收项：写配置 / 服务在跑 / 渠道真的能回包。三件事各自会单独坏，所以分开报。
const checks = computed(() => [
  {
    key: "config",
    label: "配置已写入",
    ok: props.enabled && !props.applyError,
    detail: props.applyError || (props.enabled ? (meta.value.configFiles || []).join("、") : "还没接管"),
    tone: props.applyError ? "danger" : (props.enabled ? "ok" : "idle"),
  },
  {
    key: "service",
    label: "中继服务在运行",
    ok: appState.relayRunning,
    detail: appState.relayRunning ? appState.relayListenAddr : "服务没启动，工具会连不上本机",
    tone: appState.relayRunning ? "ok" : "warn",
    action: appState.relayRunning ? "" : "启动服务",
  },
  {
    key: "channel",
    label: "渠道能回包",
    ok: Boolean(props.verifySummary),
    detail: props.verifyError || props.verifySummary || "还没测过",
    tone: props.verifyError ? "danger" : (props.verifySummary ? "ok" : "idle"),
    action: props.enabled ? (props.verifying ? "" : "测一次") : "",
  },
]);

const TONE_CLASS = {
  ok: "text-accent-ink",
  warn: "text-warn-ink",
  danger: "text-danger-ink",
  idle: "text-ink-3",
};
const TONE_ICON = {
  ok: "icon-[mdi--check-circle]",
  warn: "icon-[mdi--alert-outline]",
  danger: "icon-[mdi--close-circle-outline]",
  idle: "icon-[mdi--circle-outline]",
};

function handleAction(key) {
  if (key === "service") emit("start-service");
  if (key === "channel") emit("verify");
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <p class="text-[13.5px] leading-[1.7] text-ink-2">{{ promiseText }}</p>
    <p v-if="meta.extraNote" class="text-[12.5px] leading-[1.6] text-ink-2">{{ meta.extraNote }}</p>

    <p v-if="enabled" class="text-[12.5px] leading-[1.6] text-ink-2">{{ reopenText }}</p>

    <div v-if="clientId === CLIENT_CODEX && codexLoginMaterial" class="rounded-lg border border-warn bg-warn-tint px-3 py-2 text-[12.5px] leading-[1.6] text-warn-ink">
      检测到 Codex 的 ChatGPT 登录：它会随 auth.json 一起备份；停止服务、停用接管或退出时，恢复成本次接管前的版本。
    </div>

    <Button v-if="!enabled" variant="primary" :disabled="busy" @click="emit('apply')">
      {{ busy ? "接管中..." : "开始接管" }}
    </Button>

    <div class="flex flex-col gap-1.5 rounded-xl border border-hairline bg-canvas px-4 py-3">
      <div v-for="check in checks" :key="check.key" class="flex flex-wrap items-center gap-2.5">
        <span :class="[TONE_ICON[check.tone], TONE_CLASS[check.tone]]" class="shrink-0 text-[15px]"></span>
        <span class="text-[13px] font-medium">{{ check.label }}</span>
        <span class="min-w-0 flex-1 truncate font-num text-[12px]" :class="TONE_CLASS[check.tone]" :title="check.detail">
          {{ check.detail }}
        </span>
        <button
          v-if="check.action"
          type="button"
          class="shrink-0 rounded border border-hairline px-2 py-[3px] text-[12px] font-medium text-ink-2 transition-colors hover:border-ink hover:text-ink"
          @click="handleAction(check.key)"
        >{{ check.action }}</button>
        <span v-else-if="check.key === 'channel' && verifying" class="shrink-0 text-[12px] text-ink-3">测试中...</span>
      </div>
    </div>

    <p class="text-[12px] leading-[1.5] text-ink-2">
      「渠道能回包」是直接向渠道发一条真实请求测出来的，不经过本机中继。
    </p>
  </div>
</template>
