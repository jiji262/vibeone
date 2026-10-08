import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// 仓库没有 Vue 组件挂载测试设施,这里对 Modal 的按钮行做定向静态断言。
// 三选一时按钮行是 justify-end + 不换行的按钮,英日俄文案三个按钮加起来比卡片内宽(468px)还宽,
// 溢出会往左边伸出去被 overflow-hidden 裁掉(俄文的「取消」整个看不见)。
const modalSource = readFileSync(new URL("../src/components/ui/Modal.vue", import.meta.url), "utf8");

function buttonRowTag() {
  const extraButton = modalSource.indexOf('v-if="extraText"');
  assert.ok(extraButton >= 0, "未找到第三个按钮,Modal.vue 结构可能已变化");
  const rowStart = modalSource.lastIndexOf("<div", extraButton);
  return modalSource.slice(rowStart, modalSource.indexOf(">", rowStart) + 1);
}

test("有第三个按钮时按钮行允许换行,放不下就折到下一行而不是被裁掉", () => {
  assert.match(buttonRowTag(), /:class="extraText \? 'flex-wrap' : ''"/);
});

test("普通两按钮确认框的按钮行 class 保持原样(旧行为不变)", () => {
  const row = buttonRowTag();
  assert.match(row, /\sclass="mt-6 flex justify-end gap-\[10px\]"/);
  assert.doesNotMatch(row.replace(/:class="[^"]*"/, ""), /flex-wrap|flex-col/);
});
