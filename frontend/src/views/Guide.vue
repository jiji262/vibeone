<script setup>
// 指南页:怎么接入、会改动什么、联网去哪。
// 分路区的步骤、「会改动什么」与完成判定全部来自 state/onboarding.js,和中继页「开始使用」清单共用,
// 这里只负责排版;文案只写今天代码成立的事(报告 §4.2、§8.3)。
import ToolPathSteps from "@/components/onboarding/ToolPathSteps.vue";
import NetworkList from "@/components/guide/NetworkList.vue";
import GuideFooter from "@/components/guide/GuideFooter.vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import relayToolsArt from "@/assets/illustrations/relay-tools.png";
import keyStaysLocalArt from "@/assets/illustrations/key-stays-local.png";
import configBackupArt from "@/assets/illustrations/config-backup.png";
import modelsArt from "@/assets/illustrations/models.png";
import { appState } from "@/state/appState";
import { CLIENT_CODEX } from "@/state/clientBindings";
import { ONBOARDING_TOOLS, onboardingSnapshot, readChecklistPrefs, toolChanges } from "@/state/onboarding";
import { UI_CLIENT_CURSOR } from "@/state/uiClients";
import { isWindows } from "@/utils/isWindows";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

// H2 是单个 i18n 单元;「Claude Code」中间用 U+00A0,不在两词之间折行。
const HERO_TITLE = "你的渠道，接入 Cursor、Claude\u00a0Code 和 Codex";

const hasProviders = computed(() => appState.providers.length > 0);
const toolsRef = ref(null);

function handleHeroAction() {
  if (!hasProviders.value) {
    router.push("/models?edit=-1");
    return;
  }
  toolsRef.value?.scrollIntoView({ behavior: "smooth", block: "start" });
}

// 页签经 ?tab= 深链;路由复用同一组件,query 变化不重跑 setup,外部导航靠 watch 同步。
function tabFromQuery(value) {
  return ONBOARDING_TOOLS.includes(value) ? value : UI_CLIENT_CURSOR;
}
const tab = ref(tabFromQuery(route.query.tab));
watch(() => route.query.tab, (value) => {
  tab.value = tabFromQuery(value);
});
function setTab(next) {
  if (tab.value === next) return;
  tab.value = next;
  void router.replace({ query: { ...route.query, tab: next } });
}

const toolOptions = ONBOARDING_TOOLS.map((id) => ({
  label: CLIENT_META[id].name,
  value: id,
  badge: id === CLIENT_CODEX ? "Beta" : undefined,
}));

// Cursor 的「重开 / 选模型」无法探测,只认中继页清单里用户手动确认过的记录(只存前端 localStorage)。
// 与 StartChecklist 同一守卫:隐私模式等环境下读 window.localStorage 本身就会抛错,拿不到就当没有存储。
function checklistStorage() {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}
const prefs = readChecklistPrefs(checklistStorage());
// 快照由 onboarding.js 统一拼,与中继页清单、「已接入」计数同一口径。
const snapshot = computed(() => onboardingSnapshot(appState, prefs));

// 无标题的一条是结语(没改什么 / 怎么恢复),排在清单之后单独成段,不画成空标题的一行。
const changes = computed(() => toolChanges(tab.value, { isWindows: isWindows.value }));
const listedChanges = computed(() => changes.value.filter((change) => String(change.title)));
const closingChanges = computed(() => changes.value.filter((change) => !String(change.title)));
const showBackupArt = computed(() => tab.value !== UI_CLIENT_CURSOR);

// 只有纯路径标题(不含空格,如 ~/.codex/auth.json)才整行等宽;「~/.codex/config.toml 的 [otel] 段（与接管无关）」
// 这种带中文说明的标题按正文字体排。
function isPathTitle(title) {
  return /^~\/\S+$/.test(String(title));
}

