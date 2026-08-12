# CursorHub Usage Phase 3 Realtime Implementation Plan

> **For agentic workers:** Codex MUST use `superpowers:executing-plans` task-by-task；Claude 可使用 `superpowers:subagent-driven-development`。Track every step with its checkbox.
>
> **2026-08-12 handoff audit:** 仅回填当前源码可证明且已在本机重新验证的实现/绿色步骤。历史 RED、逐任务独立 commit、Windows 真机 smoke 和完整 delivery gate 保持未勾选。

**Goal:** 在不影响模型流量的前提下，持续保存 Relay 四阶段、SSE/WS、OTLP 三信号和 Claude raw-body，并与 Phase 1 历史事实去重关联。

**Architecture:** Phase 1 已独占 `--usage-agent` lifecycle/installer/leader/query+event IPC。Relay 请求线程只把带 producer sequence 的 envelope `TrySubmit` 到内存队列，后台写 capture spool；OTLP 在 durable capture 后确认。agent 用一个 loopback listener mux HTTP/1 与 h2c gRPC，capture 与 exporter fan-out 使用不同 record schema/目录。

**Tech Stack:** Go 1.25、Phase 1 SQLite/CAS/IPC、OTLP proto v1.11.0、gRPC v1.83.0、`x/net/http2/h2c`、Unix socket/Windows pipe、Vue/Wails fixed Usage APIs。

---

## 前置边界

- Phase 3 不创建 agent runner、installer、leader 或第二个 IPC server；只扩展 Phase 1 server/client，并在 Task 2 增加 updater、应用卸载、orphan cleanup。
- 所有自有 runtime/data 文件只取 `internal/appdata` getter，且是 `UsageDataRootPath()` 子路径；业务包禁止拼接应用根路径或 Usage 相对路径。
- `CaptureEnvelope` 只经 adapter 变成 `usage.IngestBatch`；transport 不依赖 concrete SQLite store。
- Relay 状态只读且始终采集；UI 只有 Claude/Codex source toggles，agent/OTel 使用 Phase 1 的专用 Bridge 方法。

### Task 1: Producer envelope、Relay TrySubmit 与隔离的 capture/fan-out WAL

**Files:** Create `internal/usage/realtime/{types,relay_queue,capture_spool,fanout_spool,client,adapter}.go`; Modify `internal/usage/agent/server.go`, `internal/appdata/paths.go`; Test `internal/usage/realtime/{relay_queue,capture_spool,fanout_spool,adapter}_test.go`

- [ ] **Step 1: Write failing identity/isolation tests** — `TestRelayTrySubmitNeverTouchesDiskOrBlocks`: full queue returns false <1ms/zero FS；`TestQueueFullAccumulatesIrrecoverableSequenceGap`: 8..10 exact gap；`TestAcceptedBeforeFsyncReportsConservativeCrashGap`: crash 后 range 标 `exact=false`；`TestOwnedEnvelopeHasNoCallerAliases`: caller mutate maps/headers/bytes 无 race/变化；另测 capture/fanout cross-decode/roots、envelope dedupe、sequence lease restart。

- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/realtime -run 'Test(RelayTry|QueueFull|AcceptedBeforeFsync|OwnedEnvelope|CaptureAndFanout|EnvelopeDedupe|ProducerSequenceLease)' -count=1`; Expected: FAIL，realtime contract 尚不存在。
- [x] **Step 3: Implement exact contracts**

```go
type CaptureEnvelope struct { EnvelopeID, ProducerID string; Sequence uint64; Source, Kind, SessionID, RequestID, AttemptID string; OccurredAt time.Time; Attributes map[string]string; Headers http.Header; Payload []byte; ContentType, ContentEncoding string }
type RelaySink interface { TrySubmit(CaptureEnvelope) bool }
type CaptureRecord struct { Envelope CaptureEnvelope; CRC32 uint32 }
type TLSSnapshot struct { ServerName string; InsecureSkipVerify bool; CABundle, ClientCert, ClientKey []byte }
type FanoutRecord struct { FanoutID, Signal, DestinationID, Endpoint, Protocol, GRPCMethod, GRPCCompressor, ContentType, ContentEncoding string; TLS TLSSnapshot; Metadata map[string][]string; Attempt uint32; NextAttempt time.Time; Body []byte; Headers http.Header; CRC32 uint32 }
```

  Producer state 持久化/fsync `reserved_high` 与 `durably_spooled`；restart 从 reserved high 后继续，并把 `(durably_spooled,reserved_high]` 报为 conservative `potential-crash-loss, exact=false`（含可能未使用 lease），queue-full range 才是 exact irrecoverable。`NewOwnedEnvelope` deep-copy maps/header/slices；调用方之后不持有别名，`TrySubmit` 仅转移 immutable ownership并做 bounded channel send。worker fsync record 后推进 durable watermark，再发 IPC；agent commit 才 ack/delete。capture/fanout 只能写各自 record/root；segment length+payload+CRC、16 MiB rotate、坏尾隔离。
- [x] **Step 4: Verify GREEN** — Run: `go test -race ./internal/usage/realtime -count=1`; Expected: PASS；磁盘故障不阻塞 Relay，durable records 按 identity exactly-once ingest，未 fsync crash range 保守可见，capture/fan-out 互不读取。
- [ ] **Step 5: Commit** — `git add internal/usage/realtime internal/usage/agent/server.go internal/appdata/paths.go && git commit -m "feat(usage): 建立实时捕获队列"`

### Task 2: 仅补 updater、应用卸载与 orphan cleanup

**Files:** Create `internal/usage/agent/cleanup.go`; Modify Phase1 installer, updater/bridge/NSIS, `scripts/usage-windows-smoke.ps1` (`-Cleanup`); Test cleanup/updater/bridge

- [ ] **Step 1: Write failing cleanup tests** — updater 顺序为 stop→restore overlay→replace→Phase 1 installer reinstall/restart；`--usage-agent-uninstall` 清 registration/socket/token/overlay 但保留 DB/blob；missing executable/bundle 清 orphan registration 后退出；Windows portable exe 被移动/删除后 stale Task 被清理；Settings 的 `SetUsageAgentEnabled(false)` 完成 portable ZIP cleanup，之后 true 不经 IPC 直接本地重装；NSIS 只附加调用同一 uninstall entry。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/agent ./internal/updater ./internal/bridge -run 'Test(Update|Uninstall|Orphan|Portable|NSIS)' -count=1`; Expected: FAIL，Phase 1 lifecycle 尚无 delivery cleanup。
- [x] **Step 3: Implement cleanup without duplicating lifecycle** — 复用 Phase 1 固定 label `com.cursorhub.usage-agent` / task `\\CursorHub\\UsageAgent`、installer 与 leader。新增 updater hooks、CLI uninstall entry 和 agent periodic orphan check；cleanup 路径只取 appdata getter。portable ZIP 以 Settings/CLI 为主要卸载入口；NSIS before-delete 调相同入口作为附加保障。任何 cleanup 默认保留 UsageDataRoot 的事实库，只有显式数据删除走 Phase 1 `DeleteUsage`。
- [ ] **Step 4: Verify platforms** — Run: `go test ./internal/usage/agent ./internal/updater ./internal/bridge -count=1 && GOOS=windows go test -c ./internal/usage/agent -o /tmp/usage-agent-windows.test.exe`；Windows: `New-Item -ItemType Directory -Force artifacts | Out-Null; go build -o artifacts/usage-smoke-cursorhub.exe .; pwsh -File scripts/usage-windows-smoke.ps1 -Binary artifacts/usage-smoke-cursorhub.exe -Evidence artifacts/usage-windows-cleanup.json -Cleanup`。Expected: binary/artifact PASS cleanup；无第二套 lifecycle。
- [ ] **Step 5: Commit** — `git add main.go internal/usage/agent/cleanup.go internal/usage/agent/installer*.go internal/updater internal/bridge/usage.go build/windows/nsis/project.nsi && git commit -m "feat(usage): 补齐采集器更新卸载"`

### Task 3: 单 listener OTLP HTTP/1 + h2c gRPC 三信号

**Files:** Create `internal/usage/otel/{config,receiver,mux,http,grpc,decode}.go`; Modify `go.mod`, `go.sum`, `internal/usage/agent/runner.go`; Test `internal/usage/otel/receiver_test.go`

