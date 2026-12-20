# VibeOne

VibeOne 是装在你电脑上的模型中继（Local Relay）：用你自己的 Key 和渠道，按协议接入 Cursor、Claude Code 和 Codex；模型请求从这台电脑直接发往你选的渠道。它还会在本机汇总 Claude Code、Codex 的 token 用量与费用估算。

API Key 和用量数据只保存在本机（`~/.vibeone`）；无广告、无返利链接。VibeOne 会联网的场景都列在下方「联网清单」一节。

## 界面预览

![中继控制台](docs/screenshots/relay.png)

| 模型与渠道 | Cursor 接入 |
| :---: | :---: |
| ![模型与渠道](docs/screenshots/models.png) | ![Cursor 接入](docs/screenshots/cursor.png) |
| **本机用量（日光）** | **本机用量（夜幕）** |
| ![本机用量（日光）](docs/screenshots/usage-day.png) | ![本机用量（夜幕）](docs/screenshots/usage-night.png) |
| **Claude Code 接管** | **设置与双主题** |
| ![Claude Code 接管](docs/screenshots/claude-code.png) | ![设置与双主题](docs/screenshots/settings.png) |

## 功能

- **渠道（Provider）/ 模型二层配置**：一份连接信息（Base URL + API Key）接入多个模型，支持从 `/v1/models` 拉取模型列表、逐模型调参（推理强度 / 上下文窗口 / 最大输出）
- **中继**：中继页只读，显示本机中继的运行状态和各工具的接入情况；「不经过中继」的开关在 Cursor 页，只影响 Cursor
- **Cursor 接入**：本机代理 + 一张系统信任的本机根证书（安装需要管理员授权），把 Cursor 的 Chat 与 Agent 模型请求转发到你配置的渠道；页内另有基于代理侧统计的用量标签
- **Claude Code / Codex 接管**：Claude Code 改写 `~/.claude/settings.json`；Codex（Beta）改写 `~/.codex/config.toml` 与 `auth.json`。停止服务、停用接管或退出时，Claude Code 只把接管写入的几项（请求地址、密钥与模型别名）恢复成本次接管前的值，接管期间对 `settings.json` 的其它修改会保留；Codex 的 `config.toml` 只把接管改写和暂时移走的几项恢复成本次接管前的值，接管期间的其它修改会保留（写法不支持定向合并时整份恢复），`auth.json` 整份恢复成本次接管前的版本。Claude Code 可顺带把 Claude 桌面 App 与 VS Code 扩展一起切过来
- **本机用量看板**：扫描 `~/.claude`、`~/.codex` 的本机会话历史并合并中继捕获，给出 token、费用估算、模型分布，以及按天、按工具 / 模型 / 项目的明细；只覆盖 Claude Code / Codex
- **模型连通性测速**：单模型 / 单渠道 / 全部批量测试
- **Cursor 账号（可选）**：独立登录，用于插件、Skills 和 MCP；中继期间 Cursor 窗口里显示的是本机占位账号
- **双主题**：日光 / 夜幕，应用内切换

## 平台

- **macOS**：主力平台。
- **Windows**：Beta。本机根证书写入「本机」根证书存储，影响这台电脑的所有用户。
- **Linux**：不提供安装包。

## 联网清单

| 目的地 | 什么时候 | 发送什么 | 能否关闭 |
|---|---|---|---|
| 你配置的渠道 | 每次模型请求；拉取模型列表和测速时 | 请求内容 + 你的 API Key | 不能（这是核心功能） |
| 百度，失败时换 DuckDuckGo | Cursor Agent 调用联网搜索时 | 模型生成的搜索词（可能带代码标识符或项目名） | 目前不能 |
| 目标网址 | Cursor Agent 抓取网页时 | 对目标 URL 的普通 GET 请求 | 目前不能 |
| Cursor 官方（`*.cursor.sh`） | Tab 补全、提交信息生成等不经过渠道的请求 | Cursor 原有的请求，但 Authorization 换成本机占位 token | 关掉 Cursor 接入即可 |
| `api2.cursor.sh` | 在「Cursor 账号」卡里登录后，插件、Skills、MCP 的请求 | 你的 Cursor 账号凭据 | 不登录就不会发 |
| `chatgpt.com` | 使用「本机 Codex 账号」渠道（实验）时 | 本机 Codex 的 OAuth 凭据与请求 | 不启用这个渠道就不会发 |
| 授权服务器 | 激活、每次启动、定期校验 | 激活码或授权凭据、设备标识、设备名、系统与架构、应用版本；服务器能看到你的 IP。服务器可以下发公告、要求升级、停用授权 | 不能（这是授权制的前提） |
| GitHub | 你点「检查更新」或「检查价格表」时 | 普通下载请求 | 不点就不会发 |
| GitHub（`raw.githubusercontent.com`） | 自动更新社区价格打开时（默认打开）每天最多一次，失败后每小时最多重试一次；你点「立即更新」时 | 下载 LiteLLM 社区价格表的普通请求，不带应用版本与设备信息 | 可以：在「设置 › 用量」关闭「自动更新社区价格」 |
| 本机 `127.0.0.1:18082` | 实时用量统计开启时，Claude Code / Codex 将数据发送到本机（默认关闭） | 用量指标与工具调用细节，可能含工具参数（例如命令和文件路径），Codex 还可能带上工具输出片段。为此 VibeOne 会在它们的配置里写入导出设置 | 可以：在「设置 › 用量」关闭「实时用量统计」 |
| 你原来配置的 OTel 导出地址 | 你在 Claude Code 或 Codex 里自己配置过 OTel 导出地址时 | 上一行收到的数据，原样转发。VibeOne 写入的设置不会让 Claude Code 或 Codex 记录提示词原文；如果你在别处（例如环境变量、项目设置或命令行参数）自己打开了提示词记录，提示词原文也会被接收并转发 | 可以：在「设置 › 用量」关闭「实时用量统计」 |

