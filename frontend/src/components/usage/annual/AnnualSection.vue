<script setup>
import { computed } from "vue";
import AnnualCalendar from "@/components/usage/annual/AnnualCalendar.vue";
import AnnualMonths from "@/components/usage/annual/AnnualMonths.vue";
import AnnualParts from "@/components/usage/annual/AnnualParts.vue";
import AnnualPunchCard from "@/components/usage/annual/AnnualPunchCard.vue";
import AnnualShares from "@/components/usage/annual/AnnualShares.vue";
import { keepClauses } from "@/state/annualFormat.js";
import { toolName } from "@/state/annualStory.js";

// 年度报告的一节:标题、一句说明、一张图。关掉费用后金额不进 DOM,不靠样式藏起来。
const props = defineProps({
  id: { type: String, required: true }, // 见 annualSections.js
  text: { type: Object, required: true }, // annualStory 里同名的一节
  review: { type: Object, required: true },
  view: { type: Object, required: true }, // { locale, theme, figure, showCost, format }
});

const CHARTS = { months: AnnualMonths, calendar: AnnualCalendar, hours: AnnualPunchCard, parts: AnnualParts };
const SHARES = {
  tools: ({ tools }) => tools.map((tool) => ({ ...tool, label: toolName(tool.id) })),
  models: ({ models }) => models.map((model) => ({ ...model, label: model.name || "其他模型" })),
};
const shares = computed(() => SHARES[props.id]?.(props.review));
</script>

<template>
  <section>
    <p v-if="id === 'lead'" class="ar-lead">{{ keepClauses(text.title, view.locale) }}</p>
    <h3 v-else>{{ keepClauses(text.title, view.locale) }}</h3>
    <p v-if="text.note" class="ar-note">{{ text.note }}</p>
    <ul v-if="text.items" class="ar-notes"><li v-for="(item, index) in text.items" :key="index">{{ item }}</li></ul>
    <AnnualShares v-else-if="shares" class="ar-chart" :items="shares" :review="review" :view="view" />
    <component :is="CHARTS[id]" v-else-if="CHARTS[id]" class="ar-chart" :review="review" :view="view" />
  </section>
</template>
