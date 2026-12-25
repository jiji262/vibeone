import { onBeforeUnmount, onMounted, ref, shallowRef } from "vue";
import { Events } from "@wailsio/runtime";
import { healthKnown } from "@/state/firstScan.js";
import { createScanTracker, mergeScanSources, visibleScanRows } from "@/state/usageScanModel.js";

const REFRESH_MS = 5000;
const IDLE_READS = 2;

// 口径与用量页的扫描横幅一致:只是逐个确认没有变化的例行扫描不算,除非 everything 说全都要算。
function scanRows(events, snapshots, everything) {
  return visibleScanRows(createScanTracker().update(mergeScanSources(events, snapshots)), everything);
}

// useScanRefresh 在历史还在扫描时每隔几秒叫一次 reread,直到扫完。
// 各来源依次扫描,前一个收尾、后一个还没报进度时健康状态里是空的,所以连着两次读到没在扫才算扫完;
// 空得更久,或打开页面时正好空着,由后一个来源的进度事件接上。rows 是正在扫的来源各扫到哪里。
// everything 返回真时,例行扫描和还没有进度可报的扫描任务都算在扫。
export function useScanRefresh(reread, { everything = () => false } = {}) {
  const scanning = ref(false);
  const rows = shallowRef([]);
  let idleReads = 0;
  let timer = null;
  let reading = false;
  let stopListening = () => {};

  // 进度事件每秒都来:已经排了一次就不重排,否则会一直往后推。
  function refreshLater() {
    timer ??= setTimeout(() => { timer = null; reread(); }, REFRESH_MS);
  }

  // 读的时候不排下一遍,读完再排:读得慢时,后一遍会让还没读完的这一遍作废。
  function readStarted() {
    reading = true;
    clearTimeout(timer);
    timer = null;
  }
  function readEnded() { reading = false; }

  function noteRunning(found) {
    idleReads = 0;
    scanning.value = true;
    // 列文件时没有进度可报,沿用上一次的
    if (found.length > 0) rows.value = found;
  }

  // 每读完一次就把当时的健康状态交进来,返回是不是连着几次都没在扫。读不到时不下结论,沿用上次的判断。
  function noteHealth(health) {
    const known = healthKnown(health);
    const found = known ? scanRows({}, health.scanProgress, everything()) : [];
    if (found.length > 0 || (known && everything() && health.scanning)) noteRunning(found);
    else if (known && ++idleReads >= IDLE_READS) scanning.value = false;
    if (scanning.value) refreshLater();
    return known && idleReads >= IDLE_READS;
  }

  onMounted(() => {
    stopListening = Events.On("usage:scan-progress", ({ data }) => {
      const found = scanRows({ [data.sourceID]: data }, [], everything());
      if (found.length === 0) return;
      noteRunning(found);
      if (!reading) refreshLater();
    });
  });
  function stop() {
    stopListening();
    clearTimeout(timer);
  }
  onBeforeUnmount(stop);
  return { scanning, rows, readStarted, readEnded, refreshLater, noteHealth, stop };
}
