import { onBeforeUnmount, ref } from "vue";

const MINUTE_MS = 60_000;

// 全部使用者共享一个每分钟走一次的时钟；最后一个使用者卸载时停表，不留常驻定时器。
const now = ref(Date.now());
let subscribers = 0;
let timer = null;

// useMinuteClock：返回当前时间（毫秒）的 ref，供「测于 N 分钟前」这类相对时间随时间刷新。
export function useMinuteClock() {
  subscribers += 1;
  if (timer === null) {
    now.value = Date.now();
    timer = setInterval(() => { now.value = Date.now(); }, MINUTE_MS);
  }
  onBeforeUnmount(() => {
    subscribers -= 1;
    if (subscribers === 0) {
      clearInterval(timer);
      timer = null;
    }
  });
  return now;
}
