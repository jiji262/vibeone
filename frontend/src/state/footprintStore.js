// 「VibeOne 改过的地方」的共享状态:设置页、激活页、中继页提示条读同一份。
// 接口由调用方注入(createFootprintStore),默认实例接真实绑定;逻辑可被 node --test 直接单测。
import { reactive } from "vue";
import { getLaunchResidue, getManagedFootprint, restoreAllManaged } from "../services/clientApi.js";

// 后端在 ApplicationStarted 里才拍启动残留,界面可能先读到空串(未知):按间隔有限次重试。
export const RESIDUE_POLL_LIMIT = 10;
const RESIDUE_POLL_INTERVAL_MS = 1000;
const RESIDUE_UNKNOWN = "";

function errorText(error) {
  const text = typeof error === "string" ? error : error?.message || error?.error || "";
  return String(text).trim() || "服务错误";
}

function wait(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function createFootprintStore(api, { sleep = wait } = {}) {
  const state = reactive({ footprint: null, residue: null, loading: false, busy: false, error: "", residueDismissed: false });

  async function refresh() {
    state.loading = true;
    try {
      state.footprint = await api.getManagedFootprint();
      state.error = "";
    } catch (error) {
      state.error = errorText(error);
    } finally {
      state.loading = false;
    }
    return state.footprint;
  }

  // loadResidue:拿到「已检测」的结果后缓存;一直未知时最多读 RESIDUE_POLL_LIMIT 次,结果仍为未知。
  async function loadResidue() {
    if (state.residue && state.residue.state !== RESIDUE_UNKNOWN) return state.residue;
    for (let round = 1; round <= RESIDUE_POLL_LIMIT; round += 1) {
      try {
        state.residue = await api.getLaunchResidue();
      } catch (_error) {
        state.residue = { state: RESIDUE_UNKNOWN };
      }
      if (state.residue?.state !== RESIDUE_UNKNOWN || round === RESIDUE_POLL_LIMIT) break;
      await sleep(RESIDUE_POLL_INTERVAL_MS);
    }
    return state.residue;
  }

  // restoreAll:进行中再点返回 null;失败时后端不带清单,重读一次让界面看到还剩什么。
  async function restoreAll(options) {
    if (state.busy) return null;
    state.busy = true;
    try {
      state.footprint = await api.restoreAllManaged(options);
      state.residueDismissed = true;
      state.error = "";
      return { ok: true, error: "" };
    } catch (error) {
      await refresh();
      return { ok: false, error: errorText(error) };
    } finally {
      state.busy = false;
    }
  }

  function dismissResidue() {
    state.residueDismissed = true;
  }

  return { state, refresh, loadResidue, restoreAll, dismissResidue };
}

export const footprintStore = createFootprintStore({ getLaunchResidue, getManagedFootprint, restoreAllManaged });
