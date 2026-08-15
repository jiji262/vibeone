# Claude Code 实施指令：CursorHub Atrium 重设计

把本目录的高保真设计应用到 cursorhub 仓库。**先通读 `README.md`**（token、组件、交互规范都在那里），实现时以 `CursorHub 新设计.dc.html` 为像素依据。

## 使用方式

把整个 `design_handoff_cursorhub_atrium/` 拷到仓库根目录（或任意位置），然后在仓库根目录运行 Claude Code，粘贴：

```
请阅读 design_handoff_cursorhub_atrium/README.md 和其中的 HTML 设计稿，
按 design_handoff_cursorhub_atrium/CLAUDE_CODE_PROMPT.md 的阶段计划，
将 frontend/ 重构为 Atrium 设计。每完成一个阶段停下来给我看效果。
```

## 范围与红线

- 只改 `frontend/`。**不动** Go 侧、`cursor-proxy/`、Wails 绑定与既有业务逻辑/接口调用。
- 视图层重写外观，逻辑（store、API 调用、i18n key 组织）尽量复用。
- 文案用设计稿内的中文原文；i18n 结构保留，更新 zh 文案，en 翻译对应更新。
- 旧「纸墨」主题（零圆角、朱红 #f04a00、纸纹背景）整体退役，不做兼容开关。

## 阶段计划

### 阶段 1 · Token 层
1. 重写 `frontend/src/style/global.css`：
   - 定义 `:root`（日光）与 `[data-theme="night"]`（夜幕）两组 `--atr-*` CSS 变量，值见 README「设计 Token」两张表。
   - 移除纸纹背景、零圆角规则、朱红变量。
   - `@font-face`：vendor Public Sans（400/500/600）与 Roboto Mono（400/500/600）的 woff2 到 `src/style/fonts/`（离线桌面应用，禁用 CDN）；字体栈 `'Public Sans','PingFang SC',system-ui` / 等宽 `'Roboto Mono',monospace`。
2. `frontend/tailwind.config.cjs`：colors 映射到 `var(--atr-*)`（`atr.canvas`、`atr.card`、`atr.ink`…），borderRadius/boxShadow 按 README 阶梯扩展；保留 iconify 插件。
3. 主题切换：`document.documentElement.dataset.theme`，持久化到现有设置存储；默认跟随系统。

### 阶段 2 · 全局壳 `layouts/MainLayout.vue`
按 `#1a` 左侧栏重建：232px 固定，macOS 红绿灯留白区（Wails 无边框窗口拖拽区保留 `--wails-draggable`），Logo 块（accent 方块 C + CursorHub / LOCAL RELAY），导航四项（中继/模型/用量/指南，含状态点、ON 徽标、模型计数徽标），底部账号卡 + 授权行 + 主题 ☀/☾ 胶囊 + 设置目录行。删除旧顶部标题栏与 LocaleSelect 的旧位置（语言切换移到激活页底部样式，主界面可放设置行内）。

### 阶段 3 · 路由与 IA
`/relay`（默认）、`/models`、`/usage`、`/guide`、`/activation`。删除 `/model-editor` 路由；`ModelEditor.vue` 的表单逻辑抽成 `components/ProviderDrawer.vue`。

### 阶段 4 · 逐页实现（每页对照锚点）
1. **Relay.vue**（`#1a`，夜幕 `#1f`）：SIGNAL PATH 卡（A/B/C 三格 + 两段流动虚线 + B 格 accent 高亮、端口复制）、直连模式底条、四张统计卡、本机文件行。
2. **Models.vue + ProviderDrawer.vue**（`#1d`，夜幕 `#3b`）：筛选 segmented + 搜索 + 「测试全部/新增 Provider」；Provider 卡就地展开模型行（成功/失败态、原始错误 JSON、重测）；抽屉两步表单（连接/模型，行内调参展开）。
3. **Usage.vue**（`#2a`，夜幕 `#3a`）：KPI×4（环比胶囊 + sparkline）、堆叠柱图（Y 轴网格 + 悬停气泡）、缓存命中率环 + 口径开关、按模型可展开表格、底部口径说明条。图表手写 div/SVG 即可（数据量小），不引入图表库。
4. **Guide.vue**（`#2b`，夜幕 `#3c`）：hero 卡 + 三卖点卡 + 上手三步条；插画用 `assets/illustrations/`，混合模式浅/深主题见 README「资产」。
5. **Activation.vue**（`#1g`，夜幕 `#3d`）：双栏；左表单（大号输入 52 高 + 聚焦环）、右三步卡 + 插画底格。
6. **状态集**（`#1h`）：空态（无 Provider）、首次三步向导、删除确认 Modal、成功 Toast；改造 `components/ui/{Button,Input,SegmentedControl,Switch,Modal,Toast}.vue` 至 README「组件规范」。

### 阶段 5 · 动效与收尾
README「动效」节：状态点呼吸、虚线流动、抽屉 260ms 滑入、Toast 淡入、聚焦环。全局检查两主题下的对比度与 hover 态。

## 验收清单

- [ ] 双主题所有页面与稿一致（1440×900 下逐屏对照锚点）
- [ ] 编辑 Provider 全程不离开列表页（抽屉）
- [ ] 模型测试失败能看到原始错误 JSON 并可单独重测
- [ ] 用量页三个时间段可切、口径开关生效、表格行可展开
- [ ] 主题切换即时生效并持久化；无任何残留朱红/零圆角样式
- [ ] 中文/英文 i18n 均可运行；`wails dev` 与打包均正常