- [ ] **Step 1: Pin dependencies and write failing matrix** — Run: `go get go.opentelemetry.io/proto/otlp@v1.11.0 google.golang.org/grpc@v1.83.0 golang.org/x/net@v0.57.0`；tests cover three signals/protocols/encoding/single bind；固定 `http://127.0.0.1:18082/v1/{logs,traces,metrics}` 与 HTTP `X-CursorHub-Usage-Token`/gRPC lowercase metadata。HTTP wire 16MiB/decoded 64MiB 测 boundary/+1/gzip bomb（413、零 spool），gRPC `MaxRecvMsgSize=16MiB` 测 boundary/+1（ResourceExhausted）；32 random bytes base64url token；HTTP byte-equal、gRPC proto-equal；token never persists/exports。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/otel -run 'Test(Receiver|GRPC|SingleListener|Limit|LocalToken)' -count=1`; Expected: FAIL，receiver/limits/token redaction 未注册。
- [x] **Step 3: Implement one protocol mux** — `ReceiverConfig` 固定 address/paths/header 和 `MaxHTTPWireBytes=16<<20`、`MaxHTTPDecodedBytes=64<<20`、`GRPCMaxRecvMsgSize=16<<20`；runner 生成/读取 base64.RawURLEncoding 43-char secret。认证后、任何持久 envelope 前剥除 local auth；secret 仅在 owner-only token file/内存。bind 后 h2c 分流；HTTP LimitedReader 保存 entity再限量 decode，gRPC server option 限制并 deterministic marshal 标 reencoded；durable capture 后 ack；bind/auth/limit 失败不应用 overlay并报告 Health。
- [x] **Step 4: Verify GREEN** — Run: `go test -race ./internal/usage/otel -count=1 && go mod tidy && git diff --check`; Expected: PASS；进程只有一个 receiver listener，HTTP/1 与 h2c gRPC 都可用。
- [ ] **Step 5: Commit** — `git add go.mod go.sum internal/usage/otel internal/usage/agent/runner.go && git commit -m "feat(usage): 接收完整 OTLP 三信号"`

### Task 4: 独立 exporter fan-out 与 loop prevention

**Files:** Create `internal/usage/otel/{fanout,fanout_http,fanout_grpc}.go`; Modify `internal/usage/agent/health.go`; Test `internal/usage/otel/fanout_test.go`

- [ ] **Step 1: Write failing tests** — existing HTTP/gRPC/auth/TLS/loop/crash cases；hung test 注入 controlled `Clock` 与 `WithTimeout`（记录要求的30s并由测试触发 deadline，无 wall sleep），HTTP/gRPC timeout 均 reschedule+Health且第二 record 仍投递；receiver始终success。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/otel -run TestFanout -count=1`; Expected: FAIL，原 exporter transport 尚未建模。
- [x] **Step 3: Implement isolated fan-out** — 固化 transport snapshot；local durable 后异步 fanout。`FanoutOptions` 含 `AttemptTimeout`(production default30s)、`Clock`/retry timer、`WithTimeout`(production `context.WithTimeout`)；HTTP request 与 gRPC dial+invoke 共用 attempt context。timeout记health、1s→5m nextAt重排并释放worker继续drain。at-least-once，不影响receiver。
- [x] **Step 4: Verify GREEN** — Run: `go test -race ./internal/usage/otel -run TestFanout -count=1`; Expected: PASS；controlled deadline/clock 零真实等待且确认30s production value，后续drain，restart/ack-crash可重发且health可见，最多一hop。
- [ ] **Step 5: Commit** — `git add internal/usage/otel internal/usage/agent/health.go && git commit -m "feat(usage): 转发原有 OTel exporter"`

### Task 5: Reversible Claude/Codex overlay 与 absolute raw-body watcher

**Files:** Create filelock platform files, composer/overlay, `internal/usage/otel/{rawbody,rawbody_nofollow_unix,rawbody_nofollow_windows}.go`; Modify client lifecycle/service/agent/bridge and `scripts/usage-windows-smoke.ps1` (`-Realtime`); Test composer/raw nofollow/service/bridge

- [ ] **Step 1: Write failing byte/order/path tests** — composer 4态/order/restart tests；Claude JSON/Codex TOML 在 layer active 时 external unrelated edits 必须保留，owned-key edit 标 drift且零覆盖。raw tests 在首次观察后把 root 内真实 dir 换成 relative symlink，以及 root ancestor symlink/Windows junction，均零 commit/cursor并写 recoverable unsafe-path gap/action。

