<script setup>
import { computed } from "vue";
import AnnualCalendar from "@/components/usage/annual/AnnualCalendar.vue";
import AnnualMonths from "@/components/usage/annual/AnnualMonths.vue";
import AnnualParts from "@/components/usage/annual/AnnualParts.vue";
import AnnualPunchCard from "@/components/usage/annual/AnnualPunchCard.vue";
import AnnualShares from "@/components/usage/annual/AnnualShares.vue";
import { compactParts, costText, tokenWord } from "@/state/annualFormat.js";
import { annualStory, toolName } from "@/state/annualStory.js";

// 年度报告正文。存成网页时整块克隆出去,所以样式只写在同目录的三份 css 里、只用 .ar- 开头的类,
// 不用 tailwind;关掉费用后金额不进 DOM,不靠样式藏起来。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true }, // { locale, theme, figure, showCost }
});

// 时段图至少要有一周的记录才看得出规律。
const PUNCH_CARD_MIN_DAYS = 7;

const story = computed(() => annualStory(props.review, props.view));
const total = computed(() => compactParts(props.review.totals.tokens, props.view.locale));
const cost = computed(() => (props.view.showCost ? costText(props.review.totals.cost) : ""));
const showMonths = computed(() => props.review.months.filter((month) => month.tokens > 0).length > 1);
const showCalendar = computed(() => props.review.days.length > 1);
const showHours = computed(() => Boolean(props.review.hours) && props.review.days.length >= PUNCH_CARD_MIN_DAYS);
const tools = computed(() => props.review.tools.map((tool) => ({ ...tool, label: toolName(tool.id) })));
const models = computed(() => props.review.models.map((model) => ({ ...model, label: model.name || "其他模型" })));
</script>

<template>
  <article class="ar">
    <header class="ar-head">
      <div>
        <h2 class="ar-year">{{ review.year }}</h2>
        <p class="ar-totals">
          <span><b>{{ total[0] }}</b><small>{{ total[1] }} {{ tokenWord(view.locale) }}</small></span>
          <span v-if="cost"><b>{{ cost }}</b></span>
        </p>
        <p class="ar-note">{{ story.head }}</p>
      </div>
      <div class="ar-poster" data-poster></div>
    </header>

    <section v-if="showMonths">
      <h3>{{ story.months.title }}</h3>
      <p class="ar-note">{{ story.months.note }}</p>
      <AnnualMonths :review="review" :view="view" />
    </section>

    <section v-if="showCalendar">
      <h3>{{ story.calendar.title }}</h3>
      <p class="ar-note">{{ story.calendar.note }}</p>
      <AnnualCalendar :review="review" :view="view" />
    </section>

    <section v-if="showHours">
      <h3>{{ story.hours.title }}</h3>
      <p class="ar-note">{{ story.hours.note }}</p>
      <AnnualPunchCard :review="review" :view="view" />
    </section>

    <section>
      <h3>{{ story.tools.title }}</h3>
      <p v-if="showMonths" class="ar-note ar-bars-note">{{ story.tools.note }}</p>
      <AnnualShares :items="tools" :total="review.totals.tokens" :view="view" :bars="showMonths" />
    </section>

    <section>
      <h3>{{ story.models.title }}</h3>
      <p v-if="showMonths && story.models.note" class="ar-note">{{ story.models.note }}</p>
      <AnnualShares :items="models" :total="review.totals.tokens" :view="view" :bars="showMonths" />
    </section>

    <section>
      <h3>{{ story.parts.title }}</h3>
      <p class="ar-note">{{ story.parts.note }}</p>
      <AnnualParts :totals="review.totals" :view="view" />
    </section>

    <footer class="ar-foot">
      <h3>怎么算的</h3>
      <ul><li v-for="(note, index) in story.notes" :key="index">{{ note }}</li></ul>
    </footer>
  </article>
</template>

<style src="./annualReport.css"></style>
<style src="./annualCharts.css"></style>
<style src="./annualShares.css"></style>
