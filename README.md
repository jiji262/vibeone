# CursorHub

CursorHub 是一个本地中继（Local Relay）桌面应用：把你自己的 API Key 和模型渠道接入 Cursor。

Cursor 客户端的请求经本机代理转发到你配置的 Provider（OpenAI 兼容 / Anthropic），密钥只保存在本地。

## 功能

- **Provider / 模型二层配置**：一份连接信息（Base URL + API Key）接入多个模型渠道，支持从 `/v1/models` 拉取模型列表、逐模型调参（推理强度 / 上下文窗口 / 最大输出）
- **请求链路总览**：`Cursor → 本地代理 → Provider` 链路状态、直连模式旁路开关、会话统计（缓存命中率 / 轮次 / Token / 估价）
- **模型连通性测速**：单模型 / 单 Provider / 全部批量测试
- **Cursor 控制面账号**：独立登录，用于插件、Skills 和 MCP，不影响 Cursor 客户端账号
- **cursor-agent CLI 支持**：CLI 请求同样经本地代理转发
- **纸墨双主题**：paper（暖纸浅色）/ ink（暖炭深色），应用内切换

## 开发

```bash
# 依赖：Go 1.22+、Node 18+、wails3 CLI、task
task dev          # 开发模式
task build        # 构建当前平台分发包
go test ./...     # 后端测试
cd frontend && npm run build   # 前端构建（含 i18n 扫描）
```

## 许可

MIT，见 [LICENSE](./LICENSE)。
