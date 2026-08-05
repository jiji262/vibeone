<script setup>
import Button from "@/components/ui/Button.vue";
import {
  activateLicense,
  appState,
  openLicenseRenewalPage,
  refreshLicense,
  releaseLicenseDevice,
  startService,
} from "@/state/appState";
import { currentTheme, toggleTheme } from "@/state/theme";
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
      router.replace("/");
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
    // 名额已释放，直接replay 一次激活，省去用户再点一次。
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
      router.replace("/");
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
    class="flex h-screen w-screen flex-col overflow-hidden bg-surface-base text-ink"
    style="--wails-draggable: drag"
  >
    <div class="flex min-h-0 flex-1 items-center justify-center px-6 pb-10 pt-12">
      <div class="w-full max-w-[440px]" style="--wails-draggable: no-drag">
        <!-- 品牌 -->
        <div class="mb-8 flex items-center gap-[10px]">
          <div class="grid size-[30px] shrink-0 place-items-center bg-brand text-[14px] font-extrabold text-brand-on">C</div>
          <div class="min-w-0">
            <div class="text-[13px] font-bold leading-[1.2] text-ink">CursorHub</div>
            <div class="mt-[2px] font-num text-[8.5px] tracking-[0.18em] text-ink-faint">LOCAL RELAY</div>
          </div>
        </div>

        <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">ACTIVATION</div>
        <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">激活 CursorHub</h1>
        <p class="mt-1.5 text-[12.5px] leading-6 text-ink-mute">
          输入激活码解锁本地中继服务，激活后可离线运行。
        </p>

        <!-- 授权到期：只能续期，重新校验或重输同一张码都无济于事 -->
        <div v-if="appState.licenseExpired" class="mt-4 border border-danger-edge bg-danger-tint px-3 py-3">
          <div class="text-[12.5px] font-semibold text-danger-soft">授权已到期</div>
          <div class="mt-1 text-[12px] leading-5 text-ink-mute">
            续期后无需重新输入激活码，本机会在下次校验时自动恢复。
          </div>
          <Button class="mt-2.5" variant="primary" @click="handleOpenRenewal">前往续期 →</Button>
        </div>

        <!-- 凭据被篡改：必须重新输码 -->
        <div v-else-if="blocked" class="mt-4 border border-danger-edge bg-danger-tint px-3 py-2 text-[12px] text-danger-soft">
          本地授权凭据校验失败，请重新输入激活码。
        </div>

        <!-- 已有凭据但需要联网续期 -->
        <div v-else-if="canRetryOnline" class="mt-4 border border-warn-edge bg-warn-tint px-3 py-3">
          <div class="text-[12.5px] font-semibold text-warn">授权需要重新联网校验</div>
          <div class="mt-1 text-[12px] leading-5 text-ink-mute">
            当前激活码 <span class="font-num">{{ appState.licenseMaskedKey }}</span> 仍在本机，联网校验一次即可继续使用，无需重新输入。
          </div>
          <Button class="mt-2.5" variant="primary" :disabled="busy" @click="handleRetryOnline">
            {{ busy ? "校验中..." : "立即校验" }}
          </Button>
        </div>

        <!-- 输入区 -->
        <div class="mt-5">
          <label class="mb-1.5 block text-[12.5px] font-semibold text-ink-mute">激活码</label>
          <input
            v-model="code"
            class="h-12 w-full border border-edge-strong bg-surface px-3.5 text-center font-num text-[15px] tracking-[0.08em] outline-none transition-colors focus:border-brand"
            placeholder="CRHB-XXXX-XXXX-XXXX-XXXX"
            spellcheck="false"
            autocomplete="off"
            @keydown.enter.prevent="handleActivate"
          />
          <div v-if="errorText" class="mt-2 border border-danger-edge bg-danger-tint px-3 py-2 text-[12px] leading-5 text-danger-soft">
            {{ errorText }}
          </div>
        </div>

        <!-- 设备数超限：让用户直接解绑 -->
        <div v-if="devices.length" class="mt-4 border border-edge-strong bg-surface">
          <div class="border-b border-edge-soft px-3.5 py-2.5">
            <div class="text-[12.5px] font-semibold text-ink">已绑定设备</div>
            <div class="mt-0.5 text-[11.5px] text-ink-mute">解绑其中一台即可在本机继续激活。</div>
          </div>
          <div
            v-for="device in devices"
            :key="device.deviceId"
            class="flex items-center justify-between gap-3 border-b border-edge-soft px-3.5 py-2.5 last:border-b-0"
          >
            <div class="min-w-0">
              <div class="truncate text-[13px] font-medium text-ink">{{ deviceLabel(device) }}</div>
              <div class="mt-0.5 truncate font-num text-[10.5px] text-ink-faint">
                {{ device.os || "未知系统" }} · 最后在线 {{ formatLastSeen(device.lastSeen) }}
              </div>
            </div>
            <button
              type="button"
              class="shrink-0 border border-edge-strong px-2.5 py-1 text-[11.5px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-50"
              :disabled="releasingDeviceID === device.deviceId"
              @click="handleRelease(device)"
            >
              {{ releasingDeviceID === device.deviceId ? "解绑中..." : "解绑" }}
            </button>
          </div>
        </div>

        <Button class="mt-5 !h-11 w-full !text-[14px]" variant="primary" :disabled="!canSubmit" @click="handleActivate">
          {{ busy ? "激活中..." : "激活" }}
        </Button>

        <div class="mt-5 flex items-center justify-between text-[11.5px] text-ink-faint">
          <span>激活码区分产品，请使用 CursorHub 的激活码。</span>
          <button type="button" class="font-num tracking-[0.12em] transition-colors hover:text-ink" @click="toggleTheme">
            ◐ {{ currentTheme === "paper" ? "PAPER" : "INK" }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
