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
  <div class="flex h-full min-h-0 flex-col overflow-y-auto px-6 xl:px-10 [&>*]:shrink-0">
    <header class="pb-5 pt-[26px]">
      <h1 class="text-[26px] font-semibold tracking-[-0.02em]">设置</h1>
    </header>

    <div class="grid grid-cols-1 gap-4 pb-8 xl:grid-cols-[minmax(0,1fr)_360px]">
      <div class="flex flex-col gap-4">
        <!-- 授权 -->
        <section class="overflow-hidden rounded-3xl bg-card shadow-card">
          <h2 class="px-6 pb-3 pt-5 text-[15px] font-semibold">授权</h2>
          <div class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[14px] text-ink-2">状态</span>
            <Badge class="ml-auto" :tone="license.tone" size="sm">{{ license.text }}</Badge>
          </div>
          <div v-if="appState.licenseMaskedKey" class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[14px] text-ink-2">激活码</span>
            <span class="ml-auto font-num text-[14px] text-ink-1">{{ appState.licenseMaskedKey }}</span>
          </div>
          <div v-if="expiresText" class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[14px] text-ink-2">有效期至</span>
            <span class="ml-auto font-num text-[14px] text-ink-1">{{ expiresText }}</span>
          </div>
          <div class="flex items-center justify-end gap-3 border-t border-hairline bg-foot px-6 py-4">
            <Button v-if="appState.licenseExpired" variant="primary" size="sm" :disabled="renewalChecking" @click="handleVerifyRenewal">我已续期，立即校验</Button>
            <Button variant="secondary" size="sm" @click="handleDeactivate">解绑本机</Button>
          </div>
        </section>

        <!-- 外观 -->
        <section class="overflow-hidden rounded-3xl bg-card shadow-card">
          <h2 class="px-6 pb-3 pt-5 text-[15px] font-semibold">外观</h2>
          <div class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[14px] text-ink-2">主题</span>
            <span class="ml-auto inline-flex gap-[2px] rounded-full bg-track p-[3px]">
              <button
                type="button"
                class="center-row h-[26px] gap-1.5 rounded-full px-3 text-[13px] transition-colors"
                :class="currentTheme === 'day' ? 'bg-card font-semibold text-ink shadow-card' : 'text-ink-2'"
                @click="setTheme('day')"
              >
                <span class="icon-[mdi--weather-sunny] text-[13px]"></span>日光
              </button>
              <button
                type="button"
                class="center-row h-[26px] gap-1.5 rounded-full px-3 text-[13px] transition-colors"
                :class="currentTheme === 'night' ? 'bg-card font-semibold text-ink shadow-card' : 'text-ink-2'"
                @click="setTheme('night')"
              >
                <span class="icon-[mdi--weather-night] text-[13px]"></span>夜幕
              </button>
            </span>
          </div>
          <div class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="text-[14px] text-ink-2">语言</span>
            <LocaleSelect class="ml-auto" wrapper-class="w-[160px]" />
          </div>
        </section>

        <!-- 本机文件 -->
        <section class="overflow-hidden rounded-3xl bg-card shadow-card">
          <h2 class="px-6 pb-3 pt-5 text-[15px] font-semibold">本机文件</h2>
          <div class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="min-w-0">
              <span class="block text-[14px]">数据目录</span>
              <span class="block text-[12.5px] text-ink-2"><span class="font-num">~/.vibeone</span> · <span>配置、Key、证书与用量数据</span></span>
            </span>
            <Button class="ml-auto" variant="secondary" size="sm" @click="handleOpenConfig">
              打开 <span class="icon-[mdi--open-in-new] text-[13px]"></span>
            </Button>
          </div>
          <div class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
            <span class="min-w-0">
              <span class="block text-[14px]">日志目录</span>
              <span class="block font-num text-[12.5px] text-ink-3">~/.vibeone/logs</span>
            </span>
            <Button class="ml-auto" variant="secondary" size="sm" @click="handleOpenLogs">
              打开 <span class="icon-[mdi--open-in-new] text-[13px]"></span>
            </Button>
          </div>
          <FootprintSettingsRow />
          <DiagnosticsSettingsRow />
        </section>

        <ConfigBackupSection />

        <NetworkProxySection />

        <UsageSettingsSection />
      </div>

      <!-- 关于 -->
      <section class="flex h-fit flex-col overflow-hidden rounded-3xl bg-card shadow-card">
        <h2 class="px-6 pb-3 pt-5 text-[15px] font-semibold">关于</h2>
        <div v-if="updateViewState.footerDownloading" class="flex flex-col gap-2.5 border-t border-hairline px-6 py-4">
          <div class="flex items-baseline gap-3 text-[14px]">
            <span>正在下载 v{{ appState.updateVersion }}</span>
            <span class="ml-auto font-num text-[13px] text-ink-2">{{ updateViewState.footerProgressText }}</span>
          </div>
          <span class="h-[6px] overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full bg-accent transition-[width] duration-300" :style="updateViewState.footerProgressStyle"></span>
          </span>
        </div>
        <div v-else class="flex h-[56px] items-center gap-4 border-t border-hairline px-6">
          <span class="text-[14px] text-ink-2">版本</span>
          <span class="ml-auto font-num text-[14px] text-ink-1">{{ updateViewState.footerVersionLabel }}</span>
          <Button variant="secondary" size="sm" :disabled="updateViewState.footerBusy" @click="handleCheckForUpdates">检查更新</Button>
        </div>
        <button
          type="button"
          class="flex h-[56px] items-center gap-4 border-t border-hairline px-6 text-left transition-colors hover:bg-well"
          @click="router.push('/guide')"
        >
          <span class="min-w-0">
            <span class="block text-[14px]">指南</span>
            <span class="block text-[12.5px] text-ink-2">VibeOne 怎么工作</span>
          </span>
          <span class="ml-auto text-[14px] text-ink-3">→</span>
        </button>
        <FontLicenses class="border-t border-hairline px-6 py-3" />
        <p class="border-t border-hairline px-6 py-4 text-[12.5px] leading-[1.6] text-ink-2">
          VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。
        </p>
      </section>
    </div>
  </div>
</template>
