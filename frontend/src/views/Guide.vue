<script setup>
import byokArt from "@/assets/illustrations/byok.png";
import heroArt from "@/assets/illustrations/hero.png";
import modelsArt from "@/assets/illustrations/models.png";
import nopatchArt from "@/assets/illustrations/nopatch.png";
import { useRouter } from "vue-router";

const router = useRouter();

const features = [
  {
    art: byokArt,
    alt: "自带 Key",
    title: "Key 只存在本机",
    body: "API Key 写入本地配置文件，随系统钥匙串加密。CursorHub 没有服务端，也就无从上传。",
  },
  {
    art: nopatchArt,
    alt: "不改安装",
    title: "不动 Cursor 安装",
    body: "不 patch 二进制、不注入插件，只改用户级配置把请求指回 127.0.0.1。随时一键还原。",
  },
  {
    art: modelsArt,
    alt: "任意模型",
    title: "接任意模型渠道",
    body: "OpenAI 兼容与 Anthropic 协议都支持：官方 API、OpenRouter、自建网关，混着用也行。",
  },
];

const steps = [
  { n: "1", title: "接入 Provider", body: " · 填 Base URL 和 Key，一键拉回模型列表" },
  { n: "2", title: "启动中继", body: " · 本机代理开始监听，状态在侧栏常亮" },
  { n: "3", title: "回到 Cursor", body: " · 模型下拉里选你接入的模型，直接用" },
];
</script>

<template>
  <div class="flex h-full min-h-0 flex-col overflow-y-auto px-6 xl:px-10 [&>*]:shrink-0">
    <header class="pb-5 pt-[26px]">
      <h1 class="text-[26px] font-semibold tracking-[-0.02em]">指南</h1>
    </header>

    <div class="flex flex-col gap-4 pb-8">
      <section class="flex items-center overflow-hidden rounded-3xl bg-card shadow-card">
        <div class="min-w-[300px] flex-1 py-9 pl-10 pr-2">
          <div class="font-num text-[11.5px] font-medium tracking-[0.16em] text-accent-ink">LOCAL RELAY</div>
          <h2 class="mt-3.5 max-w-[400px] text-[30px] font-semibold leading-[1.25] tracking-[-0.02em]">
            把你自己的模型，<br />接进 Cursor
          </h2>
          <p class="mt-3.5 max-w-[420px] text-[15px] leading-[1.75] text-ink-2">
            Cursor 的模型请求经本机代理转发到你配置的 Provider。Key 不出本机，请求不过任何第三方服务器。
          </p>
          <button
            type="button"
            class="center-row mt-[22px] h-[42px] gap-2 rounded-md bg-accent-deep px-5 text-[14.5px] font-semibold text-accent-on shadow-card transition hover:brightness-110"
            @click="router.push('/models')"
          >
            接入第一个 Provider →
          </button>
        </div>
        <!-- 插画随窗口收缩，否则标题列会被挤到每行三四个字 -->
        <img :src="heroArt" alt="本机中继示意" class="atr-art mr-4 w-[360px] shrink-0 lg:w-[440px] xl:w-[560px]" />
      </section>

      <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
        <div v-for="feature in features" :key="feature.title" class="flex flex-col rounded-3xl bg-card px-[26px] py-6 shadow-card">
          <div class="grid h-[118px] place-items-center rounded-xl bg-well-2">
            <img :src="feature.art" :alt="feature.alt" class="atr-art h-24" />
          </div>
          <div class="mt-[18px] text-[16.5px] font-semibold">{{ feature.title }}</div>
          <p class="mt-[7px] text-[13.5px] leading-[1.65] text-ink-2">{{ feature.body }}</p>
        </div>
      </div>

      <!-- 窄窗口三步竖排：横排到 900px 以下每步都会折成两行，读起来更费劲 -->
      <section class="flex flex-col gap-4 rounded-3xl bg-card px-[30px] py-[22px] shadow-card xl:flex-row xl:items-center xl:gap-[18px]">
        <span class="shrink-0 font-num text-[11.5px] font-medium tracking-[0.16em] text-ink-3">上手三步</span>
        <div class="flex flex-1 flex-col gap-3 xl:flex-row xl:items-center xl:gap-3.5">
          <template v-for="(step, index) in steps" :key="step.n">
            <span v-if="index > 0" class="atr-wire hidden h-[1.5px] w-9 shrink-0 xl:block"></span>
            <span class="flex flex-1 items-center gap-3">
              <span class="grid size-[30px] shrink-0 place-items-center rounded-full bg-accent font-num text-[13px] font-semibold text-accent-on">
                {{ step.n }}
              </span>
              <span class="text-[14px] leading-[1.45]">
                <b class="font-semibold">{{ step.title }}</b><span class="text-ink-2">{{ step.body }}</span>
              </span>
            </span>
          </template>
        </div>
      </section>
    </div>
  </div>
</template>