- [ ] **Step 2: Verify RED** — Run: `go test ./internal/clients ./internal/client ./internal/usage/overlay ./internal/usage/otel ./internal/usage/service ./internal/usage/agent ./internal/bridge -run 'Test(Composer|Original|ExternalEdit|Drift|RawNoFollow|ClaudeRaw|Codex|OTelAndSource)' -count=1`; Expected: FAIL，composer/no-follow wiring 不存在。
- [x] **Step 3: Implement composer + no-follow** — composer manifest 存 original、lastApplied bytes/fingerprint、Relay/OTel owned-key sets/layers。锁内读 live 做三方 merge：unowned live edits 回写 base并保留；owned key 若 live≠lastApplied 则保持文件不变、报 recoverable config-drift/action；clean 时重算 original→relay→otel atomic-write。Unix 从 `/` 逐组件 `openat(O_NOFOLLOW|O_DIRECTORY|O_CLOEXEC)`，最终 `O_NOFOLLOW`+fstat regular fd read；Windows 逐组件 handle-relative `NtCreateFile` with OPEN_REPARSE_POINT/BACKUP_SEMANTICS，拒绝 reparse tag，最终 handle 验 regular file。
  Exact layers/state：manifest/lock 只取 `UsageOverlayStatePath(tool)`/`UsageOverlayLockPath(tool)`。Claude 写 enable/enhanced、三 signal exporter/protocol/endpoint/header、`OTEL_LOG_{USER_PROMPTS,TOOL_DETAILS,TOOL_CONTENT}=1`、raw=`fmt.Sprintf("file:%s", UsageRawRootPath())`。Codex golden（43个`A` token）为 `[otel]\nexporter = { otlp-http = { endpoint = "http://127.0.0.1:18082/v1/logs", protocol = "binary", headers = { "X-CursorHub-Usage-Token" = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" } } }\nlog_user_prompt = true`。
- [ ] **Step 4: Implement watcher and verify** — stable两poll；每次read安全walk，unsafe path零提交/cursor。Run: `go test -race ./internal/clients ./internal/client ./internal/usage/overlay ./internal/usage/otel ./internal/usage/service ./internal/usage/agent ./internal/bridge -run 'Test(Composer|Original|ExternalEdit|Drift|RawNoFollow|ClaudeRaw|Codex|OTelAndSource)' -count=1`；Windows native additionally `go test ./internal/usage/otel -run TestRawNoFollow -count=1`。Expected: Unix symlink/Windows junction与ancestor替换PASS；4态/crash/external edit保留，owned drift停写，无外部编辑双off byte-exact original。
- [ ] **Step 5: Commit** — `git add internal/filelock internal/usage/{overlay,otel,service,agent} internal/clients internal/client internal/bridge/usage.go && git commit -m "feat(usage): 接入工具 OTel 与原始请求体"`

### Task 6: Relay 四阶段、provider usage 与 entity-byte fail-open capture

**Files:** Create `internal/backend/relay/{usage_observer,usage_provider}.go`; Modify `internal/backend/relay/{host,forward,claude,codex,codex_convert_forward,local_codex}.go`, `internal/client/service.go`; Test `internal/backend/relay/{usage_observer,usage_provider}_test.go` and existing Claude/Codex relay tests

- [ ] **Step 1: Write failing tests** — 四阶段 observation；Anthropic/OpenAI provider tokens；gzip entity SHA-256/downstream JSON；client `Accept-Encoding: br` 的 conversion upstream 必须主动协商 gzip；saturated queue 不改变 status/body/first-byte 且写 exact gap。

- [ ] **Step 2: Verify RED** — Run: `go test ./internal/backend/relay -run 'Test(Relay|ProviderUsage|UpstreamEntity|Saturated)' -count=1`; Expected: FAIL，observer/provider parser/entity contract 缺失。
- [x] **Step 3: Implement exact boundaries** — observer 只构造 owned envelope + `TrySubmit`。捕获 client/final-auth upstream request/upstream entity/downstream entity；recorder 保留 Flusher/Hijacker/Unwrap。provider parser 覆盖 Anthropic/OpenAI。direct path 保留客户端 Accept-Encoding；需 conversion 的 route 在发 upstream 前改为 `gzip` 主动协商；Transport `DisableCompression=true`，capture entity 后显式 gzip/deflate decode，转换结果重写 Content-Encoding/Length，downstream artifact 是实发 bytes。
- [x] **Step 4: Verify GREEN** — Run: `go test -race ./internal/backend/relay ./internal/client -count=1`; Expected: PASS；所有 relay variants、gzip/entity、provider usage、auth artifacts 可恢复，队列/磁盘失败不改变流量。
- [ ] **Step 5: Commit** — `git add internal/backend/relay internal/client/service.go && git commit -m "feat(usage): 捕获 Relay 四阶段证据"`

### Task 7: SSE/WS raw frames、转换响应与多来源 correlation

**Files:** Create `internal/backend/relay/{usage_stream,websocket}.go`; Modify `internal/backend/relay/{forward,codex_convert_forward,openai_stream_transcode}.go`, `internal/usage/realtime/adapter.go`; Test `internal/backend/relay/{usage_stream,websocket}_test.go`, `internal/usage/realtime/correlation_test.go`

