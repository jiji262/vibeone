<script setup>
import Button from "@/components/ui/Button.vue";
import artHero from "@/assets/illustrations/hero.png";
import artByok from "@/assets/illustrations/byok.png";
import artModels from "@/assets/illustrations/models.png";
import artNoPatch from "@/assets/illustrations/nopatch.png";
import artHow from "@/assets/illustrations/how.png";
import artStep1 from "@/assets/illustrations/step1.png";
import artStep2 from "@/assets/illustrations/step2.png";
import artStep3 from "@/assets/illustrations/step3.png";
import { useRouter } from "vue-router";

const router = useRouter();

// 核心差异：三张并列卡片，回答「凭什么用它」。插画只做示意，文字全部走 i18n。
const highlights = [
  {
    n: "A",
    art: artByok,
    alt: "一把钥匙连着一只计费表的手绘线条图",
    title: "无订阅 · BYOK",
    tagline: "Bring Your Own Key",
    body: "用你自己的 API Key 直接向模型厂商按量付费，不必为 Cursor 会员的模型额度重复买单。用多少花多少，账单在厂商控制台可查。",
  },
  {
    n: "B",
    art: artModels,
    alt: "一块接线面板上插着几根不同形状插头的手绘线条图",
    title: "模型自选",
    tagline: "Claude · OpenAI · DeepSeek",
    body: "任何 OpenAI 兼容或 Anthropic 协议的渠道都能接入。一份连接信息可挂多个模型，勾选后自动出现在 Cursor 的模型列表里。",
  },
  {
    n: "C",
    art: artNoPatch,
    alt: "一个未拆封的纸箱旁边放着没用上的螺丝刀和钳子的手绘线条图",
    title: "零补丁 · 可还原",
    tagline: "No patch, fully reversible",
    body: "不改 Cursor 安装目录、不打二进制补丁、不 hook 进程，所以 Cursor 升级不会让它失效。运行时只改 Cursor 的用户配置并在本机装一张 CA 证书，停止服务即一键清除。",
  },
];

// 工作原理图下方的三段注解，对应插画里「电脑 — 中继盒 — 云」三个位置。
const pipelineNodes = [
  { n: "A · CLIENT", title: "Cursor", body: "安装目录不动，只改用户配置" },
  { n: "B · HUB", title: "本地代理", body: "跑在 127.0.0.1，密钥不出本机" },
  { n: "C · UPSTREAM", title: "你的 Provider", body: "你自己的账号与 API Key" },
];

// 功能清单：按「配置 → 验证 → 观测 → 兜底」的顺序排。
const capabilities = [
  {
    icon: "icon-[mdi--layers-outline]",
    title: "Provider / 模型二层配置",
    body: "一份 Base URL 加 API Key 接入多个模型渠道，支持从 /v1/models 自动拉取模型列表。",
  },
  {
    icon: "icon-[mdi--tune-variant]",
    title: "逐模型调参",
    body: "推理强度、上下文窗口、最大输出，按模型单独设定，互不影响。",
  },
  {
    icon: "icon-[mdi--flash]",
    title: "连通性测速",
    body: "单模型、单 Provider 或全部批量测试，接入前先确认渠道真的可用。",
  },
  {
    icon: "icon-[mdi--chart-box-outline]",
    title: "会话统计",
    body: "缓存命中率、对话轮次、Token 消耗与费用估算，一屏看完。",
  },
  {
    icon: "icon-[mdi--swap-horizontal]",
    title: "直连模式旁路",
    body: "一个开关切回 Cursor 官方上游，排查问题时不用卸载或改配置。",
  },
  {
    icon: "icon-[mdi--console]",
    title: "CLI 与界面",
    body: "cursor-agent CLI 同样经本地代理转发；纸墨双主题，四种界面语言。",
  },
];

