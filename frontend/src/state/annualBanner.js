import { defaultYear } from "./annualReview.js";

// 用量页上年度回顾的横幅:只在年底出现,关掉以后这一年的不再出现。旁边的按钮全年都在,不受这里影响。
// 关过哪一年只存前端 localStorage,存储不可用时照常出现。

export const ANNUAL_BANNER_KEY = "vibeone.annualBanner";
// 十二月和一月;一月里 defaultYear 给的还是刚过去的一年。
const SEASON = [11, 0];

// 隐私模式等环境下读 window.localStorage 本身就会抛错;拿不到就当没有存储。
export function bannerStorage() {
  try {
    return globalThis.window?.localStorage ?? null;
  } catch {
    return null;
  }
}

function closedYear(storage) {
  try {
    return Number(storage?.getItem?.(ANNUAL_BANNER_KEY));
  } catch {
    return 0;
  }
}

// bannerYear 返回横幅现在该说的年份;不该出现时是 0。
export function bannerYear(now, storage) {
  const year = defaultYear(now);
  return SEASON.includes(now.getMonth()) && closedYear(storage) !== year ? year : 0;
}

export function closeBanner(year, storage) {
  try {
    storage?.setItem?.(ANNUAL_BANNER_KEY, String(year));
  } catch {
    // 写失败(配额、隐私模式)只是下次还会出现。
  }
}
