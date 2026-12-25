import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

// 年度回顾横幅的测试工具:挂上横幅的状态逻辑,健康状态、扫描事件、存储、时间都由用例给。

const { useAnnualBanner } = await import("../src/composables/useAnnualBanner.js");

export const DECEMBER = new Date(2026, 11, 25, 12);
export const memory = (initial = {}) => {
  const data = { ...initial };
  return { data, getItem: (key) => data[key] ?? null, setItem: (key, value) => { data[key] = value; } };
};
// 定时器都由用例接管,只等已经排好的异步跑完。
export const flush = async () => { for (let turn = 0; turn < 20; turn += 1) await Promise.resolve(); };

export const reviewOf = (year, tokens) => ({ year, days: tokens ? [{ date: `${year}-05-01`, tokens, tone: 4 }] : [], totals: { tokens } });
export const answerOf = (year, tokens) => ({ year, years: [year], review: reviewOf(year, tokens), cursorReadable: true });

// 健康状态照 Go 的样子写:sources 的值是有没有完整扫过,没有时给零值时间;scanning 是还有没有扫描任务。
export const NEVER = "0001-01-01T00:00:00Z";
export const DONE_AT = "2026-12-25T01:10:06Z";
export const healthOf = (sources, { progress, scanning = Boolean(progress) } = {}) => ({
  agent: {}, gaps: [], scanning,
  sources: Object.entries(sources).map(([sourceId, done]) => ({ id: sourceId, sourceId, status: done ? "complete" : "failed", lastSuccessAt: done ? DONE_AT : NEVER })),
  scanProgress: progress ? [{ sourceId: progress[0], discovered: progress[2], completedCandidates: progress[1], imported: progress[3] ?? 0, pendingWork: true }] : [],
});
export const BOTH = { "claude-code": true, codex: true };
export const USUAL = healthOf(BOTH);
export const settingsOf = (claudeCode, codex) => ({ sources: { claudeCode: { enabled: claudeCode }, codex: { enabled: codex } } });
export const emit = (sourceID, completed, total, extra = {}) =>
  window._wails.dispatchWailsEvent({ name: "usage:scan-progress", data: { sourceID, completed, total, imported: 1, pendingWork: true, ...extra } });

// 挂上用着横幅的组件。answers、healths 依次是每次读到的结果,最后一个一直沿用;函数表示自己决定。
export function setup(context, answers, { healths = [USUAL], settings = settingsOf(true, true), now = DECEMBER, storage = memory(), waiting = true } = {}) {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const asked = [];
  const next = (list) => (list.length > 1 ? list.shift() : list[0]);
  const resolved = (answer) => (typeof answer === "function" ? answer() : answer);
  let banner;
  let checks = 0;
  const { unmount } = mount({
    setup() {
      banner = useAnnualBanner({
        waiting, storage, clock: () => now,
        read: async (year) => { asked.push(year); return resolved(next(answers)); },
        api: { health: async () => { checks += 1; return resolved(next(healths)); }, settings: async () => settings },
      });
      return () => null;
    },
  });
  const wait = async (seconds) => {
    for (let second = 0; second < seconds; second += 1) { context.mock.timers.tick(1000); await flush(); }
  };
  const shown = () => [banner.state.value, banner.state.value === "ready" ? banner.review.value.totals.tokens : 0];
  // 关掉横幅会清掉这次运行里记着的回顾,用例之间互不影响。
  const finish = () => { banner.close(); unmount(); context.mock.timers.reset(); };
  const leave = () => { unmount(); context.mock.timers.reset(); };
  return { banner, asked, storage, wait, shown, finish, leave, checks: () => checks };
}
