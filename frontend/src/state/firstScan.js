// 本机用量第一次扫完没有。年度回顾要等第一次扫完才完整,中继页的横幅据此决定先显示进度还是直接画年轮。
// 第一次分两轮:先读最近 90 天,再读更早的;第一轮扫完时各来源已经记成「成功」,所以要看扫描任务还在不在。

export const FIRST_SCAN_KEY = "vibeone.firstScan";

export const SCAN_UNKNOWN = "";
export const SCAN_RUNNING = "running";
export const SCAN_DONE = "done";

// 设置里的来源名 → 健康状态里的来源名。「历史归档」不算:它在有些电脑上每次都扫不完整。
const LEDGER_SOURCES = { claudeCode: "claude-code", codex: "codex" };
// 用量服务还没起来,或者正在转换旧库,这时读到的健康状态是空的,不能下结论。
const NOT_READY = ["reconnect", "converting"];

export function healthKnown(health) {
  return Boolean(health) && !NOT_READY.includes(health.agent?.action);
}

// everScanned:开着采集的来源是不是都完整扫过一遍。只看其中一个不行:没装 Claude Code 的人,
// 那边没有文件,一启动就算扫完,Codex 可能才刚开始。没扫过时 Go 给的时间是公元 1 年。
export function everScanned(health, settings) {
  return Object.entries(LEDGER_SOURCES)
    .filter(([name]) => settings?.sources?.[name]?.enabled !== false)
    .every(([, sourceId]) => (health?.sources ?? []).some((source) => source.sourceId === sourceId && Date.parse(source.lastSuccessAt) > 0));
}

// nextFirstScan 按最近一次读到的情况往前走一步。idle 是连着几次都没有扫描任务;一旦扫完就不再回头,
// 以后的例行扫描不算。扫描暂停、失败、关掉采集时也会停在「扫完」,不会一直让人等。
export function nextFirstScan(phase, { scanned, scanning, idle }) {
  if (phase === SCAN_DONE || (phase === SCAN_UNKNOWN && scanned) || idle) return SCAN_DONE;
  return scanning ? SCAN_RUNNING : phase;
}

// 存下来的是「扫完了」,或者哪一年的横幅看到它还没扫完。没扫完就退出时,下次打开最近 90 天可能已经扫完,
// 健康状态看不出还差更早的;带上年份,是因为横幅只在年底看着它,隔了一年的「没扫完」早就不作数了。
export function storedFirstScan(storage, year) {
  try {
    const value = storage?.getItem?.(FIRST_SCAN_KEY);
    if (value === SCAN_DONE) return SCAN_DONE;
    return value === String(year) ? SCAN_RUNNING : SCAN_UNKNOWN;
  } catch {
    return SCAN_UNKNOWN;
  }
}

export function storeFirstScan(phase, storage, year) {
  if (phase === SCAN_UNKNOWN) return;
  try {
    storage?.setItem?.(FIRST_SCAN_KEY, phase === SCAN_DONE ? SCAN_DONE : String(year));
  } catch {
    // 存不了就只在这次运行里有效。
  }
}
