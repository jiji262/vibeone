import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from "vue";
import { showModal } from "@/composables/useModal";
import { usageApi } from "@/services/usageApi.js";
import { REACH_FAILED, REACH_OK } from "@/state/annualShare.js";
import { toUserError } from "@/state/appState";

// 还没定下来时多问几次;开好以后只是看看断没断。
const PENDING_MS = 1000;
const SETTLED_MS = 5000;
const NO_LINK = { state: "", url: "", reach: "", expiresAt: "", problem: "" };

// createShareStore 管应用里唯一的一条临时链接。状态只有一份、不跟着页面走:
// 点了生成就离开这一页,回来还看得到、停得掉,不会有一条自己不知道的链接开着。
export function createShareStore(api = usageApi) {
  const status = shallowRef(NO_LINK);
  const busy = ref(false);
  // 链接里现在放的是什么样子的报告
  const published = ref("");
  let viewers = 0;
  let answered = false;
  let timer = null;
  // 每发一次请求加一:停止之后才回来的旧状态不算数。
  let turn = 0;

  function pollLater() {
    clearTimeout(timer);
    // 没人在看,或者确实没有链接,就不用一直问。
    if (viewers === 0 || (answered && !status.value.state)) return;
    const pending = status.value.state && ![REACH_OK, REACH_FAILED].includes(status.value.reach);
    timer = setTimeout(poll, pending ? PENDING_MS : SETTLED_MS);
  }

  async function run(request) {
    clearTimeout(timer);
    const mine = ++turn;
    try {
      const next = await request();
      if (mine !== turn || !next) return;
      status.value = next;
      answered = true;
    } finally {
      if (mine === turn) pollLater();
    }
  }

  // 一时问不到就当没变,过一会儿再问。正在生成或停止时不问:它们自己会给出新状态。
  async function poll() {
    if (!busy.value) await run(api.annualShare).catch(() => {});
  }

  async function act(request, failure) {
    if (busy.value) return;
    busy.value = true;
    try {
      await run(request);
    } catch (error) {
      await showModal({ title: failure, content: toUserError(error), showCancel: false });
    } finally {
      busy.value = false;
      pollLater();
    }
  }

  // publish 生成链接;已经有链接时换掉里面的内容,地址不变。makeImage 返回空串表示画到一半离开了这一页,当没点过。
  const publish = ({ look, title, makeImage }) => act(async () => {
    const image = await makeImage();
    if (!image) return null;
    const next = await api.shareAnnualReport({ title, image });
    published.value = look;
    return next;
  }, "没能生成链接");
  const stop = () => act(api.stopAnnualShare, "没能停止分享");

  function watch() {
    viewers += 1;
    void poll();
  }
  function unwatch() {
    viewers -= 1;
    if (viewers === 0) clearTimeout(timer);
  }
  return { status, busy, published, publish, stop, watch, unwatch };
}

const shared = createShareStore();

// useAnnualShare 把临时链接接到页面上。look 返回一个字符串,代表页面上这份报告现在的样子。
export function useAnnualShare(look, store = shared) {
  const { status, busy, published, stop } = store;
  const outdated = computed(() => Boolean(status.value.state && published.value) && published.value !== look());
  onMounted(store.watch);
  onBeforeUnmount(store.unwatch);
  return { status, busy, outdated, stop, publish: (options) => store.publish({ ...options, look: look() }) };
}
