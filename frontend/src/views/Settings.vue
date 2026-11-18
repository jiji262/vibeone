<script setup>
import Badge from "@/components/ui/Badge.vue";
import DiagnosticsSettingsRow from "@/components/diagnostics/DiagnosticsSettingsRow.vue";
import FootprintSettingsRow from "@/components/footprint/FootprintSettingsRow.vue";
import Button from "@/components/ui/Button.vue";
import LocaleSelect from "@/components/LocaleSelect.vue";
import ConfigBackupSection from "@/components/settings/ConfigBackupSection.vue";
import FontLicenses from "@/components/settings/FontLicenses.vue";
import NetworkProxySection from "@/components/settings/NetworkProxySection.vue";
import UsageSettingsSection from "@/components/settings/UsageSettingsSection.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import {
  appState,
  checkForAppUpdates,
  deactivateLicense,
  openConfigWindow,
  openLocalLogsDirectory,
  refreshLicense,
  toUserError,
  updateViewState,
} from "@/state/appState";
import { currentTheme, setTheme } from "@/state/theme";
import dayjs from "dayjs";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();
const message = useMessage();

const license = computed(() => {
  if (appState.licenseExpired) return { tone: "danger", text: "已到期" };
  if (appState.licenseState !== "active") return { tone: "danger", text: "未激活" };
  if (appState.licenseVerifySoon) return { tone: "warn", text: "待校验" };
  // 中性色:accent 在侧栏表示「当前选中」,不兼职「状态正常」。
  return { tone: "neutral", text: "已激活" };
});

const expiresText = computed(() => {
  const seconds = Number(appState.licenseEntitlementExpiresAt) || 0;
  return seconds > 0 ? dayjs(seconds * 1000).format("YYYY-MM-DD") : "";
});

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
    showCancel: false,
  });
}

async function handleDeactivate() {
  const confirmed = await showModal({
    title: "解绑本机",
    content: "解绑后本机将停止中继服务并回到激活页，激活码名额会归还。是否继续？",
    confirmText: "解绑",
    danger: true,
  });
  if (!confirmed) return;
  const result = await deactivateLicense();
  if (!result.ok) {
    await showActionError("解绑失败", result.error);
    return;
  }
  router.replace("/activate");
}

// 续期页尚未上线:用户在购买渠道续期后回到这里校验一次,结果用轻提示反馈。
const renewalChecking = ref(false);

async function handleVerifyRenewal() {
  if (renewalChecking.value) return;
  renewalChecking.value = true;
  try {
    const result = await refreshLicense();
    if (result.ok && appState.licenseState === "active") {
      message.success("校验通过，授权已恢复");
      return;
    }
    message.error(result.error || appState.licenseError || "校验未通过，请稍后重试");
    if (appState.licenseState !== "active") router.replace("/activate");
  } finally {
    renewalChecking.value = false;
  }
}

async function handleOpenConfig() {
  try {
    await openConfigWindow();
  } catch (error) {
    await showActionError("打开失败", toUserError(error));
  }
}

async function handleOpenLogs() {
  try {
    await openLocalLogsDirectory();
  } catch (error) {
    await showActionError("打开失败", toUserError(error));
  }
}

const activeAnchor = ref("sec-license");
const SECTIONS = [
  { id: "sec-license", num: "01", label: "授权" },
  { id: "sec-appearance", num: "02", label: "外观" },
  { id: "sec-files", num: "03", label: "本机文件" },
  { id: "sec-backup", num: "04", label: "配置备份" },
  { id: "sec-network", num: "05", label: "网络" },
  { id: "sec-usage", num: "06", label: "用量" },
  { id: "sec-about", num: "07", label: "关于" },
];

function jumpToSection(id) {
  activeAnchor.value = id;
  document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
}

