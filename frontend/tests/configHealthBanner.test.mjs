import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// 仓库没有 Vue 组件挂载测试设施,这里对横幅模板做定向静态断言。
const bannerSource = readFileSync(new URL("../src/components/ConfigHealthBanner.vue", import.meta.url), "utf8");

test("横幅在非降级但有副本路径时同样显示", () => {
  const rootCondition = bannerSource.match(/<div\s+v-if="([^"]+)"/)?.[1] ?? "";
  assert.match(rootCondition, /appState\.configHealth\.degraded/);
  assert.match(rootCondition, /appState\.configHealth\.archivedPath/);
});

test("非降级分支提示原文已被覆盖并给出副本路径", () => {
  const start = bannerSource.indexOf("<template v-else>");
  assert.ok(start >= 0, "未找到非降级分支,横幅结构可能已变化");
  const block = bannerSource.slice(start, bannerSource.indexOf("</template>", start));
  assert.match(block, /无法加载的 config\.yaml 已被本次保存覆盖/);
  assert.match(block, /原内容副本：/);
  assert.match(block, /\{\{ appState\.configHealth\.archivedPath \}\}/);
});

test("降级分支告知在界面上保存会覆盖原文件,且覆盖前先另存副本", () => {
  const start = bannerSource.indexOf('<template v-if="appState.configHealth.degraded">');
  assert.ok(start >= 0, "未找到降级分支,横幅结构可能已变化");
  const block = bannerSource.slice(start, bannerSource.indexOf("</template>", start));
  assert.match(block, /在界面上保存会覆盖原文件（覆盖前会先另存副本）。/);
});
