import { computed, nextTick, onMounted, shallowRef, watch } from "vue";
import { posterFonts } from "@/composables/usePosterSheets";
import { paginate } from "@/state/annualSections.js";

// 两节之间的空:最少 gap,一页没放满时最多拉到 most。
const GAPS = { gap: 30, most: 52 };
const keyOf = (sections) => sections.join(" ");

// useReportPages 把各节分到 PDF 的几页里,返回每页的 { items: 有哪几节, gap }。长图只有一页。
// root 是装着各页的元素,options 返回 { sections, paged };watched 是会改变高度的东西。
export function useReportPages(root, options, { atFullSize, watched }) {
  const cut = shallowRef({ key: "", pages: [] });
  // 还没分好,或者换成节不一样的另一份回顾时,先全放在一页里。只是数字更新时沿用原来的分法:
  // 合并成一页再分开,页面会忽然变矮,正在看的位置就跳了。
  const pages = computed(() => {
    const { sections } = options();
    return cut.value.key === keyOf(sections) ? cut.value.pages : [{ items: sections, gap: GAPS.gap }];
  });

  async function arrange() {
    await nextTick();
    const { sections, paged } = options();
    if (!paged || !root.value) return;
    const { room, heights } = atFullSize(() => {
      const bodies = [...root.value.querySelectorAll(".ar-body")];
      return { room: bodies[0].clientHeight, heights: bodies.flatMap((body) => [...body.children]).map((node) => node.getBoundingClientRect().height) };
    });
    const next = { key: keyOf(sections), pages: paginate(heights, { room, ...GAPS }).map(({ items, gap }) => ({ gap, items: items.map((index) => sections[index]) })) };
    if (JSON.stringify(next) !== JSON.stringify(cut.value)) cut.value = next;
  }

  watch(watched, arrange, { flush: "post" });
  onMounted(async () => {
    await arrange();
    await posterFonts();
    await arrange();
  });
  return pages;
}
