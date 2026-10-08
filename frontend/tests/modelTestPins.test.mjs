import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";

// 钉子测试:测速结果持久化(C20)前后,这些现有行为必须保持不变。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { default: Modal } = await import("../src/components/ui/Modal.vue");
const { buildProviderModelTestViews } = await import("../src/state/modelTestViews.js");

function viewOf(adapter, testResults) {
  const [view] = buildProviderModelTestViews([{ id: "p", adapters: [adapter] }], {
    toAdapters: (provider) => provider.adapters,
    getRequestHash: (item) => item.requestHash,
    testResults,
  });
  return view;
}

test("结果优先按 adapter.id 匹配：hash 已变时状态照旧显示，不回到待检测", () => {
  const adapter = { id: "ch-1", modelID: "m", displayName: "m", requestHash: "new-hash" };
  const result = { adapterID: "ch-1", requestHash: "old-hash", status: "success" };
  const view = viewOf(adapter, { "ch-1": result });
  assert.equal(view.rows[0].result, result);
  assert.equal(view.rows[0].status, "success");
  assert.equal(view.passed, 1);
});

test("没有 id 时按 requestHash 兜底匹配", () => {
  const adapter = { id: "", modelID: "m", displayName: "m", requestHash: "h" };
  const result = { adapterID: "invalid:h", requestHash: "h", status: "error" };
  const view = viewOf(adapter, { "invalid:h": result });
  assert.equal(view.rows[0].result, result);
  assert.equal(view.rows[0].status, "error");
});

// Button.vue 的样式不归本测试管:按钮只留文字,Modal 自己的标记逐字比对。
async function modalMarkup(props) {
  const context = {};
  await renderToString(createSSRApp({ render: () => h(Modal, props) }), context);
  return context.teleports.body
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/<button[^>]*>([^<]*)<\/button>/g, "<button>$1</button>");
}

const DIALOG_OPEN = "<div class=\"fixed inset-0 z-999 flex items-center justify-center p-4\" style=\"background:var(--atr-scrim);\">"
  + "<div class=\"relative z-10 w-full max-w-[520px] overflow-hidden rounded-3xl bg-card p-[26px] shadow-modal\">";

test("确认弹窗不传插槽时标记与改动前一致", async () => {
  assert.equal(
    await modalMarkup({ visible: true, title: "T", content: "C", confirmText: "OK" }),
    DIALOG_OPEN
      + "<span class=\"center-row h-[26px] w-fit gap-2 rounded-full px-[11px] text-[13px] font-semibold bg-warn-tint text-warn-ink\">需要确认</span>"
      + "<h3 class=\"mt-[14px] text-[20px] font-semibold tracking-[-0.015em] text-ink\">T</h3>"
      + "<p class=\"mt-[10px] max-h-[55vh] overflow-y-auto whitespace-pre-wrap break-words text-[15px] leading-[1.7] text-ink-2\">C</p>"
      + "<div class=\"mt-6 flex justify-end gap-[10px]\"><button>取消</button><button>OK</button></div></div></div>",
  );
});

test("确认弹窗隐藏、无取消、无 kicker 时标记与改动前一致", async () => {
  assert.equal(
    await modalMarkup({ visible: false, title: "删", content: "x", danger: true, showCancel: false, kicker: "" }),
    "<div class=\"fixed inset-0 z-999 flex items-center justify-center p-4\" style=\"background:var(--atr-scrim);display:none;\">"
      + "<div class=\"relative z-10 w-full max-w-[520px] overflow-hidden rounded-3xl bg-card p-[26px] shadow-modal\" style=\"display:none;\">"
      + "<h3 class=\"mt-[14px] text-[20px] font-semibold tracking-[-0.015em] text-ink\">删</h3>"
      + "<p class=\"mt-[10px] max-h-[55vh] overflow-y-auto whitespace-pre-wrap break-words text-[15px] leading-[1.7] text-ink-2\">x</p>"
      + "<div class=\"mt-6 flex justify-end gap-[10px]\"><button>确定</button></div></div></div>",
  );
});
