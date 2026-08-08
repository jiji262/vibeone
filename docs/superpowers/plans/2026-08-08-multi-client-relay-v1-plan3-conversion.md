# 多客户端接入 V1 — Plan 3/5:responses↔chat 协议转换 + Claude 生态联动开关

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Codex 客户端(恒发 Responses 形态)可以接入 chat/completions 形态的 OpenAI 兼容渠道:relay 在请求方向做 responses→chat 转换、响应方向做 chat→responses 转换(非流式整体转换 + 流式 SSE 逐帧实时转译,绝不整体缓冲),替换 `codex.go` 现有的「形态不匹配→503」分支;同时给 relay 全部转发路径接入 `providerStreamIdleTimeout` 空闲兜底。另交付 Claude 生态三个联动开关(VS Code 扩展 primaryApiKey / 跳过首次引导 / Claude 桌面 App 3p 网关 profile)的落盘实现与生命周期同步。

**Architecture:** 协议转换全部落在 `internal/backend/relay` 新文件:请求/非流式响应转换是 `map[string]any` 上的纯函数(`openai_convert_request.go` / `openai_convert_response.go`),流式转译是带工具调用累积状态机的逐帧转译器(`openai_stream_transcode.go`),由 `codex.go` 的新分支驱动(`codex_convert_forward.go`)。**不复用** `internal/backend/agent/model` 的 `streamChatCompletions`/`streamResponses` 循环(它们强耦合内部 `ModelEvent` 与 namespace 化 tool ID,见 r4 报告),只复用其 SSE 分帧模式、字段映射知识与 `stream_idle.go`(本计划将其导出)。联动开关落在新包 `internal/clients`(Plan 2 的接管引擎同包):增量读改写 + 快照/备份/原子写/失败回滚三件套,由 `SyncClaudeIntegrations` 统一声明式同步,`ProxyService` 在启停/退出/保存配置四个时点调用。

**Tech Stack:** Go 1.25(模块名 `cursor`)、net/http、bufio(SSE 分帧)、encoding/json。无新增第三方依赖。

**Roadmap 位置:** 本计划是 V1 计划序列的第 3 份(spec:`docs/superpowers/specs/2026-08-08-multi-client-relay-design.md`,研究报告:`.superpowers/research/plan234/{r2-claude-integrations,r3-conversion-matrix,r4-cursorhub-openai}.md`)。Plan 1(配置层 + relay ingress,已合入)是硬前置;Plan 2(接管引擎 + codexauth,创建 `internal/clients` 与 `internal/codexauth` 包)先于本计划执行——本计划 Task 6-8 在 `internal/clients` 包内新增文件。前端/托盘/i18n 全部归 Plan 5,本计划**不做任何前端与托盘改动**。Plan 4 编号归本机账号渠道后端,在本计划之后执行。

## Global Constraints

- `Config.Providers` 是权威状态,`ModelAdapters` 是派生投影,永远不是写入源(CLAUDE.md 铁律)。本计划不新增配置字段,只消费 Plan 1 已落地的 `ClientBindingConfig.Integrations` / `RelayListenAddr` / `RelayPlaceholderKey`。
- **转换方向决策(spec §4.3)**:只做「客户端 responses → 渠道 chat」方向(请求 responses→chat、响应 chat→responses)。反方向「客户端 chat → 渠道 responses」**明确降级为 503**:Codex 客户端侧 `wire_api="responses"` 固定写死(spec §4.1),chat 形态入口无真实流量,反向转换(chat 请求→responses + responses SSE→chat SSE)成本约等于正向的全套重来一遍,收益为零,留给 V2 的 anthropic↔openai 互转一并评估。
- **真流式铁律**:SSE 转译必须边读边转边发,每转出一帧立即 `Flush`;禁止先聚合上游整个流再一次性输出(这是 EasyAIConfig 的头号缺陷,r3 §6.2)。
- **ID 透传铁律**:chat 侧 `tool_calls[].id` 必须原样透传为 responses 的 `call_id`,禁止重新生成(否则多轮工具调用回填断链,r3 §5.3);上游缺 id 时才合成兜底值。
- 写用户主目录文件(`~/.claude/config.json`、`~/.claude.json`、Claude 桌面 App 配置)必须:增量读改写(绝不整体覆盖未知字段)→ 内存快照 → 磁盘备份 → 原子写 → 失败按快照整体回滚;live 文件是非法 JSON 时拒绝写入绝不覆盖(桌面 App 配置按外部配置管理工具惯例宽松兜底,Claude Code 自身配置严格拒写,r2 §5.4)。**所有测试必须用 `t.TempDir()` 构造的路径,严禁触碰真实 `~/.claude` / `~/Library`。**
- **硬前置**:Plan 2 已合入是本计划 Task 6-8 的硬前置(`internal/clients` 包与 `internal/codexauth` 均由 Plan 2 创建)。`jsonfile.go` 只补 Plan 2 没有的能力(`readJSONObjectLenient`/`readJSONObjectStrict`/`writeJSONObjectAtomic`/`withRollback`/`fileExists`/`jsonObjectEquals`),其中 `writeJSONObjectAtomic` 必须基于 Plan 2 的 `atomicWrite`+`encodeJSONFile` 组合实现,备份与 Plan 2 的 `backupFile` 落同一目录(`backupsDirPath()`,即 `~/.cursorhub/clients/backups/`;`withRollback` 因需「多文件成组快照 + 备份失败即中止」的伪事务语义自带成组备份步骤,生产调用一律传 `backupsDirPath()`,绝不另设第二套备份目录);禁止重复实现原子写。
- 注释用简体中文,解释"为什么";错误信息中文;函数 ≤50 行、文件 ≤300 行、嵌套 ≤3。
- Commit 规范:`<type>(scope): <中文摘要>`,**不加** Co-Authored-By / Generated-with 尾注;身份 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local 已配置)。
- 每个任务收尾跑验证基线:`go build ./... && go test ./...`、`gofmt -l internal/`(应无输出)、`git diff --check`,全绿才 commit。

---

### Task 1: 导出 stream_idle 兜底并接入 relay 直通转发

**Files:**
- Modify: `internal/backend/agent/model/stream_idle.go`(文件末尾追加导出别名与构造函数)
- Modify: `internal/backend/relay/forward.go`(`forward` 83 行、`streamCopy` 103 行接入 watchdog)
- Modify: `internal/backend/relay/host.go`(`Host` struct 33-34 行 `startAddrOverride` 后追加字段;`NewHost` 内 41-43 行注释更新)
- Test: `internal/backend/relay/forward_idle_test.go`(新建)

**Interfaces:**
- Consumes: `serverconfig.Manager.ProviderStreamIdleTimeout(ctx context.Context) time.Duration`(manager.go:109,已归一化 ≥30s);既有 `forward`/`streamCopy`/`bindClaudeFixture`。
- Produces(Task 5 依赖):
  - `type modeladapter.ProviderStreamIdleWatchdog = providerStreamIdleWatchdog`(导出别名,方法 `AttachBody(io.Closer)` / `MarkEffectiveContent()` / `Stop()` / `Err() error` 本就是导出名)
  - `func modeladapter.NewProviderStreamIdleWatchdog(parent context.Context, timeout time.Duration) (context.Context, *ProviderStreamIdleWatchdog)`
  - `func (host *Host) idleTimeout(ctx context.Context) time.Duration` + `Host.idleTimeoutOverride time.Duration`(测试钩子)
  - `streamCopy(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog)`(签名变更)

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/forward_idle_test.go`:

```go
package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestForwardCutsIdleUpstream 验证直通转发接入空闲兜底:上游发出首块后
// 挂死不再产出内容,relay 必须在超时后主动切断,handler 不得永久悬挂。
func TestForwardCutsIdleUpstream(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte("event: message_start\ndata: {}\n\n"))
		flusher.Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()

	host := bindClaudeFixture(t, upstream.URL)
	host.idleTimeoutOverride = 200 * time.Millisecond
	request := httptest.NewRequest(http.MethodPost, "/claude/v1/messages",
		strings.NewReader(`{"model":"cursorhub-sonnet","stream":true,"messages":[]}`))
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		host.mux.ServeHTTP(recorder, request)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("空闲上游未在超时后被切断,handler 悬挂")
	}
	if !strings.Contains(recorder.Body.String(), "message_start") {
		t.Fatalf("超时前已到达的内容应被转发: %q", recorder.Body.String())
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run TestForwardCutsIdleUpstream -v`
Expected: 编译失败(`host.idleTimeoutOverride` 未定义)。

- [ ] **Step 3: stream_idle.go 追加导出**

`internal/backend/agent/model/stream_idle.go` 文件末尾(133 行后)追加:

```go
// ProviderStreamIdleWatchdog 是流空闲兜底的导出别名,供 relay 中继复用
// 与 Cursor 出口适配器完全相同的超时语义(spec §4.2)。
type ProviderStreamIdleWatchdog = providerStreamIdleWatchdog

// NewProviderStreamIdleWatchdog 是导出构造。与包内 newProviderStreamIdleWatchdog
// 的唯一差别是不做 30s 下限收紧:生产调用方传入 Manager.ProviderStreamIdleTimeout
// 的归一化结果(本就 ≥30s),而测试需要注入亚秒级超时来验证切断行为。
func NewProviderStreamIdleWatchdog(parent context.Context, timeout time.Duration) (context.Context, *ProviderStreamIdleWatchdog) {
	if parent == nil {
		parent = context.Background()
	}
	if timeout <= 0 {
		timeout = defaultProviderStreamIdleTimeout
	}
	ctx, cancel := context.WithCancelCause(parent)
	watchdog := &providerStreamIdleWatchdog{
		ctx:     ctx,
		cancel:  cancel,
		timeout: timeout,
		err:     providerStreamIdleTimeoutError(timeout),
	}
	watchdog.timer = time.AfterFunc(watchdog.timeout, watchdog.expire)
	return ctx, watchdog
}
```

- [ ] **Step 4: host.go 追加超时钩子**

`Host` struct 的 `startAddrOverride` 字段后追加:

```go
	// idleTimeoutOverride 仅供测试注入亚秒级空闲超时,生产恒为 0。
	idleTimeoutOverride time.Duration
```

文件末尾追加方法:

```go
// idleTimeout 返回流空闲超时:测试 override 优先,否则读配置热加载值。
func (host *Host) idleTimeout(ctx context.Context) time.Duration {
	if host.idleTimeoutOverride > 0 {
		return host.idleTimeoutOverride
	}
	return host.configs.ProviderStreamIdleTimeout(ctx)
}
```

`NewHost` 中 `upstream` 字段上方注释(41-43 行)改为:

```go
		// 无总超时;流空闲兜底在 forward 路径接入 providerStreamIdleTimeout,
		// 与 anthropic 出口适配器同一套语义。
```

- [ ] **Step 5: forward.go 接入 watchdog**

import 块追加 `"cursor/internal/backend/agent/model"`(别名 `modeladapter`)。`forward` 整体替换为:

```go
// forward 发起上游请求并流式回写:每读一块立即 Flush,SSE 零缓冲;
// 空闲兜底复用 providerStreamIdleTimeout,长时间无字节到达时切断上游连接。
func (host *Host) forward(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, writeError errorWriterFunc, applyAuth func(*http.Request)) {
	idleCtx, watchdog := modeladapter.NewProviderStreamIdleWatchdog(r.Context(), host.idleTimeout(r.Context()))
	defer watchdog.Stop()
	upstreamReq, err := http.NewRequestWithContext(idleCtx, r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyForwardHeaders(upstreamReq.Header, r.Header)
	applyAuth(upstreamReq)
	applyCustomHeaders(upstreamReq, provider)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		if idleErr := watchdog.Err(); idleErr != nil {
			err = idleErr
		}
		writeError(w, http.StatusBadGateway, "请求上游失败: "+err.Error())
		return
	}
	watchdog.AttachBody(response.Body)
	defer response.Body.Close()
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	streamCopy(w, response.Body, watchdog)
}
```

`streamCopy` 整体替换为:

```go
// streamCopy 纯字节直通;每转发一块即视为有效内容,重置空闲计时。
func streamCopy(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog) {
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := body.Read(buffer)
		if n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			watchdog.MarkEffectiveContent()
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}
```

- [ ] **Step 6: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: 新测试 PASS(约 0.2-0.5s 完成),既有测试无回归。

- [ ] **Step 7: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/backend/agent/model/stream_idle.go internal/backend/relay/
git commit -m "feat(relay): 转发路径接入 providerStreamIdleTimeout 空闲兜底"
```

---

### Task 2: 请求方向 responses→chat 纯函数转换器

**Files:**
- Create: `internal/backend/relay/openai_convert_request.go`
- Test: `internal/backend/relay/openai_convert_request_test.go`

**Interfaces:**
- Consumes: 无(纯函数,仅标准库)。
- Produces(Task 5 依赖):
  - `func convertResponsesRequestToChat(payload map[string]any) (map[string]any, error)`
  - `func isTrue(value any) bool`
- 转换规则真源:r3 报告 §1 逐字段表 + r4 报告 §4 字段映射表。**修正 r3 一处错误**:responses 的 `tool_choice` 对象形态 `{type:"function",name}` 与 chat 的 `{type:"function",function:{name}}` **不同构**,必须嵌套转换(r3 表中"直通"是 EasyAIConfig 凑巧没炸的漏做)。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/openai_convert_request_test.go`:

```go
package relay

import (
	"strings"
	"testing"
)

func TestConvertResponsesRequestBasics(t *testing.T) {
	input := map[string]any{
		"model":             "cursorhub-main",
		"instructions":      "be nice",
		"input":             "hi",
		"max_output_tokens": float64(100),
		"reasoning":         map[string]any{"effort": "high"},
		"stream":            true,
		"store":             false,
		"include":           []any{"reasoning.encrypted_content"},
		"temperature":       0.5,
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("应生成 system+user 两条消息: %#v", messages)
	}
	system := messages[0].(map[string]any)
	if system["role"] != "system" || system["content"] != "be nice" {
		t.Fatalf("instructions 应转 system 消息: %#v", system)
	}
	user := messages[1].(map[string]any)
	if user["role"] != "user" || user["content"] != "hi" {
		t.Fatalf("字符串 input 应转 user 消息: %#v", user)
	}
	if output["max_tokens"] != float64(100) || output["reasoning_effort"] != "high" {
		t.Fatalf("标量改名错误: %#v", output)
	}
	streamOptions, _ := output["stream_options"].(map[string]any)
	if streamOptions == nil || streamOptions["include_usage"] != true {
		t.Fatalf("流式请求应补 stream_options: %#v", output)
	}
	if output["temperature"] != 0.5 {
		t.Fatal("同名字段应直通")
	}
	for _, gone := range []string{"instructions", "input", "max_output_tokens", "reasoning", "store", "include", "previous_response_id"} {
		if _, exists := output[gone]; exists {
			t.Fatalf("字段 %s 应被移除", gone)
		}
	}
}

func TestConvertResponsesRequestToolHistory(t *testing.T) {
	input := map[string]any{
		"input": []any{
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "input_text", "text": "查天气"},
			}},
			map[string]any{"type": "function_call", "call_id": "call_abc", "name": "get_weather", "arguments": `{"city":"sf"}`},
			map[string]any{"type": "function_call_output", "call_id": "call_abc", "output": "sunny"},
		},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("工具调用历史不得丢失: %#v", messages)
	}
	assistant := messages[1].(map[string]any)
	toolCalls, _ := assistant["tool_calls"].([]any)
	if assistant["role"] != "assistant" || len(toolCalls) != 1 {
		t.Fatalf("function_call 应转 assistant tool_calls: %#v", assistant)
	}
	call := toolCalls[0].(map[string]any)
	if call["id"] != "call_abc" {
		t.Fatalf("call_id 必须透传: %#v", call)
	}
	toolMessage := messages[2].(map[string]any)
	if toolMessage["role"] != "tool" || toolMessage["tool_call_id"] != "call_abc" || toolMessage["content"] != "sunny" {
		t.Fatalf("function_call_output 应转 tool 消息: %#v", toolMessage)
	}
}

