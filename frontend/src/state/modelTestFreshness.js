// 测速结果的新旧判定（C20）：结果跨重启保留后，要让人看出它测于多久前、是否已过期。
// 分支只比较枚举与时间戳；文案在最后一步按枚举映射，返回 "" 表示不显示。

const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

// 超过这个时长的结果显示「结果较旧」。
export const MODEL_TEST_STALE_AFTER_MS = 7 * DAY_MS;

const TERMINAL_STATUSES = new Set(["success", "error"]);

function testedAtMilliseconds(testedAt) {
  if (typeof testedAt !== "string" || !testedAt) return Number.NaN;
  return Date.parse(testedAt);
}

// modelTestAgeText：「测于 N 分钟 / 小时 / 天前」；时间读不懂返回 ""，时钟回拨按刚刚处理。
export function modelTestAgeText(testedAt, now) {
  const then = testedAtMilliseconds(testedAt);
  if (Number.isNaN(then)) return "";
  const elapsed = Math.max(0, now - then);
  if (elapsed < MINUTE_MS) return "刚刚测试";
  if (elapsed < HOUR_MS) return `测于 ${Math.floor(elapsed / MINUTE_MS)} 分钟前`;
  if (elapsed < DAY_MS) return `测于 ${Math.floor(elapsed / HOUR_MS)} 小时前`;
  return `测于 ${Math.floor(elapsed / DAY_MS)} 天前`;
}

// modelTestStaleReason：结果与当前配置的 hash 不一致返回 "config"，超过 7 天返回 "age"，否则 ""。
// 结果优先按渠道 ID 匹配，改了不进 ID 的参数（思考强度等）后仍会命中旧结果，所以 hash 判定优先。
export function modelTestStaleReason(result, currentHash, now) {
  if (!result || !TERMINAL_STATUSES.has(result.status)) return "";
  if (result.requestHash && currentHash && result.requestHash !== currentHash) return "config";
  const then = testedAtMilliseconds(result.testedAt);
  if (!Number.isNaN(then) && now - then > MODEL_TEST_STALE_AFTER_MS) return "age";
  return "";
}

export function modelTestStaleLabel(reason) {
  if (reason === "config") return "配置已改动";
  if (reason === "age") return "结果较旧";
  return "";
}
