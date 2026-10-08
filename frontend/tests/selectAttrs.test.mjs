import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

// Select.vue 的模板是两个根节点（div + Teleport），又没有转发 $attrs：
// 写在 <Select> 上的 class / style 会被 Vue 静默丢掉，布局类只能放在包住它的元素上。
const srcDir = fileURLToPath(new URL("../src/", import.meta.url));
const selectSource = readFileSync(`${srcDir}components/ui/Select.vue`, "utf8");

// 已经存在、写了也不生效的用法。改成生效会改变现有布局，所以只登记、不修。
const KNOWN_DROPPED = new Set(["components/clients/steps/StepMapping.vue"]);

function vueFiles() {
  return readdirSync(srcDir, { recursive: true })
    .filter((file) => file.endsWith(".vue"))
    .map((file) => file.split("\\").join("/"));
}

function selectTags(source) {
  const tags = [];
  for (let start = source.indexOf("<Select"); start >= 0; start = source.indexOf("<Select", start + 1)) {
    const end = source.indexOf("/>", start);
    assert.ok(end > start, "<Select> 应为自闭合标签");
    tags.push({ start, end, text: source.slice(start, end) });
  }
  return tags;
}

test("Select.vue 仍是多根组件且不转发 $attrs（前提一变，下面的守卫要跟着改）", () => {
  assert.match(selectSource, /<Teleport to="body">/);
  assert.doesNotMatch(selectSource, /\$attrs|inheritAttrs/);
});

test("不在 <Select> 上写 class / style：Vue 会丢掉它们", () => {
  const offenders = [];
  for (const file of vueFiles().filter((name) => !KNOWN_DROPPED.has(name))) {
    const source = readFileSync(`${srcDir}${file}`, "utf8");
    for (const tag of selectTags(source)) {
      if (/\s:?(class|style)=/.test(tag.text)) offenders.push(file);
    }
  }
  assert.deepEqual(offenders, []);
});

test("预设下拉的拉伸类放在 Select 的直接父元素上", () => {
  const source = readFileSync(`${srcDir}components/providers/ProviderPresetPicker.vue`, "utf8");
  const [tag] = selectTags(source);
  const parentStart = source.lastIndexOf("<div", tag.start);
  const parentEnd = source.indexOf(">", parentStart) + 1;
  assert.equal(source.slice(parentEnd, tag.start).trim(), "", "Select 之前不应有兄弟节点");
  assert.match(source.slice(parentStart, parentEnd), /class="min-w-0 flex-1"/);
});
