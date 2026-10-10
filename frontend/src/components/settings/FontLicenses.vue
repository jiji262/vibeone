<script setup>
// 界面字体都按 SIL OFL 1.1 分发;条款 2 要求每份副本都带版权声明与许可正文,并且用户能方便地看到。
// 许可原文取自两款字体的官方仓库(adobe-fonts/source-sans、IBM/plex),只把换行统一成 LF、去掉行尾空格。
// 设置 › 关于与激活页都放一份:未激活、授权到期的用户进不了设置页,同样在用这些字体。
// 外边框与内边距由调用方按所在位置给。
import sourceSansLicense from "../../style/fonts/OFL-SourceSans3.txt?raw";
import plexMonoLicense from "../../style/fonts/OFL-IBMPlexMono.txt?raw";

const FONT_LICENSES = [
  { name: "Source Sans 3", text: sourceSansLicense },
  { name: "IBM Plex Mono", text: plexMonoLicense },
];
</script>

<template>
  <details class="text-[12.5px] leading-[1.6] text-ink-2">
    <summary class="cursor-pointer">界面字体 Source Sans 3 与 IBM Plex Mono 按 SIL Open Font License 1.1 分发 · 查看许可</summary>
    <div v-for="font in FONT_LICENSES" :key="font.name" class="mt-3">
      <h3 class="font-num text-[12px] text-ink-1">{{ font.name }}</h3>
      <pre class="mt-1 whitespace-pre-wrap break-words font-num text-[12px] text-ink-2">{{ font.text }}</pre>
    </div>
  </details>
</template>