- [ ] **Step 1: Write failing tests** — direct/converted SSE 同时保留 upstream/downstream frame order/raw payload且首字节不变；WS 保存 handshake、双向 opcode/payload/close；Relay+OTel+transcript 只聚合一次且三份 observations 可查；ambiguous match 保持分离并写 gap。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/backend/relay ./internal/usage/realtime -run 'Test(SSE|WebSocket|Correlation)' -count=1`; Expected: FAIL，frame/correlation 尚不存在。
- [x] **Step 3: Implement bounded stream capture** — raw tee/frame parsing 走 `TrySubmit`；conversion 记录上下游 SSE。handler 必须在 hop-header stripping 和 body read 前识别 WS Upgrade，WS 分支保留所需 Connection/Upgrade 再双向 proxy，sequence 单调。correlation 先 native IDs 再 fingerprint；Relay wins wire，provider/OTel usage 仅补缺，transcript wins Session。
- [x] **Step 4: Verify GREEN** — Run: `go test -race ./internal/backend/relay ./internal/usage/realtime ./internal/usage/aggregate -count=1`; Expected: PASS；client bytes 等价、逻辑 request 计一次、attempt 费用保留。
- [ ] **Step 5: Commit** — `git add internal/backend/relay internal/usage/realtime && git commit -m "feat(usage): 记录流事件并关联多来源"`

### Task 8: Health/gap diagnostics 与 Phase 3 gates

**Files:** Create `internal/usage/realtime/integration_test.go`, `internal/usage/otel/integration_test.go`; Modify `internal/usage/agent/health.go`, `frontend/src/state/usageState.js`, `frontend/src/views/UsageSettings.vue`; Test `frontend/tests/usageState.test.mjs`

- [ ] **Step 1: Write failing recovery/health tests** — existing gap/replay/health tests；Windows `-Realtime -Cleanup` checklist 再断言 junction/reparse+ancestor rejection、cross-process composer lock/4态、single HTTP1+h2c receiver/auth/limits、update/uninstall cleanup。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/realtime ./internal/usage/otel -run 'Test(RealtimeRecovery|AgentRestart|Health)' -count=1`；Windows: `New-Item -ItemType Directory -Force artifacts | Out-Null; go build -o artifacts/usage-smoke-cursorhub.exe .; pwsh -File scripts/usage-windows-smoke.ps1 -Binary artifacts/usage-smoke-cursorhub.exe -Evidence artifacts/usage-windows-realtime-red.json -Realtime -Cleanup`。Expected: binary exists；missing contracts FAIL。
- [x] **Step 3: Surface through existing fixed API** — 扩展 Health DTO，不加第17方法；显示 agent/event connection、receiver、persisted sequence、capture backlog、fan-out at-least-once backlog/duplicate risk、irrecoverable ranges、overlay/raw cursor。Relay 只读；重新应用 OTel 复用 setter，historical/rebuild scan 复用 typed `RunUsageScan`。
- [ ] **Step 4: Run delivery gates** — Run: `go test -race ./internal/usage/... ./internal/backend/relay ./internal/client ./internal/updater && go build ./... && go test ./... && (cd frontend && yarn build) && git diff --check`；Windows: `New-Item -ItemType Directory -Force artifacts | Out-Null; go build -o artifacts/usage-smoke-cursorhub.exe .; pwsh -File scripts/usage-windows-smoke.ps1 -Binary artifacts/usage-smoke-cursorhub.exe -Evidence artifacts/usage-windows-realtime.json -Realtime -Cleanup`。Expected: all PASS；native JSON逐项证明 reparse/composer/receiver/cleanup，不以跨编译代替。
- [ ] **Step 5: Commit** — `git add internal/usage internal/backend/relay frontend/src/state/usageState.js frontend/src/views/UsageSettings.vue frontend/tests/usageState.test.mjs && git commit -m "feat(usage): 完成实时采集诊断闭环"`

## Completion audit

- [ ] Phase 1 lifecycle ownership 未被复制；固定 macOS/Windows 名称、updater、portable/NSIS uninstall、orphan cleanup 均通过。
- [ ] Relay goroutine 只有 `TrySubmit`；capture/fan-out schema 和 appdata roots 隔离；每条 envelope 有 ProducerID/Sequence/EnvelopeID。
- [ ] OTLP logs/traces/metrics 由同一 listener 接收 HTTP/1 JSON/protobuf/gzip 与 h2c gRPC，fan-out 最多一 hop。
- [ ] Overlay 全顺序恢复 original bytes；Claude absolute raw directory 与 enhanced telemetry env 生效。
- [ ] Relay provider usage、四阶段 entity bytes、SSE/WS 可恢复，失败不改变客户端流量；Health 精确区分 backlog 与 irrecoverable gap。
