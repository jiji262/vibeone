import test from "node:test";
import assert from "node:assert/strict";
import { modalState, resolveModal, showModal } from "../src/composables/useModal.js";

// 第三个按钮只在传了 extraText 时出现;弹窗状态是全局共享的,下一次普通确认框必须把它清掉,
// 否则三选一之后的任何确认框都会多出一个按钮。
test("extraText 只对本次弹窗生效,点第三个按钮 resolve 为 extra", async () => {
  const pending = showModal({ title: "停用接管", extraText: "恢复接管前的值" });
  assert.equal(modalState.extraText, "恢复接管前的值");
  resolveModal("extra");
  assert.equal(await pending, "extra");
  const ordinary = showModal({ title: "提示" });
  assert.equal(modalState.extraText, "", "普通确认框不能带上一次的第三个按钮");
  resolveModal(true);
  assert.equal(await ordinary, true);
});
