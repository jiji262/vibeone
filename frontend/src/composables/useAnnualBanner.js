import { ref, shallowRef, watch } from "vue";
import { readOneYear } from "@/composables/useAnnualReview";
import { bannerStorage, bannerYear, closeBanner } from "@/state/annualBanner.js";

// 这次运行里最近读到的回顾。回到用量页时先用它,横幅从第一帧就在,不会晚一拍冒出来把下面的卡片往下推。
let latest = null;
// 最近一次读的序号:先发出、后读完的旧结果不算数。
let lastRead = 0;

// useAnnualBanner 给出横幅要画的回顾,null 就是不显示:不在年底、关掉了、这一年没有记录、读不出来都一样。
// 读一次要汇总全年的账本,所以只在打开页面和扫描收尾(scanning 变回 false)时读,不跟着用量页定时刷新。
// entering 说明要不要放进场动画,放完由横幅改成 false。
export function useAnnualBanner(scanning, { read = readOneYear, clock = () => new Date(), storage = bannerStorage() } = {}) {
  const year = bannerYear(clock(), storage);
  const review = shallowRef(latest?.year === year ? latest : null);
  const entering = ref(!review.value);
  let closed = !year;

  async function refresh() {
    if (closed) return;
    const ticket = ++lastRead;
    const result = await read(year).catch(() => null);
    // 读不出来时留着原来的,页面自己会报错。
    if (closed || !result || ticket !== lastRead) return;
    review.value = latest = result.review.days.length > 0 ? result.review : null;
  }

  function close() {
    closed = true;
    closeBanner(year, storage);
    review.value = latest = null;
  }

  void refresh();
  watch(scanning, (active) => { if (!active) void refresh(); });
  return { review, entering, close };
}
