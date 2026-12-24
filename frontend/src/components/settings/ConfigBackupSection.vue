<script setup>
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { exportConfig, listConfigRestorePoints, restoreConfigRestorePoint } from "@/services/clientApi";
import { reloadUserConfig, toUserError } from "@/state/appState";
import { normalizeRestorePoints, restorePointDetail } from "@/state/configBackup";
import dayjs from "dayjs";
import { onMounted, ref } from "vue";

// 设置页「配置备份」小节:导出不含凭据的配置包,以及列出 / 恢复 config.yaml 的恢复点。
// 恢复点由 Go 侧在显式保存删除渠道或改动凭据前自动留存(internal/backend/server/config/restore_points.go)。
const message = useMessage();

const points = ref([]);
const loaded = ref(false);
const busy = ref(false);
const errorText = ref("");

function formatTime(point) {
  return dayjs(point.createdAtUnixMs).format("YYYY-MM-DD HH:mm:ss");
}

async function loadPoints() {
  try {
    points.value = normalizeRestorePoints(await listConfigRestorePoints());
    loaded.value = true;
  } catch (error) {
    errorText.value = toUserError(error);
  }
}

onMounted(loadPoints);

async function handleExport() {
  if (busy.value) return;
  busy.value = true;
  errorText.value = "";
  try {
    const path = await exportConfig();
    if (path) message.success(`已导出到 ${path}`);
  } catch (error) {
    errorText.value = toUserError(error);
  } finally {
    busy.value = false;
  }
}

async function handleRestore(point) {
  if (busy.value || !point.loadable) return;
  const confirmed = await showModal({
    title: "恢复配置",
    content: `把渠道与模型恢复成 ${formatTime(point)} 的设置？客户端接管等其他设置保持不变；当前配置会先留一个恢复点。`,
    confirmText: "恢复",
    danger: true,
  });
  if (!confirmed) return;
  busy.value = true;
  errorText.value = "";
  try {
    await restoreConfigRestorePoint(point.id);
    // 后端改了配置:前端镜像整份刷新,免得之后的保存用旧界面状态覆盖恢复结果。
    await reloadUserConfig().catch(() => {});
    message.success("已恢复渠道与模型");
  } catch (error) {
    errorText.value = toUserError(error);
  } finally {
    busy.value = false;
    await loadPoints();
  }
}
</script>

<template>
  <section class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
      <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">03</span>
      <h2 class="text-[15px] font-semibold text-ink">配置备份</h2>
    </div>
    <div class="flex min-h-[58px] items-center gap-4 px-6 py-3">
      <span class="min-w-0">
        <span class="block text-[14px] font-medium text-ink">导出配置</span>
        <span class="block text-[12.5px] text-ink-2">只含渠道与模型；API Key、请求头的取值、地址里的账号密码与查询参数都会去掉</span>
      </span>
      <Button class="ml-auto" variant="secondary" size="sm" :disabled="busy" @click="handleExport">导出…</Button>
    </div>
    <div class="border-t border-hairline px-6 py-3">
      <span class="block text-[14px] text-ink">恢复点</span>
      <p class="mt-0.5 text-[12.5px] leading-[1.6] text-ink-2">
        保存时删除渠道，或改动渠道的 Key、接口地址、凭据来源、自定义请求头，会先自动留一份改动前的配置，最多 10 份。恢复只换回渠道与模型。恢复点和 config.yaml 一样含 Key 明文，只存放在本机 ~/.vibeone。
      </p>
    </div>
    <div v-for="point in points" :key="point.id" class="flex h-[48px] items-center gap-4 border-t border-hairline px-6 transition-colors hover:bg-well/35">
      <span class="font-num text-[13px] text-ink-1">{{ formatTime(point) }}</span>
      <span class="min-w-0 truncate text-[12.5px] text-ink-2">{{ restorePointDetail(point) }}</span>
      <Button class="ml-auto" variant="secondary" size="sm" :disabled="busy || !point.loadable" @click="handleRestore(point)">恢复</Button>
    </div>
    <p v-if="loaded && points.length === 0" class="border-t border-hairline bg-well/35 px-6 py-3 text-[12.5px] text-ink-3">还没有恢复点</p>
    <p v-if="errorText" class="border-t border-hairline bg-danger-surface px-6 py-3 text-[12.5px] leading-[1.6] text-danger-ink">
      {{ errorText }}
    </p>
  </section>
</template>
