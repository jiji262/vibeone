<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, applyCursorCAStatus, syncCursorCAStatus, toUserError } from "@/state/appState";
import { cursorCaCardModel, residueFingerprints } from "@/state/cursorCaSelectors";
import { installCursorCA, removeCursorCA } from "@/services/clientApi";
import { computed, ref } from "vue";

// emphasized:证书没装时由页面置顶，并用 warn 边框标出（accent 在侧栏表示「当前选中」，不能兼职）。
defineProps({
  emphasized: { type: Boolean, default: false },
});

const message = useMessage();
const busy = ref(false);
const model = computed(() => cursorCaCardModel(appState.cursorCAStatus));

const TONE_BADGE = { accent: "accent", warn: "warn", danger: "danger", idle: "neutral" };
const ACTION_LABEL = { install: "安装证书", reinstall: "重新安装证书", retry: "重新检测" };

const PLATFORM_WINDOWS = "windows";
const isWindowsCard = computed(() => (appState.cursorCAStatus || {}).platform === PLATFORM_WINDOWS);

// 说明写成单个 \n 字符串:i18n 静态扫描按字面量逐个切分翻译单元——
// 数组 + join("\n") 里的每个数组元素都是独立字面量，会被拆成互不相关的碎片
// (与在模板里用 <span> / {{ }} 切句子是同一类问题)，所以每个分支各自都是一个完整字符串字面量，
// 不做拼接、不做模板插值。四份文案对应 darwin/windows × 有/无残留证书，
// 平台无关的段落（尤其是「仅 *.cursor.sh」「以 CONNECT 隧道原样转发」两句）逐字保持一致——
// 这是逐句对照代码核实过的安全承诺，不是可精简的重复。
// 钥匙串/证书存储里的条目名是 VibeOne Local Relay CA（certs.CASubjectCommonName），四条文案里逐字一致。
// 代理和证书路径按归属清理，停服不动证书信任。与指南和还原确认框同步。
// Windows 真机验证清单还没勾完，所以两条 Windows 文案开头先给手动删除方法；
// 证书装在 LocalMachine\Root（windows_cert.go），对应的管理单元是 certlm.msc，不是 certmgr.msc。
// macOS 手动删除必须两步，与指南页脚「完全卸载」第 1 步一致：证书装在登录钥匙串、信任写在 admin 域
// (darwin_cert.go InstallCACert 的 add-trusted-cert -d)，只在钥匙串里删证书会留下孤儿信任条目
// (RemoveCACertByFingerprint 的注释)；remove-trusted-cert 只接受证书文件路径，本机 CA 即 ~/.vibeone/data/ca.crt。
// 「撤销」段与移除确认只说「不再经过本机中继」：「直连官方」要等真机验证（报告 §6），
// 且已开着的 Cursor 要重开才读到清掉的设置，不能说「立即」。
const SAFETY_NOTICE_DARWIN = "Grok Build 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，VibeOne 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Grok Build 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— VibeOne 只能看到目标主机名和字节数，看不到内容。\n\n会改动什么：不修改操作系统的全局代理设置。VibeOne 会写入 Grok Build 的 5 个代理项。遇到冲突会保留原设置并停止写入。停止服务时，只有代理仍指向本机中继，才会移除与写入值相符的项。Grok Build 的登录缓存会被改写：中继期间 Grok Build 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Grok Build 的付费权益；Grok Build 的功能开关缓存也会换成本机的一份。停止服务后两者都恢复原样，完全退出并重开 Grok Build 后生效。macOS 上还会设置用户级环境变量 NODE_EXTRA_CA_CERTS。本次登录后新启动的 Node 应用可能读取该变量。已有的其他证书路径会保留，停止服务时只清除仍指向 VibeOne 证书的值。停止服务不会移除证书，要移除请点「移除证书」。注意 Grok Build 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 ~/.vibeone/data/ca.key（文件权限 600），不随安装包分发、不上传。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。\n\n撤销：随时点「移除证书」。要手动删除：先在终端执行 security remove-trusted-cert -d ~/.vibeone/data/ca.crt 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 VibeOne Local Relay CA。移除后 Grok Build 不再经过本机中继。";

const SAFETY_NOTICE_DARWIN_WITH_RESIDUE = "Grok Build 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，VibeOne 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Grok Build 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— VibeOne 只能看到目标主机名和字节数，看不到内容。\n\n会改动什么：不修改操作系统的全局代理设置。VibeOne 会写入 Grok Build 的 5 个代理项。遇到冲突会保留原设置并停止写入。停止服务时，只有代理仍指向本机中继，才会移除与写入值相符的项。Grok Build 的登录缓存会被改写：中继期间 Grok Build 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Grok Build 的付费权益；Grok Build 的功能开关缓存也会换成本机的一份。停止服务后两者都恢复原样，完全退出并重开 Grok Build 后生效。macOS 上还会设置用户级环境变量 NODE_EXTRA_CA_CERTS。本次登录后新启动的 Node 应用可能读取该变量。已有的其他证书路径会保留，停止服务时只清除仍指向 VibeOne 证书的值。停止服务不会移除证书，要移除请点「移除证书」。注意 Grok Build 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 ~/.vibeone/data/ca.key（文件权限 600），不随安装包分发、不上传。\n\n授权预告：检测到残留证书，本次会先清理再安装。macOS 上清理与安装可能连续弹出多次系统授权确认（每张证书各一次，系统限制无法合并）。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。\n\n撤销：随时点「移除证书」。要手动删除：先在终端执行 security remove-trusted-cert -d ~/.vibeone/data/ca.crt 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 VibeOne Local Relay CA。移除后 Grok Build 不再经过本机中继。";

