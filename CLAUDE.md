# VibeOne 开发守则

VibeOne 是本地中继桌面应用（Go + Wails v3 + Vue 3 + Tailwind），把用户自己的 API Key 和模型渠道接入 Cursor。

@docs/spec/top-rules.md

## 按需检索
`docs/spec/` 下的大文件不常驻。改下列路径前,先读对应 `##` 段(CM = common-mistakes.md,CV = conventions.md):
- `internal/usage/store/`(含 migrations)、`internal/usage/quicktally/` → CM「Artifact 分段读取」「持久索引代际」「用量定价」
- `internal/usage/collector/`、`internal/usage/realtime/` → CM「Usage 历史采集」「Artifact 分段读取」「测试设计」
- `internal/usage/otel/`、`internal/usage/runtime/`、`internal/usage/pricing/` → CM「OTel 恢复」「用量定价」
- `internal/usage/overlay/` → CM「OTel overlay 接管字段」
- `internal/usage/agent/`、`internal/cursor/`、`internal/appdata/`、`internal/app/` → CM「用量 agent 注册（macOS）」
- `internal/backend/forwarder/`、`internal/mitm/` → CM「Bidi 上行通道」「会话历史持久化」「启动路径」;CV「Cursor prompt-cache 请求稳定性」
- `internal/backend/agent/model/`、`internal/promptcache/` → CV「Cursor prompt-cache 请求稳定性」
- `internal/backend/relay/`、`internal/reqdiag/`、`frontend/src/state/requestDiagnostics.js` → CV「relay 与 forwarder 的错误/诊断契约」;CM「relay 直通流与诊断」
- `internal/backend/host*.go`、`internal/client/lifecycle*.go`、`internal/bridge/` → CM「启动路径」,以及「Artifact 分段读取」里的退出钩子条
- `internal/backend/server/config/`、`frontend/src/state/appState.js` 的保存 / 启动流程 → CM「配置加载与热重载」
- `internal/clients/`、`internal/client/restore_all.go`、`frontend/src/state/restoreChoice.js` → CM「客户端接管还原」;`internal/client/diagnostics_*.go`、`frontend/src/components/diagnostics/` → CM「诊断信息」
- `frontend/src/components/`、`frontend/src/composables/` → CM「前端组件」;`frontend/tests/`、`frontend/src/i18n/` → CM「前端测试」;界面文案、`frontend/src/state/onboarding.js`、`frontend/src/components/guide/`、README → CM「界面文案与状态口径」
- 新增或修改任何测试(`*_test.go`、`internal/testhome/`) → CM「测试设计」
- 没有命中:先 `grep -n '^## \|^### ' docs/spec/common-mistakes.md docs/spec/conventions.md` 列目录,再 `sed -n '起,止p'` 只读命中的那一段。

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

4. **界面系统（晨光 · 曜石 Horizon 双主题控制台）**
   - 双主题 CSS 变量定义在 `frontend/src/style/global.css`（默认 `:root` = 日光冷瓷面，`[data-theme="night"]` = 夜幕深海曜石面），tailwind token 全部映射到变量，模板禁止裸 hex。
   - **token 是生成物**：改配色改 `design_theme_v2/build_palette.py` 的基色后跑 `python3 emit_css.py`，把输出替换进 global.css 的 token 块，不要手改 hex。脚本负责推导 `-ink`/`-tint`/`on-*` 并保证双主题 AA（≥4.5:1）。
   - **语义分色**：每个功能域一个固定色，跨页面恒定 —— relay 绿（`accent`）/ input 蓝（`info`）/ output 紫 / cache 青 / cost 品红 / warn 琥珀 / danger 红 / idle 灰。图表三段、KPI 指示与 sparkline 都走这套映射。
   - **建筑感圆角与双主题立体层级**：`tailwind.config.cjs` 定义统一圆角阶梯（`sm: 6px`、`DEFAULT: 8px`、`md: 10px`、`lg: 12px`、`xl: 14px`、`2xl: 16px`、`3xl: 20px`、`badge/full: 9999px`），不要引入 `rounded-[Npx]` 任意值。带 `border` 的卡片叠加 `shadow-soft` / `shadow-hero`（纯深度投影与夜幕顶缘微高光，不含 1px 描边环，避免与 `border` 形成双边）；无 `border` 浮层与卡片使用 `shadow-card` / `shadow-pop` / `shadow-modal` / `shadow-drawer`。
   - **彩色底前景自动对比度校准**（`--atr-on-*`）：由 `build_palette.py` 按对比度自动选取深/浅文字（日光主色底配纯白字、夜幕高亮色底配深曜石字），文字场景统一使用 `-ink` 变体，禁止裸用基色当前景字。
   - **一色一义**：角色色不能兼职。模型分布环走独立的 `series-1..6` 序数梯度，不借角色色 —— 同一屏里紫已经表示「输出 token」，不能再表示「第三个模型」。
   - 字体：Source Sans 3（UI）+ IBM Plex Mono（数值 / model id / 端口 / SECTION 小标题），已 vendor 到 `frontend/src/style/fonts/`，不接 CDN。中文回退各平台自带字体（PingFang SC / Microsoft YaHei UI / Noto Sans CJK SC），不打包：PingFang 等系统字体不允许再分发，`fonts/` 只放 OFL 这类可再分发的字体（`fontLicenses.test.mjs` 钉住）；每款字体配一份 `OFL-<Family>.txt`（版权声明 + 许可全文），在设置 › 关于与激活页底部可展开查看（`fontNotices.test.mjs` 钉住）。
   - 单窗口控制台：侧栏导航 + 状态条 + 明暗主题快切，无自绘标题栏；编辑器经路由 `/model-editor?index=N` 进入。
   - 保留 `SegmentedControl.vue` 及其在 Provider 界面的使用。

5. **i18n**
   - `frontend/src/i18n/generated/catalog.json` 是纯生成物（`npm run build --scan` 重新生成），不要手改、冲突时按 locale 源文件语义合并后重建。
   - 新增界面文案后需在 `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json` 补翻译（zh-CN 由扫描自动带入）。

## 验证基线

```bash
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
cd frontend && npm run build && npm test
git diff --check
```

跨编译那两行是为了抓 build tag 分平台的包漏写 stub —— 只跑宿主 GOOS 测不出来（`unsupportedInstaller` 缺 `Restart` 就这样潜伏了很久）。`internal/cursor` 按 darwin / windows / 其余平台三分支实现，只验一边同样漏得掉，所以 linux 与 windows 都要跨编译验证。范围只能到这几个包：`internal/client` 以上会拉进 wails v3，它的 linux 分支需要 cgo 与系统头文件，从 macOS 跨编译必然失败，与代码正确性无关。