设置页「网络」里的出站代理作用于 VibeOne 自己发出的请求：渠道请求（含本机 Codex 账号）、模型列表与测速、联网搜索与网页抓取、转发给 Cursor 官方的请求、Cursor 账号的请求、授权校验、检查更新与检查价格表、拉取社区价格表，以及转发到你原来配置的 OTel 导出地址。选「手动」时经由你填写的代理，选「直连」时一律直连，环境变量与系统里的代理都不用。本机地址始终直连；Cursor 未被本机接管、直接放行的连接不受这项设置影响。

## 完全卸载

1. 在 Cursor 页移除本机根证书。授权失效、进不了 Cursor 页时手动删除：
   - macOS：先执行 `security remove-trusted-cert -d ~/.vibeone/data/ca.crt` 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 `VibeOne Local Relay CA`。
   - Windows：运行 `certlm.msc`，在「受信任的根证书颁发机构 › 证书」里删除 `VibeOne Local Relay CA`。
2. 在设置页打开「VibeOne 改过的地方」，点「卸载前清理」：还原 Claude Code、Codex 与 Cursor 的改动，并关掉全部接管开关。授权失效、进不了设置页时，从激活页底部的链接打开同一个清单。
3. 退出 VibeOne。
4. 删除数据目录：macOS 为 `~/.vibeone`，Windows 为 `%USERPROFILE%\.vibeone`。里面的 `config.yaml` 与配置恢复点 `config.yaml.bak-*` 都含 Key 明文。
5. 删除界面缓存目录，里面有一份配置副本（含 Key）：macOS 为 `~/Library/WebKit/com.vibeone.app`，Windows 为 `%APPDATA%\VibeOne.exe`。

## 声明

VibeOne 是独立产品，与 Cursor（Anysphere）、Anthropic、OpenAI 均无关联，也未获得它们的认可；相关名称与商标归各自所有者。

## macOS 首次运行

**当前发布包只做了 ad-hoc 签名，没有 Apple 公证（notarization）。** 从网上下载的 DMG 会带上隔离属性（`com.apple.quarantine`），首次打开时 macOS 弹出「VibeOne 已损坏，无法打开。你应该将它移到废纸篓。」——应用本身没有损坏，这是 Gatekeeper 对未公证应用的拦截提示。

最直接的解决办法：把应用拖进「应用程序」后，在终端里执行

```bash
xattr -cr /Applications/VibeOne.app
```

然后正常打开即可。

DMG 里附带的「提示损坏？点我.command」做的就是上面这条命令。它本身同样带隔离属性，双击会被拦下，需要：

1. 右键点击该文件 → 「打开」→ 在确认框里再点「打开」；
2. macOS 15 (Sequoia) 起右键「打开」不再提供绕过入口，改为：先双击一次（会被拒绝），再进「系统设置 → 隐私与安全性」，在底部找到被拦截的项目点「仍要打开」。

不想动终端也不想跑脚本时，第 2 条的「系统设置 → 隐私与安全性 → 仍要打开」对应用本体也适用。

公证落地后这一节和那个脚本都会删掉；计划见 `docs/superpowers/specs/2026-09-09-macos-notarization.md`。

## 开发

```bash
# 依赖：Go 1.22+、Node 18+、wails3 CLI、task
task dev          # 开发模式
task build        # 构建当前平台分发包
go test ./...     # 后端测试
cd frontend && npm run build && npm test   # 前端构建（含 i18n 扫描）与测试
```
