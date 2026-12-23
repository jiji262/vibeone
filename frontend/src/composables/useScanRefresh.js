import { onBeforeUnmount, onMounted, ref } from "vue";
import { Events } from "@wailsio/runtime";
import { createScanTracker, mergeScanSources, visibleScanRows } from "@/state/usageScanModel.js";

const REFRESH_MS = 5000;
const IDLE_READS = 2;

// 口径与用量页的扫描横幅一致:只是逐个确认没有变化的例行扫描不算。
function scanRunning(events, snapshots) {
  return visibleScanRows(createScanTracker().update(mergeScanSources(events, snapshots)), false).length > 0;
}

// useScanRefresh 在历史还在扫描时每隔几秒叫一次 reread,直到扫完。
// 各来源依次扫描,前一个收尾、后一个还没报进度时健康状态里是空的,所以连着两次读到没在扫才算扫完;
// 空得更久,或打开页面时正好空着,由后一个来源的进度事件接上。
export function useScanRefresh(reread) {
  const scanning = ref(false);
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

  function noteRunning() {
    idleReads = 0;
    scanning.value = true;
  }

  // 每读完一次就把当时的健康状态交进来。读不到时不下结论,沿用上次的判断。
  function noteHealth(health) {
    const known = Boolean(health) && health.agent?.action !== "reconnect";
    if (known && scanRunning({}, health.scanProgress)) noteRunning();
    else if (known && ++idleReads >= IDLE_READS) scanning.value = false;
    if (scanning.value) refreshLater();
  }

  onMounted(() => {
    stopListening = Events.On("usage:scan-progress", ({ data }) => {
      if (!scanRunning({ [data.sourceID]: data })) return;
      noteRunning();
      if (!reading) refreshLater();
    });
  });
  onBeforeUnmount(() => {
    stopListening();
    clearTimeout(timer);
  });
  return { scanning, readStarted, readEnded, refreshLater, noteHealth };
}