const SAFETY_NOTICE_WINDOWS = "Windows 上的证书安装还是 Beta。如需手动删除：运行 certlm.msc，在「受信任的根证书颁发机构 › 证书」里删除 VibeOne Local Relay CA。\n\nGrok Build 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，VibeOne 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Grok Build 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— VibeOne 只能看到目标主机名和字节数，看不到内容。\n\n会改动什么：不修改操作系统的全局代理设置。VibeOne 会写入 Grok Build 的 5 个代理项。遇到冲突会保留原设置并停止写入。停止服务时，只有代理仍指向本机中继，才会移除与写入值相符的项。Grok Build 的登录缓存会被改写：中继期间 Grok Build 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Grok Build 的付费权益；Grok Build 的功能开关缓存也会换成本机的一份。停止服务后两者都恢复原样，完全退出并重开 Grok Build 后生效。停止服务不会移除证书，要移除请点「移除证书」。注意 Grok Build 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 %USERPROFILE%\\.vibeone\\data\\ca.key（文件权限 600），不随安装包分发、不上传。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；证书装进本机 Root 证书存储 —— 影响这台电脑的所有用户，安装与移除都需要管理员授权（UAC）。\n\n撤销：随时点「移除证书」，或按开头的方法在 certlm.msc 里手动删除。移除后 Grok Build 不再经过本机中继。";

const SAFETY_NOTICE_WINDOWS_WITH_RESIDUE = "Windows 上的证书安装还是 Beta。如需手动删除：运行 certlm.msc，在「受信任的根证书颁发机构 › 证书」里删除 VibeOne Local Relay CA。\n\nGrok Build 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，VibeOne 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。\n\n只解密哪些流量：仅 *.cursor.sh（任意子域）。Grok Build 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— VibeOne 只能看到目标主机名和字节数，看不到内容。\n\n会改动什么：不修改操作系统的全局代理设置。VibeOne 会写入 Grok Build 的 5 个代理项。遇到冲突会保留原设置并停止写入。停止服务时，只有代理仍指向本机中继，才会移除与写入值相符的项。Grok Build 的登录缓存会被改写：中继期间 Grok Build 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Grok Build 的付费权益；Grok Build 的功能开关缓存也会换成本机的一份。停止服务后两者都恢复原样，完全退出并重开 Grok Build 后生效。停止服务不会移除证书，要移除请点「移除证书」。注意 Grok Build 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。\n\n这张证书：每台设备首次使用时独立生成，私钥只存在 %USERPROFILE%\\.vibeone\\data\\ca.key（文件权限 600），不随安装包分发、不上传。\n\n授权预告：检测到残留证书，本次会先清理再安装。Windows 上清理与安装合并成一次管理员授权（UAC）。\n\n能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；证书装进本机 Root 证书存储 —— 影响这台电脑的所有用户，安装与移除都需要管理员授权（UAC）。\n\n撤销：随时点「移除证书」，或按开头的方法在 certlm.msc 里手动删除。移除后 Grok Build 不再经过本机中继。";

// 移除确认文案同样分平台：darwin 的登录钥匙串写入不弹系统级管理员授权，
// Windows 的 Root 存储写入必须提权，缺了这句用户会被 UAC 弹窗打个措手不及。
const REMOVE_CONFIRM_DARWIN = "移除后 Grok Build 不再经过本机中继，Claude Code / Codex 不受影响。\n\n随时可以重新安装。";
const REMOVE_CONFIRM_WINDOWS = "移除后 Grok Build 不再经过本机中继，Claude Code / Codex 不受影响。\n\n会弹出管理员授权（UAC）。\n\n随时可以重新安装。";

// needs_attention 内联提示：会不会连续弹多次系统授权，两个平台口径不同——
// Windows 一次批量提权就能清完全部残留，macOS 的钥匙串命令一次只接受一张证书，
// 残留不止一张就会连续弹好几次。判据用去重后的残留数量（residueFingerprints），
// 其中的去重是防御性的：当前两张历史共享 CA 的 CN 与本机 CA 不同，落不进 orphans，
// 两条来源实际不会重叠（见 cursorCaSelectors.js 的说明）。
const RESIDUE_NOTICE_SINGLE = "重新安装会先清理它们，再装当前证书。会请求一次系统授权。";
const RESIDUE_NOTICE_MULTIPLE = "重新安装会先清理它们，再装当前证书。macOS 上可能连续请求多次系统授权（残留证书各一次）。";

