<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, syncCursorCAStatus, toUserError } from "@/state/appState";
import { cursorCaCardModel, residueFingerprints } from "@/state/cursorCaSelectors";
import { installCursorCA, removeCursorCA } from "@/services/clientApi";
import { computed, ref } from "vue";

const message = useMessage();
const busy = ref(false);
const model = computed(() => cursorCaCardModel(appState.cursorCAStatus));

const TONE_BADGE = { accent: "accent", warn: "warn", danger: "danger", idle: "neutral" };
const ACTION_LABEL = { install: "安装证书", reinstall: "重新安装证书", retry: "重新检测" };

const PLATFORM_WINDOWS = "windows";

// 说明写成单个 \n 字符串:i18n 静态扫描按字面量逐个切分翻译单元——
// 数组 + join("\n") 里的每个数组元素都是独立字面量，会被拆成互不相关的碎片
// (与在模板里用 <span> / {{ }} 切句子是同一类问题)，所以每个分支各自都是一个完整字符串字面量，
// 不做拼接、不做模板插值。四份文案对应 darwin/windows × 有/无残留证书，
// 平台无关的段落（尤其是「仅 *.cursor.sh」「以 CONNECT 隧道原样转发」两句）逐字保持一致——
// 这是逐句对照代码核实过的安全承诺，不是可精简的重复。
const SAFETY_NOTICE_DARWIN = "Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，CursorHub 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Cursor 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— CursorHub 只能看到目标主机名和字节数，看不到内容。\n\n接管范围：不修改操作系统的全局代理设置，只写 Cursor 自己的 settings.json。注意 Cursor 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 ~/.cursorhub/data/ca.key（文件权限 600），不随安装包分发、不上传。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。\n\n撤销：随时点「移除证书」，或在钥匙串访问里搜索 CursorHub Local Relay CA 手动删除。移除后 Cursor 自动回到直连官方。";

const SAFETY_NOTICE_DARWIN_WITH_RESIDUE = "Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，CursorHub 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Cursor 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— CursorHub 只能看到目标主机名和字节数，看不到内容。\n\n接管范围：不修改操作系统的全局代理设置，只写 Cursor 自己的 settings.json。注意 Cursor 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 ~/.cursorhub/data/ca.key（文件权限 600），不随安装包分发、不上传。\n\n授权预告：检测到残留证书，本次会先清理再安装。macOS 上清理与安装可能连续弹出多次系统授权确认（每张证书各一次，系统限制无法合并）。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。\n\n撤销：随时点「移除证书」，或在钥匙串访问里搜索 CursorHub Local Relay CA 手动删除。移除后 Cursor 自动回到直连官方。";

const SAFETY_NOTICE_WINDOWS = "Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，CursorHub 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Cursor 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— CursorHub 只能看到目标主机名和字节数，看不到内容。\n\n接管范围：不修改操作系统的全局代理设置，只写 Cursor 自己的 settings.json。注意 Cursor 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 %USERPROFILE%\\.cursorhub\\data\\ca.key（文件权限 600），不随安装包分发、不上传。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；证书装进本机 Root 证书存储 —— 影响这台电脑的所有用户，安装与移除都需要管理员授权（UAC）。\n\n撤销：随时点「移除证书」，或在 certmgr.msc 的「受信任的根证书颁发机构」里搜索 CursorHub Local Relay CA 手动删除。移除后 Cursor 自动回到直连官方。";

const SAFETY_NOTICE_WINDOWS_WITH_RESIDUE = "Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，CursorHub 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Cursor 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— CursorHub 只能看到目标主机名和字节数，看不到内容。\n\n接管范围：不修改操作系统的全局代理设置，只写 Cursor 自己的 settings.json。注意 Cursor 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 %USERPROFILE%\\.cursorhub\\data\\ca.key（文件权限 600），不随安装包分发、不上传。\n\n授权预告：检测到残留证书，本次会先清理再安装。Windows 上清理与安装合并成一次管理员授权（UAC）。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；证书装进本机 Root 证书存储 —— 影响这台电脑的所有用户，安装与移除都需要管理员授权（UAC）。\n\n撤销：随时点「移除证书」，或在 certmgr.msc 的「受信任的根证书颁发机构」里搜索 CursorHub Local Relay CA 手动删除。移除后 Cursor 自动回到直连官方。";

// 移除确认文案同样分平台：darwin 的登录钥匙串写入不弹系统级管理员授权，
// Windows 的 Root 存储写入必须提权，缺了这句用户会被 UAC 弹窗打个措手不及。
const REMOVE_CONFIRM_DARWIN = "移除后 Cursor 会立即回到直连官方上游，Claude Code / Codex 不受影响。\n\n随时可以重新安装。";
const REMOVE_CONFIRM_WINDOWS = "移除后 Cursor 会立即回到直连官方上游，Claude Code / Codex 不受影响。\n\n会弹出管理员授权（UAC）。\n\n随时可以重新安装。";