// 卡 2 不放插画:证书插画依赖「授权失效后也能在应用内移除证书」(C4)落地。
// 先用中性线性图标占住同高的 well,三张卡的标题才对齐。
const trustCards = computed(() => [
  {
    key: "key",
    art: keyStaysLocalArt,
    alt: "本机抽屉里放着一把钥匙，授权服务器和钥匙之间没有连线",
    title: "Key 只存在这台电脑上",
    body: "API Key 保存在本机 ~/.vibeone/config.yaml（仅本人可读），只随模型请求发给你配置的渠道。VibeOne 的授权服务器负责激活、定期校验和停用授权，不接收 Key，也不接收对话内容。界面还会在本机的 WebView 存储里缓存一份配置。完整去向见下方「联网清单」。",
  },
  {
    key: "patch",
    icon: "icon-[mdi--file-document-check-outline]",
    title: "不 patch Cursor，改了什么都列在这里",
    body: isWindows.value
      ? "不改 Cursor 的程序文件，也不装插件。接入 Cursor 会改动本机根证书、Cursor 设置里的 5 个代理项、Cursor 的登录缓存。每一项的细节在上方 Cursor 页签的「会改动什么」里。"
      : "不改 Cursor 的程序文件，也不装插件。接入 Cursor 会改动本机根证书、Cursor 设置里的 5 个代理项、Cursor 的登录缓存，以及用户级环境变量 NODE_EXTRA_CA_CERTS。每一项的细节在上方 Cursor 页签的「会改动什么」里。",
  },
  {
    key: "protocol",
    art: modelsArt,
    alt: "形状各异的插口与插头，表示按协议匹配渠道",
    title: "按协议接你自己的渠道",
    body: "支持 OpenAI 兼容与 Anthropic 两种协议，官方 API、OpenRouter、中转站、自建网关都能接。Cursor 两种都能用；Claude Code 只用 Anthropic 协议渠道，Codex 只用 OpenAI 兼容渠道。",
  },
]);

