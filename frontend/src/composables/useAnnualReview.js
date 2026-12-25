import { computed, onBeforeUnmount, onMounted, shallowReactive, toRefs } from "vue";
import { useScanRefresh } from "@/composables/useScanRefresh";
import { useUsageConversion } from "@/composables/useUsageConversion";
import { getHomeMetricsSummary } from "@/services/clientApi";
import { usageApi } from "@/services/usageApi.js";
import { availableYears, buildAnnualReview, defaultYear } from "@/state/annualReview.js";
import { toUserError } from "@/state/appState";
import { defaultUsageQuery } from "@/state/usageQuery.js";

const MINUTE_MS = 60_000;

function localDate(now) {
  return new Date(now.getTime() - now.getTimezoneOffset() * MINUTE_MS).toISOString().slice(0, 10);
}

// Cursor 的历史读不出来时照样出回顾,只是不含 Cursor;readable 让页面把这件事说出来。
// 不走 syncHomeMetrics:它为刷新按钮的转圈至少等 600 毫秒。
async function readCursorDays() {
  try {
    const { daily } = await getHomeMetricsSummary();
    return { readable: true, days: daily };
  } catch {
    return { readable: false, days: [] };
  }
}

const LOCAL = { api: usageApi, readCursor: readCursorDays, clock: () => new Date() };

// readOneYear 读出一年的回顾;这一年没有记录时 review 是空的一年。
export async function readOneYear(target, source = LOCAL) {
  const [summary, settings, cursor] = await Promise.all([
    source.api.annualSummary({ year: target, timezone: defaultUsageQuery().timezone }), source.api.settings(), source.readCursor(),
  ]);
  const review = buildAnnualReview({
    year: target, today: localDate(source.clock()), summary, cursorDays: cursor.days, pricing: settings.pricing,
  });
  return { year: target, years: availableYears(summary, cursor.days), review, cursorReadable: cursor.readable };
}

// readYear 在这一年没有记录时,改看最近有记录的一年。
async function readYear(target, source) {
  const result = await readOneYear(target, source);
  const [latest] = result.years;
  return latest && !result.years.includes(target) ? readYear(latest, source) : result;
}

// useAnnualReview 载入一年的回顾。账本、价格、Cursor 历史都在本机,换年份时重读一遍;
// 历史还在扫描时数字不全,由 useScanRefresh 定时重读,直到扫完。
export function useAnnualReview(overrides = {}) {
  const source = { ...LOCAL, ...overrides };
  const { api, clock } = source;
  const state = shallowReactive({
    year: defaultYear(clock()), years: [], review: null, cursorReadable: true, loading: true, error: "", health: null,
  });
  const empty = computed(() => Boolean(state.review) && state.review.days.length === 0);
  let latest = 0;
  // 自己选过的年份。没选过时每次都从默认年份读起:扫描到一半退到了去年,等今年有了记录要能换回来。
  let picked = 0;

  const loadHealth = async () => { state.health = await api.health().catch(() => null); };
  const scan = useScanRefresh(() => { void reload({ quiet: true }); });

  // 定时重读(quiet)不打扰:不转圈;读失败了留着正在看的这份,过几秒再试。
  async function reload({ quiet }) {
    const ticket = ++latest;
    scan.readStarted();
    if (!quiet) Object.assign(state, { loading: true, error: "" });
    try {
      const [result] = await Promise.all([readYear(picked || defaultYear(clock()), source), loadHealth()]);
      if (ticket !== latest) return;
      Object.assign(state, result, { error: "" });
      scan.noteHealth(state.health);
    } catch (cause) {
      if (ticket !== latest) return;
      // 旧用量库还在转换时也走到这里,由健康状态区分。
      if (quiet) scan.refreshLater();
      else Object.assign(state, { review: null, error: toUserError(cause) });
    } finally {
      if (ticket === latest) {
        state.loading = false;
        scan.readEnded();
      }
    }
  }

  // load 换到选中的年份;不给年份就重读一遍。
  function load(target = 0) {
    if (target) picked = state.year = target;
    return reload({ quiet: false });
  }

  const converting = useUsageConversion({ health: () => state.health, poll: loadHealth, onFinished: () => { void load(); } });
  onMounted(() => { void load(); });
  onBeforeUnmount(() => { latest += 1; });
  return { ...toRefs(state), empty, converting, scanning: scan.scanning, load };
}