// 三步上手：前两步给按钮直接跳到对应页面，第三步在 Cursor 内完成。
const steps = [
  {
    n: "01",
    art: artStep1,
    alt: "一只手往盒子的卡槽里插卡的手绘线条图",
    title: "添加 Provider",
    body: "填写 Base URL 和 API Key，拉取模型列表后勾选要在 Cursor 里用的模型。",
    action: { label: "去配置模型", path: "/model-config" },
  },
  {
    n: "02",
    art: artStep2,
    alt: "手指按下盒子上的圆形开关、盒子发出信号波的手绘线条图",
    title: "启动本地服务",
    body: "回到总览点「启动服务」，本地代理会监听本机端口并接管 Cursor 的模型请求。",
    action: { label: "回到总览", path: "/" },
  },
  {
    n: "03",
    art: artStep3,
    alt: "一个下拉列表中某一项被打勾选中的手绘线条图",
    title: "在 Cursor 里选模型",
    body: "重启 Cursor，勾选过的模型会出现在模型列表中，直接选用即可，无需其它设置。",
    action: null,
  },
];

function goto(path) {
  if (router.currentRoute.value.path === path) return;
  router.push(path);
}
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[920px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头：标题 + 一图看懂 -->
      <div class="mb-[18px]">
        <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">ABOUT</div>
        <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">功能介绍</h1>
        <p class="mt-1 max-w-[620px] text-[12.5px] leading-6 text-ink-mute">
          CursorHub 是一个本地中继：把你自己的 API Key 和模型渠道接进 Cursor。不订阅、不打补丁、不上传。
        </p>
        <img
          :src="artHero"
          alt="笔记本电脑经一台小中继盒连到三个模型容器的手绘线条图"
          class="v-art mt-[14px] h-[168px] w-full object-contain"
        />
        <div class="mt-[6px] border-t border-dashed border-edge pt-[7px] text-center font-num text-[9px] tracking-[0.16em] text-ink-faint">
          CURSOR → 本机中继 → 你自己的模型渠道
        </div>
      </div>

      <!-- 核心差异 -->
      <section class="mb-3 border border-edge-strong bg-surface shadow-print">
        <div class="flex items-center justify-between border-b border-edge-soft px-[18px] py-[9px]">
          <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">WHY CURSORHUB · 核心差异</span>
          <span class="font-num text-[9px] tracking-[0.1em] text-ink-faint">FIG. 01</span>
        </div>
        <div class="v-cols grid grid-cols-3 gap-px bg-edge-soft">
          <div v-for="item in highlights" :key="item.n" class="bg-surface px-[18px] pb-[16px] pt-[14px]">
            <div class="h-[104px] overflow-hidden border-b border-dashed border-edge-soft pb-[10px]">
              <img :src="item.art" :alt="item.alt" class="v-art h-full w-full object-contain" />
            </div>
            <div class="mt-[11px] center-row gap-[8px]">
              <span class="grid size-[17px] shrink-0 place-items-center border border-brand-edge bg-brand-tint font-num text-[9px] font-bold text-brand">{{ item.n }}</span>
              <span class="text-[14px] font-bold text-white">{{ item.title }}</span>
            </div>
            <div class="mt-[3px] font-num text-[9.5px] tracking-[0.1em] text-brand">{{ item.tagline }}</div>
            <p class="mt-[8px] text-[12px] leading-[1.75] text-ink-mute">{{ item.body }}</p>
          </div>
        </div>
      </section>

      <!-- 工作原理 -->
      <section class="mb-3 border border-edge-strong bg-surface shadow-print">
        <div class="flex items-center justify-between border-b border-edge-soft px-[18px] py-[9px]">
          <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">HOW IT WORKS · 工作原理</span>
          <span class="font-num text-[9px] tracking-[0.1em] text-ink-faint">FIG. 02</span>
        </div>

        <img
          :src="artHow"
          alt="虚线框住笔记本电脑和本地中继盒、框外三朵云代表上游 Provider 的手绘线条图"
          class="v-art h-[210px] w-full object-contain px-[26px] pb-[6px] pt-[18px]"
        />
        <div class="mx-[26px] mb-[14px] text-center font-num text-[9px] tracking-[0.14em] text-ink-faint">虚线之内 = 你的电脑</div>

        <div class="v-cols grid grid-cols-3 gap-px border-t border-edge-soft bg-edge-soft">
          <div v-for="node in pipelineNodes" :key="node.n" class="bg-surface px-[18px] py-[12px]">
            <div class="font-num text-[8.5px] font-bold tracking-[0.18em]" :class="node.n === 'B · HUB' ? 'text-brand' : 'text-ink-faint'">{{ node.n }}</div>
            <div class="mt-[5px] text-[13px] font-bold text-white">{{ node.title }}</div>
            <div class="mt-[2px] text-[11.5px] leading-[1.6] text-ink-mute">{{ node.body }}</div>
          </div>
        </div>

        <p class="border-t border-edge-soft px-[18px] py-[11px] text-[12px] leading-[1.75] text-ink-mute">
          请求只在「Cursor → 本机 → 你配置的 Provider」之间流转。API Key 保存在本机配置文件里，不经过任何第三方服务器；停止服务就立刻恢复 Cursor 的官方链路。
        </p>
      </section>

      <!-- 功能清单 -->
      <section class="mb-3 border border-edge-strong bg-surface shadow-print">
        <div class="flex items-center justify-between border-b border-edge-soft px-[18px] py-[9px]">
          <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">WHAT'S INSIDE · 功能清单</span>
          <span class="font-num text-[9px] tracking-[0.1em] text-ink-faint">FIG. 03</span>
        </div>
        <div class="v-cols grid grid-cols-2 gap-px bg-edge-soft">
          <div v-for="item in capabilities" :key="item.title" class="center-row items-start gap-[11px] bg-surface px-[18px] py-[13px]">
            <div class="mt-[2px] grid size-[26px] shrink-0 place-items-center border border-edge bg-surface-base text-ink-mute">
              <span :class="item.icon" class="text-[14px]"></span>
            </div>
            <div class="min-w-0">
              <div class="text-[13px] font-bold text-white">{{ item.title }}</div>
              <p class="mt-[3px] text-[12px] leading-[1.7] text-ink-mute">{{ item.body }}</p>
            </div>
          </div>
        </div>
      </section>

      <!-- 三步上手 -->
      <section class="mb-3 border border-edge-strong bg-surface shadow-print">
        <div class="flex items-center justify-between border-b border-edge-soft px-[18px] py-[9px]">
          <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">GET STARTED · 三步上手</span>
          <span class="font-num text-[9px] tracking-[0.1em] text-ink-faint">FIG. 04</span>
        </div>
        <div
          v-for="step in steps"
          :key="step.n"
          class="relative flex flex-wrap items-center gap-x-4 gap-y-3 border-b border-edge-soft py-[13px] pl-[24px] pr-[18px] last:border-b-0"
        >
          <div class="absolute bottom-0 left-0 top-0 w-[3px] bg-brand-tint"></div>
          <div class="size-[74px] shrink-0 overflow-hidden border border-dashed border-edge-soft p-[6px]">
            <img :src="step.art" :alt="step.alt" class="v-art h-full w-full object-contain" />
          </div>
          <span class="font-num text-[9px] font-bold tracking-[0.1em] text-brand">{{ step.n }}</span>
          <div class="min-w-[240px] flex-1">
            <div class="text-[13.5px] font-bold text-white">{{ step.title }}</div>
            <p class="mt-[3px] text-[12px] leading-[1.7] text-ink-mute">{{ step.body }}</p>
          </div>
          <Button v-if="step.action" variant="default" class="ml-auto" @click="goto(step.action.path)">
            {{ step.action.label }}
          </Button>
        </div>
      </section>

      <!-- 产品原则 -->
      <div class="center-row gap-[9px] border border-dashed border-edge-strong px-[18px] py-[11px]">
        <span class="icon-[mdi--information-outline] shrink-0 text-[14px] text-ink-faint"></span>
        <p class="text-[12px] leading-[1.7] text-ink-mute">
          无广告、无遥测、无作者导流。应用更新只在你手动点击「检查更新」时才会发生，密钥与配置始终保存在本机。
        </p>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 插画是带 alpha 的纯墨线 PNG：纸主题直接压淡，墨主题整体反相成浅色线。 */
.v-art {
  opacity: 0.78;
}

[data-theme="ink"] .v-art {
  filter: invert(1);
  opacity: 0.7;
}

/* 窄宽：多列并成单列（与总览页断点一致） */
@media (max-width: 900px) {
  .v-cols {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
