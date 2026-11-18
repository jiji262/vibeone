<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import BrandMark from "@/components/BrandMark.vue";
import FootprintActivationLink from "@/components/footprint/FootprintActivationLink.vue";
import FontLicenses from "@/components/settings/FontLicenses.vue";
import LocaleSelect from "@/components/LocaleSelect.vue";
import relayToolsArt from "@/assets/illustrations/relay-tools.png";
import { showModal } from "@/composables/useModal";
import { activateLicense, appState, refreshLicense, releaseLicenseDevice, startService, updateViewState } from "@/state/appState";
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";
import { currentTheme, setTheme } from "@/state/theme";
import { isWindows } from "@/utils/isWindows";
import { computed, nextTick, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

const code = ref("");
// 进行中的动作（verify / activate）：两处按钮同屏时各自只显示自己的进度文案。
const pending = ref("");
const busy = computed(() => pending.value !== "");
// 激活 / 解绑的错误贴在输入框下；联网校验的错误贴在校验按钮下，两处互不串位。
const errorText = ref("");
const verifyError = ref("");
const devices = ref([]);
const releasingDeviceID = ref("");
const activateButton = ref(null);
// 回访态（到期 / 需联网）一屏只放一个主动作，激活码输入框折叠成文字链。
const formOpen = ref(false);

// 首屏按授权状态分四态。到期排最前：重新校验或重输同一张码都没用，只能续期；
// 短 token 过期时后端返回 unactivated 但本机凭据仍在（有脱敏串），联网校验一次就能恢复。
const mode = computed(() => {
  if (appState.licenseExpired) return "expired";
  if (appState.licenseState === "blocked") return "blocked";
  return appState.licenseMaskedKey ? "online" : "first";
});
const collapsible = computed(() => mode.value === "expired" || mode.value === "online");
const formVisible = computed(() => !collapsible.value || formOpen.value);

// VBON + 16 位正文；与后端 NormalizeKey 一致，只去首尾空白和短横线，不计入长度。
const KEY_LENGTH = 20;
const canSubmit = computed(() => code.value.trim().replace(/-/g, "").length >= KEY_LENGTH && !busy.value);

// 整句是单个翻译单元：「Claude Code」之间用不换行空格，不拆 span、不用 <br />。
const heroTitle = "用你自己的 Key，接入 Cursor、Claude\u00a0Code 和 Codex";

// 回访态 H1 即状态句（报告 §8.2），正文进状态框。warn 还没有 -edge / -surface token，先用 warn 描边 + warn-tint 底顶替。
const STATUS = {
  expired: { title: "授权已到期", tone: "rounded-xl border-danger-edge bg-danger-surface", body: "续期后点「我已续期，立即校验」即可恢复，不用重新输入激活码；你的渠道和接管设置都还在。" },
  blocked: { title: "这台电脑上的授权信息无法校验", tone: "rounded-xl border-danger-edge bg-danger-surface", body: "重新输入原激活码即可恢复，你的渠道和接管设置都还在。重新激活可能会占用一个设备名额，旧的记录可以在下方列表里解绑。" },
  online: { title: "联网校验一次即可继续", tone: "rounded-xl border-warn/35 bg-warn-tint", body: "" },
};
// 首次态带后端错误 = 凭据刚被清空（设备停用 / 本机凭据读不出）；本页激活失败后同一句已在 errorText 里。
const revokedNotice = computed(() => mode.value === "first" && appState.licenseError && !errorText.value && !devices.value.length);
const statusBody = computed(() =>
  mode.value === "online" ? `当前激活码 ${appState.licenseMaskedKey} 仍在本机。` : STATUS[mode.value]?.body);

// 主按钮保留 44px / 15px 控制台尺寸；禁用态与 Button.vue 同一套实底（onboardingCopy.test.mjs 钉住 BIG_BUTTON + focus-visible:shadow-ring）。
const BIG_BUTTON = "center-row h-11 w-fit cursor-pointer rounded-md border px-6 text-[15px] font-semibold shadow-soft outline-none transition active:scale-[0.985] focus-visible:shadow-ring disabled:pointer-events-none disabled:border-hairline disabled:bg-track disabled:text-ink-2 disabled:shadow-none";
const PRIMARY = "border-accent bg-accent text-accent-on hover:brightness-[1.06]";
const SECONDARY = "border-hairline-strong bg-card text-ink hover:border-ink-3 hover:bg-well-2";
const ERROR_BOX = "rounded-xl border border-danger-edge bg-danger-surface px-4 py-3 text-[13px] leading-[1.6] text-danger-ink";

// 激活后可以做的三件事：Cursor 排第一（独家能力），只写今天代码成立的事。
const capabilities = computed(() => [
  {
    num: "01",
    icon: "icon-[mdi--cursor-default-outline]",
    title: "接入 Cursor",
    body: isWindows.value
      ? "在 Cursor 页安装一张系统信任的本机根证书（需要管理员授权），再关掉 Cursor 的全部窗口重新打开，模型下拉里就是你自己的模型。"
      : "在 Cursor 页安装一张系统信任的本机根证书（需要管理员授权），再按 ⌘Q 完全退出并重开 Cursor，模型下拉里就是你自己的模型。",
  },
  { num: "02", icon: "icon-[mdi--console-line]", title: "接入 Claude Code 与 Codex", body: "选一个协议匹配的渠道，VibeOne 改写它们的配置，指向本机中继。之后在托盘菜单里就能换渠道。" },
  { num: "03", icon: "icon-[mdi--chart-box-outline]", title: "看清本机用量", body: "扫描 Claude Code、Codex 在这台电脑上的历史记录，按模型和项目估算 token 与费用。Cursor 的用量在 Cursor 页单独统计。" },
]);

// 回访右栏只读配置（未激活时 bootstrapAppState 也会加载），不显示实时漂移。
const configSummary = computed(() => {
  const models = appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0);
  return `${appState.providers.length} 个渠道 · ${models} 个启用模型`;
});
// 服务没在运行时开关仍为开，下次启动按开关重新接管；强制退出时配置不会被恢复，所以只说「未运行」。
const takeoverRows = computed(() => [["Claude Code", CLIENT_CLAUDE_CODE], ["Codex", CLIENT_CODEX]].map(([name, id]) => {
  const enabled = Boolean(appState.clients?.[id]?.enabled);
  const value = enabled ? "开" : "关";
  return { id, text: `${name} 接管开关：${value}`, paused: enabled && !appState.serviceRunning };
}));

