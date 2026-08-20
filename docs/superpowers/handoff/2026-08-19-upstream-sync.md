# 上游同步记录（2026-08-19）

## 上游关系

本仓库 fork 自 [leookun/cursor-byok](https://github.com/leookun/cursor-byok)（MIT）。

| 项 | 值 |
|---|---|
| fork 基线 | 上游 `622a57f`（2026-08-04） |
| 我们的起点 | `f9ebae0`「CursorHub 初始版本」（2026-08-05，历史已压平） |
| 历史重写 | 2026-08-19 用 `git filter-repo` 从全史清除 `internal/certs/ca.key` 并强推，**所有提交 SHA 已变更**（旧 `639e35a` → 新 `f9ebae0`）。重写前的远程镜像备份在 `~/cursorhub-prefilter-backup-3fb54a2.git` |
| 本次同步到 | 上游 `e9d3845`（2026-08-19，tag v0.0.48 之后） |
| remote | `git remote add upstream https://github.com/leookun/cursor-byok.git` |

`LICENSE` 首行仍是 `Copyright (c) 2026 leookun`。MIT 要求保留版权与许可声明——**分发前需确认署名与来源披露是否到位**，本次同步未处理。

## 下次同步怎么做

```bash
git fetch upstream
git log --oneline --no-merges 622a57f..upstream/main   # 换成上次同步到的 commit
```

判断某个文件能不能整取，看三个哈希：

```bash
f=internal/backend/forwarder/projector.go
git show HEAD:$f | md5     # 我们现在
git show f9ebae0:$f | md5  # 我们 fork 时
git show 622a57f:$f | md5  # 上游 fork 基线
```

三者相同 → 可以 `git checkout upstream/main -- $f`。否则必须逐 hunk 人工合并。

### 两个必踩的坑

1. **上游历史不是线性的。** `b475166` / `85a4311` / `8f8d288`（read image）在 PR#270 侧分支上，不是 `9373e57` 的祖先。从 `8f8d288` 取 `service.go` 会静默回退整个 `9373e57` checkpoint 批。跨分支取文件前先跑 `git merge-base --is-ancestor A B`。
2. **`upstream/main` 的 forwarder 包不能整取。** 它引用 `service.contentBlobs` / `NewContentBlobStore` / 5 参 `NewPromptCompiler`，取之前必须先把 read-image 那批接线好。本次是先 pin `9373e57` 拿 checkpoint，再单独接 read-image。

## 明确不拿的东西

| 内容 | 原因 |
|---|---|
| `frontend/` 全部 | 前端已整体重写为 provider/model/client 三层 IA，上游只有 3 个 view |
| `frontend/src/i18n/generated/catalog.json` | 生成物，跑 `npm run build --scan` 重建 |
| `proto/` 重生（`2e265d4` 那 2792+3353 行） | 我们的 gen/ 是按现有 .proto 生成的，重抽 proto 要连 gen 一起重做 |
| `internal/backend/server/config/types.go` 整取 | 上游是单文件，我们已拆成 types/provider/modeladapter/client_binding 四个 |
| `3fc04ee` 配置导入导出 | 上游 `importedUserConfigDocument` 的 `LegacyRouting` 会在 yaml 解码时 panic（duplicated key 'routing'）；且 License 凭据不能被导出，上游没有这个概念 |
| `internal/ads` 相关 | 我们去广告去导流，永久不取 |

## 本次同步做了什么

### P0 安全：每安装实例独立根 CA（上游 `2b8d1c9`）

修复前：`internal/certs/ca.key` 被 git 跟踪并 `//go:embed` 进二进制，所有安装共用同一把根私钥且装进用户系统信任库。

两张作废的根证书（都已进 `legacySharedCASHA256s` / `legacySharedCASHA1s` 指纹表）：

| 证书 | SHA-1 | SHA-256 | 暴露面 |
|---|---|---|---|
| whistle CA（上游内置，本项目 08-05..08-14 也在用） | `C14B7488…1FC0` | `836E6B…E9FF` | **公开**，私钥在 leookun/cursor-byok 仓库里 |
| CursorHub Local Relay CA（08-14 起） | `91D51389…F9A1` | `D12446…120C` | 有本仓库权限的人 + 本机 |

相对上游的 4 处本地化改动（下次同步别被上游版本覆盖）：

1. `legacySharedCASHA256` 单常量 → `legacySharedCASHA256s` 列表（上游只认自己那张）
2. `generateCA` 的 subject 改回 `CursorHub Local Relay CA`，并补 `ExtKeyUsage: serverAuth`（上游不设 EKU = 无限制，会退回我们做过的硬化）
3. `LoadOrCreateManager` 增加「有 cert 无 key → 重新生成」分支。**这一条不加，所有存量用户升级后应用直接起不来**——旧版本只往 `data/` 写过 `ca.crt`，从来没有 `ca.key`，上游原版在这里返回 `installation CA is incomplete`
4. `darwin_cert.go` / `windows_cert.go` 的 SHA-1 常量同样改成列表

新增回归测试：`TestLoadOrCreateManagerReplacesLegacyCursorHubCertificate`、`TestLoadOrCreateManagerRecoversFromCertificateWithoutKey`、`TestGeneratedCAUsesCursorHubSubject`、`TestGeneratedCAConstraints`（EKU 断言从「没有非 serverAuth 的」升级成「恰好一条 serverAuth」，否则 EKU 被删会静默通过）。

### 其余批次

| 批 | 上游提交 | 内容 |
|---|---|---|
| D | `e9dc2e0` | `NetworkService/IsConnected` 精确路由恒回 200。此前落进通配路由拿 404，客户端扩展在慢请求约 10s 后探测到就判定断网并 abort 仍在流式返回的请求 |
| B | `2e265d4` `a7f9494` `9373e57` | checkpoint 幂等恢复、中断输出持久化、compaction append-only。整包 pin 到 `9373e57` |
| E-1 | `b475166` `85a4311` `8f8d288` | Read 工具读图片。修复前模型 100% 只能看到 `read binary bytes=N`，图片从未进过 provider 请求。图片按 SHA-256 落 `history/.blobs`，canonical history 保持纯文本，只在 provider 请求边界临时挂载 |
| C | `5d04b5b` `b7f8237` | tool call 与结果之间穿插 assistant 文本时不再被误判为悬空调用；Responses API 孤儿 tool 结果补占位 `function_call` |
| C | `fa36dc2` | thinking carrier：某轮次没有 reasoning 时用最近一轮的 thinking+signature 兜底 |
| C | `67a9c27` | Responses 请求带 `reasoning.summary="auto"` |
| — | `225de8b` 一行 | `finish_reason` 为空字符串时不再提前 flush。DeepSeek 这类会发 `finish_reason: ""` 的上游会重复发 `thinking_completed` |
| — | `297b56a` 四行 | CLI 模型列表补 `displayName` / `displayNameShort`，否则 Cursor CLI 里只显示裸 channel ID |

### 相对上游的本地适配（不是照抄）

- **`anthropic.go` hunk 6（我们独有）**：上游 `fa36dc2` 删掉了 `shouldIncludeAnthropicThinkingBlock` 里的 `ReasoningContent == ""` 闸门。但 `buildAnthropicThinkingConfig` 在「用户显式关闭推理」时返回的是 `{"type":"disabled"}`（**非 nil**），所以原样拿会给关闭推理的会话也塞空 thinking 块，与 body 里的 `thinking:{type:"disabled"}` 冲突必 400，而 `anthropicThinkingDisableFallbackBody` 只清 body 不清消息块，重试同样 400。新增 `anthropicThinkingBlocksExpected()` 做判定。
- 同上，`anthropicStableProviderMessageCount` 也改用同一个 helper。上游建议保持 `thinkingConfig != nil` 不动，**未采纳**：hunk 5 之后「只有 thinking 块的 assistant 消息」可能从被丢弃变成保留，两处传不同 flag 会让缓存断点计数与真实消息列表对不上。
- `service.go` 回贴了我们的两处：渠道失败的常规 `log.Printf`（带 model_id）、无名字无 call id 的孤儿 invocation 丢弃守卫（**必须排在上游新增的 `isKnownToolName` 检查之前**）。
- `token_usage.go` 回贴 `Model` / `Provider` 两行——用量看板的模型分布环全靠它，整取会让看板直接空。
- `host.go` 的 IsConnected 路由补了 `server.Upstream(DirectAction(...))` 臂，上游只有 Local 臂（我们保留 routing 双 action 架构）。
- `projector_fork_test.go` 删掉 `TestProjectCheckpointProjectionMergesToolCallWithCompletedResult`：它断言 `agentv1.ToolCall` 的 `tool_call_id` / `started_at_ms` / `completed_at_ms`，三个字段来自上游 `2f47f02` 重抽的 proto，我们没有。生产代码不受影响（forwarder 只用 `GrepArgs.ToolCallId` 这类 args 字段）。同步 proto 后可补回。

## 待办

1. **`edd59dc`「支持不设置推理强度」未拿**。需要改 4 个校验点（`types_provider.go:185` 是主写入路径，上游没有这个文件）+ 2 处 `normalizeReasoningEffort` + `model_adapter_benchmark.go` + 前端 5 处 + 三语 locale。是可用性改进不是修复，单独排期。
2. **LICENSE 署名与来源披露**未处理。
3. `internal/usage/runtime` 的 `TestFanoutShutdownDeadlineRetainsPendingHealth` 在并行负载下偶发失败（单独连跑 3 次全过），与本次同步无关。

## 验证

```
gofmt -l ./internal/ ./cursor-proxy-debugger/   # 空
go vet ./internal/... ./cursor-proxy-debugger/...  # 干净
go build ./...                                  # 通过
go test ./...                                   # 41 ok / 0 FAIL
git diff --check                                # 干净
```

前端未改动，`npm run build` 未跑。
