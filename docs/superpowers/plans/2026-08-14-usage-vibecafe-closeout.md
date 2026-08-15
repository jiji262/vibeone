# 用量页对齐 vibecafe 收口计划

> 2026-08-14。基于三方对比:Chrome 里的 vibecafe.ai/usage 真实页面(90D/7D 双档实测)、
> 分支 codex/usage-dashboard 现状、~/codes/vibe-usage 源码。
> 决策已经 grill-me 确认,不再复议。

## 已确认的决策

1. **页面骨架**:单页到底(KPI→趋势/热力→4 张分布环形图→详细记录分页表),
   SESSIONS/REQUESTS 页签保留但降为次要入口,详细记录行点击可下钻。
2. **详细记录行粒度**:按日×(终端,工具,模型,项目)维度组合聚合,与 vibecafe 行密度一致。
3. **超集控件**:主页只留 vibecafe 同款;REQUEST KPI 组移除(REQUESTS 页签里本来就有),
   捕获等级筛选/快照价切换/时区选择器移入用量设置页。
4. **隐私打码眼睛**:不做。
5. **工具覆盖**:本轮不扩,维持 claude-code/codex。

## 参考页实测要点(照此实现)

- KPI 两排各 5 张,7D 档右上角有环比 delta 徽标(90D 未见,超过对比窗口则隐藏)。
- 趋势图自适应:≤7D「每日趋势」日柱(标签 8/9);90D「每周趋势」周柱(标签 5/17-5/23);
  Token/费用/时长三档切换,Token 档堆叠 输出/输入/缓存。
- 分时活跃:周几×24h 热力图,同款三档切换,右下「少→多」图例。
- 分布卡 2×2:终端/工具/模型/项目,环形图+图例(名称/数值/百分比),Token/费用切换。
- 详细记录:列=日期↓/终端/工具/模型/项目/输入 TOKEN/输出 TOKEN/缓存 TOKEN/预估费用,
  工具列是灰底胶囊,费用列绿色,分页「显示 1-100 条, 共 N 条」。

## 数据底座核对(vibe-usage vs 我们)

vibe-usage 的 30 分钟桶键 `source|model|project|hostname` 与我们 bucket 缓存维度
(source_tool/model/project/terminal/device)一一对应;会话 KPI 语义(turn=首 AI 响应→
下一 user 前最后 AI,activeSeconds=生成时长和)与现有 KPI 投影一致。数据层无缺口,
缺的全在查询与展示层。

## 任务

### T1 后端:rankings 补 terminal 维度
`rankingsFromCachedRows`(internal/usage/store/dashboard*.go)现只出 tools/models/projects,
分布卡需要第四个维度。RED:dashboard 查询断言 rankings 含 terminals。

### T2 后端:详细记录分页查询
新查询:按日×(terminal,tool,model,project)聚合 usage_buckets(日粒度行已在缓存中),
按日期倒序分页,行含 token 三段+预估费用。走 store→service→agent Service→bridge→
frontend api 全链。RED:store 层分页/排序/筛选口径测试;bridge 层接线测试。
注意:查询路径禁止碰 usageMutationMu(spec 有案)。

### T3 前端:分布环形图卡 ×4
新组件 UsageDistribution.vue(SVG donut+图例+Token/费用切换,纯计算入 usageChartModel.js
以便 node --test)。替换 UsageRankings 的文字排行;点击图例项仍下钻(保留现有能力)。

### T4 前端:详细记录表
新组件 UsageDailyRecords.vue:vibecafe 同款列/胶囊/绿色费用/分页条。行点击→带
(日期+维度)筛选跳 REQUESTS 页签。

### T5 前端:主页重排 + 控件下沉
UsageDashboard.vue 单页到底;REQUEST KPI 组下线(usageKpiModel 保留分组但主页不渲染);
捕获等级/快照价/时区三控件从 UsageFilters 移到 UsageSettings;趋势图按范围自适应
日/周粒度并切换标题;RANKINGS 遗留印刷风样式(大写字距标题/border-l/shadow-print)清除。

### T6 i18n + 验证基线
新文案补 en-US/ja-JP/ru-RU;`npm run build --scan` 重建 catalog;
门禁:`go build ./... && go test ./... && cd frontend && npm run build && npm test`。