const THEME_OPTIONS = [
  { value: "day", icon: "icon-[mdi--weather-sunny]", label: "日光主题", shortLabel: "日光" },
  { value: "night", icon: "icon-[mdi--weather-night]", label: "夜幕主题", shortLabel: "夜幕" },
];

function formatLastSeen(timestamp) {
  const value = Number(timestamp) || 0;
  if (value <= 0) return "未知";
  const days = Math.floor((Date.now() - value) / 86400000);
  if (days <= 0) return "今天";
  if (days === 1) return "昨天";
  return `${days} 天前`;
}

function deviceLabel(device) {
  const hostname = String(device?.hostname || "").trim();
  if (hostname) return hostname;
  const id = String(device?.deviceId || "");
  return id ? `设备 ${id.slice(0, 8)}` : "未知设备";
}

async function handleActivate() {
  if (!canSubmit.value) return;
  pending.value = "activate";
  errorText.value = "";
  try {
    const result = await activateLicense(code.value);
    if (result.ok) {
      devices.value = [];
      // 开机自启在未激活时已被闸门拦掉且不会重试，
      // 这里补一次启动，避免用户激活完还要自己去点「启动服务」。
      await startService().catch(() => {});
      router.replace("/relay");
      return;
    }
    devices.value = result.deviceLimitReached ? result.devices : [];
    // 设备超限时列表标题已经说明原因，不再叠一个错误框，也不把输入框标红（激活码本身没错）。
    errorText.value = devices.value.length ? "" : result.error;
    if (devices.value.length) {
      await nextTick();
      activateButton.value?.scrollIntoView({ block: "nearest" });
    }
  } finally {
    pending.value = "";
  }
}

async function handleRelease(device) {
  releasingDeviceID.value = device.deviceId;
  errorText.value = "";
  try {
    const result = await releaseLicenseDevice(code.value, device.deviceId);
    if (!result.ok) {
      errorText.value = result.error;
      return;
    }
    devices.value = devices.value.filter((item) => item.deviceId !== device.deviceId);
    // 名额已释放，直接 replay 一次激活，省去用户再点一次。
    await handleActivate();
  } finally {
    releasingDeviceID.value = "";
  }
}

