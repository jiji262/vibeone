VibeOne 0.1.0 是第一个独立发布的版本：用你自己的 API Key 和模型渠道接入 Cursor、Claude Code 和 Codex，模型请求从这台电脑直接发往你选的渠道；Key 与用量数据只保存在本机。

主要功能

- 渠道与模型：一份连接信息接入多个模型；渠道可复制（Key 需重新填写），模型可批量启用与停用，「刷新列表」后标出新发现与本次未返回的模型。
- Claude Code / Codex 接管：接管 Claude Code 只改 settings.json 的 env 段，接管 Codex 时定向合并 config.toml；停用时只恢复接管改过的几项，接管期间你对其他配置的修改会保留（文件写法不支持合并时整份恢复）。Codex 的 auth.json 整份恢复，接管期间重新登录或换的 Key 不会保留。「VibeOne 改过的地方」清单可「全部还原」或「卸载前清理」。
- Cursor 接入：本机代理加一张本机根证书（安装需要管理员授权），把 Cursor 的 Chat 与 Agent 模型请求转发到你配置的渠道。
- 本机用量看板：汇总 Claude Code、Codex 的 token 用量与费用估算，可把当前筛选下的会话与请求明细导出为 CSV。内置价格表为 2026-10-09 版；内置价格表没收录的 Anthropic / OpenAI 模型按 LiteLLM 社区价格表估算，费用卡片注明其中按社区价估算的金额。价格表更新后，未定价、按社区价估算以及内置价格被修正的历史调用会在后台重算。
- 设置 › 用量：可分别开关「扫描 Claude Code 历史」「扫描 Codex 历史」「实时用量统计」与「自动更新社区价格」，也可手动「检查价格表」或「立即更新」社区价格表。VibeOne 为实时统计写入的设置不会让 Claude Code 或 Codex 记录提示词原文。
- 模型测速：结果保存在本机（最多 30 天），重启后仍显示测于多久之前；一次测试 10 个及以上已启用模型时先确认费用；OpenAI 渠道走 /v1/responses 返回 404/405 时，可一键改用 /v1/chat/completions 并重测。
- 请求诊断：Claude Code、Codex 与 Cursor 页显示本次运行最近失败的请求；诊断抽屉可按工具和状态码筛选、展开详情，生成预览后复制或另存诊断信息（已尽量遮住 Key 和令牌，发出前请再检查）。
- 配置与网络：「配置备份」可导出不含凭据的渠道与模型、从自动留存的恢复点恢复；「网络」可设出站代理（跟随系统 / 手动 / 直连）。config.yaml 无法加载时原文件保持不动并另存副本，界面提示正沿用上次可用的配置运行。
- 字体：中文使用系统自带字体；界面字体的 OFL 许可可在「设置 › 关于」与激活页底部查看。

安装

- macOS：按芯片下载 macos-arm64（Apple 芯片）或 macos-amd64（Intel）的 tar.gz，解压后把 VibeOne.app 拖进「应用程序」。本版只做了 ad-hoc 签名，首次打开提示「已损坏」时，在终端执行 xattr -cr /Applications/VibeOne.app
- Windows（Beta）：解压后直接运行其中的 exe，无需安装；exe 没有代码签名，SmartScreen 可能提示。
- Linux：附带 amd64 归档，仅供尝试，不在支持范围内。