// needs_attention 内联提示：会不会连续弹多次系统授权，两个平台口径不同——
// Windows 一次批量提权就能清完全部残留，macOS 的钥匙串命令一次只接受一张证书，
// 残留不止一张就会连续弹好几次。判据必须用去重后的残留数量（residueFingerprints），
// 否则同一张 legacy 共享 CA 会被同时算进 orphans 与 legacyShared，误判成"多张"。
const RESIDUE_NOTICE_SINGLE = "重新安装会先清理它们，再装当前证书。会请求一次系统授权。";
const RESIDUE_NOTICE_MULTIPLE = "重新安装会先清理它们，再装当前证书。macOS 上可能连续请求多次系统授权（残留证书各一次）。";

function hasResidueCerts(status) {
  return residueFingerprints(status).length > 0;
}

function residueNoticeFor(status) {
  if ((status || {}).platform === PLATFORM_WINDOWS) return RESIDUE_NOTICE_SINGLE;
  return residueFingerprints(status).length > 1 ? RESIDUE_NOTICE_MULTIPLE : RESIDUE_NOTICE_SINGLE;
}

// 只在确实有残留证书要清理时才提授权次数预告——没有残留就不必吓用户。
//
// 只分 windows 与「其余」两支：cursorCaSelectors 里 unsupported 状态的
// primaryAction 恒为 null(见 MODEL.unsupported),不支持自动安装的平台
// 压根不会渲染出安装按钮,这两个函数也就不会被调用到——不需要为它专门写第三套文案。
function safetyNoticeFor(status) {
  const residue = hasResidueCerts(status);
  if ((status || {}).platform === PLATFORM_WINDOWS) {
    return residue ? SAFETY_NOTICE_WINDOWS_WITH_RESIDUE : SAFETY_NOTICE_WINDOWS;
  }
  return residue ? SAFETY_NOTICE_DARWIN_WITH_RESIDUE : SAFETY_NOTICE_DARWIN;
}

function removeConfirmFor(status) {
  return (status || {}).platform === PLATFORM_WINDOWS ? REMOVE_CONFIRM_WINDOWS : REMOVE_CONFIRM_DARWIN;
}

async function run(action, successText, failTitle) {
  busy.value = true;
  try {
    await action();
    await syncCursorCAStatus();
    message.success(successText);
  } catch (error) {
    await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
  } finally {
    busy.value = false;
  }
}

async function handlePrimary() {
  if (model.value.primaryAction === "retry") {
    await run(() => Promise.resolve(), "已重新检测", "检测失败");
    return;
  }
  const confirmed = await showModal({
    title: "安装本机证书",
    kicker: "需要系统授权",
    content: safetyNoticeFor(appState.cursorCAStatus),
    confirmText: "我已了解，继续安装",
  });
  if (!confirmed) return;
  await run(installCursorCA, "证书已安装", "安装证书失败");
}

async function handleRemove() {
  const confirmed = await showModal({
    title: "移除本机证书",
    kicker: "需要系统授权",
    content: removeConfirmFor(appState.cursorCAStatus),
    confirmText: "移除",
    danger: true,
  });
  if (!confirmed) return;
  await run(removeCursorCA, "证书已移除", "移除证书失败");
}
</script>

<template>
  <section class="flex flex-col rounded-2xl bg-card px-6 py-[22px] shadow-card">
    <div class="flex items-center gap-3">
      <h3 class="text-[15px] font-semibold">本机证书</h3>
      <Badge :tone="TONE_BADGE[model.tone]" size="sm">{{ model.title }}</Badge>
      <div class="ml-auto flex items-center gap-2">
        <Button
          v-if="model.primaryAction"
          variant="secondary"
          size="sm"
          :disabled="busy"
          @click="handlePrimary"
        >{{ busy ? "处理中..." : ACTION_LABEL[model.primaryAction] }}</Button>
        <Button v-if="model.canRemove" variant="text" size="sm" :disabled="busy" @click="handleRemove">移除证书</Button>
      </div>
    </div>

    <p v-if="model.detail" class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2">{{ model.detail }}</p>

    <div
      v-if="model.state === 'needs_attention'"
      class="mt-3 rounded-lg border border-warn bg-warn-tint px-3 py-2.5"
    >
      <div class="text-[12px] font-bold text-warn-ink">检测到残留证书</div>
      <div class="mt-0.5 text-[11px] leading-5 text-warn-ink">{{ residueNoticeFor(appState.cursorCAStatus) }}</div>
    </div>

    <div v-if="appState.cursorCAStatus?.fingerprint" class="mt-3 flex items-center gap-3">
      <span class="w-[76px] shrink-0 text-[13.5px] text-ink-2">指纹</span>
      <span class="font-num text-[12.5px] text-ink-3">SHA-256 {{ appState.cursorCAStatus.fingerprint }}</span>
    </div>
  </section>
</template>