// 续期页尚未上线（internal/license/keys.go 的 defaultRenewalURL），只说明去哪续期，不放外链。
function handleHowToRenew() {
  const content = "续期请联系你购买激活码的渠道。续期完成后回到这里，点「我已续期，立即校验」。";
  showModal({ title: "如何续期", content, kicker: "", showCancel: false });
}

async function handleRetryOnline() {
  pending.value = "verify";
  verifyError.value = "";
  try {
    const result = await refreshLicense();
    if (result.ok && appState.licenseState === "active") {
      await startService().catch(() => {});
      router.replace("/relay");
      return;
    }
    verifyError.value = result.error || appState.licenseError || "校验未通过，请稍后重试";
  } finally {
    pending.value = "";
  }
}
</script>

<template>
  <div class="grid h-screen w-screen grid-cols-1 overflow-y-auto bg-canvas text-ink lg:grid-cols-[1.06fr_0.94fr] lg:overflow-hidden" style="--wails-draggable: drag">
    <!-- 左：品牌栏 + 大标题 + 激活主卡。窄于 1024 时两栏上下排列，整页滚动 -->
    <div class="flex flex-col px-8 pb-10 pt-11 lg:min-h-0 lg:overflow-y-auto lg:px-[64px] lg:pb-12 lg:pt-[64px] [&>*]:shrink-0" style="--wails-draggable: no-drag">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <BrandMark :size="36" />
          <span class="text-[17px] font-semibold tracking-[-0.015em] text-ink">VibeOne</span>
          <span class="rounded-badge border border-hairline bg-well px-2.5 py-0.5 font-num text-[10.5px] font-semibold tracking-[0.12em] text-ink-3">LOCAL AI GATEWAY</span>
        </div>

        <div class="inline-flex items-center gap-1 rounded-lg border border-hairline bg-well p-1">
          <button
            v-for="option in THEME_OPTIONS"
            :key="option.value"
            type="button"
            :aria-label="option.label"
            class="center-row h-7 cursor-pointer gap-1.5 rounded px-2.5 text-[12.5px] outline-none transition focus-visible:shadow-ring"
            :class="currentTheme === option.value ? 'bg-card font-semibold text-ink shadow-soft' : 'font-medium text-ink-2 hover:text-ink'"
            @click="setTheme(option.value)"
          >
            <span :class="[option.icon, currentTheme === option.value ? 'text-accent-ink' : 'text-ink-3']" class="text-[14px]"></span>
            <span>{{ option.shortLabel }}</span>
          </button>
        </div>
      </div>

      <h1
        class="mt-10 max-w-[580px] text-[29px] font-semibold leading-[1.2] tracking-[-0.025em] text-ink lg:mt-11 lg:text-[36px]"
        :class="mode === 'first' ? 'text-balance break-keep [overflow-wrap:anywhere]' : ''"
      >{{ mode === "first" ? heroTitle : STATUS[mode].title }}</h1>
      <p v-if="mode === 'first'" class="mt-4 max-w-[540px] text-[15.5px] leading-[1.72] text-ink-2">
        渠道（Provider）和模型在一处管理，按协议分给各个工具。Key 只存在这台电脑上，模型请求从这里直接发往你选的渠道。
      </p>
      <div v-else class="mt-6 max-w-[480px] border px-5 py-4 text-[13.5px] leading-[1.65]" :class="STATUS[mode].tone" :role="mode === 'blocked' ? 'alert' : 'status'">
        <p class="text-ink-1 [text-wrap:pretty]">{{ statusBody }}</p>
        <p v-if="mode === 'blocked' && appState.licenseError" class="mt-2 text-[12.5px] leading-[1.6] text-ink-2 [text-wrap:pretty]">{{ appState.licenseError }}</p>
      </div>

      <!-- 到期 / 需联网：主动作是联网校验；到期多一个「如何续期」说明 -->
      <div v-if="collapsible" class="mt-6 flex flex-wrap gap-3">
        <button type="button" :class="[BIG_BUTTON, PRIMARY]" :disabled="busy" @click="handleRetryOnline">
          {{ pending === "verify" ? "校验中..." : mode === "expired" ? "我已续期，立即校验" : "立即校验" }}
        </button>
        <button v-if="mode === 'expired'" type="button" :class="[BIG_BUTTON, SECONDARY]" @click="handleHowToRenew">如何续期</button>
      </div>
      <div v-if="collapsible && verifyError" class="mt-4 max-w-[480px]" :class="ERROR_BOX">{{ verifyError }}</div>
      <button
        v-if="collapsible"
        type="button"
        class="center-row mt-4 w-fit cursor-pointer gap-1.5 rounded px-1 py-0.5 text-[13.5px] font-medium text-ink-2 underline decoration-hairline-strong underline-offset-[3px] outline-none hover:text-ink focus-visible:shadow-ring"
        :aria-expanded="formOpen"
        @click="formOpen = !formOpen"
      >
        {{ mode === "expired" ? "使用新的激活码" : "改用其他激活码" }}
        <span class="icon-[mdi--chevron-down] text-[16px] transition-transform" :class="formOpen ? 'rotate-180' : ''"></span>
      </button>

      <div v-if="formVisible" class="atr-surface-hero mt-7 flex w-full max-w-[480px] flex-col rounded-2xl border border-hairline p-6 shadow-hero">
        <!-- 设备在服务端被停用时本机凭据已清空（license/manager.go applyHeartbeatFailure），落回首次态；
             把后端原因贴在输入框上方。本次页面里激活失败时原因已在下方错误框里，不重复 -->
        <div v-if="revokedNotice" class="mb-5 rounded-xl border border-danger-edge bg-danger-surface px-4 py-3.5 text-[13.5px] leading-[1.65]" role="alert">
          <p class="font-semibold text-danger-ink">授权没有通过校验</p>
          <p class="mt-1 text-ink-1 [text-wrap:pretty]">{{ appState.licenseError }}</p>
        </div>
        <label class="flex flex-col gap-2.5">
          <span class="flex items-center justify-between">
            <span class="center-row gap-2 text-[14px] font-semibold text-ink">
              <span class="icon-[mdi--key-variant] text-[16px] text-accent-ink" aria-hidden="true"></span>
              激活码
            </span>
            <span class="rounded-badge border border-hairline bg-well px-2 py-0.5 font-num text-[10.5px] font-semibold tracking-[0.1em] text-ink-3">LICENSE KEY</span>
          </span>
          <Input
            v-model="code" size="lg" mono :invalid="Boolean(errorText) && !devices.length" placeholder="VBON-XXXX-XXXX-XXXX-XXXX"
            border-class="border-hairline-strong" spellcheck="false" autocomplete="off" @keydown.enter.prevent="handleActivate"
          />
        </label>
        <p class="mt-2.5 text-[12.5px] leading-[1.6] text-ink-2 [text-wrap:pretty]">激活码在购买凭据里，形如 VBON-XXXX-XXXX-XXXX-XXXX；可以直接粘贴，大小写和短横线都不影响。</p>

        <div v-if="errorText" class="mt-3.5" :class="ERROR_BOX">{{ errorText }}</div>

        <!-- 设备数超限：让用户直接解绑 -->
        <div v-if="devices.length" class="mt-4 overflow-hidden rounded-xl border border-hairline bg-well/45">
          <div class="border-b border-hairline bg-well px-4 py-3">
            <div class="text-[13.5px] font-semibold text-ink">已绑定设备</div>
            <div class="mt-0.5 text-[12.5px] text-ink-2">解绑其中一台即可在本机继续激活。</div>
          </div>
          <div v-for="device in devices" :key="device.deviceId" class="flex items-center justify-between gap-3 border-b border-hairline bg-card px-4 py-3 last:border-b-0">
            <div class="min-w-0">
              <div class="truncate text-[13.5px] font-medium text-ink">{{ deviceLabel(device) }}</div>
              <div class="mt-0.5 truncate font-num text-[12px] text-ink-2">
                {{ device.os || "未知系统" }} · 最后在线 {{ formatLastSeen(device.lastSeen) }}
              </div>
            </div>
            <Button variant="secondary" size="sm" :disabled="releasingDeviceID === device.deviceId" @click="handleRelease(device)">
              {{ releasingDeviceID === device.deviceId ? "解绑中..." : "解绑" }}
            </Button>
          </div>
        </div>

        <!-- 回访态里主动作是校验，这里降为次按钮 -->
        <div class="mt-5 flex flex-wrap items-center gap-3">
          <button ref="activateButton" type="button" :class="[BIG_BUTTON, collapsible ? SECONDARY : PRIMARY]" :disabled="!canSubmit" @click="handleActivate">
            {{ pending === "activate" ? "激活中..." : mode === "blocked" ? "重新激活" : "激活并启动服务" }}
          </button>
          <span v-if="!canSubmit && !busy" class="text-[12.5px] text-ink-3">输入完整的激活码后可以点击。</span>
        </div>
      </div>

      <div class="mt-auto flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-hairline pt-6 mt-10 text-[13px] text-ink-2">
        <span class="font-num text-[12.5px]">{{ updateViewState.footerVersionLabel }}</span>
        <LocaleSelect :border="false" wrapper-class="w-auto" button-class="h-[26px] bg-transparent px-0 text-[13px] !text-ink-2" />
        <FootprintActivationLink />
        <FontLicenses class="basis-full pt-1" />
      </div>
    </div>

    <!-- 右：大气极光展示舞台，首次打开讲激活后能做什么；回访讲配置都还在 -->
    <div
      class="atr-surface-stage flex flex-col px-8 pb-12 lg:min-h-0 lg:overflow-y-auto lg:border-l lg:border-t-0 lg:border-hairline lg:px-14 lg:pb-14 lg:pt-[64px] [&>*]:shrink-0"
      :class="mode === 'first' ? 'pt-8' : 'border-t border-hairline pt-10'"
    >
      <template v-if="mode === 'first'">
        <figure class="overflow-hidden rounded-2xl border border-hairline bg-card px-8 py-6 shadow-soft">
          <img :src="relayToolsArt" alt="三个编程工具经本机中继连到多个渠道的示意图" class="atr-art mx-auto h-auto max-h-[152px] w-full max-w-[540px] object-contain" />
        </figure>
        <p class="mt-3 text-center font-num text-[12px] text-ink-2">Cursor · Claude Code · Codex → 本机中继 → 你的渠道</p>

        <div class="mt-8 flex items-center gap-2.5">
          <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">激活后可以做的三件事</span>
          <span class="h-px flex-1 bg-hairline"></span>
        </div>
        <div class="mt-3.5 flex max-w-[720px] flex-col gap-3">
          <div
            v-for="item in capabilities"
            :key="item.icon"
            class="flex gap-4 rounded-xl border border-hairline bg-card px-5 py-4 shadow-soft"
          >
            <span class="mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg border border-accent/25 bg-accent-tint font-num text-[11.5px] font-semibold text-accent-ink">
              {{ item.num }}
            </span>
            <span class="min-w-0">
              <span class="flex items-center gap-2 text-[15px] font-semibold leading-[1.45] text-ink">
                <span :class="item.icon" class="text-[17px] text-accent-ink"></span>
                <span>{{ item.title }}</span>
              </span>
              <span class="mt-1 block text-[13.5px] leading-[1.65] text-ink-2">{{ item.body }}</span>
            </span>
          </div>
        </div>
      </template>

      <template v-else>
        <div class="flex items-center gap-2.5 lg:mt-[64px]">
          <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">你的配置都还在</span>
          <span class="h-px flex-1 bg-hairline"></span>
        </div>
        <div class="mt-3.5 max-w-[560px] overflow-hidden rounded-2xl border border-hairline bg-card text-[14px] shadow-soft divide-y divide-hairline">
          <div class="flex items-center gap-2.5 bg-well/60 px-5 py-4 font-semibold text-ink">
            <span class="icon-[mdi--cube-outline] text-[17px] text-accent-ink"></span>
            <span>{{ configSummary }}</span>
          </div>
          <div v-for="row in takeoverRows" :key="row.id" class="px-5 py-3.5 text-ink">
            {{ row.text }}<span v-if="row.paused" class="text-ink-2">（服务未运行）</span>
          </div>
          <div v-if="appState.cursorCAState === 'ok'" class="px-5 py-3.5 text-ink">Cursor 本机根证书：已安装</div>
        </div>
        <p class="mt-4 text-[13px] leading-[1.65] text-ink-2">恢复授权后服务自动启动，按原来的开关重新接管。</p>
      </template>
    </div>
  </div>
</template>