func TestConvertResponsesRequestToolsAndChoice(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{map[string]any{
			"type": "function", "name": "run", "description": "d",
			"parameters": map[string]any{"type": "object"}, "strict": true,
		}},
		"tool_choice": map[string]any{"type": "function", "name": "run"},
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "out", "schema": map[string]any{"type": "object"}, "strict": true,
		}},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	tools, _ := output["tools"].([]any)
	function, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if function == nil || function["name"] != "run" || function["strict"] != true {
		t.Fatalf("tools 应转嵌套形态: %#v", tools)
	}
	choice, _ := output["tool_choice"].(map[string]any)
	choiceFunction, _ := choice["function"].(map[string]any)
	if choiceFunction == nil || choiceFunction["name"] != "run" {
		t.Fatalf("tool_choice 对象形态必须嵌套转换: %#v", choice)
	}
	format, _ := output["response_format"].(map[string]any)
	schema, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || schema["name"] != "out" {
		t.Fatalf("text.format 应转 response_format: %#v", format)
	}
	if _, exists := output["text"]; exists {
		t.Fatal("text 字段应被移除")
	}
}

func TestConvertResponsesRequestRejectsNonFunctionTool(t *testing.T) {
	input := map[string]any{
		"input": "hi",
		"tools": []any{map[string]any{"type": "web_search"}},
	}
	if _, err := convertResponsesRequestToChat(input); err == nil || !strings.Contains(err.Error(), "web_search") {
		t.Fatalf("非 function 工具应显式报错而非静默丢弃,得到 %v", err)
	}
}

func TestConvertResponsesRequestMultimodalContent(t *testing.T) {
	input := map[string]any{
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": "看图"},
			map[string]any{"type": "input_image", "image_url": "https://example.com/a.png"},
		}}},
	}
	output, err := convertResponsesRequestToChat(input)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	messages, _ := output["messages"].([]any)
	parts, _ := messages[0].(map[string]any)["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("多模态 content 应转成 parts 数组: %#v", parts)
	}
	image, _ := parts[1].(map[string]any)
	imageURL, _ := image["image_url"].(map[string]any)
	if image["type"] != "image_url" || imageURL["url"] != "https://example.com/a.png" {
		t.Fatalf("input_image 映射错误: %#v", image)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run TestConvertResponsesRequest -v`
Expected: 编译失败(`convertResponsesRequestToChat` 未定义)。

- [ ] **Step 3: 实现 openai_convert_request.go**

```go
package relay

import (
	"encoding/json"
	"fmt"
	"strings"
)

// convertResponsesRequestToChat 把 Responses API 请求体转成 Chat Completions 请求体。
// 输入是客户端原始 JSON(map 形态),规则见 r3 报告 §1;未知同名标量字段直通。
func convertResponsesRequestToChat(payload map[string]any) (map[string]any, error) {
	output := make(map[string]any, len(payload))
	for key, value := range payload {
		output[key] = value
	}
	messages, err := chatMessagesFromResponsesInput(payload["instructions"], payload["input"])
	if err != nil {
		return nil, err
	}
	output["messages"] = messages
	delete(output, "instructions")
	delete(output, "input")
	if tools, ok := payload["tools"].([]any); ok {
		converted, err := chatToolsFromResponsesTools(tools)
		if err != nil {
			return nil, err
		}
		output["tools"] = converted
	}
	convertResponsesScalarsToChat(payload, output)
	return output, nil
}

// convertResponsesScalarsToChat 搬运标量字段:改名、嵌套调整与不可转字段的显式丢弃。
func convertResponsesScalarsToChat(input map[string]any, output map[string]any) {
	if value, ok := input["max_output_tokens"]; ok {
		output["max_tokens"] = value
		delete(output, "max_output_tokens")
	}
	if _, ok := input["reasoning"]; ok {
		if reasoning, ok := input["reasoning"].(map[string]any); ok {
			if effort, ok := reasoning["effort"].(string); ok && effort != "" {
				output["reasoning_effort"] = effort
			}
		}
		delete(output, "reasoning")
	}
	if choice, ok := input["tool_choice"].(map[string]any); ok {
		// responses 的 {type:"function",name} 与 chat 的嵌套形态不同构,必须转换。
		if name, _ := choice["name"].(string); choice["type"] == "function" && name != "" {
			output["tool_choice"] = map[string]any{
				"type": "function", "function": map[string]any{"name": name},
			}
		}
	}
	if text, ok := input["text"].(map[string]any); ok {
		if format, ok := text["format"].(map[string]any); ok {
			output["response_format"] = chatResponseFormatFromResponsesFormat(format)
		}
		delete(output, "text")
	}
	if isTrue(output["stream"]) {
		// 让上游在最后一个 chunk 带 usage,转译器才能把计费信息还给客户端。
		output["stream_options"] = map[string]any{"include_usage": true}
	}
	// chat 协议无服务端会话与按需展开概念,显式丢弃避免上游拒绝未知字段;
	// 多轮历史由客户端在 input 里带全量(Codex 默认 store:false 即此模式)。
	delete(output, "store")
	delete(output, "previous_response_id")
	delete(output, "include")
}

// chatResponseFormatFromResponsesFormat 把 responses 的 text.format(扁平)
// 转成 chat 的 response_format(json_schema 需嵌套一层)。
func chatResponseFormatFromResponsesFormat(format map[string]any) map[string]any {
	formatType, _ := format["type"].(string)
	if formatType != "json_schema" {
		return map[string]any{"type": formatType}
	}
	schema := map[string]any{}
	for _, key := range []string{"name", "schema", "strict", "description"} {
		if value, ok := format[key]; ok {
			schema[key] = value
		}
	}
	return map[string]any{"type": "json_schema", "json_schema": schema}
}

// chatMessagesFromResponsesInput:instructions 转开头的 system 消息,
// input 按 string / item 数组两种形态展开。
func chatMessagesFromResponsesInput(instructions any, input any) ([]any, error) {
	messages := make([]any, 0, 8)
	if text, ok := instructions.(string); ok && strings.TrimSpace(text) != "" {
		messages = append(messages, map[string]any{"role": "system", "content": text})
	}
	switch typed := input.(type) {
	case nil:
	case string:
		messages = append(messages, map[string]any{"role": "user", "content": typed})
	case []any:
		for _, item := range typed {
			entry, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("input 数组元素必须是对象")
			}
			converted, err := chatMessageFromResponsesItem(entry)
			if err != nil {
				return nil, err
			}
			messages = append(messages, converted...)
		}
	default:
		return nil, fmt.Errorf("input 字段必须是字符串或数组")
	}
	return messages, nil
}

// chatMessageFromResponsesItem 转换单个 input item。function_call /
// function_call_output 必须映射而不能静默丢弃(EasyAIConfig 缺陷 r3 §6.6);
// 未识别 item 类型跳过,绝不把原始 JSON 字符串化混入文本(r3 §6.7)。
func chatMessageFromResponsesItem(item map[string]any) ([]any, error) {
	itemType, _ := item["type"].(string)
	switch itemType {
	case "function_call":
		callID, _ := item["call_id"].(string)
		name, _ := item["name"].(string)
		arguments, _ := item["arguments"].(string)
		if callID == "" || name == "" {
			return nil, fmt.Errorf("function_call 项缺少 call_id 或 name")
		}
		return []any{map[string]any{
			"role": "assistant",
			"tool_calls": []any{map[string]any{
				"id": callID, "type": "function",
				"function": map[string]any{"name": name, "arguments": arguments},
			}},
		}}, nil
	case "function_call_output":
		callID, _ := item["call_id"].(string)
		if callID == "" {
			return nil, fmt.Errorf("function_call_output 项缺少 call_id")
		}
		return []any{map[string]any{
			"role": "tool", "tool_call_id": callID,
			"content": stringifyResponsesOutput(item["output"]),
		}}, nil
	case "", "message":
		role, _ := item["role"].(string)
		if role == "" {
			role = "user"
		}
		content, err := chatContentFromResponsesContent(role, item["content"])
		if err != nil {
			return nil, err
		}
		if content == nil {
			return nil, nil
		}
		return []any{map[string]any{"role": role, "content": content}}, nil
	default:
		return nil, nil
	}
}

// chatContentFromResponsesContent 转换消息 content:纯文本合并成字符串,
// 含图片时输出 chat parts 数组;assistant 消息 chat 侧只认字符串,丢图取文。
func chatContentFromResponsesContent(role string, content any) (any, error) {
	switch typed := content.(type) {
	case nil:
		return nil, nil
	case string:
		return typed, nil
	case []any:
		var texts []string
		var parts []any
		for _, block := range typed {
			entry, ok := block.(map[string]any)
			if !ok {
				continue
			}
			switch entry["type"] {
			case "input_text", "output_text", "text":
				if text, ok := entry["text"].(string); ok {
					texts = append(texts, text)
					parts = append(parts, map[string]any{"type": "text", "text": text})
				}
			case "input_image":
				if url, ok := entry["image_url"].(string); ok && url != "" {
					parts = append(parts, map[string]any{
						"type": "image_url", "image_url": map[string]any{"url": url},
					})
				}
			}
			// 其余块类型(input_file / file_id 图片)无 chat 等价物,显式跳过。
		}
		if role == "assistant" || len(parts) == len(texts) {
			joined := strings.Join(texts, "")
			if joined == "" {
				return nil, nil
			}
			return joined, nil
		}
		return parts, nil
	default:
		return nil, fmt.Errorf("content 字段必须是字符串或数组")
	}
}

// chatToolsFromResponsesTools 把 responses 扁平工具定义转成 chat 嵌套形态;
// 非 function 工具(web_search 等)无 chat 等价物,显式报错而非静默丢弃。
func chatToolsFromResponsesTools(tools []any) ([]any, error) {
	converted := make([]any, 0, len(tools))
	for _, tool := range tools {
		entry, ok := tool.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("tools 数组元素必须是对象")
		}
		toolType, _ := entry["type"].(string)
		if toolType != "function" {
			return nil, fmt.Errorf("工具类型 %q 无法转换为 chat 形态", toolType)
		}
		function := map[string]any{}
		for _, key := range []string{"name", "description", "parameters", "strict"} {
			if value, ok := entry[key]; ok {
				function[key] = value
			}
		}
		if function["name"] == nil {
			return nil, fmt.Errorf("function 工具缺少 name")
		}
		converted = append(converted, map[string]any{"type": "function", "function": function})
	}
	return converted, nil
}

