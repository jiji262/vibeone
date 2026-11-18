<script setup>
// 指南页脚:独立产品声明(G9)与完全卸载步骤。
// 证书的名字与存储位置按代码核实:CN 见 internal/certs/fingerprint.go 的 CASubjectCommonName;
// macOS 装进登录钥匙串并写 admin 域信任(internal/cursor/darwin_cert.go InstallCACert,移除时先 remove-trusted-cert -d);
// Windows 装在 Cert:\LocalMachine\Root(windows_cert.go),所以手动删除用 certlm.msc,不是 certmgr.msc。
// 授权失效时进不了 Cursor 页(路由只放行激活页),第 1 步必须给出手动删除的办法。
// 第 4 步:数据目录里的 config.yaml 与配置恢复点 config.yaml.bak-*(server/config/restore_points.go)都含 Key 明文。
// 第 5 步:界面在 WebView 存储里缓存了一份配置(含 Key,见 state/appState.js 的 localStorage 同步),
// 只删 ~/.vibeone 删不到它。macOS 路径按 bundle id(build/darwin/Info.plist);Windows 是 Wails v3
// WebviewUserDataPath 为空时的默认值 %APPDATA%\[BinaryName.exe](application_options.go)。
// 按平台分支的句子写成两条完整字面量,每条是一个 i18n 单元。
// 第 2 步指向「卸载前清理」(internal/client/restore_all.go):按快照条目还原、不看开关、不经授权闸门,
// 授权失效时从激活页打开。与 README「完全卸载」第 2 步逐字一致(onboardingCopy.test.mjs 守护)。
import { isWindows } from "@/utils/isWindows";
import { computed } from "vue";

// 终端命令不进翻译:作为 {0} 插值传入,译文里原样保留,渲染时按它切开、单独包成不折行的 <code>。
const MAC_UNTRUST_COMMAND = "security remove-trusted-cert -d ~/.vibeone/data/ca.crt";

const uninstallSteps = computed(() => [
  isWindows.value
    ? { text: "在 Cursor 页移除本机根证书。授权失效时：运行 certlm.msc，在「受信任的根证书颁发机构 › 证书」里删除 VibeOne Local Relay CA。" }
    : {
      text: `在 Cursor 页移除本机根证书。授权失效时：先在终端执行 ${MAC_UNTRUST_COMMAND} 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 VibeOne Local Relay CA。`,
      code: MAC_UNTRUST_COMMAND,
    },
  { text: "在设置页打开「VibeOne 改过的地方」，点「卸载前清理」：还原 Claude Code、Codex 与 Cursor 的改动，并关掉全部接管开关。授权失效、进不了设置页时，从激活页底部的链接打开同一个清单。" },
  { text: "退出 VibeOne。" },
  {
    text: isWindows.value
      ? "删除数据目录 %USERPROFILE%\\.vibeone，里面的 config.yaml 与配置恢复点 config.yaml.bak-* 都含\u00a0Key 明文。"
      : "删除数据目录 ~/.vibeone，里面的 config.yaml 与配置恢复点 config.yaml.bak-* 都含\u00a0Key 明文。",
  },
  {
    text: isWindows.value
      ? "删除界面缓存目录 %APPDATA%\\VibeOne.exe，里面有一份配置副本（含\u00a0Key）。"
      : "删除界面缓存目录 ~/Library/WebKit/com.vibeone.app，里面有一份配置副本（含\u00a0Key）。",
  },
]);

// 把译文按命令切成三段;译文里找不到命令(译者误改)时退回整句纯文本,不丢字。
// String() 在 computed 里求值,切换界面语言时随之重算。
function stepParts(step) {
  const text = String(step.text);
  const index = step.code ? text.indexOf(step.code) : -1;
  if (index < 0) return { before: text, code: "", after: "" };
  return { before: text.slice(0, index), code: step.code, after: text.slice(index + step.code.length) };
}

const stepRows = computed(() => uninstallSteps.value.map(stepParts));
</script>

<template>
  <footer
    id="uninstall"
    class="scroll-mt-4 grid grid-cols-1 overflow-hidden rounded-2xl border border-hairline bg-card text-[13px] leading-[1.68] text-ink-2 shadow-soft lg:grid-cols-[minmax(0,0.85fr)_minmax(0,1.35fr)]"
  >
    <div class="border-b border-hairline bg-well/25 p-6 lg:border-b-0 lg:border-r xl:p-7">
      <div class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">INDEPENDENT PRODUCT</div>
      <h3 class="mt-1 text-[15px] font-semibold text-ink">独立产品</h3>
      <p class="mt-2">VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。</p>
    </div>
    <div class="p-6 xl:p-7">
      <div class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">CLEAN UNINSTALL</div>
      <h3 class="mt-1 text-[15px] font-semibold text-ink">完全卸载</h3>
      <ol class="mt-3 divide-y divide-hairline">
        <li v-for="(row, index) in stepRows" :key="index" class="grid grid-cols-[32px_minmax(0,1fr)] items-baseline py-2.5 first:pt-0 last:pb-0">
          <span class="font-num text-[11.5px] font-semibold text-accent-ink">{{ String(index + 1).padStart(2, "0") }}</span>
          <!-- 「含」与「Key」之间是 U+00A0 不折行空格,让「（含 Key）。」成为一个整体;keep-all 让中文只在标点与空格处折行,pretty 再把前一个分句一起带下去,末行不留孤字 -->
          <span class="break-words [text-wrap:pretty] [word-break:keep-all]">{{ row.before }}<code
            v-if="row.code"
            class="whitespace-nowrap rounded-sm border border-hairline bg-well px-1.5 py-[1px] font-num text-[11.5px] text-ink"
          >{{ row.code }}</code>{{ row.after }}</span>
        </li>
      </ol>
    </div>
  </footer>
</template>
