# CursorHub 开发守则

CursorHub 是本地中继桌面应用（Go + Wails v3 + Vue 3 + Tailwind），把用户自己的 API Key 和模型渠道接入 Cursor。

@docs/spec/common-mistakes.md

## 架构约定（必须保持）

1. **Provider + Model 二层配置**
   - `Config.Providers` 是用户维护的权威状态；`Config.ModelAdapters` 是派生投影，永远不是写入源。
   - Go 侧归一化/投影逻辑在 `internal/backend/server/config/types.go`，与前端 `frontend/src/state/appState.js` 一一对应，双侧改一处必须同步看另一侧。

2. **模型兼容与路由**
   - `internal/modelcaps` 是模型能力表公共基础设施；渠道 hash 漂移容错在 `internal/modelchannel` + `internal/runtime`。
   - Anthropic 端点/system 格式/beta header 兼容逻辑在 `internal/backend/agent/model/anthropic.go`。
   - 保留 routing（直连上游）双 action 架构：`server.Upstream(DirectAction(...))`、`PolicyMiddleware`、`policy.go`。

3. **产品原则**
   - 无广告、无作者导流、无遥测。
   - 应用更新只允许用户手动触发（`internal/updater` 不得恢复启动自检或周期轮询）。

4. **界面系统（纸墨工程图纸风）**
   - 双主题 CSS 变量定义在 `frontend/src/style/global.css`（`data-theme="paper"/"ink"`），tailwind token 全部映射到变量，模板禁止裸 hex。
   - 圆角标尺见 `frontend/tailwind.config.cjs`：2026-08-12 起 `/usage` 对齐 Vibe Usage，radius 已从「全局归零」改为真实标尺（`rounded-lg` = 12px、`rounded-full` = 胶囊）。卡片用 `shadow-card`（柔和投影），控制类元素仍可用 `shadow-print`（偏移实心）；等宽字体担任展示字（font-num）。
   - 单窗口控制台：侧栏导航 + 状态条，无自绘标题栏；编辑器经路由 `/model-editor?index=N` 进入。
   - 保留 `SegmentedControl.vue` 及其在 Provider 界面的使用。

5. **i18n**
   - `frontend/src/i18n/generated/catalog.json` 是纯生成物（`npm run build --scan` 重新生成），不要手改、冲突时按 locale 源文件语义合并后重建。
   - 新增界面文案后需在 `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json` 补翻译（zh-CN 由扫描自动带入）。

## 验证基线

```bash
go build ./... && go test ./...
cd frontend && npm run build
git diff --check
```