async function handleCheckForUpdates() {
  if (updateViewState.footerBusy || updateViewState.footerDownloading) return;
  const loadingID = message.loading("检查更新中...");
  try {
    await checkForAppUpdates();
  } finally {
    if (loadingID) message.remove(loadingID);
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto [&>*]:shrink-0">
    <header class="border-b border-hairline bg-card/45 px-8 pb-6 pt-7 xl:px-11">
      <div class="mx-auto max-w-[1160px]">
        <div class="font-num text-[11px] font-semibold uppercase tracking-[0.16em] text-ink-3">PREFERENCES & SYSTEM</div>
        <h1 class="mt-1 text-[28px] font-semibold tracking-[-0.025em] text-ink">设置</h1>
        <p class="mt-1.5 text-[14px] text-ink-2">本机授权、明暗双色系外观、数据目录、网络代理与用量采集</p>
      </div>
    </header>

    <div class="mx-auto grid w-full max-w-[1160px] grid-cols-1 gap-7 px-8 pb-12 pt-7 xl:grid-cols-[208px_minmax(0,1fr)] xl:px-11">
      <nav aria-label="设置分区导航" class="xl:sticky xl:top-6 xl:self-start">
        <div class="flex flex-wrap gap-1 rounded-2xl border border-hairline bg-card p-2 shadow-soft xl:flex-col">
          <button
            v-for="sec in SECTIONS"
            :key="sec.id"
            type="button"
            class="flex items-center gap-2.5 rounded-xl px-3.5 py-2.5 text-left text-[13.5px] transition-all duration-150 focus-visible:shadow-ring"
            :class="activeAnchor === sec.id
              ? 'bg-accent-tint font-semibold text-accent-ink'
              : 'text-ink-2 hover:bg-well hover:text-ink'"
            @click="jumpToSection(sec.id)"
          >
            <span class="font-num text-[11px]" :class="activeAnchor === sec.id ? 'text-accent-ink' : 'text-ink-3'">{{ sec.num }}</span>
            <span>{{ sec.label }}</span>
          </button>
        </div>
      </nav>

      <div class="flex min-w-0 flex-col gap-5">
        <!-- 授权 -->
        <section id="sec-license" class="scroll-mt-6 overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
          <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
            <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">01</span>
            <h2 class="text-[15px] font-semibold text-ink">授权</h2>
          </div>
          <div class="flex h-[54px] items-center gap-4 px-6">
            <span class="text-[13.5px] text-ink-2">状态</span>
            <Badge class="ml-auto" :tone="license.tone" size="sm">{{ license.text }}</Badge>
          </div>
          <div v-if="appState.licenseMaskedKey" class="flex h-[54px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[13.5px] text-ink-2">激活码</span>
            <span class="ml-auto font-num text-[13.5px] text-ink-1">{{ appState.licenseMaskedKey }}</span>
          </div>
          <div v-if="expiresText" class="flex h-[54px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[13.5px] text-ink-2">有效期至</span>
            <span class="ml-auto font-num text-[13.5px] text-ink-1">{{ expiresText }}</span>
          </div>
          <div class="flex items-center justify-end gap-3 border-t border-hairline bg-foot px-6 py-3.5">
            <Button v-if="appState.licenseExpired" variant="primary" size="sm" :disabled="renewalChecking" @click="handleVerifyRenewal">我已续期，立即校验</Button>
            <Button variant="secondary" size="sm" @click="handleDeactivate">解绑本机</Button>
          </div>
        </section>

        <!-- 外观 -->
        <section id="sec-appearance" class="scroll-mt-6 overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
          <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
            <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">02</span>
            <h2 class="text-[15px] font-semibold text-ink">外观</h2>
          </div>
          <div class="px-6 py-5">
            <div class="flex items-baseline justify-between gap-3">
              <span class="text-[13.5px] font-medium text-ink">主题色系</span>
              <span class="text-[12px] text-ink-3">即时切换日光浅色与夜幕深色界面</span>
            </div>
            <div class="mt-3.5 grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <button
                type="button"
                class="group flex flex-col gap-3 rounded-xl border p-3.5 text-left transition-all duration-150 focus-visible:shadow-ring"
                :class="currentTheme === 'day'
                  ? 'border-accent bg-accent-tint/45 shadow-soft'
                  : 'border-hairline bg-well/35 hover:border-hairline-strong hover:bg-well/65'"
                @click="setTheme('day')"
              >
                <div aria-hidden="true" class="flex h-[72px] w-full overflow-hidden rounded-lg border border-[#CBD5E1]/70 bg-[#F5F7FA] p-2">
                  <div class="flex w-[42px] shrink-0 flex-col gap-1.5 rounded-md bg-[#EDF0F6] p-1.5">
                    <span class="h-2 w-5 rounded-full bg-[#0E8759]"></span>
                    <span class="h-1.5 w-6 rounded-full bg-[#94A3B8]/60"></span>
                    <span class="h-1.5 w-4 rounded-full bg-[#94A3B8]/40"></span>
                  </div>
                  <div class="ml-2 flex flex-1 flex-col gap-1.5">
                    <div class="flex items-center justify-between rounded-md border border-[#E2E8F0] bg-[#FFFFFF] px-2 py-1.5 shadow-sm">
                      <span class="h-2 w-12 rounded-full bg-[#0F172A]/85"></span>
                      <span class="h-2 w-6 rounded-full bg-[#0E8759]"></span>
                    </div>
                    <div class="grid flex-1 grid-cols-2 gap-1.5">
                      <span class="rounded-md border border-[#E2E8F0] bg-[#FFFFFF]"></span>
                      <span class="rounded-md border border-[#E2E8F0] bg-[#FFFFFF]"></span>
                    </div>
                  </div>
                </div>
                <div class="flex items-center gap-2">
                  <span class="icon-[mdi--weather-sunny] text-[15px]" :class="currentTheme === 'day' ? 'text-accent-ink' : 'text-ink-2'"></span>
                  <span class="text-[14px] font-semibold text-ink">日光</span>
                  <span
                    class="ml-auto inline-flex size-4 items-center justify-center rounded-full border transition-colors"
                    :class="currentTheme === 'day' ? 'border-accent bg-accent text-accent-on' : 'border-hairline-strong bg-card'"
                  >
                    <span v-if="currentTheme === 'day'" class="size-1.5 rounded-full bg-accent-on"></span>
                  </span>
                </div>
                <p class="text-[12px] leading-[1.5] text-ink-2">清透冷瓷浅色主题，适合日间与明亮工作环境</p>
              </button>

              <button
                type="button"
                class="group flex flex-col gap-3 rounded-xl border p-3.5 text-left transition-all duration-150 focus-visible:shadow-ring"
                :class="currentTheme === 'night'
                  ? 'border-accent bg-accent-tint/45 shadow-soft'
                  : 'border-hairline bg-well/35 hover:border-hairline-strong hover:bg-well/65'"
                @click="setTheme('night')"
              >
                <div aria-hidden="true" class="flex h-[72px] w-full overflow-hidden rounded-lg border border-[#324463]/80 bg-[#0B101B] p-2">
                  <div class="flex w-[42px] shrink-0 flex-col gap-1.5 rounded-md bg-[#080C14] p-1.5">
                    <span class="h-2 w-5 rounded-full bg-[#34D399]"></span>
                    <span class="h-1.5 w-6 rounded-full bg-[#64748B]/60"></span>
                    <span class="h-1.5 w-4 rounded-full bg-[#64748B]/40"></span>
                  </div>
                  <div class="ml-2 flex flex-1 flex-col gap-1.5">
                    <div class="flex items-center justify-between rounded-md border border-[#223047] bg-[#131B2B] px-2 py-1.5">
                      <span class="h-2 w-12 rounded-full bg-[#F1F5F9]/85"></span>
                      <span class="h-2 w-6 rounded-full bg-[#34D399]"></span>
                    </div>
                    <div class="grid flex-1 grid-cols-2 gap-1.5">
                      <span class="rounded-md border border-[#223047] bg-[#131B2B]"></span>
                      <span class="rounded-md border border-[#223047] bg-[#131B2B]"></span>
                    </div>
                  </div>
                </div>
                <div class="flex items-center gap-2">
                  <span class="icon-[mdi--weather-night] text-[15px]" :class="currentTheme === 'night' ? 'text-accent-ink' : 'text-ink-2'"></span>
                  <span class="text-[14px] font-semibold text-ink">夜幕</span>
                  <span
                    class="ml-auto inline-flex size-4 items-center justify-center rounded-full border transition-colors"
                    :class="currentTheme === 'night' ? 'border-accent bg-accent text-accent-on' : 'border-hairline-strong bg-card'"
                  >
                    <span v-if="currentTheme === 'night'" class="size-1.5 rounded-full bg-accent-on"></span>
                  </span>
                </div>
                <p class="text-[12px] leading-[1.5] text-ink-2">深海曜石深色主题，适合夜间与高对比度编码环境</p>
              </button>
            </div>
          </div>
          <div class="flex h-[54px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[13.5px] text-ink-2">语言</span>
            <LocaleSelect class="ml-auto" wrapper-class="w-[168px]" />
          </div>
        </section>

        <!-- 本机文件 -->
        <section id="sec-files" class="scroll-mt-6 overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
          <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
            <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">03</span>
            <h2 class="text-[15px] font-semibold text-ink">本机文件</h2>
          </div>
          <div class="flex min-h-[58px] items-center gap-4 px-6 py-3">
            <span class="min-w-0">
              <span class="block text-[14px] font-medium text-ink">数据目录</span>
              <span class="block text-[12.5px] text-ink-2"><span class="font-num">~/.vibeone</span> · <span>配置、Key、证书与用量数据</span></span>
            </span>
            <Button class="ml-auto" variant="secondary" size="sm" @click="handleOpenConfig">
              打开 <span class="icon-[mdi--open-in-new] text-[13px]"></span>
            </Button>
          </div>
          <div class="flex min-h-[58px] items-center gap-4 border-t border-hairline px-6 py-3">
            <span class="min-w-0">
              <span class="block text-[14px] font-medium text-ink">日志目录</span>
              <span class="block font-num text-[12.5px] text-ink-3">~/.vibeone/logs</span>
            </span>
            <Button class="ml-auto" variant="secondary" size="sm" @click="handleOpenLogs">
              打开 <span class="icon-[mdi--open-in-new] text-[13px]"></span>
            </Button>
          </div>
          <FootprintSettingsRow />
          <DiagnosticsSettingsRow />
        </section>

        <div id="sec-backup" class="scroll-mt-6">
          <ConfigBackupSection />
        </div>

        <div id="sec-network" class="scroll-mt-6">
          <NetworkProxySection />
        </div>

        <div id="sec-usage" class="scroll-mt-6">
          <UsageSettingsSection />
        </div>

        <!-- 关于 -->
        <section id="sec-about" class="scroll-mt-6 flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
          <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
            <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">07</span>
            <h2 class="text-[15px] font-semibold text-ink">关于</h2>
          </div>
          <div v-if="updateViewState.footerDownloading" class="flex flex-col gap-2.5 px-6 py-4">
            <div class="flex items-baseline gap-3 text-[13.5px]">
              <span>正在下载 v{{ appState.updateVersion }}</span>
              <span class="ml-auto font-num text-[12.5px] text-ink-2">{{ updateViewState.footerProgressText }}</span>
            </div>
            <span class="h-[6px] overflow-hidden rounded-full bg-track-2">
              <span class="block h-full rounded-full bg-accent transition-[width] duration-300" :style="updateViewState.footerProgressStyle"></span>
            </span>
          </div>
          <div v-else class="flex h-[54px] items-center gap-4 px-6">
            <span class="text-[13.5px] text-ink-2">版本</span>
            <span class="ml-auto font-num text-[13.5px] text-ink-1">{{ updateViewState.footerVersionLabel }}</span>
            <Button variant="secondary" size="sm" :disabled="updateViewState.footerBusy" @click="handleCheckForUpdates">检查更新</Button>
          </div>
          <button
            type="button"
            class="flex h-[56px] items-center gap-4 border-t border-hairline px-6 text-left transition-colors hover:bg-well/55 focus-visible:shadow-ring"
            @click="router.push('/guide')"
          >
            <span class="min-w-0">
              <span class="block text-[14px] font-medium text-ink">指南</span>
              <span class="block text-[12.5px] text-ink-2">VibeOne 怎么工作</span>
            </span>
            <span class="ml-auto text-[14px] text-ink-3">→</span>
          </button>
          <FontLicenses class="border-t border-hairline px-6 py-3.5" />
          <p class="border-t border-hairline bg-well/35 px-6 py-3.5 text-[12.5px] leading-[1.6] text-ink-2">
            VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。
          </p>
        </section>
      </div>
    </div>
  </div>
</template>
