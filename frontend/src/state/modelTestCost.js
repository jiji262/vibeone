// 批量测速的费用确认（C20）：每个模型都会发一次真实生成请求、按渠道计费，
// 达到阈值才问；「不再提示」只存前端 localStorage，存储不可用时照常提示、不打断测速。

export const MODEL_TEST_COST_NOTICE_KEY = "vibeone.modelTestCostNotice";
export const MODEL_TEST_COST_NOTICE_THRESHOLD = 10;

const DISMISSED = "dismissed";

// 隐私模式等环境下读 window.localStorage 本身就会抛错；拿不到就当没有存储。
export function modelTestCostStorage() {
  try {
    return globalThis.window?.localStorage ?? null;
  } catch {
    return null;
  }
}

export function needsModelTestCostConfirm(count, storage) {
  if (!(count >= MODEL_TEST_COST_NOTICE_THRESHOLD)) return false;
  try {
    return storage?.getItem?.(MODEL_TEST_COST_NOTICE_KEY) !== DISMISSED;
  } catch {
    return true;
  }
}

export function dismissModelTestCostNotice(storage) {
  try {
    storage?.setItem?.(MODEL_TEST_COST_NOTICE_KEY, DISMISSED);
  } catch {
    // 写失败（配额、隐私模式）只是下次还会再问，不影响本次测速。
  }
}