// stringifyResponsesOutput:工具输出 string 直用,结构化输出 JSON 序列化兜底。
func stringifyResponsesOutput(output any) string {
	if text, ok := output.(string); ok {
		return text
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func isTrue(value any) bool {
	flag, ok := value.(bool)
	return ok && flag
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -run TestConvertResponsesRequest -v`
Expected: 5 个测试全 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/backend/relay/openai_convert_request.go internal/backend/relay/openai_convert_request_test.go
git commit -m "feat(relay): responses→chat 请求体转换器"
```

---

### Task 3: 非流式响应 chat→responses 转换器

**Files:**
- Create: `internal/backend/relay/openai_convert_response.go`
- Test: `internal/backend/relay/openai_convert_response_test.go`

**Interfaces:**
- Consumes: 无(纯函数)。
- Produces(Task 4/5 依赖):
  - `func convertChatResponseToResponses(payload map[string]any) map[string]any`
  - `func responsesUsageFromChatUsage(usage map[string]any) map[string]any`
  - `func responsesIDFromChat(raw any) string` / `func chatCreatedAt(raw any) any`
- ID 策略(r3 §2 要求显式选定并保持稳定):保留上游语义,`resp_` 前缀 + 上游 chat id;上游缺 id 时生成 `resp_relay_<unix 毫秒>` 兜底。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/openai_convert_response_test.go`:

```go
package relay

import (
	"strings"
	"testing"
)

func chatResponseFixture() map[string]any {
	return map[string]any{
		"id": "chatcmpl-1", "object": "chat.completion",
		"created": float64(1700000000), "model": "gpt-5.3",
		"choices": []any{map[string]any{
			"finish_reason": "tool_calls",
			"message": map[string]any{
				"role": "assistant", "content": "我来查",
				"tool_calls": []any{map[string]any{
					"id": "call_xyz", "type": "function",
					"function": map[string]any{"name": "get_weather", "arguments": `{"city":"sf"}`},
				}},
			},
		}},
		"usage": map[string]any{
			"prompt_tokens": float64(10), "completion_tokens": float64(5), "total_tokens": float64(15),
			"prompt_tokens_details":     map[string]any{"cached_tokens": float64(3)},
			"completion_tokens_details": map[string]any{"reasoning_tokens": float64(2)},
		},
	}
}

func TestConvertChatResponseToResponses(t *testing.T) {
	response := convertChatResponseToResponses(chatResponseFixture())
	if response["object"] != "response" || response["status"] != "completed" {
		t.Fatalf("顶层字段错误: %#v", response)
	}
	if id, _ := response["id"].(string); !strings.HasPrefix(id, "resp_chatcmpl-1") {
		t.Fatalf("id 应保留上游语义加前缀: %q", id)
	}
	if response["created_at"] != float64(1700000000) || response["model"] != "gpt-5.3" {
		t.Fatalf("created_at/model 透传错误: %#v", response)
	}
	output, _ := response["output"].([]any)
	if len(output) != 2 {
		t.Fatalf("应有 message + function_call 两个 output item: %#v", output)
	}
	message := output[0].(map[string]any)
	content, _ := message["content"].([]any)
	part := content[0].(map[string]any)
	if message["type"] != "message" || part["type"] != "output_text" || part["text"] != "我来查" {
		t.Fatalf("message item 结构错误: %#v", message)
	}
	call := output[1].(map[string]any)
	if call["type"] != "function_call" || call["call_id"] != "call_xyz" || call["name"] != "get_weather" {
		t.Fatalf("call_id 必须透传上游原始 id: %#v", call)
	}
	if response["output_text"] != "我来查" {
		t.Fatalf("output_text 便捷字段错误: %#v", response["output_text"])
	}
	usage, _ := response["usage"].(map[string]any)
	if usage["input_tokens"] != float64(10) || usage["output_tokens"] != float64(5) {
		t.Fatalf("usage 改名错误: %#v", usage)
	}
	inputDetails, _ := usage["input_tokens_details"].(map[string]any)
	outputDetails, _ := usage["output_tokens_details"].(map[string]any)
	if inputDetails["cached_tokens"] != float64(3) || outputDetails["reasoning_tokens"] != float64(2) {
		t.Fatalf("cached/reasoning tokens 必须传递: %#v", usage)
	}
}

func TestConvertChatResponseLengthAndFallbacks(t *testing.T) {
	payload := chatResponseFixture()
	payload["choices"].([]any)[0].(map[string]any)["finish_reason"] = "length"
	delete(payload, "id")
	response := convertChatResponseToResponses(payload)
	if response["status"] != "incomplete" {
		t.Fatalf("length 应转 incomplete: %#v", response["status"])
	}
	details, _ := response["incomplete_details"].(map[string]any)
	if details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete_details 错误: %#v", details)
	}
	if id, _ := response["id"].(string); !strings.HasPrefix(id, "resp_relay_") {
		t.Fatalf("上游缺 id 应生成兜底: %q", id)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run TestConvertChatResponse -v`
Expected: 编译失败(`convertChatResponseToResponses` 未定义)。

- [ ] **Step 3: 实现 openai_convert_response.go**

```go
package relay

import (
	"fmt"
	"time"
)

// convertChatResponseToResponses 把非流式 Chat Completions 响应转成 Responses
// 响应(r3 §2 规格)。n>1 的多 choice 无损转换不可行,只取 choices[0]。
func convertChatResponseToResponses(payload map[string]any) map[string]any {
	message, finishReason := firstChatChoice(payload)
	output, outputText := responsesOutputFromChatMessage(message)
	response := map[string]any{
		"id":          responsesIDFromChat(payload["id"]),
		"object":      "response",
		"created_at":  chatCreatedAt(payload["created"]),
		"model":       payload["model"],
		"output":      output,
		"output_text": outputText,
	}
	applyResponsesStatus(response, finishReason)
	if usage, ok := payload["usage"].(map[string]any); ok {
		response["usage"] = responsesUsageFromChatUsage(usage)
	}
	return response
}

func firstChatChoice(payload map[string]any) (map[string]any, string) {
	choices, _ := payload["choices"].([]any)
	if len(choices) == 0 {
		return nil, ""
	}
	choice, _ := choices[0].(map[string]any)
	if choice == nil {
		return nil, ""
	}
	message, _ := choice["message"].(map[string]any)
	finishReason, _ := choice["finish_reason"].(string)
	return message, finishReason
}

// responsesOutputFromChatMessage 从 chat message 生成 output 数组:
// 文本转 message item,tool_calls 逐个转 function_call item(call_id 透传)。
func responsesOutputFromChatMessage(message map[string]any) ([]any, string) {
	output := make([]any, 0, 2)
	outputText := ""
	if message == nil {
		return output, outputText
	}
	if text, ok := message["content"].(string); ok && text != "" {
		outputText = text
		output = append(output, map[string]any{
			"id": "msg_0", "type": "message", "status": "completed", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		})
	}
	toolCalls, _ := message["tool_calls"].([]any)
	for index, raw := range toolCalls {
		call, _ := raw.(map[string]any)
		if call == nil {
			continue
		}
		callID, _ := call["id"].(string)
		if callID == "" {
			callID = fmt.Sprintf("call_%d", index)
		}
		item := map[string]any{
			"id": fmt.Sprintf("fc_%d", index), "type": "function_call",
			"status": "completed", "call_id": callID,
		}
		if function, ok := call["function"].(map[string]any); ok {
			item["name"] = function["name"]
			item["arguments"] = function["arguments"]
		}
		output = append(output, item)
	}
	return output, outputText
}

// applyResponsesStatus 按 chat finish_reason 写 responses 顶层状态,
// 不能像 EasyAIConfig 一样固定写 completed(r3 §2 finish_reason 行)。
func applyResponsesStatus(response map[string]any, finishReason string) {
	switch finishReason {
	case "length":
		response["status"] = "incomplete"
		response["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	case "content_filter":
		response["status"] = "failed"
		response["error"] = map[string]any{
			"type": "server_error", "message": "上游因内容过滤终止输出", "code": "content_filter",
		}
	default:
		response["status"] = "completed"
	}
}

// responsesUsageFromChatUsage 改名 usage 字段,并补上 EasyAIConfig 遗漏的
// cached_tokens / reasoning_tokens 传递(r3 §6.8)。
func responsesUsageFromChatUsage(usage map[string]any) map[string]any {
	converted := map[string]any{
		"input_tokens":  usage["prompt_tokens"],
		"output_tokens": usage["completion_tokens"],
		"total_tokens":  usage["total_tokens"],
	}
	if details, ok := usage["prompt_tokens_details"].(map[string]any); ok {
		if cached, ok := details["cached_tokens"]; ok {
			converted["input_tokens_details"] = map[string]any{"cached_tokens": cached}
		}
	}
	if details, ok := usage["completion_tokens_details"].(map[string]any); ok {
		if reasoning, ok := details["reasoning_tokens"]; ok {
			converted["output_tokens_details"] = map[string]any{"reasoning_tokens": reasoning}
		}
	}
	return converted
}

// responsesIDFromChat 保留上游 id 语义并加前缀标记;缺 id 才生成兜底,
// 避免"客户端以为是上游 id 实际是代理伪造"的静默污染(r3 §5.3)。
func responsesIDFromChat(raw any) string {
	if id, ok := raw.(string); ok && id != "" {
		return "resp_" + id
	}
	return fmt.Sprintf("resp_relay_%d", time.Now().UnixMilli())
}

func chatCreatedAt(raw any) any {
	if created, ok := raw.(float64); ok && created > 0 {
		return created
	}
	return time.Now().Unix()
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -run TestConvertChatResponse -v`
Expected: 2 个测试 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/backend/relay/openai_convert_response.go internal/backend/relay/openai_convert_response_test.go
git commit -m "feat(relay): chat→responses 非流式响应转换器"
```

---

### Task 4: 流式 SSE chat→responses 实时转译器

**Files:**
- Create: `internal/backend/relay/openai_stream_transcode.go`
- Test: `internal/backend/relay/openai_stream_transcode_test.go`

**Interfaces:**
- Consumes: Task 3 的 `responsesUsageFromChatUsage` / `responsesIDFromChat` / `chatCreatedAt`。
- Produces(Task 5 依赖):
  - `type chatToResponsesTranscoder struct{ ... }`(状态机,按 chat `tool_calls[].index` 分桶累积)
  - `func newChatToResponsesTranscoder(write func(eventType string, payload map[string]any) error, markEffective func()) *chatToResponsesTranscoder`
  - `func (transcoder *chatToResponsesTranscoder) feed(data []byte) error`(处理一个 chat `data:` 帧)
  - `func (transcoder *chatToResponsesTranscoder) finish(streamErr error)`(收口:completed/incomplete/failed)
- 事件集按 r3 §3.2 最小必需集:`response.created` → `response.output_item.added` → `response.content_part.added` / `response.output_text.delta`* / `response.function_call_arguments.delta`* → 各 `.done` → `response.completed` / `response.incomplete` / `response.failed`。工具参数增量逐片段转发(r3 §3.3),`[DONE]` 不透传(r3 §3.4),流中途错误发 `response.failed`(HTTP 头已发无法改状态码,r3 §4.3)。

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/openai_stream_transcode_test.go`:

```go
package relay

import (
	"errors"
	"testing"
)

type capturedEvent struct {
	eventType string
	payload   map[string]any
}

func collectTranscoder() (*chatToResponsesTranscoder, *[]capturedEvent) {
	events := &[]capturedEvent{}
	transcoder := newChatToResponsesTranscoder(func(eventType string, payload map[string]any) error {
		*events = append(*events, capturedEvent{eventType: eventType, payload: payload})
		return nil
	}, nil)
	return transcoder, events
}

func eventTypes(events []capturedEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.eventType)
	}
	return types
}

func feedAll(t *testing.T, transcoder *chatToResponsesTranscoder, frames []string) {
	t.Helper()
	for _, frame := range frames {
		if err := transcoder.feed([]byte(frame)); err != nil {
			t.Fatalf("feed %q: %v", frame, err)
		}
	}
}

func TestTranscodeTextStream(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-1","model":"gpt-5.3","created":123,"choices":[{"delta":{"content":"He"}}]}`,
		`{"choices":[{"delta":{"content":"llo"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
	})
	transcoder.finish(nil)
	want := []string{
		"response.created", "response.output_item.added", "response.content_part.added",
		"response.output_text.delta", "response.output_text.delta",
		"response.output_text.done", "response.content_part.done", "response.output_item.done",
		"response.completed",
	}
	got := eventTypes(*events)
	if len(got) != len(want) {
		t.Fatalf("事件序列 = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("事件[%d] = %s, want %s(全序列 %v)", index, got[index], want[index], got)
		}
	}
	created := (*events)[0].payload["response"].(map[string]any)
	if created["id"] != "resp_chatcmpl-1" || created["status"] != "in_progress" {
		t.Fatalf("response.created 快照错误: %#v", created)
	}
	firstDelta := (*events)[3].payload
	if firstDelta["delta"] != "He" || firstDelta["content_index"] != 0 {
		t.Fatalf("文本增量错误: %#v", firstDelta)
	}
	completed := (*events)[8].payload["response"].(map[string]any)
	if completed["status"] != "completed" || completed["output_text"] != "Hello" {
		t.Fatalf("completed 快照错误: %#v", completed)
	}
	usage := completed["usage"].(map[string]any)
	if usage["input_tokens"] != float64(10) {
		t.Fatalf("usage 应随 completed 下发: %#v", usage)
	}
}

func TestTranscodeToolCallStream(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-2","model":"gpt-5.3","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_abc","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"sf\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	})
	transcoder.finish(nil)
	want := []string{
		"response.created", "response.output_item.added",
		"response.function_call_arguments.delta", "response.function_call_arguments.delta",
		"response.function_call_arguments.done", "response.output_item.done",
		"response.completed",
	}
	got := eventTypes(*events)
	if len(got) != len(want) {
		t.Fatalf("事件序列 = %v, want %v", got, want)
	}
	added := (*events)[1].payload["item"].(map[string]any)
	if added["call_id"] != "call_abc" || added["name"] != "get_weather" || added["status"] != "in_progress" {
		t.Fatalf("call_id 必须透传 chat 原始 id: %#v", added)
	}
	if (*events)[2].payload["delta"] != `{"city":` {
		t.Fatalf("参数增量必须逐片段转发: %#v", (*events)[2].payload)
	}
	done := (*events)[4].payload
	if done["arguments"] != `{"city":"sf"}` {
		t.Fatalf("参数聚合错误: %#v", done)
	}
	completedOutput := (*events)[6].payload["response"].(map[string]any)["output"].([]any)
	call := completedOutput[0].(map[string]any)
	if call["type"] != "function_call" || call["call_id"] != "call_abc" {
		t.Fatalf("completed 聚合体错误: %#v", call)
	}
}

func TestTranscodeLengthFinish(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-3","model":"gpt-5.3","choices":[{"delta":{"content":"部分"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
	})
	transcoder.finish(nil)
	last := (*events)[len(*events)-1]
	if last.eventType != "response.incomplete" {
		t.Fatalf("length 应收口为 incomplete: %s", last.eventType)
	}
	response := last.payload["response"].(map[string]any)
	details := response["incomplete_details"].(map[string]any)
	if response["status"] != "incomplete" || details["reason"] != "max_output_tokens" {
		t.Fatalf("incomplete 快照错误: %#v", response)
	}
}

func TestTranscodeUpstreamErrorFrame(t *testing.T) {
	transcoder, events := collectTranscoder()
	err := transcoder.feed([]byte(`{"error":{"message":"boom","type":"server_error"}}`))
	if err == nil {
		t.Fatal("错误帧应终止转译")
	}
	last := (*events)[len(*events)-1]
	if last.eventType != "response.failed" {
		t.Fatalf("应发 response.failed: %v", eventTypes(*events))
	}
	response := last.payload["response"].(map[string]any)
	errorObj := response["error"].(map[string]any)
	if response["status"] != "failed" || errorObj["message"] != "boom" {
		t.Fatalf("failed 快照错误: %#v", response)
	}
}

func TestTranscodeAbruptEOF(t *testing.T) {
	transcoder, events := collectTranscoder()
	feedAll(t, transcoder, []string{
		`{"id":"chatcmpl-4","model":"gpt-5.3","choices":[{"delta":{"content":"半截"}}]}`,
	})
	transcoder.finish(errors.New("上游连接中断"))
	last := (*events)[len(*events)-1]
	if last.eventType != "response.failed" {
		t.Fatalf("流中断应发 response.failed: %v", eventTypes(*events))
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run TestTranscode -v`
Expected: 编译失败(`chatToResponsesTranscoder` 未定义)。

- [ ] **Step 3: 实现 openai_stream_transcode.go**

```go
package relay

import (
	"encoding/json"
	"fmt"
	"strings"
)

// chatToResponsesTranscoder 把上游 chat SSE 逐帧转译为 responses SSE 事件。
// 关键设计(修正 EasyAIConfig 三大缺陷,r3 §6):真流式逐帧转发不缓冲、
// 工具参数按片段转发 delta、call_id 透传上游原始值不重新生成。
type chatToResponsesTranscoder struct {
	write         func(eventType string, payload map[string]any) error
	markEffective func()

	started      bool
	finished     bool
	responseID   string
	model        string
	createdAt    any
	nextIndex    int
	textIndex    int // 文本 item 的 output_index;-1 表示未开
	textClosed   bool
	textBuilder  strings.Builder
	toolOrder    []int
	tools        map[int]*toolCallState
	usage        map[string]any
	finishReason string
}

// toolCallState 按 chat delta.tool_calls[].index 分桶累积参数片段。
type toolCallState struct {
	outputIndex int
	callID      string
	name        string
	arguments   strings.Builder
	closed      bool
}

func newChatToResponsesTranscoder(write func(eventType string, payload map[string]any) error, markEffective func()) *chatToResponsesTranscoder {
	if markEffective == nil {
		markEffective = func() {}
	}
	return &chatToResponsesTranscoder{
		write:         write,
		markEffective: markEffective,
		textIndex:     -1,
		tools:         map[int]*toolCallState{},
	}
}

// feed 处理一个 chat data 帧。无法解析的帧按容错跳过(与直通路径同等语义)。
func (transcoder *chatToResponsesTranscoder) feed(data []byte) error {
	var chunk map[string]any
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil
	}
	transcoder.ensureStarted(chunk)
	if errObj, ok := chunk["error"].(map[string]any); ok {
		return transcoder.failWithUpstreamError(errObj)
	}
	if usage, ok := chunk["usage"].(map[string]any); ok {
		transcoder.usage = responsesUsageFromChatUsage(usage)
	}
	choices, _ := chunk["choices"].([]any)
	if len(choices) == 0 {
		return nil
	}
	choice, _ := choices[0].(map[string]any)
	if choice == nil {
		return nil
	}
	if reason, ok := choice["finish_reason"].(string); ok && reason != "" {
		transcoder.finishReason = reason
	}
	delta, _ := choice["delta"].(map[string]any)
	if delta == nil {
		return nil
	}
	if text, ok := delta["content"].(string); ok && text != "" {
		if err := transcoder.emitTextDelta(text); err != nil {
			return err
		}
	}
	if toolCalls, ok := delta["tool_calls"].([]any); ok {
		return transcoder.emitToolCallDeltas(toolCalls)
	}
	return nil
}

// ensureStarted 首帧到达时发 response.created;id/model 从首帧透传。
func (transcoder *chatToResponsesTranscoder) ensureStarted(chunk map[string]any) {
	if transcoder.started {
		return
	}
	transcoder.started = true
	transcoder.responseID = responsesIDFromChat(chunk["id"])
	transcoder.model, _ = chunk["model"].(string)
	transcoder.createdAt = chatCreatedAt(chunk["created"])
	_ = transcoder.write("response.created", map[string]any{
		"type":     "response.created",
		"response": transcoder.responseSnapshot("in_progress", nil),
	})
}

func (transcoder *chatToResponsesTranscoder) responseSnapshot(status string, output []any) map[string]any {
	if output == nil {
		output = []any{}
	}
	snapshot := map[string]any{
		"id": transcoder.responseID, "object": "response",
		"created_at": transcoder.createdAt, "status": status,
		"model": transcoder.model, "output": output,
	}
	if transcoder.usage != nil && status != "in_progress" {
		snapshot["usage"] = transcoder.usage
	}
	return snapshot
}

func (transcoder *chatToResponsesTranscoder) textItemID() string {
	return fmt.Sprintf("msg_%d", transcoder.textIndex)
}

// emitTextDelta:首个文本增量先开 item + content part,之后逐帧转发 delta。
func (transcoder *chatToResponsesTranscoder) emitTextDelta(text string) error {
	if transcoder.textIndex < 0 {
		transcoder.textIndex = transcoder.nextIndex
		transcoder.nextIndex++
		if err := transcoder.write("response.output_item.added", map[string]any{
			"type": "response.output_item.added", "output_index": transcoder.textIndex,
			"item": map[string]any{
				"id": transcoder.textItemID(), "type": "message", "status": "in_progress",
				"role": "assistant", "content": []any{},
			},
		}); err != nil {
			return err
		}
		if err := transcoder.write("response.content_part.added", map[string]any{
			"type": "response.content_part.added", "item_id": transcoder.textItemID(),
			"output_index": transcoder.textIndex, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
		}); err != nil {
			return err
		}
	}
	transcoder.textBuilder.WriteString(text)
	transcoder.markEffective()
	return transcoder.write("response.output_text.delta", map[string]any{
		"type": "response.output_text.delta", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0, "delta": text,
	})
}

// emitToolCallDeltas 处理 chat 的工具调用增量:首见 index 开 item,
// 参数片段原样转发为 delta(不等聚齐,r3 §3.3)。
func (transcoder *chatToResponsesTranscoder) emitToolCallDeltas(toolCalls []any) error {
	for _, raw := range toolCalls {
		entry, _ := raw.(map[string]any)
		if entry == nil {
			continue
		}
		index := intFromJSON(entry["index"])
		state, exists := transcoder.tools[index]
		if !exists {
			opened, err := transcoder.openToolCall(index, entry)
			if err != nil {
				return err
			}
			state = opened
		}
		function, _ := entry["function"].(map[string]any)
		if function == nil {
			continue
		}
		if name, ok := function["name"].(string); ok && name != "" && state.name == "" {
			state.name = name
		}
		fragment, _ := function["arguments"].(string)
		if fragment == "" {
			continue
		}
		state.arguments.WriteString(fragment)
		transcoder.markEffective()
		if err := transcoder.write("response.function_call_arguments.delta", map[string]any{
			"type":    "response.function_call_arguments.delta",
			"item_id": fmt.Sprintf("fc_%d", state.outputIndex),
			"output_index": state.outputIndex, "delta": fragment,
		}); err != nil {
			return err
		}
	}
	return nil
}

// openToolCall 首见某 index:先闭合文本 item(responses 同刻只开一个 item),
// call_id 直接透传 chat 侧原始 id,缺失才合成兜底。
func (transcoder *chatToResponsesTranscoder) openToolCall(index int, entry map[string]any) (*toolCallState, error) {
	if err := transcoder.closeTextItem(); err != nil {
		return nil, err
	}
	callID, _ := entry["id"].(string)
	if callID == "" {
		callID = fmt.Sprintf("call_%d", index)
	}
	name := ""
	if function, ok := entry["function"].(map[string]any); ok {
		name, _ = function["name"].(string)
	}
	state := &toolCallState{outputIndex: transcoder.nextIndex, callID: callID, name: name}
	transcoder.nextIndex++
	transcoder.tools[index] = state
	transcoder.toolOrder = append(transcoder.toolOrder, index)
	return state, transcoder.write("response.output_item.added", map[string]any{
		"type": "response.output_item.added", "output_index": state.outputIndex,
		"item": map[string]any{
			"id": fmt.Sprintf("fc_%d", state.outputIndex), "type": "function_call",
			"status": "in_progress", "call_id": callID, "name": name, "arguments": "",
		},
	})
}

// closeTextItem 收口文本 item:done 三连(text/part/item)。
func (transcoder *chatToResponsesTranscoder) closeTextItem() error {
	if transcoder.textIndex < 0 || transcoder.textClosed {
		return nil
	}
	transcoder.textClosed = true
	fullText := transcoder.textBuilder.String()
	if err := transcoder.write("response.output_text.done", map[string]any{
		"type": "response.output_text.done", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0, "text": fullText,
	}); err != nil {
		return err
	}
	if err := transcoder.write("response.content_part.done", map[string]any{
		"type": "response.content_part.done", "item_id": transcoder.textItemID(),
		"output_index": transcoder.textIndex, "content_index": 0,
		"part": map[string]any{"type": "output_text", "text": fullText, "annotations": []any{}},
	}); err != nil {
		return err
	}
	return transcoder.write("response.output_item.done", map[string]any{
		"type": "response.output_item.done", "output_index": transcoder.textIndex,
		"item": transcoder.textItemSnapshot(fullText),
	})
}

func (transcoder *chatToResponsesTranscoder) textItemSnapshot(text string) map[string]any {
	return map[string]any{
		"id": transcoder.textItemID(), "type": "message", "status": "completed",
		"role": "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
	}
}

// closeToolCalls 收口全部工具调用 item:arguments.done + item.done。
func (transcoder *chatToResponsesTranscoder) closeToolCalls() error {
	for _, index := range transcoder.toolOrder {
		state := transcoder.tools[index]
		if state == nil || state.closed {
			continue
		}
		state.closed = true
		if err := transcoder.write("response.function_call_arguments.done", map[string]any{
			"type":    "response.function_call_arguments.done",
			"item_id": fmt.Sprintf("fc_%d", state.outputIndex),
			"output_index": state.outputIndex, "arguments": state.arguments.String(),
		}); err != nil {
			return err
		}
		if err := transcoder.write("response.output_item.done", map[string]any{
			"type": "response.output_item.done", "output_index": state.outputIndex,
			"item": state.snapshot(),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (state *toolCallState) snapshot() map[string]any {
	return map[string]any{
		"id": fmt.Sprintf("fc_%d", state.outputIndex), "type": "function_call",
		"status": "completed", "call_id": state.callID, "name": state.name,
		"arguments": state.arguments.String(),
	}
}

func (transcoder *chatToResponsesTranscoder) aggregatedOutput() []any {
	output := make([]any, 0, 1+len(transcoder.toolOrder))
	if transcoder.textIndex >= 0 {
		output = append(output, transcoder.textItemSnapshot(transcoder.textBuilder.String()))
	}
	for _, index := range transcoder.toolOrder {
		if state := transcoder.tools[index]; state != nil {
			output = append(output, state.snapshot())
		}
	}
	return output
}

// finish 收口整条流:正常结束发 completed/incomplete;异常中断发 failed。
// HTTP 头早已发出无法改状态码,只能靠终止事件告知客户端(r3 §4.3)。
func (transcoder *chatToResponsesTranscoder) finish(streamErr error) {
	if transcoder.finished {
		return
	}
	transcoder.finished = true
	if !transcoder.started {
		transcoder.ensureStarted(map[string]any{})
	}
	if streamErr != nil {
		_ = transcoder.write("response.failed", map[string]any{
			"type": "response.failed", "response": transcoder.failedSnapshot(streamErr.Error()),
		})
		return
	}
	if err := transcoder.closeTextItem(); err != nil {
		return
	}
	if err := transcoder.closeToolCalls(); err != nil {
		return
	}
	eventType := "response.completed"
	snapshot := transcoder.responseSnapshot("completed", transcoder.aggregatedOutput())
	if transcoder.finishReason == "length" {
		eventType = "response.incomplete"
		snapshot["status"] = "incomplete"
		snapshot["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	snapshot["output_text"] = transcoder.textBuilder.String()
	_ = transcoder.write(eventType, map[string]any{"type": eventType, "response": snapshot})
}

// failWithUpstreamError 处理上游在流内夹带的 error 帧。
func (transcoder *chatToResponsesTranscoder) failWithUpstreamError(errObj map[string]any) error {
	transcoder.finished = true
	message, _ := errObj["message"].(string)
	_ = transcoder.write("response.failed", map[string]any{
		"type": "response.failed", "response": transcoder.failedSnapshot(message),
	})
	return fmt.Errorf("上游流内错误: %s", message)
}

func (transcoder *chatToResponsesTranscoder) failedSnapshot(message string) map[string]any {
	snapshot := transcoder.responseSnapshot("failed", transcoder.aggregatedOutput())
	snapshot["error"] = map[string]any{"type": "server_error", "message": message}
	return snapshot
}

func intFromJSON(value any) int {
	if number, ok := value.(float64); ok {
		return int(number)
	}
	return 0
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -run TestTranscode -v`
Expected: 5 个测试全 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/backend/relay/openai_stream_transcode.go internal/backend/relay/openai_stream_transcode_test.go
git commit -m "feat(relay): chat→responses SSE 实时转译状态机"
```

---

### Task 5: codex.go 接入转换分支(替换 503)+ 错误体规范化

**Files:**
- Create: `internal/backend/relay/codex_convert_forward.go`
- Modify: `internal/backend/relay/codex.go`(44-50 行「形态不匹配→503」分支替换)
- Modify: `internal/backend/relay/codex_test.go`(`TestCodexShapeMismatchReturns503` 改为只覆盖反向)
- Test: `internal/backend/relay/codex_convert_test.go`(新建)

**Interfaces:**
- Consumes: Task 1 的 `NewProviderStreamIdleWatchdog`/`host.idleTimeout`;Task 2 的 `convertResponsesRequestToChat`/`isTrue`;Task 3 的 `convertChatResponseToResponses`;Task 4 的转译器;既有 `modeladapter.OpenAIEndpointURL`(openai.go:298)、`copyForwardHeaders`/`applyCustomHeaders`/`writeOpenAIError`/`maxRelayBodyBytes`/`applyOpenAIExtraParams`/`readLimitedBody`。
- Produces:
  - `func (host *Host) forwardCodexConverted(w http.ResponseWriter, r *http.Request, provider serverconfig.ProviderConfig, target serverconfig.ProviderModelConfig, payload map[string]any)`
  - `func openAIErrorTypeForStatus(status int) string`(r3 §4.1 映射表)
  - `func transcodeChatStreamToResponses(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog)`(SSE 驱动循环)

- [ ] **Step 1: 写失败测试**

`internal/backend/relay/codex_convert_test.go`:

```go
package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCodexConvertNonStreaming(t *testing.T) {
	var gotBody map[string]any
	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","created":123,"model":"gpt-5.3",` +
			`"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses", strings.NewReader(
		`{"model":"cursorhub-main","instructions":"be nice","input":[{"role":"user","content":"hi"}],`+
			`"tools":[{"type":"function","name":"run","parameters":{"type":"object"}}],"max_output_tokens":100}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("应打到渠道 chat 端点: %q", gotPath)
	}
	messages, _ := gotBody["messages"].([]any)
	if gotBody["model"] != "gpt-5.3" || len(messages) != 2 {
		t.Fatalf("上游应收到已转换的 chat 请求: %#v", gotBody)
	}
	tools, _ := gotBody["tools"].([]any)
	function, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if function == nil || function["name"] != "run" {
		t.Fatalf("tools 应转嵌套形态: %#v", tools)
	}
	if gotBody["max_tokens"] != float64(100) {
		t.Fatalf("max_output_tokens 应改名: %#v", gotBody)
	}
	if _, exists := gotBody["input"]; exists {
		t.Fatal("input 不应透传给 chat 上游")
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("响应应为 JSON: %v", err)
	}
	if response["object"] != "response" || response["output_text"] != "ok" || response["status"] != "completed" {
		t.Fatalf("响应应转回 responses 形态: %#v", response)
	}
	usage, _ := response["usage"].(map[string]any)
	if usage["input_tokens"] != float64(1) {
		t.Fatalf("usage 应改名: %#v", usage)
	}
}

func TestCodexConvertStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		if !isTrue(payload["stream"]) {
			t.Errorf("上游应收到流式请求: %#v", payload)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		frames := []string{
			`data: {"id":"chatcmpl-9","model":"gpt-5.3","created":1,"choices":[{"delta":{"content":"Hi"}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}]}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: [DONE]`,
		}
		for _, frame := range frames {
			_, _ = w.Write([]byte(frame + "\n\n"))
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":"hi","stream":true}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "text/event-stream" {
		t.Fatalf("Content-Type = %q", contentType)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		"event: response.created", "response.output_text.delta",
		`"call_id":"call_1"`, "event: response.completed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE 输出缺少 %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "[DONE]") {
		t.Fatal("responses SSE 不应透传 [DONE] 哨兵")
	}
}

func TestCodexConvertUpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	}))
	defer upstream.Close()

	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/responses",
		strings.NewReader(`{"model":"cursorhub-main","input":"hi"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("应透传上游状态码,得到 %d", recorder.Code)
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("错误体应为 JSON: %v", err)
	}
	if payload.Error.Message != "bad key" || payload.Error.Type != "authentication_error" {
		t.Fatalf("错误体应规范化补齐 type: %s", recorder.Body.String())
	}
}

func TestCodexReverseDirectionStays503(t *testing.T) {
	// 渠道 responses 形态 + 客户端 chat 形态:V1 明确不做反向转换。
	host := bindCodexFixture(t, "https://example.invalid", "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/chat/completions",
		strings.NewReader(`{"model":"cursorhub-main","messages":[]}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("反向应保持 503,得到 %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "反向转换") {
		t.Fatalf("错误文案应说明反向不支持: %s", recorder.Body.String())
	}
}
```

- [ ] **Step 2: 调整既有 503 测试**

`internal/backend/relay/codex_test.go` 中 `TestCodexShapeMismatchReturns503` 整体替换为(正向已由转换覆盖,只留反向断言;避免与新测试重复):

```go
func TestCodexShapeMismatchReturns503(t *testing.T) {
	// 渠道 chat 形态 + 请求 responses 形态自 Plan 3 起走转换,不再 503;
	// 本用例仅守住反向(chat 请求→responses 渠道)的显式降级。
	host := bindCodexFixture(t, "https://example.invalid", "/v1/responses")
	request := httptest.NewRequest(http.MethodPost, "/codex/v1/chat/completions",
		strings.NewReader(`{"model":"cursorhub-main"}`))
	recorder := httptest.NewRecorder()
	host.mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("反向形态不匹配应 503,得到 %d", recorder.Code)
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload.Error.Message == "" {
		t.Fatalf("错误应为 OpenAI 结构: %s", recorder.Body.String())
	}
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/backend/relay/ -run 'TestCodexConvert|TestCodexReverse|TestCodexShapeMismatch' -v`
Expected: `TestCodexConvertNonStreaming` 等失败(当前实现对 responses→chat 组合返回 503);`TestCodexReverseDirectionStays503` 失败于文案断言(现文案是「后续版本支持」)。

- [ ] **Step 4: 实现 codex_convert_forward.go**

```go
package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	modeladapter "cursor/internal/backend/agent/model"
	serverconfig "cursor/internal/backend/server/config"
)

// forwardCodexConverted:客户端 responses 形态、渠道 chat 形态时的转换转发入口。
// payload 是已解析的客户端原始请求体(model 仍是别名)。
func (host *Host) forwardCodexConverted(w http.ResponseWriter, r *http.Request, provider serverconfig.ProviderConfig, target serverconfig.ProviderModelConfig, payload map[string]any) {
	converted, err := convertResponsesRequestToChat(payload)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "responses→chat 转换失败: "+err.Error())
		return
	}
	converted["model"] = target.ModelID
	applyOpenAIExtraParams(converted, target.OpenAIEndpoint, target)
	encoded, err := json.Marshal(converted)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "重写请求体失败: "+err.Error())
		return
	}
	upstreamURL := modeladapter.OpenAIEndpointURL(provider.BaseURL, target.OpenAIEndpoint)
	if r.URL.RawQuery != "" {
		upstreamURL += "?" + r.URL.RawQuery
	}
	host.forwardConverted(w, r, upstreamURL, encoded, provider, isTrue(converted["stream"]))
}