// 能力三格:能跳转的整格是 <button>,托盘不是页面,那一格只做说明、不可点。
const tiles = [
  {
    key: "usage",
    icon: "icon-[mdi--chart-box-outline]",
    title: "用量",
    body: "扫描 Claude Code、Codex 在这台电脑上的历史记录，按模型和项目估算 token 与费用。Cursor 的用量在 Cursor 页单独统计。",
    to: "/usage",
  },
  {
    key: "speed",
    icon: "icon-[mdi--speedometer]",
    title: "模型测速",
    body: "给每个模型发一条测试请求，看首字延迟和每秒输出多少 token，顺便确认渠道能正常响应。",
    to: "/models",
  },
  {
    key: "tray",
    icon: "icon-[mdi--swap-horizontal]",
    title: "托盘换渠道",
    body: "Claude Code、Codex 的主渠道可以在托盘菜单里直接切换，下一条请求就生效。",
    to: "",
  },
];
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto px-6 xl:px-10 [&>*]:shrink-0">
    <header class="pb-5 pt-[26px]">
      <h1 class="text-[26px] font-semibold tracking-[-0.02em]">指南</h1>
      <p class="mt-[5px] text-[14px] text-ink-2">怎么接入、会改动什么、联网去哪</p>
    </header>

    <div class="flex flex-col gap-[18px] pb-9">
      <!-- hero:窄于 xl 时图落到文字下方,否则标题列会被挤到每行三四个字 -->
      <section class="flex flex-col bg-card shadow-card xl:flex-row">
        <div class="min-w-0 flex-1 px-10 pb-10 pt-[38px]">
          <div class="font-num text-[11.5px] font-medium tracking-[0.16em] text-accent-ink">LOCAL RELAY</div>
          <h2 class="mt-3.5 max-w-[440px] text-balance text-[30px] font-semibold leading-[1.25] tracking-[-0.02em]">
            {{ HERO_TITLE }}
          </h2>
          <p class="mt-4 max-w-[460px] text-[15px] leading-[1.75] text-ink-2 [text-wrap:pretty]">
            在「模型」页添加渠道（Provider）。Cursor 通过本机代理和一张本机根证书接入；Claude Code 与 Codex 通过改写各自的配置文件接入，按协议选用渠道。模型请求从这台电脑直接发往你选的渠道，不经过 VibeOne 的服务器。
          </p>
          <Button :variant="hasProviders ? 'secondary' : 'primary'" size="lg" class="mt-6" @click="handleHeroAction">
            <template v-if="hasProviders">看各工具怎么接</template>
            <template v-else>添加第一个渠道</template>
            <span
              :class="hasProviders ? 'icon-[mdi--arrow-down]' : 'icon-[mdi--arrow-right]'"
              class="text-[16px]"
              aria-hidden="true"
            ></span>
          </Button>
        </div>
        <div
          class="flex items-center justify-center border-t border-hairline bg-well px-6 py-7 xl:w-[48%] xl:shrink-0 xl:border-l xl:border-t-0"
        >
          <img
            :src="relayToolsArt"
            alt="三个编程工具经本机中继连到多个渠道的示意图"
            class="atr-art w-full min-w-[360px] max-w-[560px]"
          />
        </div>
      </section>

      <!-- 分路区:三个工具走的路不同,按页签分开讲 -->
      <section ref="toolsRef" class="scroll-mt-4 bg-card px-6 pb-7 pt-[26px] shadow-card xl:px-8">
        <div class="flex flex-wrap items-end justify-between gap-x-7 gap-y-3.5">
          <h2 class="text-[19px] font-semibold tracking-[-0.01em]">接入你的工具</h2>
          <SegmentedControl :model-value="tab" :options="toolOptions" aria-label="选择编程工具" @update:model-value="setTab" />
        </div>
        <div class="mt-6 grid grid-cols-1 items-start gap-8 xl:grid-cols-[minmax(0,1.32fr)_minmax(0,1fr)]">
          <ToolPathSteps :tool="tab" :snapshot="snapshot" variant="full" :is-windows="isWindows" />
          <aside class="bg-well px-[22px] pb-[22px] pt-5">
            <div class="flex items-start justify-between gap-4">
              <h3 class="text-[15.5px] font-semibold">会改动什么</h3>
              <img
                v-if="showBackupArt"
                :src="configBackupArt"
                alt="一份配置文件和它的备份副本"
                class="atr-art -mt-1 w-[160px] shrink-0"
              />
            </div>
            <dl class="mt-3.5">
              <div v-for="(change, index) in listedChanges" :key="index" class="border-t border-hairline-strong py-3">
                <dt class="font-semibold" :class="isPathTitle(change.title) ? 'font-num text-[12.5px]' : 'text-[13.5px]'">
                  {{ change.title }}
                </dt>
                <dd class="mt-1 text-[13px] leading-[1.6] text-ink-2 [text-wrap:pretty]">{{ change.body }}</dd>
              </div>
            </dl>
            <p
              v-for="(change, index) in closingChanges"
              :key="`closing-${index}`"
              class="border-t border-hairline-strong pt-3 text-[13px] leading-[1.6] text-ink-2 [text-wrap:pretty]"
            >
              {{ change.body }}
            </p>
          </aside>
        </div>
      </section>

      <!-- 信任卡:插画放在 well 凹槽里;窄于 xl 时改成左图右文的单列,免得三列把图挤出卡片 -->
      <div class="grid grid-cols-1 gap-4 xl:grid-cols-3">
        <article
          v-for="card in trustCards"
          :key="card.key"
          class="flex gap-6 bg-card px-[26px] pb-[26px] pt-6 shadow-card xl:flex-col xl:gap-[18px]"
        >
          <!-- 与分路区配图同一个 well 色;没有插画的卡放中性线性图标,well 照样同高 -->
          <div class="grid h-[168px] w-[232px] shrink-0 place-items-center bg-well xl:w-auto">
            <img v-if="card.art" :src="card.art" :alt="String(card.alt)" class="atr-art w-[200px]" />
            <span v-else :class="card.icon" class="text-[48px] text-ink-2" aria-hidden="true"></span>
          </div>
          <div class="min-w-0">
            <!-- 标题只在空格与标点处断行,避免「改 / 了」这种把词拆开的折行 -->
            <h3 class="text-balance break-keep text-[16.5px] font-semibold leading-[1.4] [overflow-wrap:anywhere]">{{ card.title }}</h3>
            <p class="mt-[7px] text-[13.5px] leading-[1.68] text-ink-2 [text-wrap:pretty]">{{ card.body }}</p>
          </div>
        </article>
      </div>

      <NetworkList />

      <section class="mt-1.5">
        <h2 class="text-[19px] font-semibold tracking-[-0.01em]">接好之后</h2>
        <div class="mt-3.5 grid grid-cols-1 gap-4 md:grid-cols-3">
          <component
            :is="tile.to ? 'button' : 'div'"
            v-for="tile in tiles"
            :key="tile.key"
            :type="tile.to ? 'button' : undefined"
            class="flex flex-col gap-2.5 bg-card px-[22px] pb-[22px] pt-5 text-left shadow-card"
            :class="tile.to ? 'outline-none transition-colors hover:bg-well-2 focus-visible:shadow-ring' : ''"
            @click="tile.to && router.push(tile.to)"
          >
            <span class="mb-1 grid size-10 place-items-center bg-well text-ink-1">
              <span :class="tile.icon" class="text-[22px]" aria-hidden="true"></span>
            </span>
            <span class="text-[15.5px] font-semibold">{{ tile.title }}</span>
            <span class="text-[13px] leading-[1.62] text-ink-2 [text-wrap:pretty]">{{ tile.body }}</span>
          </component>
        </div>
      </section>

      <GuideFooter class="mt-2.5" />
    </div>
  </div>
</template>
