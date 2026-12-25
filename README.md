# VibeOne

简体中文 · [English](README_EN.md) · [下载](https://github.com/jiji262/vibeone/releases) · [参与贡献](CONTRIBUTING.md) · [安全反馈](SECURITY.md)

**免费开源，无需注册或激活。** 从 0.2.0 起，VibeOne 的桌面功能全部开放。模型渠道和第三方服务仍按各自规则计费。

VibeOne 是装在你电脑上的模型中继（Local Relay）：用你自己的 Key 和渠道，按协议接入 Grok Build、Claude Code 和 Codex；模型请求从这台电脑直接发往你选的渠道。它还会在本机汇总 Claude Code、Codex 的 token 用量与费用估算。

配置和用量记录保存在本机。模型请求会把必要的凭据和请求内容发送到你选择的渠道，详情见[联网清单](#联网清单)。应用无广告、无产品遥测，只在手动操作时检查应用更新。

## 快速开始

1. 在 [Releases](https://github.com/jiji262/vibeone/releases) 选择与你的系统和处理器匹配的 0.2.0 或更高版本，核对发布页的 SHA-256 后解压。也可以[从源码构建](#开发)。
2. **打开应用后，中继会自动尝试启动，并按已保存的开关重新接管客户端。** 首次打开前请先看下方的系统改动说明。需要手动启停时，在「中继」页点「启动服务」或「停止服务」。
3. 在「模型与渠道」添加渠道、填写服务地址和自己的 API Key，选好模型并测试连通性。在对应工具页查看改动清单后再启用接管。只看 Claude Code、Codex 的本机用量时，无需安装 Grok Build 根证书。
4. 不再使用时，在设置页打开「VibeOne 改过的地方」检查还原状态。卸载前请先完成[清理步骤](#完全卸载)。

### 首次打开前了解系统改动

- 在 macOS 和 Windows 上，已信任本机证书时，中继启动会尝试写入 Grok Build 代理设置并更新登录缓存。证书未受信任时会尝试清理本应用残留的设置。macOS 还会检查并尝试移除旧版本的共享证书。
- 在 Linux 上，应用不管理系统证书信任。中继启动时仍会尝试写入 Grok Build 设置。使用前请先备份，并确认是否需要这项集成。
- 若 Grok Build 设置无法解析、代理项冲突，或 macOS 的 `NODE_EXTRA_CA_CERTS` 已指向其他证书，应用会保留原值并停止写入。启动可能因此失败。请先备份并核对原有配置，保留工作网络需要的设置。

### 从旧版本升级

旧版仍能打开时，先关掉不再需要的接管开关，停止中继并退出。安全备份 `~/.vibeone` 和相关客户端配置后再替换应用。旧版无法进入主界面时，先退出旧进程并完成备份，直接下载新版即可。无需清空数据目录，渠道、模型、用量与恢复点继续使用。仅停止服务不会关闭接管开关，重新打开会按原开关恢复接管。

新版启动和运行中继均不依赖旧授权文件，不会自动删除它。只有主动生成诊断报告时，应用才会尝试只读识别旧文件中的敏感值，用于遮盖本地日志。无法安全读取时跳过该段日志。请勿分享原始配置、旧授权文件或备份。

## 界面预览

截图使用示例数据。

![中继控制台](docs/screenshots/relay.png)

| 模型与渠道 | Grok Build 接入 |
| :---: | :---: |
| ![模型与渠道](docs/screenshots/models.png) | ![Grok Build 接入](docs/screenshots/cursor.png) |
| **本机用量（日光）** | **本机用量（夜幕）** |
| ![本机用量（日光）](docs/screenshots/usage-day.png) | ![本机用量（夜幕）](docs/screenshots/usage-night.png) |
| **Claude Code 接管** | **设置与双主题** |
| ![Claude Code 接管](docs/screenshots/claude-code.png) | ![设置与双主题](docs/screenshots/settings.png) |

## 年度回顾

把这一年的 token 用量和费用画成一张图：一圈年轮或一根羽枝是一天，颜色是当月用得最多的模型。在「用量」页点「年度回顾」打开，能存成分享图、长图或 PDF，也能用 cloudflared 生成最长 24 小时的临时链接。费用可以先隐藏再分享。

> **年度回顾用到的所有数据都保存在本机，不会上传到服务器。** 图里没有项目名、文件路径、对话内容和渠道名。只有你生成临时链接时，报告的长图才会经 Cloudflare 传给打开链接的人。

截图使用示例数据。

![年度回顾](docs/screenshots/annual-review.png)

| 年轮 | 羽毛 | PDF 报告的一页 |
| :---: | :---: | :---: |
| ![年轮分享图](docs/screenshots/annual-rings.png) | ![羽毛分享图](docs/screenshots/annual-feather.png) | ![PDF 报告的一页](docs/screenshots/annual-report.png) |

## 功能

- **渠道（Provider）/ 模型二层配置**：一份连接信息（Base URL + API Key）接入多个模型，支持从 `/v1/models` 拉取模型列表、逐模型调参（推理强度 / 上下文窗口 / 最大输出）
- **中继**：在中继页启停本机服务，查看运行状态和各工具的接入情况；「不经过中继」的开关在 Grok Build 页，只影响 Grok Build
- **Grok Build 接入**：本机代理 + 一张系统信任的本机根证书（安装需要管理员授权），把 Grok Build 的 Chat 与 Agent 模型请求转发到你配置的渠道；页内另有基于代理侧统计的用量标签
- **Claude Code / Codex 接管**：Claude Code 改写 `~/.claude/settings.json`；Codex（Beta）改写 `~/.codex/config.toml` 与 `auth.json`。停止服务、停用接管或退出时，Claude Code 只把接管写入的几项（请求地址、密钥与模型别名）恢复成本次接管前的值，接管期间对 `settings.json` 的其它修改会保留；Codex 的 `config.toml` 只把接管改写和暂时移走的几项恢复成本次接管前的值，接管期间的其它修改会保留（写法不支持定向合并时整份恢复），`auth.json` 整份恢复成本次接管前的版本。Claude Code 可顺带把 Claude 桌面 App 与 VS Code 扩展一起切过来
- **本机用量看板**：扫描 `~/.claude`、`~/.codex` 的本机会话历史并合并中继捕获，给出 token、费用估算、模型分布，以及按天、按工具 / 模型 / 项目的明细；只覆盖 Claude Code / Codex
- **[年度回顾](#年度回顾)**：从本机用量生成年度报告与分享图，数据都保存在本机；保存前可以隐藏费用
- **模型连通性测速**：单模型 / 单渠道 / 全部批量测试
- **Grok Build 账号（可选）**：独立登录，用于插件、Skills 和 MCP；中继期间 Grok Build 窗口里显示的是本机占位账号
- **双主题**：日光 / 夜幕，应用内切换

## 平台

- **macOS**（Apple Silicon、Intel）：下载 `macos-arm64.tar.gz` 或 `macos-amd64.tar.gz`。应用仅做 ad-hoc 签名，未经 Apple 公证。请核对来源与校验值，遇到系统安全警告时可选择从源码构建。
- **Windows x64**（Beta）：下载 `windows-amd64.zip`。本机根证书写入「本机」根证书存储，影响这台电脑的所有用户。
- **Linux x64**（实验性）：下载 `linux-amd64.tar.gz`，需 GTK 3 与 WebKitGTK 4.1。部分系统集成功能仅适用于 macOS 和 Windows。

## 联网清单

| 目的地 | 什么时候 | 发送什么 | 能否关闭 |
|---|---|---|---|
| 你配置的渠道 | 每次模型请求；拉取模型列表和测速时 | 请求内容 + 你的 API Key | 不能（这是核心功能） |
| 百度，失败时换 DuckDuckGo | Grok Build Agent 调用联网搜索时 | 模型生成的搜索词（可能带代码标识符或项目名） | 目前不能 |
| 目标网址 | Grok Build Agent 抓取网页时 | 对目标 URL 的普通 GET 请求 | 目前不能 |
| Grok Build 官方（`*.cursor.sh`） | Tab 补全、提交信息生成等不经过渠道的请求 | Grok Build 原有的请求，但 Authorization 换成本机占位 token | 关掉 Grok Build 接入即可 |
| `api2.cursor.sh` | 在「Grok Build 账号」卡里登录后，插件、Skills、MCP 的请求 | 你的 Grok Build 账号凭据 | 不登录就不会发 |
| `chatgpt.com` | 使用「本机 Codex 账号」渠道（实验）时 | 本机 Codex 的 OAuth 凭据与请求 | 不启用这个渠道就不会发 |
| GitHub | 你点「检查更新」或「检查价格表」时 | 普通下载请求 | 不点就不会发 |
| GitHub | 你点击项目或反馈链接时 | 由系统浏览器打开对应页面，遵循浏览器的网络和登录设置 | 不点就不会发 |
| GitHub（`raw.githubusercontent.com`） | 自动更新社区价格打开时（默认打开）每天最多一次，失败后每小时最多重试一次；你点「立即更新」时 | 下载 LiteLLM 社区价格表的普通请求，不带应用版本与设备信息 | 可以：在「设置 › 用量」关闭「自动更新社区价格」 |
| Cloudflare（`trycloudflare.com`、`*.trycloudflare.com`、`*.argotunnel.com`、`api.cloudflare.com`） | 你在年度回顾里点「生成链接」之后，到停止分享、退出应用或满 24 小时为止 | 年度报告的长图。拿到链接的人都能打开，他们的访问经 Cloudflare 转发到这台电脑。连接由你自己安装的 cloudflared 建立 | 不点就不会发 |
| 本机 `127.0.0.1:18082` | 实时用量统计开启时，Claude Code / Codex 将数据发送到本机（默认关闭） | 用量指标与工具调用细节，可能含工具参数（例如命令和文件路径），Codex 还可能带上工具输出片段。为此 VibeOne 会在它们的配置里写入导出设置 | 可以：在「设置 › 用量」关闭「实时用量统计」 |
| 你原来配置的 OTel 导出地址 | 你在 Claude Code 或 Codex 里自己配置过 OTel 导出地址时 | 上一行收到的数据，原样转发。VibeOne 写入的设置不会让 Claude Code 或 Codex 记录提示词原文；如果你在别处（例如环境变量、项目设置或命令行参数）自己打开了提示词记录，提示词原文也会被接收并转发 | 可以：在「设置 › 用量」关闭「实时用量统计」 |

设置页「网络」里的出站代理作用于 VibeOne 自己发出的请求：渠道请求（含本机 Codex 账号）、模型列表与测速、联网搜索与网页抓取、转发给 Grok Build 官方的请求、Grok Build 账号的请求、检查更新与检查价格表、拉取社区价格表、确认年度回顾的临时链接能不能打开，以及转发到你原来配置的 OTel 导出地址。选「手动」时经由你填写的代理，选「直连」时一律直连，环境变量与系统里的代理都不用。本机地址始终直连；Grok Build 未被本机接管、直接放行的连接，以及临时链接用的 cloudflared，不受这项设置影响。

## 完全卸载

1. 在 Grok Build 页移除本机根证书。若无法打开应用，手动移除证书。
   - macOS：先执行 `security remove-trusted-cert -d ~/.vibeone/data/ca.crt` 撤掉信任设置（需要管理员授权），再打开「钥匙串访问」，在「登录」钥匙串里删除 `VibeOne Local Relay CA`。
   - Windows：运行 `certlm.msc`，在「受信任的根证书颁发机构 › 证书」里删除 `VibeOne Local Relay CA`。
2. 在设置页打开「VibeOne 改过的地方」，点「卸载前清理」：还原 Claude Code、Codex 与 Grok Build 的改动，并关掉全部接管开关。
3. 退出 VibeOne。
4. 删除数据目录：macOS 为 `~/.vibeone`，Windows 为 `%USERPROFILE%\.vibeone`。里面的 `config.yaml` 与配置恢复点 `config.yaml.bak-*` 都含 Key 明文。
5. 删除界面缓存目录，里面有一份配置副本（含 Key）：macOS 为 `~/Library/WebKit/com.vibeone.app`，Windows 为 `%APPDATA%\VibeOne.exe`。

## 声明

VibeOne 是独立产品，与 Grok Build、Claude Code 和 Codex 的提供方均无关联，也未获得它们的认可。相关名称与商标归各自所有者。

## 开发

建议使用 Go 1.26.3（模块声明最低 1.25）、Node.js 24、Yarn Classic 1.22.22、Task 3、protoc 35.1。macOS 需要 Xcode Command Line Tools，Linux 需要 GCC、pkg-config、GTK 3 与 WebKitGTK 4.1 的开发包。将 Go 的 bin 目录加入 PATH 后执行以下命令。

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0-alpha.74
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.20.0
task common:build:frontend
go build ./...
go test ./...
(cd frontend && npm test)
```

首次构建会安装锁定的前端依赖并生成绑定。无需安装 Grok Build、配置 API Key 或连接任何授权服务。开发运行用 `task dev`，在本机打包用 `task build`。更多验证和发布说明见[贡献指南](CONTRIBUTING.md)。

## 许可与致谢

感谢 [leookun/cursor-byok](https://github.com/leookun/cursor-byok) 的开源工作。VibeOne 基于其 Go 版本继续开发，在 [MIT 许可](LICENSE) 下发布。协议定义与模板的来源、第三方权利边界及依赖许可见[第三方声明](THIRD_PARTY_NOTICES.md)与[许可全文](THIRD_PARTY_LICENSES.txt)。使用 Grok Build 等第三方产品仍需遵守各自适用的服务条款。

## 友情链接

- [LINUX DO](https://linux.do/)：新的理想型社区