// forwardConverted 发出 chat 请求并把响应转回 responses 形态。
// 流式路径逐帧转译逐帧 Flush,绝不整体缓冲;空闲兜底复用 providerStreamIdleTimeout。
func (host *Host) forwardConverted(w http.ResponseWriter, r *http.Request, upstreamURL string, body []byte, provider serverconfig.ProviderConfig, streaming bool) {
	idleCtx, watchdog := modeladapter.NewProviderStreamIdleWatchdog(r.Context(), host.idleTimeout(r.Context()))
	defer watchdog.Stop()
	upstreamReq, err := http.NewRequestWithContext(idleCtx, r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "构造上游请求失败: "+err.Error())
		return
	}
	copyForwardHeaders(upstreamReq.Header, r.Header)
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+provider.APIKey)
	applyCustomHeaders(upstreamReq, provider)
	response, err := host.upstream.Do(upstreamReq)
	if err != nil {
		if idleErr := watchdog.Err(); idleErr != nil {
			err = idleErr
		}
		writeOpenAIError(w, http.StatusBadGateway, "请求上游失败: "+err.Error())
		return
	}
	watchdog.AttachBody(response.Body)
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		writeNormalizedOpenAIError(w, response)
		return
	}
	if streaming {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		transcodeChatStreamToResponses(w, response.Body, watchdog)
		return
	}
	writeConvertedChatResponse(w, response)
}

