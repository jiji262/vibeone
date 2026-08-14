<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import LocaleSelect from "@/components/LocaleSelect.vue";
import heroArt from "@/assets/illustrations/hero.png";
import {
  activateLicense,
  appState,
  openLicenseRenewalPage,
  refreshLicense,
  releaseLicenseDevice,
  startService,
  updateViewState,
} from "@/state/appState";
import { currentTheme, setTheme } from "@/state/theme";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

const code = ref("");
const busy = ref(false);
const errorText = ref("");
const devices = ref([]);
const releasingDeviceID = ref("");

// 短 token 过期时后端返回 unactivated 但本地凭据仍在，
// 这种情况下一次联网校验就能恢复，不需要用户重新输码。
const canRetryOnline = computed(() => Boolean(appState.licenseMaskedKey));
const blocked = computed(() => appState.licenseState === "blocked");

const normalizedPreview = computed(() => code.value.trim().toUpperCase());
const canSubmit = computed(() => normalizedPreview.value.length >= 20 && !busy.value);

const steps = [
  { n: "1", title: "添加 Provider", body: "填 Base URL 和 API Key，拉取模型列表后勾选要用的模型。" },
  { n: "2", title: "启动本地中继", body: "本机监听一个端口，接管 Cursor 的模型请求。" },
  { n: "3", title: "在 Cursor 里选模型", body: "重启 Cursor，勾选过的模型会出现在模型列表里。" },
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
  busy.value = true;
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
    errorText.value = result.error;
    devices.value = result.deviceLimitReached ? result.devices : [];
  } finally {
    busy.value = false;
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

async function handleOpenRenewal() {
  const result = await openLicenseRenewalPage();
  if (!result.ok) {
    errorText.value = result.error;
  }
}

async function handleRetryOnline() {
  busy.value = true;
  errorText.value = "";
  try {
    const result = await refreshLicense();
    if (result.ok && appState.licenseState === "active") {
      await startService().catch(() => {});
      router.replace("/relay");
      return;
    }
    errorText.value = result.error || appState.licenseError || "校验未通过，请稍后重试";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div
    class="grid h-screen w-screen grid-cols-[1.05fr_0.95fr] overflow-hidden bg-canvas text-ink"
    style="--wails-draggable: drag"
  >
    <!-- 左：只有一件事要做 -->
    <div class="flex min-h-0 flex-col overflow-y-auto px-[72px] pb-16 pt-[88px] [&>*]:shrink-0" style="--wails-draggable: no-drag">
      <div class="flex items-center gap-3">
        <span class="grid size-[34px] place-items-center rounded-lg bg-accent text-[16px] font-semibold text-accent-on">C</span>
        <span class="text-[17px] font-semibold tracking-[-0.01em]">CursorHub</span>
      </div>

      <h1 class="mt-[52px] max-w-[420px] text-[38px] font-semibold leading-[1.15] tracking-[-0.025em]">
        用你自己的 Key，<br />接管 Cursor 的模型
      </h1>
      <p class="mt-5 max-w-[420px] text-[16px] leading-[1.75] text-ink-2">
        输入激活码后本机会启动中继服务。密钥只保存在这台机器上，不改 Cursor 的安装目录。
      </p>

      <!-- 授权到期：只能续期，重新校验或重输同一张码都无济于事 -->
      <div v-if="appState.licenseExpired" class="mt-8 max-w-[440px] rounded-2xl bg-danger-surface px-5 py-4">
        <div class="text-[14.5px] font-semibold text-danger-ink">授权已到期</div>
        <div class="mt-1 text-[13.5px] leading-[1.6] text-ink-2">续期后无需重新输入激活码，本机会在下次校验时自动恢复。</div>
        <Button class="mt-3" variant="primary" @click="handleOpenRenewal">前往续期 →</Button>
      </div>

      <!-- 凭据被篡改：必须重新输码 -->
      <div v-else-if="blocked" class="mt-8 max-w-[440px] rounded-2xl bg-danger-surface px-5 py-4 text-[13.5px] text-danger-ink">
        本地授权凭据校验失败，请重新输入激活码。
      </div>

      <!-- 已有凭据但需要联网续期 -->
      <div v-else-if="canRetryOnline" class="mt-8 max-w-[440px] rounded-2xl bg-warn-tint px-5 py-4">
        <div class="text-[14.5px] font-semibold text-warn-ink">授权需要重新联网校验</div>
        <div class="mt-1 text-[13.5px] leading-[1.6] text-ink-2">
          当前激活码 <span class="font-num">{{ appState.licenseMaskedKey }}</span> 仍在本机，联网校验一次即可继续使用，无需重新输入。
        </div>
        <Button class="mt-3" variant="primary" :disabled="busy" @click="handleRetryOnline">
          {{ busy ? "校验中..." : "立即校验" }}
        </Button>
      </div>

      <div class="mt-10 flex max-w-[440px] flex-col gap-3.5">
        <label class="flex flex-col gap-2.5">
          <span class="text-[14px] font-medium">激活码</span>
          <Input
            v-model="code"
            size="lg"
            mono
            :invalid="Boolean(errorText)"
            placeholder="CRHB-XXXX-XXXX-XXXX-XXXX"
            spellcheck="false"
            autocomplete="off"
            @keydown.enter.prevent="handleActivate"
          />
        </label>

        <div v-if="errorText" class="rounded-lg bg-danger-surface px-4 py-3 text-[13.5px] leading-[1.6] text-danger-ink">
          {{ errorText }}
        </div>

        <!-- 设备数超限：让用户直接解绑 -->
        <div v-if="devices.length" class="overflow-hidden rounded-2xl bg-card shadow-card">
          <div class="border-b border-hairline px-4 py-3">
            <div class="text-[14px] font-semibold">已绑定设备</div>
            <div class="mt-0.5 text-[13px] text-ink-2">解绑其中一台即可在本机继续激活。</div>
          </div>
          <div
            v-for="device in devices"
            :key="device.deviceId"
            class="flex items-center justify-between gap-3 border-b border-hairline px-4 py-3 last:border-b-0"
          >
            <div class="min-w-0">
              <div class="truncate text-[14px] font-medium">{{ deviceLabel(device) }}</div>
              <div class="mt-0.5 truncate font-num text-[12.5px] text-ink-3">
                {{ device.os || "未知系统" }} · 最后在线 {{ formatLastSeen(device.lastSeen) }}
              </div>
            </div>
            <Button variant="secondary" size="sm" :disabled="releasingDeviceID === device.deviceId" @click="handleRelease(device)">
              {{ releasingDeviceID === device.deviceId ? "解绑中..." : "解绑" }}
            </Button>
          </div>
        </div>

        <button
          type="button"
          class="center-row h-12 w-fit rounded-lg bg-accent px-[26px] text-[16px] font-semibold text-accent-on shadow-card transition hover:brightness-105 disabled:pointer-events-none disabled:opacity-50"
          :disabled="!canSubmit"
          @click="handleActivate"
        >
          {{ busy ? "激活中..." : "激活并启动服务" }}
        </button>
        <span class="text-[13.5px] text-ink-3">一个激活码可绑定 3 台设备，可在此页释放名额。</span>
      </div>

      <div class="mt-auto flex items-center gap-[18px] pt-10 text-[13.5px] text-ink-3">
        <span class="font-num">{{ updateViewState.footerVersionLabel }}</span>
        <LocaleSelect :border="false" wrapper-class="w-auto" button-class="h-[26px] bg-transparent px-0 text-[13.5px] !text-ink-3" />
        <span class="center-row gap-2">
          主题
          <span class="inline-flex gap-[2px] rounded-full bg-track p-[2px]">
            <button
              type="button"
              class="grid h-5 w-6 place-items-center rounded-full text-[10px] transition-colors"
              :class="currentTheme === 'day' ? 'bg-card text-ink shadow-card' : 'text-ink-3'"
              aria-label="日光主题"
              @click="setTheme('day')"
            >
              <span class="icon-[mdi--weather-sunny]"></span>
            </button>
            <button
              type="button"
              class="grid h-5 w-6 place-items-center rounded-full text-[10px] transition-colors"
              :class="currentTheme === 'night' ? 'bg-card text-ink shadow-card' : 'text-ink-3'"
              aria-label="夜幕主题"
              @click="setTheme('night')"
            >
              <span class="icon-[mdi--weather-night]"></span>
            </button>
          </span>
        </span>
      </div>
    </div>

    <!-- 右：激活后三步上手 -->
    <div class="flex min-h-0 flex-col gap-[18px] overflow-y-auto bg-sidebar px-16 pb-16 pt-[88px] [&>*]:shrink-0">
      <div class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">激活后三步上手</div>
      <div class="flex flex-col gap-3">
        <div v-for="step in steps" :key="step.n" class="flex gap-[18px] rounded-2xl bg-card px-6 py-[22px] shadow-card">
          <span class="grid size-8 shrink-0 place-items-center rounded-md bg-accent-tint font-num text-[14px] font-medium text-accent-ink">
            {{ step.n }}
          </span>
          <span>
            <span class="block text-[16px] font-semibold">{{ step.title }}</span>
            <span class="mt-1.5 block text-[14px] leading-[1.7] text-ink-2">{{ step.body }}</span>
          </span>
        </div>
      </div>
      <div class="mt-auto grid h-[200px] place-items-center overflow-hidden rounded-2xl bg-well">
        <img :src="heroArt" alt="本机中继示意" class="atr-art w-[94%]" />
      </div>
    </div>
  </div>
</template>
