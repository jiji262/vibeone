<script setup>
// 联网清单(报告 §5):VibeOne 会联网的场景逐条列出,四列「目的地 / 什么时候 / 发送什么 / 能否关闭」。
// 不写「只在 N 种情况下联网」这种把话说死的句子;只写今天代码成立的事——
// 18082 的用量接收默认关闭,可在设置页「用量」的「实时用量统计」关闭(UsageSettingsSection.vue)。
// OTel 两行按代码核实:Codex 的 overlay 生效期间强制 log_user_prompt = false(internal/usage/overlay/codex.go),
// 但用户用命令行 -c 或 profile 自己打开时仍会记录并被转发,所以不写「不含提示词原文」;
// 工具参数来自 Claude 侧 OTEL_LOG_TOOL_DETAILS 与 Codex 的工具调用事件;
// 用户原来配置过的导出地址会被冻结成快照、收到的数据原样转发过去(internal/usage/runtime/exporter_snapshot*.go)。
// 授权服务器收到的 device.os 是「系统-架构」(internal/license/manager.go Activate)。
// 引用的界面名以代码为准:本机 Codex 渠道叫「本机 Codex 账号」(LocalAccountCard);
// 价格表检查(CheckUsagePriceCatalogUpdate)在设置页「用量」手动触发,访问 api.github.com 与 GitHub release 资源,
// 所以 GitHub 行写「检查更新」与「检查价格表」两个入口。
// 社区价格表(internal/usage/pricing/community_fetch.go)由定价维护 hook 拉取,地址写死、走 netproxy、只带通用 UA;
// 成功后每天最多一次,失败(连不上或没通过校验)不记成功时间,每小时检查时会再拉,所以写明失败后每小时最多重试一次(community_refresh.go)。
// host 单独一行等宽显示;没有中文名的目的地(域名本身就是名字)只填 host。
// 出站代理设置(手动 / 直连)只作用于经 internal/netproxy 的出站;Cursor 非白名单的 CONNECT 直通走 goproxy 的 ConnectDial,三种模式都管不到它。
const ROWS = [
  {
    key: "provider",
    dest: "你配置的渠道",
    when: "每次模型请求；拉取模型列表和测速时",
    sends: "请求内容 + 你的 API Key",
    off: "不能（这是核心功能）",
  },
  {
    key: "search",
    dest: "百度，失败时换 DuckDuckGo",
    when: "Cursor Agent 调用联网搜索时",
    sends: "模型生成的搜索词（可能带代码标识符或项目名）",
    off: "目前不能",
  },
  {
    key: "fetch",
    dest: "目标网址",
    when: "Cursor Agent 抓取网页时",
    sends: "对目标 URL 的普通 GET 请求",
    off: "目前不能",
  },
  {
    key: "cursor",
    dest: "Cursor 官方",
    host: "*.cursor.sh",
    when: "Tab 补全、提交信息生成等不经过渠道的请求",
    sends: "Cursor 原有的请求，但 Authorization 换成本机占位 token",
    off: "关掉 Cursor 接入即可",
  },
  {
    key: "cursor-account",
    host: "api2.cursor.sh",
    when: "在「Cursor 账号」卡里登录后，插件、Skills、MCP 的请求",
    sends: "你的 Cursor 账号凭据",
    off: "不登录就不会发",
  },
  {
    key: "chatgpt",
    host: "chatgpt.com",
    when: "使用「本机 Codex 账号」渠道（实验）时",
    sends: "本机 Codex 的 OAuth 凭据与请求",
    off: "不启用这个渠道就不会发",
  },
  {
    key: "license",
    dest: "授权服务器",
    when: "激活、每次启动、定期校验",
    sends: "激活码或授权凭据、设备标识、设备名、系统与架构、应用版本；服务器能看到你的 IP。服务器可以下发公告、要求升级、停用授权。",
    off: "不能（这是授权制的前提）",
  },
  {
    key: "github",
    dest: "GitHub",
    when: "你点「检查更新」或「检查价格表」时",
    sends: "普通下载请求",
    off: "不点就不会发",
  },
  {
    key: "community-prices",
    dest: "GitHub",
    host: "raw.githubusercontent.com",
    when: "自动更新社区价格打开时（默认打开）每天最多一次，失败后每小时最多重试一次；你点「立即更新」时",
    sends: "下载 LiteLLM 社区价格表的普通请求，不带应用版本与设备信息",
    off: "可以：在「设置 › 用量」关闭「自动更新社区价格」",
  },
  {
    key: "otel",
    dest: "本机",
    host: "127.0.0.1:18082",
    when: "实时用量统计开启时，Claude Code / Codex 将数据发送到本机（默认关闭）",
    sends: "用量指标与工具调用细节，可能含工具参数（例如命令和文件路径），Codex 还可能带上工具输出片段。为此 VibeOne 会在它们的配置里写入导出设置。",
    off: "可以：在「设置 › 用量」关闭「实时用量统计」",
  },
  {
    key: "otel-forward",
    dest: "你原来配置的 OTel 导出地址",
    when: "你在 Claude Code 或 Codex 里自己配置过 OTel 导出地址时",
    sends: "上一行收到的数据，原样转发。VibeOne 写入的设置不会让 Claude Code 或 Codex 记录提示词原文；如果你在别处（例如环境变量、项目设置或命令行参数）自己打开了提示词记录，提示词原文也会被接收并转发。",
    off: "可以：在「设置 › 用量」关闭「实时用量统计」",
  },
];