// transcodeChatStreamToResponses 逐行读上游 chat SSE,实时转译并写给客户端。
// [DONE] 哨兵不透传;上游中途断流补发 response.failed(r3 §3.4 / §4.3)。
func transcodeChatStreamToResponses(w http.ResponseWriter, body io.Reader, watchdog *modeladapter.ProviderStreamIdleWatchdog) {
	flusher, _ := w.(http.Flusher)
	transcoder := newChatToResponsesTranscoder(func(eventType string, payload map[string]any) error {
		return writeResponsesSSE(w, flusher, eventType, payload)
	}, watchdog.MarkEffectiveContent)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), maxRelayBodyBytes)
	sawDone := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			break
		}
		if data == "" {
			continue
		}
		if err := transcoder.feed([]byte(data)); err != nil {
			return
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		if idleErr := watchdog.Err(); idleErr != nil {
			scanErr = idleErr
		}
		transcoder.finish(scanErr)
		return
	}
	if !sawDone && transcoder.finishReason == "" {
		transcoder.finish(fmt.Errorf("上游流未正常收口即断开"))
		return
	}
	transcoder.finish(nil)
}

// writeResponsesSSE 写一帧 responses SSE(event+data 双行)并立即 Flush。
func writeResponsesSSE(w http.ResponseWriter, flusher http.Flusher, eventType string, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, encoded); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

// writeConvertedChatResponse 读取非流式 chat 响应并转成 responses JSON 返回。
func writeConvertedChatResponse(w http.ResponseWriter, response *http.Response) {
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRelayBodyBytes))
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "读取上游响应失败: "+err.Error())
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "上游响应不是合法 JSON: "+err.Error())
		return
	}
	writeJSONStatus(w, http.StatusOK, convertChatResponseToResponses(payload))
}

// writeNormalizedOpenAIError 把上游错误体规范化为标准 OpenAI 结构后原状态码返回。
// chat 与 responses 的错误体本就同构,规范化的意义是补齐缺失的 type/param/code
// 并显式测试这条"看似不用写"的路径(r3 §4.1)。
func writeNormalizedOpenAIError(w http.ResponseWriter, response *http.Response) {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxRelayBodyBytes))
	message := strings.TrimSpace(string(data))
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err == nil {
		if errObj, ok := payload["error"].(map[string]any); ok {
			if text, ok := errObj["message"].(string); ok && text != "" {
				message = text
			}
			writeJSONStatus(w, response.StatusCode, map[string]any{"error": map[string]any{
				"message": message,
				"type":    errorTypeOrDefault(errObj["type"], response.StatusCode),
				"param":   errObj["param"],
				"code":    errObj["code"],
			}})
			return
		}
	}
	writeJSONStatus(w, response.StatusCode, map[string]any{"error": map[string]any{
		"message": message, "type": openAIErrorTypeForStatus(response.StatusCode),
		"param": nil, "code": nil,
	}})
}

func errorTypeOrDefault(raw any, status int) string {
	if text, ok := raw.(string); ok && text != "" {
		return text
	}
	return openAIErrorTypeForStatus(status)
}

