import { computed, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { readOneYear } from "@/composables/useAnnualReview";
import { useScanRefresh } from "@/composables/useScanRefresh";
import { usageApi } from "@/services/usageApi.js";
import { bannerStorage, bannerYear, closeBanner } from "@/state/annualBanner.js";
import { everScanned, healthKnown, nextFirstScan, SCAN_DONE, SCAN_RUNNING, SCAN_UNKNOWN, storedFirstScan, storeFirstScan } from "@/state/firstScan.js";

// 横幅现在的样子;空串是不显示。
export const BANNER_WAITING = "waiting";
export const BANNER_READY = "ready";

// 这次运行里最近读到的回顾。中继页和用量页共用:换页面时先用它,横幅从第一帧就在,不会晚一拍冒出来把下面的卡片往下推。
let latest = null;
// 最近一次读的序号:先发出、后读完的旧结果不算数。
let lastRead = 0;

const HIDDEN = { year: 0, state: ref(""), review: shallowRef(null), row: ref(null), close() {} };

// useAnnualBanner 决定横幅显示什么:不在年底、关掉了、这一年没有记录、读不出来时都不显示。
// 第一次扫描没扫完时数字不全,waiting 为真的页面提示扫完再看,row 是正在扫的来源;别的页面先不显示。
// 读一次要汇总全年的账本,所以只在打开页面和扫描收尾时读;扫没扫完由健康状态判断,那个很快。
export function useAnnualBanner({
  waiting = false, api = usageApi, read = readOneYear, clock = () => new Date(), storage = bannerStorage(),
} = {}) {
  const year = bannerYear(clock(), storage);
  if (!year) return HIDDEN;
  const review = shallowRef(latest?.year === year ? latest : null);
  const phase = ref(review.value ? SCAN_DONE : storedFirstScan(storage, year));
  // 用量服务答不上来时不说「正在扫」,免得它一直起不来,提示也一直挂着。
  const answering = ref(true);
  const closed = ref(false);
  let left = false;

  const scan = useScanRefresh(() => { void check(); }, { everything: () => phase.value !== SCAN_DONE });
  const state = computed(() => {
    if (closed.value) return "";
    if (phase.value === SCAN_RUNNING) return waiting && answering.value ? BANNER_WAITING : "";
    return phase.value === SCAN_DONE && review.value ? BANNER_READY : "";
  });

  async function check() {
    scan.readStarted();
    const [health, settings] = await Promise.all([api.health().catch(() => null), phase.value ? null : api.settings().catch(() => null)]);
    if (closed.value || left) return;
    scan.readEnded();
    answering.value = healthKnown(health);
    const idle = scan.noteHealth(health);
    if (answering.value) {
      phase.value = nextFirstScan(phase.value, { scanned: everScanned(health, settings), scanning: scan.scanning.value, idle });
      storeFirstScan(phase.value, storage, year);
    }
    if (phase.value !== SCAN_DONE || !answering.value) scan.refreshLater();
  }

  async function refresh() {
    const ticket = ++lastRead;
    const result = await read(year).catch(() => null);
    // 读不出来时留着原来的,页面自己会报错。
    if (closed.value || !result || ticket !== lastRead) return;
    review.value = latest = result.review.days.length > 0 ? result.review : null;
  }

  function close() {
    closed.value = true;
    closeBanner(year, storage);
    latest = null;
    scan.stop();
  }

  watch([phase, scan.scanning, answering], ([now, active, answers], [before, wasActive, answered]) => {
    if (closed.value) return;
    // 还不知道是不是第一次时,进度事件一到就问一次,不等五秒后的那次。
    if (now === SCAN_UNKNOWN && active && !wasActive) void check();
    if (now === SCAN_DONE && (before !== SCAN_DONE || (wasActive && !active) || (answers && !answered))) void refresh();
  });
  onBeforeUnmount(() => { left = true; });
  if (phase.value === SCAN_DONE) void refresh();
  void check();
  return { year, state, review, row: computed(() => scan.rows.value[0] ?? null), close };
}