const CELL = "px-4 py-3 align-top";
</script>

<template>
  <section id="network" class="scroll-mt-4 overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex flex-wrap items-baseline justify-between gap-2 border-b border-hairline bg-well/40 px-6 py-4 xl:px-8">
      <div>
        <div class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">03 · NETWORK AUDIT</div>
        <h2 class="mt-0.5 text-[18px] font-semibold tracking-[-0.01em] text-ink">联网清单</h2>
      </div>
      <p class="text-[13px] leading-[1.6] text-ink-2">下面列出 VibeOne 会联网的场景。</p>
    </div>
    <!-- 窄窗口下四列挤不下时横向滚动,不把「什么时候」压成一字一行 -->
    <div class="overflow-x-auto">
      <table class="w-full min-w-[620px] table-fixed border-collapse text-left text-[13px] leading-[1.6]">
        <colgroup>
          <col class="w-[21%]" />
          <col class="w-[22%]" />
          <col class="w-[35%]" />
          <col class="w-[22%]" />
        </colgroup>
        <thead>
          <tr class="border-b border-hairline bg-well/55 text-[12px] text-ink-2">
            <th scope="col" class="px-4 py-3 pl-6 font-semibold xl:pl-8">目的地</th>
            <th scope="col" class="px-4 py-3 font-semibold">什么时候</th>
            <th scope="col" class="px-4 py-3 font-semibold">发送什么</th>
            <th scope="col" class="px-4 py-3 pr-6 font-semibold xl:pr-8">能否关闭</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-hairline">
          <tr v-for="row in ROWS" :key="row.key" class="transition-colors hover:bg-well/40">
            <th scope="row" :class="CELL" class="pl-6 font-semibold text-ink xl:pl-8">
              <div v-if="row.dest">{{ row.dest }}</div>
              <div
                v-if="row.host"
                class="break-all font-num text-[11.5px]"
                :class="row.dest ? 'mt-0.5 font-normal text-ink-2' : 'font-medium text-ink'"
              >
                {{ row.host }}
              </div>
            </th>
            <td :class="CELL" class="text-ink">{{ row.when }}</td>
            <td :class="CELL" class="text-ink-2">{{ row.sends }}</td>
            <td class="px-4 py-3 pr-6 align-top text-ink-2 xl:pr-8">{{ row.off }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="border-t border-hairline bg-well/40 px-6 py-4 xl:px-8">
      <p class="text-[12.5px] leading-[1.65] text-ink-2">
        设置页「网络」里的出站代理作用于 VibeOne 自己发出的请求：渠道请求（含本机 Codex 账号）、模型列表与测速、联网搜索与网页抓取、转发给 Cursor 官方的请求、Cursor 账号的请求、授权校验、检查更新与检查价格表、拉取社区价格表，以及转发到你原来配置的 OTel 导出地址。选「手动」时经由你填写的代理，选「直连」时一律直连，环境变量与系统里的代理都不用。本机地址始终直连；Cursor 未被本机接管、直接放行的连接不受这项设置影响。
      </p>
    </div>
  </section>
</template>