func writeJSONStatus(w http.ResponseWriter, status int, payload map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// openAIErrorTypeForStatus 按状态码映射标准错误 type(r3 §4.1 映射表)。
func openAIErrorTypeForStatus(status int) string {
	switch {
	case status == 401:
		return "authentication_error"
	case status == 403:
		return "permission_error"
	case status == 404:
		return "not_found_error"
	case status == 408 || status == 409 || status == 425 || status == 429:
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}
```

- [ ] **Step 5: codex.go 替换 503 分支**

`handleCodex` 中原 44-50 行的形态判断块(`if shape != "" && target.OpenAIEndpoint != "/custom" && target.OpenAIEndpoint != shape { ... 503 ... }`)整体替换为:

```go
	rest := strings.TrimPrefix(r.URL.Path, "/codex")
	shape := incomingOpenAIShape(rest)
	if shape == "/v1/chat/completions" && target.OpenAIEndpoint == "/v1/responses" {
		// 反向(chat 客户端→responses 渠道)V1 不做:Codex 客户端 wire_api
		// 固定为 responses(spec §4.1),chat 入口无真实流量,成本留给 V2。
		writeOpenAIError(w, http.StatusServiceUnavailable,
			"渠道端点形态(/v1/responses)与请求(/v1/chat/completions)不一致,chat→responses 反向转换暂不支持")
		return
	}
	if shape == "/v1/responses" && target.OpenAIEndpoint == "/v1/chat/completions" {
		if !hasJSONBody {
			writeOpenAIError(w, http.StatusBadRequest, "responses→chat 转换要求请求体为 JSON")
			return
		}
		host.forwardCodexConverted(w, r, provider, target, payload)
		return
	}
```

(`rest`/`shape` 两行是原有语句,保持原位置;其后的 `outBody := rawBody` 直通逻辑不动。)

- [ ] **Step 6: 跑测试确认通过**

Run: `go test ./internal/backend/relay/ -v`
Expected: 全部 PASS(含 Task 1-4 与既有测试)。

- [ ] **Step 7: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/backend/relay/
git commit -m "feat(relay): Codex 形态不匹配改走 responses↔chat 协议转换"
```

---

### Task 6: internal/clients JSON 事务基础设施 + VS Code 扩展/跳过引导开关

**Files:**
- Create: `internal/clients/jsonfile.go`(Plan 2 已合入是硬前置;本文件只补 Plan 2 没有的能力,`writeJSONObjectAtomic` 基于 Plan 2 的 `atomicWrite`+`encodeJSONFile`,见 Global Constraints)
- Create: `internal/clients/claude_ext.go`
- Test: `internal/clients/claude_ext_test.go`

**Interfaces:**
- Consumes: 标准库。
- Produces(Task 7/8 依赖):
  - `func readJSONObjectLenient(path string) map[string]any`(容错兜底空对象)
  - `func readJSONObjectStrict(path string) (map[string]any, bool, error)`(存在但非对象→报错拒写)
  - `func writeJSONObjectAtomic(path string, payload map[string]any) error`
  - `func withRollback(paths []string, backupDir string, op func() error) error`(快照→备份→执行→失败回滚)
  - `func fileExists(path string) bool`
  - `func jsonObjectEquals(a map[string]any, b map[string]any) bool`(语义比较,Task 7 幂等短路依赖)
  - `func ApplyVSCodePrimaryAPIKey(configPath string, backupDir string, statePath string, managed bool) error`
  - `func ApplyOnboardingSkip(claudeJSONPath string, backupDir string, enabled bool) error`
  - `func ClaudeVSCodeConfigPath() (string, error)` / `func ClaudeOnboardingPath() (string, error)`
- 行为决策(相对外部配置管理工具的两处收紧,r2 §2/§3 基础上适配声明式同步):
  1. `primaryApiKey` 关闭时的删除需要**双重证据**:现值恰为 `"any"` **且** 我方接管记录存在。`"any"` 不是 CursorHub 专属标记——r2 §2 证实外部配置管理工具写入的就是同一个值,只看现值会把外部工具用户的标记误删(声明式同步在每个生命周期时点都会跑 `managed=false` 分支)。因此引入 `statePath` 状态文件(`~/.cursorhub/clients/integration_state.json`,我方私有,键 `vscodeMarkerManaged`):写入 `"any"` 时置 true,删除成功后清除;记录不存在时 `managed=false` 恒 no-op,零写盘。状态文件损坏按 lenient 读兜底为「无记录」,失效方向是"不删"——安全侧。【裁定 2026-08-08:本条双重证据设计与 `TestApplyVSCodePrimaryAPIKeyKeepsForeignMarker` 已在批评修订轮闭环,verify-only,照现文实施,勿再改设计】;
  2. 跳过引导关闭时**不删除** `hasCompletedOnboarding`——该键也会被 Claude Code 自身写入,声明式同步无法区分「用户关开关」与「用户真实完成过引导」,删除会误伤。

- [ ] **Step 1: 写失败测试**

`internal/clients/claude_ext_test.go`:

```go
package clients

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func readTestJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return payload
}

func TestApplyVSCodePrimaryAPIKey(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	payload := readTestJSON(t, configPath)
	if payload["primaryApiKey"] != "any" || payload["theme"] != "dark" {
		t.Fatalf("应增量写入且保留既有字段: %#v", payload)
	}
	if readTestJSON(t, statePath)["vscodeMarkerManaged"] != true {
		t.Fatal("写入标记后必须落接管记录")
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("写前必须落备份: %v %d", err, len(entries))
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, false); err != nil {
		t.Fatalf("unmanage: %v", err)
	}
	payload = readTestJSON(t, configPath)
	if _, exists := payload["primaryApiKey"]; exists {
		t.Fatalf("关闭应删除标记键: %#v", payload)
	}
	if flag, _ := readTestJSON(t, statePath)["vscodeMarkerManaged"].(bool); flag {
		t.Fatal("删除成功后接管记录应清除")
	}
}

func TestApplyVSCodePrimaryAPIKeyDefensive(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	missing := filepath.Join(dir, "config.json")
	// 键与文件都不存在时 no-op,不凭空建文件。
	if err := ApplyVSCodePrimaryAPIKey(missing, backupDir, statePath, false); err != nil {
		t.Fatalf("no-op 不应报错: %v", err)
	}
	if fileExists(missing) {
		t.Fatal("不应凭空创建文件")
	}
	// 用户自己填的 primaryApiKey 不是我们的标记,关闭时不得删除。
	if err := os.WriteFile(missing, []byte(`{"primaryApiKey":"sk-user-own"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(missing, backupDir, statePath, false); err != nil {
		t.Fatalf("defensive: %v", err)
	}
	if readTestJSON(t, missing)["primaryApiKey"] != "sk-user-own" {
		t.Fatal("用户自己的值不得被删除")
	}
	// 损坏文件必须拒写。
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte(`not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(corrupt, backupDir, statePath, true); err == nil {
		t.Fatal("非法 JSON 应拒绝写入")
	}
	if data, _ := os.ReadFile(corrupt); string(data) != `not-json` {
		t.Fatal("拒写时不得改动原文件")
	}
}

func TestApplyVSCodePrimaryAPIKeyKeepsForeignMarker(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	statePath := filepath.Join(dir, "integration_state.json")
	configPath := filepath.Join(dir, "config.json")
	// 外部配置管理工具写入的同值标记:现值是 "any" 但我方接管记录不存在,
	// managed=false 绝不删除(r2 §2:"any" 不是 CursorHub 专属值)。
	if err := os.WriteFile(configPath, []byte(`{"primaryApiKey":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyVSCodePrimaryAPIKey(configPath, backupDir, statePath, false); err != nil {
		t.Fatalf("unmanage: %v", err)
	}
	if readTestJSON(t, configPath)["primaryApiKey"] != "any" {
		t.Fatal("无接管记录时不得删除他方写入的标记")
	}
	if fileExists(statePath) {
		t.Fatal("no-op 不得凭空创建状态文件")
	}
	if entries, err := os.ReadDir(backupDir); err == nil && len(entries) > 0 {
		t.Fatal("no-op 不得产生备份")
	}
}

func TestApplyOnboardingSkip(t *testing.T) {
	dir := t.TempDir()
	claudeJSON := filepath.Join(dir, ".claude.json")
	backupDir := filepath.Join(dir, "backups")
	if err := os.WriteFile(claudeJSON, []byte(`{"numStartups":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyOnboardingSkip(claudeJSON, backupDir, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	payload := readTestJSON(t, claudeJSON)
	if payload["hasCompletedOnboarding"] != true || payload["numStartups"] != float64(3) {
		t.Fatalf("应写标记且保留既有字段: %#v", payload)
	}
	// 关闭是 no-op:该键可能是 Claude Code 自己写的,删除会误伤。
	if err := ApplyOnboardingSkip(claudeJSON, backupDir, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if readTestJSON(t, claudeJSON)["hasCompletedOnboarding"] != true {
		t.Fatal("关闭开关不得删除引导完成标记")
	}
}

func TestWithRollbackRestoresOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.json")
	if err := os.WriteFile(target, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("中途失败")
	err := withRollback([]string{target}, filepath.Join(dir, "backups"), func() error {
		if err := writeJSONObjectAtomic(target, map[string]any{"broken": true}); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("应透传业务错误: %v", err)
	}
	if readTestJSON(t, target)["keep"] != true {
		t.Fatal("失败后必须按快照回滚")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -v`
Expected: 编译失败(`ApplyVSCodePrimaryAPIKey` 等未定义;`internal/clients` 包本身已由 Plan 2 创建,硬前置见 Global Constraints)。

- [ ] **Step 3: 实现 jsonfile.go**

```go
// Package clients 提供 CLI/桌面客户端配置文件的接管与联动写入。
// 铁律:增量读改写绝不整体覆盖;写前快照+备份,失败整体回滚;
// live 文件非法 JSON 时按各文件的策略拒写或兜底,绝不静默毁坏用户配置。
package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// readJSONObjectLenient 读 JSON 对象;不存在/非对象时兜底空对象。
// 用于 Claude 桌面 App 配置(容错优先,对齐外部配置管理工具的宽松策略)。
func readJSONObjectLenient(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return map[string]any{}
	}
	return payload
}

// readJSONObjectStrict 读 JSON 对象;文件存在但不是合法对象时报错拒写,
// 绝不覆盖疑似损坏或手改的 Claude Code 自身配置(严格策略,r2 §5.4)。
// 第二个返回值表示文件是否存在。
func readJSONObjectStrict(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return nil, true, fmt.Errorf("文件 %s 不是合法 JSON 对象,拒绝覆盖", path)
	}
	return payload, true, nil
}

// writeJSONObjectAtomic 统一 JSON 对象落盘:编码走 Plan 2 的 encodeJSONFile
// (两空格缩进、不转义 HTML、末尾换行、键字母序),写入走 Plan 2 的 atomicWrite
// (同包,含建父目录与临时文件+rename 原子替换)。禁止重复实现原子写。
func writeJSONObjectAtomic(path string, payload map[string]any) error {
	data, err := encodeJSONFile(payload)
	if err != nil {
		return err
	}
	return atomicWrite(path, data)
}

// fileSnapshot 记录单个文件的原始字节;content 为 nil 表示原本不存在。
type fileSnapshot struct {
	path    string
	content []byte
}

func snapshotFiles(paths []string) []fileSnapshot {
	snapshots := make([]fileSnapshot, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			snapshots = append(snapshots, fileSnapshot{path: path})
			continue
		}
		snapshots = append(snapshots, fileSnapshot{path: path, content: data})
	}
	return snapshots
}

// backupSnapshots 把已存在的文件备份到 backupDir(时间戳+序号+原名),
// 备份失败即中止——没有备份就不允许动用户文件。生产调用一律传接管引擎的
// backupsDirPath()(Plan 2 Task 1,~/.cursorhub/clients/backups/),与 Plan 2
// 的 backupFile 共用同一个备份目录,绝不另设第二套;此处不复用尽力而为的
// backupFile 本体,因为伪事务需要「多文件成组 + 失败中止」语义。
func backupSnapshots(snapshots []fileSnapshot, backupDir string) error {
	stamp := time.Now().Format("20060102-150405.000")
	for index, snapshot := range snapshots {
		if snapshot.content == nil {
			continue
		}
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			return err
		}
		name := fmt.Sprintf("%s-%d-%s", stamp, index, filepath.Base(snapshot.path))
		if err := os.WriteFile(filepath.Join(backupDir, name), snapshot.content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func restoreSnapshots(snapshots []fileSnapshot) error {
	var finalErr error
	for _, snapshot := range snapshots {
		if snapshot.content == nil {
			if err := os.Remove(snapshot.path); err != nil && !os.IsNotExist(err) {
				finalErr = errors.Join(finalErr, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(snapshot.path), 0o755); err != nil {
			finalErr = errors.Join(finalErr, err)
			continue
		}
		if err := os.WriteFile(snapshot.path, snapshot.content, 0o600); err != nil {
			finalErr = errors.Join(finalErr, err)
		}
	}
	return finalErr
}

// withRollback 把多文件写入包成伪事务:快照→备份→执行→失败按快照整体回滚,
// 杜绝「根配置已改而 profile 写失败」的半写状态(r2 §1.7)。
func withRollback(paths []string, backupDir string, op func() error) error {
	snapshots := snapshotFiles(paths)
	if err := backupSnapshots(snapshots, backupDir); err != nil {
		return fmt.Errorf("写前备份失败: %w", err)
	}
	if err := op(); err != nil {
		if rollbackErr := restoreSnapshots(snapshots); rollbackErr != nil {
			return fmt.Errorf("%w;回滚失败: %v", err, rollbackErr)
		}
		return err
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// jsonObjectEquals 语义比较两个 JSON 对象:encoding/json 序列化时对 map 键
// 排序,结果确定,逐字节比对即语义等价。用于写盘前的幂等短路判断。
func jsonObjectEquals(a map[string]any, b map[string]any) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}
```

- [ ] **Step 4: 实现 claude_ext.go**

```go
package clients

import (
	"os"
	"path/filepath"
)

// ClaudeVSCodeConfigPath 返回 VS Code 扩展鉴权标记文件 ~/.claude/config.json。
func ClaudeVSCodeConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "config.json"), nil
}

// ClaudeOnboardingPath 返回引导标记文件 ~/.claude.json(注意与上者是两个文件)。
func ClaudeOnboardingPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude.json"), nil
}

// integrationStateKeyVSCodeMarker 是我方私有状态文件里「VS Code 标记曾由
// CursorHub 写入」的记录键。它是删除标记的必要证据:"any" 不是 CursorHub
// 专属值(外部配置管理工具写的也是它,r2 §2),没有这条记录就没有删除的权利——
// 与桌面 App 用 profile 文件存在性做接管证据同一原则。
const integrationStateKeyVSCodeMarker = "vscodeMarkerManaged"

// ApplyVSCodePrimaryAPIKey 写/删 ~/.claude/config.json 的 primaryApiKey。
// managed=true 写 "any" 放行 VS Code Claude Code 扩展的独立鉴权门槛,并在
// statePath 落接管记录;false 时需双重证据(现值恰为 "any" 且接管记录存在)
// 才删除:只看现值会把外部工具用户的同值标记误删(声明式同步在启停/保存
// 配置的每个时点都会跑到这里)。键与文件都不存在时 no-op,不凭空建文件(r2 §2)。
func ApplyVSCodePrimaryAPIKey(configPath string, backupDir string, statePath string, managed bool) error {
	payload, exists, err := readJSONObjectStrict(configPath)
	if err != nil {
		return err
	}
	state := readJSONObjectLenient(statePath)
	stateManaged, _ := state[integrationStateKeyVSCodeMarker].(bool)
	if !managed {
		current, _ := payload["primaryApiKey"].(string)
		if !stateManaged || current != "any" {
			return nil // 无接管记录(可能是外部配置管理工具写的)或值已非标记:零写盘
		}
		delete(payload, "primaryApiKey")
		if err := withRollback([]string{configPath}, backupDir, func() error {
			return writeJSONObjectAtomic(configPath, payload)
		}); err != nil {
			return err
		}
		delete(state, integrationStateKeyVSCodeMarker)
		return writeJSONObjectAtomic(statePath, state)
	}
	if current, _ := payload["primaryApiKey"].(string); exists && current == "any" {
		if stateManaged {
			return nil // 幂等:已是期望状态,不产生多余写盘与备份
		}
		// 值已在(他方写入)但记录缺失:用户此刻显式开启了我们的开关,
		// 只补接管记录不重写用户文件——后续关闭时按用户声明的意图删除。
		state[integrationStateKeyVSCodeMarker] = true
		return writeJSONObjectAtomic(statePath, state)
	}
	payload["primaryApiKey"] = "any"
	if err := withRollback([]string{configPath}, backupDir, func() error {
		return writeJSONObjectAtomic(configPath, payload)
	}); err != nil {
		return err
	}
	state[integrationStateKeyVSCodeMarker] = true
	return writeJSONObjectAtomic(statePath, state)
}

// ApplyOnboardingSkip 开关开时写 hasCompletedOnboarding=true;关时刻意 no-op——
// 该标记也会被 Claude Code 自身在完成引导后写入,声明式同步无法区分
// 「用户关开关」与「用户真实完成过引导」,删除会把用户打回引导流程。
func ApplyOnboardingSkip(claudeJSONPath string, backupDir string, enabled bool) error {
	if !enabled {
		return nil
	}
	payload, exists, err := readJSONObjectStrict(claudeJSONPath)
	if err != nil {
		return err
	}
	if flag, _ := payload["hasCompletedOnboarding"].(bool); exists && flag {
		return nil
	}
	payload["hasCompletedOnboarding"] = true
	return withRollback([]string{claudeJSONPath}, backupDir, func() error {
		return writeJSONObjectAtomic(claudeJSONPath, payload)
	})
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 本任务 5 个测试与 Plan 2 既有测试全部 PASS。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/clients/
git commit -m "feat(clients): JSON 事务基础与 VS Code 扩展/跳过引导联动开关"
```

---

### Task 7: Claude 桌面 App 3p 网关 profile 接管

**Files:**
- Create: `internal/clients/claude_desktop.go`(路径探测 + apply/restore)
- Create: `internal/clients/claude_desktop_profile.go`(profile/meta 构造)
- Test: `internal/clients/claude_desktop_test.go`

**Interfaces:**
- Consumes: Task 6 的 `readJSONObjectLenient`/`writeJSONObjectAtomic`/`withRollback`/`fileExists`;Plan 1 的 `serverconfig.ClientTiers`/`serverconfig.TierAlias`/`serverconfig.ClientClaudeCode`。
- Produces(Task 8 依赖):
  - `type ClaudeDesktopPaths struct { NormalConfig, ThreePConfig, ProfileDir string }` + 方法 `profilePath()` / `metaPath()` / `managedFiles() []string`
  - `func DetectClaudeDesktopPaths() (ClaudeDesktopPaths, bool)`(仅 macOS/Windows;未安装→ok=false)
  - `func ApplyClaudeDesktopGateway(paths ClaudeDesktopPaths, backupDir string, gatewayBaseURL string, gatewayAPIKey string) error`
  - `func RestoreClaudeDesktopOfficial(paths ClaudeDesktopPaths, backupDir string) error`
- 关键语义(r2 §1):四文件伪事务;`deploymentMode` 双根配置同写;`_meta.json` 只动自己那条 entry、`appliedId` 仅在指向我们时才改;profile 的 `inferenceModels` 写四档**稳定别名**(name=labelOverride=`cursorhub-<tier>`,不写 `supports1m`)——与外部配置管理工具透传官方模型名不同,因为 CursorHub 是仅中继模式,别名让切 Provider 零桌面侧写盘;profile UUID 用 CursorHub 专属固定值,与其他工具共存互不覆盖。
- **幂等短路(必须)**:`ApplyClaudeDesktopGateway` 入口先读现状比对——双根配置 `deploymentMode` 均已是 `3p`、profile 内容与 `buildClaudeDesktopProfile(baseURL, key)` 语义一致、meta 的 entries 含我们的 entry 且 `appliedId` 指向我们时,直接 `return nil`,不写盘不备份。原因:`syncClaudeIntegrations` 挂在 `SaveUserConfig` 末尾,前端任何一次配置保存(改主题、改 Provider、拨任何开关)都会触发;没有短路则桌面开关开启期间每次保存都重写 4 个文件 + 各落一份时间戳备份,备份目录无限增长,且 `claude_desktop_config.json`/`_meta.json` mtime 反复抖动(桌面 App 若 watch 文件还可能产生副作用)。`RestoreClaudeDesktopOfficial` 不需要同款短路——Task 8 的 sync 层已用「profile 文件存在」做前置守卫,恢复一次后天然 no-op。【裁定 2026-08-08:本短路设计与 `TestApplyClaudeDesktopGatewayIdempotent`(连续 Apply 零写盘零备份、mtime 不变)已在批评修订轮闭环,verify-only,照现文实施,勿再改设计】

- [ ] **Step 1: 写失败测试**

`internal/clients/claude_desktop_test.go`:

```go
package clients

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func desktopFixture(t *testing.T) (ClaudeDesktopPaths, string) {
	t.Helper()
	dir := t.TempDir()
	paths := ClaudeDesktopPaths{
		NormalConfig: filepath.Join(dir, "Claude", "claude_desktop_config.json"),
		ThreePConfig: filepath.Join(dir, "Claude-3p", "claude_desktop_config.json"),
		ProfileDir:   filepath.Join(dir, "Claude-3p", "configLibrary"),
	}
	if err := os.MkdirAll(filepath.Dir(paths.NormalConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.NormalConfig, []byte(`{"userPref":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return paths, filepath.Join(dir, "backups")
}

func TestApplyClaudeDesktopGateway(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	// 预置其它工具的 meta entry,验证共存不踩踏。
	if err := writeJSONObjectAtomic(paths.metaPath(), map[string]any{
		"appliedId": "other-id",
		"entries":   []any{map[string]any{"id": "other-id", "name": "cc-switch"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	normal := readTestJSON(t, paths.NormalConfig)
	threeP := readTestJSON(t, paths.ThreePConfig)
	if normal["deploymentMode"] != "3p" || threeP["deploymentMode"] != "3p" {
		t.Fatalf("双根配置都应写 3p: %#v %#v", normal, threeP)
	}
	if normal["userPref"] != float64(1) {
		t.Fatal("增量写入不得丢既有字段")
	}
	profile := readTestJSON(t, paths.profilePath())
	if profile["inferenceGatewayBaseUrl"] != "http://127.0.0.1:18081/claude" ||
		profile["inferenceGatewayApiKey"] != "cursorhub-relay" ||
		profile["inferenceGatewayAuthScheme"] != "bearer" ||
		profile["inferenceProvider"] != "gateway" {
		t.Fatalf("profile 网关字段错误: %#v", profile)
	}
	models, _ := profile["inferenceModels"].([]any)
	if len(models) != 4 {
		t.Fatalf("应写四档别名: %#v", models)
	}
	first := models[0].(map[string]any)
	if first["name"] != "cursorhub-haiku" || first["labelOverride"] != "cursorhub-haiku" {
		t.Fatalf("模型应为稳定别名: %#v", first)
	}
	if _, exists := first["supports1m"]; exists {
		t.Fatal("不得写 supports1m 键")
	}
	meta := readTestJSON(t, paths.metaPath())
	if meta["appliedId"] != claudeDesktopProfileID {
		t.Fatalf("appliedId 应指向我们: %#v", meta)
	}
	entries, _ := meta["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("其它工具 entry 必须保留: %#v", entries)
	}
}

func TestApplyClaudeDesktopGatewayIdempotent(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	baseURL, key := "http://127.0.0.1:18081/claude", "cursorhub-relay"
	if err := ApplyClaudeDesktopGateway(paths, backupDir, baseURL, key); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	firstBackups, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	watched := []string{paths.NormalConfig, paths.ThreePConfig, paths.profilePath(), paths.metaPath()}
	beforeContent := map[string][]byte{}
	beforeModTime := map[string]time.Time{}
	for _, path := range watched {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		beforeContent[path] = data
		beforeModTime[path] = info.ModTime()
	}
	// 第二次 apply 已是期望状态:必须短路,零写盘零备份。
	if err := ApplyClaudeDesktopGateway(paths, backupDir, baseURL, key); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	secondBackups, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondBackups) != len(firstBackups) {
		t.Fatalf("幂等调用不得新增备份: %d -> %d", len(firstBackups), len(secondBackups))
	}
	for _, path := range watched {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, beforeContent[path]) || !info.ModTime().Equal(beforeModTime[path]) {
			t.Fatalf("幂等调用不得改写文件 %s(内容或 mtime 变化)", path)
		}
	}
}

func TestRestoreClaudeDesktopOfficial(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatal(err)
	}
	// 预置 enterpriseConfig 残留(旧版本行为/手改),恢复时应精确清理。
	threeP := readTestJSON(t, paths.ThreePConfig)
	threeP["enterpriseConfig"] = map[string]any{
		"inferenceGatewayBaseUrl": "http://stale", "keepMe": true,
	}
	if err := writeJSONObjectAtomic(paths.ThreePConfig, threeP); err != nil {
		t.Fatal(err)
	}
	if err := RestoreClaudeDesktopOfficial(paths, backupDir); err != nil {
		t.Fatalf("restore: %v", err)
	}
	normal := readTestJSON(t, paths.NormalConfig)
	restored := readTestJSON(t, paths.ThreePConfig)
	if normal["deploymentMode"] != "1p" || restored["deploymentMode"] != "1p" {
		t.Fatal("恢复应写回 1p")
	}
	enterprise, _ := restored["enterpriseConfig"].(map[string]any)
	if enterprise == nil || enterprise["keepMe"] != true {
		t.Fatalf("enterpriseConfig 用户键必须保留: %#v", restored)
	}
	if _, exists := enterprise["inferenceGatewayBaseUrl"]; exists {
		t.Fatal("网关残留键应被清理")
	}
	if fileExists(paths.profilePath()) {
		t.Fatal("profile 文件应被删除")
	}
	meta := readTestJSON(t, paths.metaPath())
	if _, exists := meta["appliedId"]; exists {
		t.Fatalf("entries 已空时 appliedId 应删除: %#v", meta)
	}
}

func TestRestoreKeepsForeignAppliedID(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err != nil {
		t.Fatal(err)
	}
	// 用户手动切到其它 profile:appliedId 已不指向我们,恢复时绝不覆盖。
	meta := readTestJSON(t, paths.metaPath())
	meta["appliedId"] = "other-id"
	meta["entries"] = append(meta["entries"].([]any), map[string]any{"id": "other-id", "name": "cc-switch"})
	if err := writeJSONObjectAtomic(paths.metaPath(), meta); err != nil {
		t.Fatal(err)
	}
	if err := RestoreClaudeDesktopOfficial(paths, backupDir); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after := readTestJSON(t, paths.metaPath())
	if after["appliedId"] != "other-id" {
		t.Fatalf("指向他人的 appliedId 不得改动: %#v", after)
	}
}

func TestApplyRollsBackOnFailure(t *testing.T) {
	paths, backupDir := desktopFixture(t)
	// 把 configLibrary 位置占成普通文件,迫使 profile 写入的 MkdirAll 失败。
	if err := os.MkdirAll(filepath.Dir(paths.ProfileDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ProfileDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyClaudeDesktopGateway(paths, backupDir, "http://127.0.0.1:18081/claude", "cursorhub-relay"); err == nil {
		t.Fatal("profile 写入失败时 apply 应报错")
	}
	normal := readTestJSON(t, paths.NormalConfig)
	if _, exists := normal["deploymentMode"]; exists {
		t.Fatalf("失败后根配置必须回滚: %#v", normal)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run TestApplyClaudeDesktop -v`
Expected: 编译失败(`ClaudeDesktopPaths` 未定义)。

- [ ] **Step 3: 实现 claude_desktop.go**

```go
package clients

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	// claudeDesktopProfileID 是 CursorHub 专属固定 profile UUID:
	// 刻意与其他工具的 ID 不同,多工具共存时各自维护
	// 自己的 profile 互不覆盖(r2 §1.1)。
	claudeDesktopProfileID   = "00000000-0000-4000-8000-004375480001"
	claudeDesktopProfileName = "CursorHub"
	claudeDesktopMetaFile    = "_meta.json"
	claudeDesktopConfigFile  = "claude_desktop_config.json"
)

// enterpriseCleanupKeys 是恢复官方时需从 3p 根配置 enterpriseConfig
// 精确摘除的键;其余用户键保留(r2 §1.5)。
var enterpriseCleanupKeys = []string{
	"disableDeploymentModeChooser",
	"inferenceGatewayApiKey",
	"inferenceGatewayAuthScheme",
	"inferenceGatewayBaseUrl",
	"inferenceProvider",
}

// ClaudeDesktopPaths 描述桌面 App 四个受管文件的位置;测试注入临时目录。
type ClaudeDesktopPaths struct {
	NormalConfig string // 正常版根配置 claude_desktop_config.json
	ThreePConfig string // 3p 版根配置 claude_desktop_config.json
	ProfileDir   string // 3p 版 configLibrary 目录
}

func (paths ClaudeDesktopPaths) profilePath() string {
	return filepath.Join(paths.ProfileDir, claudeDesktopProfileID+".json")
}

func (paths ClaudeDesktopPaths) metaPath() string {
	return filepath.Join(paths.ProfileDir, claudeDesktopMetaFile)
}

func (paths ClaudeDesktopPaths) managedFiles() []string {
	return []string{paths.NormalConfig, paths.ThreePConfig, paths.profilePath(), paths.metaPath()}
}

// DetectClaudeDesktopPaths 探测本机 Claude 桌面 App 数据目录。
// 仅 macOS/Windows 支持,Linux no-op;未安装(两个目录都不存在)返回
// ok=false,绝不为不存在的 App 凭空建目录(r2 §1.1)。
func DetectClaudeDesktopPaths() (ClaudeDesktopPaths, bool) {
	normalDir, threePDir := claudeDesktopDataDirs()
	if normalDir == "" || threePDir == "" {
		return ClaudeDesktopPaths{}, false
	}
	if !dirExists(normalDir) && !dirExists(threePDir) {
		return ClaudeDesktopPaths{}, false
	}
	return ClaudeDesktopPaths{
		NormalConfig: filepath.Join(normalDir, claudeDesktopConfigFile),
		ThreePConfig: filepath.Join(threePDir, claudeDesktopConfigFile),
		ProfileDir:   filepath.Join(threePDir, "configLibrary"),
	}, true
}

func claudeDesktopDataDirs() (string, string) {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", ""
		}
		support := filepath.Join(home, "Library", "Application Support")
		return filepath.Join(support, "Claude"), filepath.Join(support, "Claude-3p")
	case "windows":
		localAppData := os.Getenv("LOCALAPPDATA")
		if localAppData == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", ""
			}
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		return pickWindowsClaudeDir(localAppData, false), pickWindowsClaudeDir(localAppData, true)
	default:
		return "", ""
	}
}

// pickWindowsClaudeDir:精确目录不存在时扫描 Claude* 前缀目录,按 -3p 后缀
// 区分正常/3p 版并取排序后第一个,兼容带后缀的安装目录(r2 §1.1)。
func pickWindowsClaudeDir(localAppData string, threep bool) string {
	exact := filepath.Join(localAppData, "Claude")
	if threep {
		exact = filepath.Join(localAppData, "Claude-3p")
	}
	if dirExists(exact) {
		return exact
	}
	entries, err := os.ReadDir(localAppData)
	if err != nil {
		return exact
	}
	var candidates []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "Claude") {
			continue
		}
		if strings.Contains(name, "-3p") == threep {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return exact
	}
	sort.Strings(candidates)
	return filepath.Join(localAppData, candidates[0])
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ApplyClaudeDesktopGateway 把桌面 App 切到 3p 网关 profile,指向本地中继。
// 四个文件的写入是一个伪事务,任一步失败整体回滚。已是期望状态时短路,
// 零写盘零备份——本函数经 SaveUserConfig 钩子被每次配置保存触发,
// 没有短路则备份目录无限增长、受管文件 mtime 反复抖动。
func ApplyClaudeDesktopGateway(paths ClaudeDesktopPaths, backupDir string, gatewayBaseURL string, gatewayAPIKey string) error {
	if claudeDesktopGatewayInSync(paths, gatewayBaseURL, gatewayAPIKey) {
		return nil
	}
	return withRollback(paths.managedFiles(), backupDir, func() error {
		if err := writeDeploymentMode(paths, "3p"); err != nil {
			return err
		}
		if err := writeJSONObjectAtomic(paths.profilePath(), buildClaudeDesktopProfile(gatewayBaseURL, gatewayAPIKey)); err != nil {
			return err
		}
		return writeClaudeDesktopMeta(paths.metaPath(), true)
	})
}

// claudeDesktopGatewayInSync 判断桌面 App 是否已处于期望的网关接管状态:
// 双根配置 deploymentMode 均为 3p、profile 内容与期望构造语义一致、
// meta 含我们的 entry 且 appliedId 指向我们。任一条不满足都重新写入。
func claudeDesktopGatewayInSync(paths ClaudeDesktopPaths, gatewayBaseURL string, gatewayAPIKey string) bool {
	for _, configPath := range []string{paths.NormalConfig, paths.ThreePConfig} {
		if readJSONObjectLenient(configPath)["deploymentMode"] != "3p" {
			return false
		}
	}
	if !jsonObjectEquals(readJSONObjectLenient(paths.profilePath()), buildClaudeDesktopProfile(gatewayBaseURL, gatewayAPIKey)) {
		return false
	}
	meta := readJSONObjectLenient(paths.metaPath())
	if meta["appliedId"] != claudeDesktopProfileID {
		return false
	}
	entries, _ := meta["entries"].([]any)
	for _, raw := range entries {
		if entry, ok := raw.(map[string]any); ok && entry["id"] == claudeDesktopProfileID {
			return true
		}
	}
	return false
}

// RestoreClaudeDesktopOfficial 恢复桌面 App 官方模式:退 1p、清 enterpriseConfig
// 残留、删 profile、摘除 meta 里我们自己的 entry。
func RestoreClaudeDesktopOfficial(paths ClaudeDesktopPaths, backupDir string) error {
	return withRollback(paths.managedFiles(), backupDir, func() error {
		if err := writeDeploymentMode(paths, "1p"); err != nil {
			return err
		}
		if err := removeEnterpriseConfigKeys(paths.ThreePConfig); err != nil {
			return err
		}
		if err := os.Remove(paths.profilePath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return writeClaudeDesktopMeta(paths.metaPath(), false)
	})
}

// writeDeploymentMode 双根配置同写同一个值,只改这一个字段(r2 §1.2)。
func writeDeploymentMode(paths ClaudeDesktopPaths, mode string) error {
	for _, configPath := range []string{paths.NormalConfig, paths.ThreePConfig} {
		payload := readJSONObjectLenient(configPath)
		payload["deploymentMode"] = mode
		if err := writeJSONObjectAtomic(configPath, payload); err != nil {
			return err
		}
	}
	return nil
}

// removeEnterpriseConfigKeys 防御性清理:即便 profile 已删,3p 根配置里的
// 历史网关字段也要精确摘除;删空后连 enterpriseConfig 键一并删除。
func removeEnterpriseConfigKeys(threePConfigPath string) error {
	payload := readJSONObjectLenient(threePConfigPath)
	enterprise, ok := payload["enterpriseConfig"].(map[string]any)
	if !ok {
		return nil
	}
	for _, key := range enterpriseCleanupKeys {
		delete(enterprise, key)
	}
	if len(enterprise) == 0 {
		delete(payload, "enterpriseConfig")
	} else {
		payload["enterpriseConfig"] = enterprise
	}
	return writeJSONObjectAtomic(threePConfigPath, payload)
}
```

- [ ] **Step 4: 实现 claude_desktop_profile.go**

```go
package clients

import (
	serverconfig "cursor/internal/backend/server/config"
)

// buildClaudeDesktopProfile 构造 3p 网关 profile:base_url 指向本地中继的
// /claude 前缀,key 用占位符(中继会剥离并注入渠道真实 key)。
// inferenceModels 写四档稳定别名而非真实模型名——CursorHub 是仅中继模式,
// 别名让切 Provider 只动中继内存映射,桌面 App 侧零写盘(spec §4.1)。
func buildClaudeDesktopProfile(gatewayBaseURL string, gatewayAPIKey string) map[string]any {
	models := make([]any, 0, 4)
	for _, tier := range serverconfig.ClientTiers(serverconfig.ClientClaudeCode) {
		alias := serverconfig.TierAlias(tier)
		// 刻意不写 supports1m:是否支持 1M 上下文取决于当前绑定的渠道,
		// 静态 profile 无法保证,写了反而给用户暴露会报错的选项。
		models = append(models, map[string]any{"name": alias, "labelOverride": alias})
	}
	return map[string]any{
		"coworkEgressAllowedHosts":     []any{"*"},
		"disableDeploymentModeChooser": true,
		"inferenceGatewayApiKey":       gatewayAPIKey,
		"inferenceGatewayAuthScheme":   "bearer",
		"inferenceGatewayBaseUrl":      gatewayBaseURL,
		"inferenceModels":              models,
		"inferenceProvider":            "gateway",
	}
}

// writeClaudeDesktopMeta 维护 configLibrary/_meta.json:entries 只增删自己
// 那条;appliedId 仅在恰好指向我们时才改写/让位——用户手动切到其它工具的
// profile 时绝不覆盖,与其他工具共存不踩踏(r2 §1.6)。
func writeClaudeDesktopMeta(metaPath string, applied bool) error {
	payload := readJSONObjectLenient(metaPath)
	entries, _ := payload["entries"].([]any)
	kept := make([]any, 0, len(entries)+1)
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		if ok && entry["id"] == claudeDesktopProfileID {
			continue
		}
		kept = append(kept, raw)
	}
	if applied {
		kept = append(kept, map[string]any{"id": claudeDesktopProfileID, "name": claudeDesktopProfileName})
		payload["appliedId"] = claudeDesktopProfileID
	} else if payload["appliedId"] == claudeDesktopProfileID {
		if len(kept) > 0 {
			if first, ok := kept[0].(map[string]any); ok {
				payload["appliedId"] = first["id"]
			} else {
				delete(payload, "appliedId")
			}
		} else {
			delete(payload, "appliedId")
		}
	}
	payload["entries"] = kept
	return writeJSONObjectAtomic(metaPath, payload)
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: Task 6 + Task 7 全部测试 PASS。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/ && git diff --check
git add internal/clients/
git commit -m "feat(clients): Claude 桌面 App 3p 网关 profile 接管"
```

---

### Task 8: 联动开关同步引擎 + ProxyService 生命周期接线

**Files:**
- Create: `internal/clients/sync.go`
- Create: `internal/client/integrations.go`(ProxyService 薄装配)
- Modify: `internal/client/lifecycle.go`(StartProxy 成功路径、StopProxy、ShutdownForQuit 三处插调用)
- Modify: `internal/client/config.go`(SaveUserConfig 末尾插调用)
- Test: `internal/clients/sync_test.go`(ProxyService 装配层纯接线,无独立单测,靠 build + 既有测试)

**Interfaces:**
- Consumes: Task 6/7 全部;Plan 1 的 `serverconfig.Config.Clients`/`ClientBindingConfig`/`RelayPlaceholderKey`/`ClientClaudeCode`;`relay.Host.BaseURL()/IsRunning()`;`appdata.RootDir()`(paths.go:18)与同包 Plan 2 Task 1 的 `backupsDirPath()`。
- Produces:
  - `type ClaudeIntegrationTargets struct { VSCodeConfigPath, OnboardingPath string; Desktop ClaudeDesktopPaths; DesktopPresent bool; BackupDir string; StatePath string }`
  - `func DefaultClaudeIntegrationTargets(statePath string) (ClaudeIntegrationTargets, error)`(`BackupDir` 由同包接管引擎的 `backupsDirPath()` 填充,装配层不再自拼备份路径)
  - `func SyncClaudeIntegrations(cfg serverconfig.Config, targets ClaudeIntegrationTargets, relayBaseURL string, relayRunning bool) error`
  - `func (s *ProxyService) syncClaudeIntegrations()`(Plan 5 前端保存配置后经 SaveUserConfig 自动触达,无需新增绑定方法)
- 统一判定源(修正外部工具『进程在跑』与『路由已接』两个信号不一致的缺陷,r2 §4.1):`takeoverActive = binding.Enabled && relayRunning`,VS Code 与桌面 App 两个开关都用这一个条件;跳过引导与接管状态解耦纯开关直传。**「从未 opt-in 的用户零写盘」对三个落盘目标一体适用**:桌面 App 用 profile 文件存在性做接管证据(不存在绝不写恢复);VS Code 标记用 Task 6 的 `statePath` 接管记录做等价证据(记录不存在时 `managed=false` 恒 no-op,外部工具写的同值 `"any"` 不会被删,见 Task 6 行为决策 1)。

**对 Plan 5 的行为契约(联动开关)**(前端文案与交互必须与此逐字对齐,杜绝 UI 与实现背离):

1. 三个开关字段:`clients.claude-code.integrations.{desktopApp,vscodeExtension,skipOnboarding}`(Plan 1 已落配置层)。
2. 生效时机:`SaveUserConfig` 末尾与 `StartProxy`/`StopProxy`/`ShutdownForQuit` 四个时点自动声明式同步;拨动开关保存即触发,无需手动应用。
3. 生效条件:`desktopApp` 与 `vscodeExtension` 仅在 `takeoverActive`(=claude-code 绑定启用 且 relay 运行中)时真正写盘;服务未启动时开关只保存偏好,启动后自动生效。`skipOnboarding` 与接管状态解耦,开即写 `hasCompletedOnboarding=true`。
4. 关闭清理:`desktopApp` 关闭或接管失效 → 若我方 profile 存在则恢复官方(`deploymentMode` 回 `1p`、删我方 profile、meta 只摘自己 entry);`vscodeExtension` 关闭 → 仅当我方接管记录存在且现值为标记值时删除 `primaryApiKey`;`skipOnboarding` 关闭 → 不删标记(该键可能是 Claude Code 自己写的)。
5. 桌面 App 配置进程启动时才读取,前端须提示『重启 Claude 桌面 App 生效』。

- [ ] **Step 1: 写失败测试**

`internal/clients/sync_test.go`:

```go
package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func syncFixture(t *testing.T) ClaudeIntegrationTargets {
	t.Helper()
	dir := t.TempDir()
	desktop := ClaudeDesktopPaths{
		NormalConfig: filepath.Join(dir, "Claude", "claude_desktop_config.json"),
		ThreePConfig: filepath.Join(dir, "Claude-3p", "claude_desktop_config.json"),
		ProfileDir:   filepath.Join(dir, "Claude-3p", "configLibrary"),
	}
	if err := os.MkdirAll(filepath.Dir(desktop.NormalConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	return ClaudeIntegrationTargets{
		VSCodeConfigPath: filepath.Join(dir, "dot-claude", "config.json"),
		OnboardingPath:   filepath.Join(dir, ".claude.json"),
		Desktop:          desktop,
		DesktopPresent:   true,
		BackupDir:        filepath.Join(dir, "backups"),
		StatePath:        filepath.Join(dir, "integration_state.json"),
	}
}

func syncConfig(enabled bool, integrations serverconfig.ClientIntegrationsConfig) serverconfig.Config {
	return serverconfig.Config{Clients: map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: enabled, Integrations: integrations},
	}}
}

func TestSyncAppliesAllSwitches(t *testing.T) {
	targets := syncFixture(t)
	cfg := syncConfig(true, serverconfig.ClientIntegrationsConfig{
		VSCodeExtension: true, DesktopApp: true, SkipOnboarding: true,
	})
	if err := SyncClaudeIntegrations(cfg, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"] != "any" {
		t.Fatal("VS Code 标记未写入")
	}
	if readTestJSON(t, targets.OnboardingPath)["hasCompletedOnboarding"] != true {
		t.Fatal("引导标记未写入")
	}
	profile := readTestJSON(t, targets.Desktop.profilePath())
	if profile["inferenceGatewayBaseUrl"] != "http://127.0.0.1:18081/claude" ||
		profile["inferenceGatewayApiKey"] != serverconfig.RelayPlaceholderKey {
		t.Fatalf("桌面 profile 应指向中继 /claude 且用占位 key: %#v", profile)
	}
}

func TestSyncRestoresWhenRelayStopped(t *testing.T) {
	targets := syncFixture(t)
	cfg := syncConfig(true, serverconfig.ClientIntegrationsConfig{
		VSCodeExtension: true, DesktopApp: true, SkipOnboarding: true,
	})
	if err := SyncClaudeIntegrations(cfg, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatal(err)
	}
	// 中继停止:接管失效,VS Code 标记应摘除、桌面应恢复官方;引导标记保留。
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync stopped: %v", err)
	}
	if _, exists := readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"]; exists {
		t.Fatal("中继停止后 VS Code 标记应摘除")
	}
	if fileExists(targets.Desktop.profilePath()) {
		t.Fatal("中继停止后桌面 profile 应删除")
	}
	if readTestJSON(t, targets.Desktop.ThreePConfig)["deploymentMode"] != "1p" {
		t.Fatal("桌面应退回 1p")
	}
	if readTestJSON(t, targets.OnboardingPath)["hasCompletedOnboarding"] != true {
		t.Fatal("引导标记与接管解耦,不应被删除")
	}
}

func TestSyncNeverTouchesUnmanagedDesktop(t *testing.T) {
	targets := syncFixture(t)
	// 开关全关且从未接管:不得对桌面 App 做任何写入(包括"恢复")。
	cfg := syncConfig(false, serverconfig.ClientIntegrationsConfig{})
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if fileExists(targets.Desktop.ThreePConfig) || fileExists(targets.Desktop.metaPath()) {
		t.Fatal("从未接管的桌面 App 配置不得被创建/改写")
	}
	if fileExists(targets.VSCodeConfigPath) || fileExists(targets.OnboardingPath) {
		t.Fatal("全关状态不得凭空建任何文件")
	}
	// 外部工具用户场景:config.json 已有同值标记 "any",但我方从未接管
	// (无接管记录)。启动/停止/保存配置触发的全关同步绝不能删它。
	if err := os.MkdirAll(filepath.Dir(targets.VSCodeConfigPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targets.VSCodeConfigPath, []byte(`{"primaryApiKey":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync with foreign marker: %v", err)
	}
	if readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"] != "any" {
		t.Fatal("他方工具写入的标记不得被全关同步删除")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run TestSync -v`
Expected: 编译失败(`ClaudeIntegrationTargets` 未定义)。

- [ ] **Step 3: 实现 sync.go**

```go
package clients

import (
	"errors"

	serverconfig "cursor/internal/backend/server/config"
)

// ClaudeIntegrationTargets 汇总三个联动开关涉及的落盘位置;测试注入临时目录。
// StatePath 是我方私有接管记录文件(Task 6),VS Code 标记删除的证据来源。
type ClaudeIntegrationTargets struct {
	VSCodeConfigPath string
	OnboardingPath   string
	Desktop          ClaudeDesktopPaths
	DesktopPresent   bool
	BackupDir        string
	StatePath        string
}

// DefaultClaudeIntegrationTargets 解析真实用户目录下的落盘位置。
// BackupDir 直接取同包接管引擎的 backupsDirPath()(Plan 2 Task 1),
// 与接管快照/备份统一落在 ~/.cursorhub/clients/ 子树,不另设第二套备份目录;
// 装配层因此无需自拼备份路径。
func DefaultClaudeIntegrationTargets(statePath string) (ClaudeIntegrationTargets, error) {
	vscodePath, err := ClaudeVSCodeConfigPath()
	if err != nil {
		return ClaudeIntegrationTargets{}, err
	}
	onboardingPath, err := ClaudeOnboardingPath()
	if err != nil {
		return ClaudeIntegrationTargets{}, err
	}
	desktop, present := DetectClaudeDesktopPaths()
	return ClaudeIntegrationTargets{
		VSCodeConfigPath: vscodePath,
		OnboardingPath:   onboardingPath,
		Desktop:          desktop,
		DesktopPresent:   present,
		BackupDir:        backupsDirPath(),
		StatePath:        statePath,
	}, nil
}

// SyncClaudeIntegrations 把三个联动开关声明式同步到期望状态(幂等)。
// 统一判定源(修正外部工具「进程在跑」与「路由已接」两个信号不一致的缺陷,
// r2 §4.1):takeoverActive = 绑定启用 && 中继在跑,VS Code 与桌面 App 都用它;
// 跳过引导与接管状态解耦,纯开关直传。三个开关互不阻塞,错误聚合返回。
func SyncClaudeIntegrations(cfg serverconfig.Config, targets ClaudeIntegrationTargets, relayBaseURL string, relayRunning bool) error {
	binding := cfg.Clients[serverconfig.ClientClaudeCode]
	takeoverActive := binding.Enabled && relayRunning && relayBaseURL != ""
	var finalErr error
	managed := binding.Integrations.VSCodeExtension && takeoverActive
	if err := ApplyVSCodePrimaryAPIKey(targets.VSCodeConfigPath, targets.BackupDir, targets.StatePath, managed); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	if err := ApplyOnboardingSkip(targets.OnboardingPath, targets.BackupDir, binding.Integrations.SkipOnboarding); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	if err := syncClaudeDesktop(binding, targets, takeoverActive, relayBaseURL); err != nil {
		finalErr = errors.Join(finalErr, err)
	}
	return finalErr
}

// syncClaudeDesktop:开关开且接管生效→应用网关;否则仅当我们的 profile
// 存在(说明曾接管过)才恢复官方,从未 opt-in 的用户零写盘。
func syncClaudeDesktop(binding serverconfig.ClientBindingConfig, targets ClaudeIntegrationTargets, takeoverActive bool, relayBaseURL string) error {
	if !targets.DesktopPresent {
		return nil
	}
	if binding.Integrations.DesktopApp && takeoverActive {
		return ApplyClaudeDesktopGateway(targets.Desktop, targets.BackupDir,
			relayBaseURL+"/claude", serverconfig.RelayPlaceholderKey)
	}
	if !fileExists(targets.Desktop.profilePath()) {
		return nil
	}
	return RestoreClaudeDesktopOfficial(targets.Desktop, targets.BackupDir)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 全部 PASS。

- [ ] **Step 5: ProxyService 装配**

新建 `internal/client/integrations.go`:

```go
package client

import (
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/clients"
	"cursor/internal/logger"
)

// syncClaudeIntegrations 把 Claude 生态联动开关同步到期望状态。
// 幂等;失败只记日志不阻断服务启停——联动开关是增值能力,不该拖垮主链路。
// 桌面 App 配置只在进程启动时读取,前端需提示「重启 Claude 桌面 App 生效」(Plan 5)。
func (s *ProxyService) syncClaudeIntegrations() {
	if s == nil {
		return
	}
	cfg, err := s.LoadUserConfig()
	if err != nil {
		logger.Errorf("load config for claude integrations failed: %v", err)
		return
	}
	// integration_state.json 是我方私有接管记录(VS Code 标记删除的证据),
	// 与接管快照/备份同落 ~/.cursorhub/clients/ 子树,与用户的 ~/.claude
	// 完全隔离;备份目录由 DefaultClaudeIntegrationTargets 用同包
	// backupsDirPath() 填充(~/.cursorhub/clients/backups/),装配层不自拼。
	statePath := filepath.Join(appdata.RootDir(), "clients", "integration_state.json")
	targets, err := clients.DefaultClaudeIntegrationTargets(statePath)
	if err != nil {
		logger.Errorf("resolve claude integration targets failed: %v", err)
		return
	}
	relayBaseURL := ""
	relayRunning := false
	if s.relayHost != nil {
		relayBaseURL = s.relayHost.BaseURL()
		relayRunning = s.relayHost.IsRunning()
	}
	if err := clients.SyncClaudeIntegrations(cfg, targets, relayBaseURL, relayRunning); err != nil {
		logger.Errorf("sync claude integrations failed: %v", err)
	}
}
```

`internal/client/lifecycle.go` 三处插入(均为单行,幂等,与 Plan 2 的接管 apply/restore 接线互不冲突):

1. `StartProxy`:`ApplyCursorSettings` 的错误处理块结束之后、`s.setLastError(nil)` 之前插入:

```go
	s.syncClaudeIntegrations()
```

2. `StopProxy`:relay 停止块(`if s.relayHost != nil && s.relayHost.IsRunning() { ... }`)之后、`ClearCursorSettings` 之前插入:

```go
	s.syncClaudeIntegrations()
```

3. `ShutdownForQuit`:`s.relayHost.Stop(ctx)` 块之后、`s.backendHost.Stop(ctx)` 块之前插入:

```go
	s.syncClaudeIntegrations()
```

`internal/client/config.go` 的 `SaveUserConfig` 中 `s.emitUserConfigChanged(normalized)` 之后、`return nil` 之前插入(覆盖「切主 Provider / 拨动开关」的热同步):

```go
	s.syncClaudeIntegrations()
```

- [ ] **Step 6: 全量验证 + Commit**

Run: `go build ./... && go test ./...`
Expected: 全绿(装配层无独立单测,`internal/clients` 测试 + 编译共同兜底;默认配置 `Clients` 为空 map,`syncClaudeIntegrations` 对未启用用户是纯 no-op,不产生任何写盘)。

```bash
gofmt -l internal/ && git diff --check
git add internal/clients/sync.go internal/clients/sync_test.go internal/client/integrations.go internal/client/lifecycle.go internal/client/config.go
git commit -m "feat(clients): 联动开关同步引擎接入服务生命周期"
```

---

## Self-Review 记录

- **Scope 覆盖对照(任务要求逐条)**:请求 responses→chat → Task 2;非流式响应 chat→responses → Task 3;流式 SSE 真流式转译(逐帧 Flush 不缓冲)→ Task 4(状态机)+ Task 5(驱动循环,`writeResponsesSSE` 每帧 Flush);反向 chat→responses → **明确降级 503**,理由写入 Global Constraints 与 Task 5 代码注释(Codex 客户端 wire_api 固定 responses,反向无真实流量,成本≈正向全套重来);错误体规范化 → Task 5 `writeNormalizedOpenAIError`/`openAIErrorTypeForStatus`(非流式)+ Task 4 `response.failed`(流内);stream_idle watchdog → Task 1(直通路径 + 导出)+ Task 5(转换路径);三个联动开关 → Task 6(VS Code/引导)+ Task 7(桌面 App)+ Task 8(开关拨动与主 Provider 切换经 SaveUserConfig 钩子同步);ProxyService 方法 → Task 8 `syncClaudeIntegrations`。前端/托盘零改动。
- **占位符扫描**:全部代码块为完整实现,无 TBD/TODO/「类似 Task N」;Task 6 开头「若 Plan 2 已提供等价 helper 则复用」附带了完整默认实现,属 Plan 1 已有先例的替换建议而非占位。
- **类型一致性**:`convertResponsesRequestToChat`/`convertChatResponseToResponses`/`chatToResponsesTranscoder`/`NewProviderStreamIdleWatchdog` 的签名在定义任务与消费任务(Task 5)间一致;`responsesUsageFromChatUsage` 在 Task 3 定义、Task 4 复用;`withRollback`/`fileExists`/`readTestJSON` 在 Task 6 定义、Task 7/8 复用(同包);`streamCopy` 签名变更只影响 `forward` 一个调用点(已在 Task 1 同步改)。
- **依赖顺序**:Task 1 独立;Task 2/3 独立纯函数;Task 4 依赖 Task 3 的 usage/id helper;Task 5 依赖 1-4;Task 6→7→8 递进;无循环依赖,每任务收尾可编译、测试全绿。
- **批评修订轮(2 条 major,均已落进任务正文)**:①VS Code `primaryApiKey:"any"` 非 CursorHub 专属(外部配置管理工具同值,r2 §2),`managed=false` 只看现值会误删他方标记——Task 6 引入 `statePath` 接管记录(`~/.cursorhub/clients/integration_state.json`,键 `vscodeMarkerManaged`)作为删除的必要证据,与桌面 App 的 profile 存在性证据同一原则;`ApplyVSCodePrimaryAPIKey` 增至 4 参,Task 8 的 `ClaudeIntegrationTargets`/`DefaultClaudeIntegrationTargets`/装配层同步更新,新增 `TestApplyVSCodePrimaryAPIKeyKeepsForeignMarker` 并扩展 `TestSyncNeverTouchesUnmanagedDesktop`(预置 `"any"` + 全关配置断言不删)。②`ApplyClaudeDesktopGateway` 原实现每次调用无条件重写 4 文件 + 备份,经 SaveUserConfig 钩子会随每次配置保存触发,备份目录无限增长——Task 7 增加 `claudeDesktopGatewayInSync` 入口短路(双根配置 3p + profile 语义一致 + meta entry/appliedId 指向我们时零写盘零备份,`jsonObjectEquals` 落在 Task 6 jsonfile.go),新增 `TestApplyClaudeDesktopGatewayIdempotent`(连续两次 Apply 断言备份数、文件内容与 mtime 均不变);`RestoreClaudeDesktopOfficial` 不需同款短路,sync 层已用 profile 存在性守卫。
- **与 spec / 现有代码的冲突**:①r3 报告称 responses/chat 的对象形态 `tool_choice`「直通即可」与 OpenAI 官方 chat 协议不符(chat 要求嵌套 `function.name`),本计划按官方协议做嵌套转换并加测试;②Plan 1 文档「Roadmap 位置」称转换归 Plan 2,与本轮任务划分(转换归 Plan 3)不一致,以本计划划分为准;③Plan 2 已合入是 Task 6-8 的硬前置(`internal/clients` 与 `internal/codexauth` 均由 Plan 2 创建),Task 6-8 的文件在既有包内新建,`jsonfile.go` 只补 Plan 2 没有的能力并复用其 `atomicWrite`/`encodeJSONFile`/`backupsDirPath()`,禁止重复实现原子写与第二套备份目录(见 Global Constraints);④外部配置管理工具的「关闭开关即删 hasCompletedOnboarding/primaryApiKey」语义在声明式同步下会误删用户自有状态,本计划收紧为「只删自己写的标记、引导标记只写不删」,属有意偏离并已写明理由。
