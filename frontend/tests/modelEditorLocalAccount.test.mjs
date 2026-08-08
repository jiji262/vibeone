import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// finding #8:本机 Codex 账号(local-codex)Provider 的「Provider 类型」控件此前
// 未跟随 isLocalAccount 禁用,用户可切到 anthropic 构造一个前端校验放行、
// 后端必然拒绝(types.go: credentialSource=local-codex 时 type 必须为 openai)
// 的无效状态。仓库没有 Vue 组件挂载测试基础设施(无 @vue/test-utils/jsdom),
// 这里改为对源码做定向静态断言:直接锁定「Provider 类型」SegmentedControl
// 那个模板块,确认它绑定了 :disabled="isLocalAccount",而不是泛泛搜索整份
// 文件里是否出现过 isLocalAccount 字样。
const modelEditorPath = fileURLToPath(new URL("../src/views/ModelEditor.vue", import.meta.url));

function extractProviderTypeControlBlock(source) {
  const anchor = source.indexOf("Provider 类型</span>");
  assert.ok(anchor >= 0, "未找到「Provider 类型」标签,ModelEditor.vue 结构可能已变化");
  const controlStart = source.indexOf("<SegmentedControl", anchor);
  assert.ok(controlStart >= 0, "「Provider 类型」标签后未找到 SegmentedControl");
  const controlEnd = source.indexOf("/>", controlStart);
  assert.ok(controlEnd >= 0, "SegmentedControl 标签未正常闭合");
  return source.slice(controlStart, controlEnd);
}

test("Provider 类型 SegmentedControl 必须随 isLocalAccount 禁用", () => {
  const source = readFileSync(modelEditorPath, "utf8");
  const block = extractProviderTypeControlBlock(source);
  assert.match(
    block,
    /:disabled="isLocalAccount"/,
    "本机 Codex 账号只读态下,「Provider 类型」控件必须禁用,否则用户可切到后端拒绝的 type",
  );
});