// 装完证书还差一步：Cursor 只在进程启动时读 settings.json 与 NODE_EXTRA_CA_CERTS，
// 已经开着的那个 Cursor 读不到我们刚写的东西。这一步用弹窗说而不是 toast——
// toast 几秒就消失，而漏了这步的表现是「装了证书模型还是没出现」，用户无从归因。
const RESTART_NOTICE_DARWIN = "证书已装好，但 Grok Build 只在启动时读取配置，现在开着的这个读不到。\n\n请按 ⌘Q 完全退出 Grok Build（只关窗口不算），再重新打开——你接入的模型才会出现在模型列表里。";
const RESTART_NOTICE_WINDOWS = "证书已装好，但 Grok Build 只在启动时读取配置，现在开着的这个读不到。\n\n请关掉 Grok Build 的全部窗口彻底退出，再重新打开——你接入的模型才会出现在模型列表里。";

function restartNoticeFor(status) {
  return (status || {}).platform === PLATFORM_WINDOWS ? RESTART_NOTICE_WINDOWS : RESTART_NOTICE_DARWIN;
}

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

// 返回是否成功：安装分支要在成功后接一个弹窗，失败时不能弹。
// successText 为空表示收尾交给调用方，不再补 toast。
async function run(action, successText, failTitle, requiresTrust = false) {
  busy.value = true;
  try {
    const status = await action();
    if (status) {
      // 安装/移除已在后端重新探测，直接使用返回值，不再丢弃它另查一次旧状态。
      applyCursorCAStatus(status);
    } else {
      const result = await syncCursorCAStatus();
      if (!result.ok) throw new Error(result.error);
    }
    if (appState.cursorCAStatus.probeFailed) {
      throw new Error(appState.cursorCAStatus.lastError || "证书状态探测失败。");
    }
    if (requiresTrust && !appState.cursorCAStatus.trusted) {
      throw new Error("安装后未检测到当前证书，请重新安装。");
    }
    if (requiresTrust && status?.lastError) {
      await showModal({
        title: "证书已安装，Grok Build 接管未完成",
        content: status.lastError,
        showCancel: false,
      });
      return false;
    }
    if (successText) message.success(successText);
    return true;
  } catch (error) {
    await syncCursorCAStatus();
    await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
    return false;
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
    title: "安装本机根证书",
    kicker: "需要系统授权",
    content: safetyNoticeFor(appState.cursorCAStatus),
    confirmText: "我已了解，继续安装",
  });
  if (!confirmed) return;
  if (!(await run(installCursorCA, "", "安装证书失败", true))) return;
  await showModal({
    title: "证书已安装，还差最后一步",
    kicker: "重开 Grok Build",
    content: restartNoticeFor(appState.cursorCAStatus),
    confirmText: "知道了",
    showCancel: false,
  });
}

async function handleRemove() {
  const confirmed = await showModal({
    title: "移除本机根证书",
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
  <!-- 强调态用均匀 1px warn 实线边框提示，避免粗彩边在圆角处形成色带阴影 -->
  <section
    class="flex flex-col overflow-hidden rounded-2xl border bg-card shadow-soft"
    :class="emphasized ? 'border-warn/55' : 'border-hairline'"
  >
    <div class="flex flex-wrap items-center gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="icon-[mdi--shield-check-outline] text-[18px] text-accent-ink" aria-hidden="true"></span>
      <h3 class="text-[15.5px] font-semibold">本机根证书</h3>
      <Badge v-if="isWindowsCard" :dot="false" size="sm">Beta</Badge>
      <Badge :tone="TONE_BADGE[model.tone]" size="sm">{{ model.title }}</Badge>
      <div class="ml-auto flex items-center gap-2">
        <Button
          v-if="model.primaryAction"
          :variant="emphasized ? 'primary' : 'secondary'"
          size="sm"
          :disabled="busy"
          @click="handlePrimary"
        >{{ busy ? "处理中..." : ACTION_LABEL[model.primaryAction] }}</Button>
        <Button v-if="model.canRemove" variant="text" size="sm" :disabled="busy" @click="handleRemove">移除证书</Button>
      </div>
    </div>

    <div class="flex flex-col gap-3.5 px-6 py-5">
      <p v-if="model.detail" class="text-[13.5px] leading-[1.65] text-ink-2">{{ model.detail }}</p>

      <div
        v-if="model.state === 'needs_attention'"
        class="rounded-xl border border-warn/40 bg-warn-tint px-4 py-3"
      >
        <div class="text-[12.5px] font-semibold text-warn-ink">检测到残留证书</div>
        <div class="mt-0.5 text-[12px] leading-5 text-warn-ink">{{ residueNoticeFor(appState.cursorCAStatus) }}</div>
      </div>

      <div v-if="appState.cursorCAStatus?.fingerprint" class="flex flex-wrap items-center gap-3 rounded-xl border border-hairline bg-well px-4 py-2.5">
        <span class="shrink-0 font-num text-[11.5px] font-semibold tracking-[0.08em] text-ink-3">指纹</span>
        <span class="break-all font-num text-[12px] text-ink-2">SHA-256 {{ appState.cursorCAStatus.fingerprint }}</span>
      </div>
    </div>
  </section>
</template>
