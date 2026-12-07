package forwarder

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
	legacyruntime "cursor/internal/runtime"
)

// 从落盘的历史条目一路走到最终请求体:只测路由层或投影层中的一层,会漏掉两层之间的规则错配。

// wireCall 是一次工具调用;signature 非空表示它带着自己的推理签名,source 缺省为 Responses 加密推理。
type wireCall struct {
	id, tool, reasoning            string
	signature, source, reasoningID string
}

type wireResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (resolver wireResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return resolver.channel, nil
}

func (resolver wireResolver) ProviderStreamIdleTimeout(context.Context) time.Duration {
	return time.Minute
}

var (
	wireResponses = legacyruntime.ResolvedChannel{Provider: "openai", Model: "gpt-5.5", OpenAIEndpoint: "/v1/responses"}
	wireChat      = legacyruntime.ResolvedChannel{Provider: "openai", Model: "gpt-5.5", OpenAIEndpoint: "/v1/chat/completions"}
	wireAnthropic = legacyruntime.ResolvedChannel{Provider: "anthropic", Model: "claude-sonnet-5"}
)

func wireToolCall(tool string) *agentv1.ToolCall {
	if tool == "GenerateImage" {
		return &agentv1.ToolCall{Tool: &agentv1.ToolCall_GenerateImageToolCall{GenerateImageToolCall: &agentv1.GenerateImageToolCall{Args: &agentv1.GenerateImageArgs{}}}}
	}
	return &agentv1.ToolCall{Tool: &agentv1.ToolCall_ShellToolCall{ShellToolCall: &agentv1.ShellToolCall{Args: &agentv1.ShellArgs{Command: "ls"}}}}
}

func (call wireCall) entry(t *testing.T) HistoryEntry {
	t.Helper()
	payload, err := protojson.Marshal(wireToolCall(call.tool))
	if err != nil {
		t.Fatal(err)
	}
	source := call.source
	if call.signature != "" && source == "" {
		source = modeladapter.ReasoningSignatureSourceOpenAIResponses
	}
	return newToolCallEntryWithProviderMetadata(1, "r", call.id, call.tool, call.reasoning, call.signature, source,
		call.reasoningID, "completed", json.RawMessage(`[]`), "fc_"+call.id, call.id, "completed", payload)
}

func (call wireCall) result(t *testing.T) HistoryEntry {
	t.Helper()
	payload, err := protojson.Marshal(wireToolCall(call.tool))
	if err != nil {
		t.Fatal(err)
	}
	return newToolResultEntry(1, "r", call.id, call.tool, "{}", "ok "+call.id, "", payload)
}

func wireUser(t *testing.T) HistoryEntry {
	t.Helper()
	payload, err := protojson.Marshal(&agentv1.UserMessage{Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	return HistoryEntry{TurnSeq: 1, Kind: "user_message", Role: "user", Payload: payload}
}

// wireSummary 投影并真正发出请求,返回按顺序压缩成短串的消息/条目。
func wireSummary(t *testing.T, channel legacyruntime.ResolvedChannel, entries []HistoryEntry) []string {
	t.Helper()
	messages, err := NewHistoryProjector().ProjectPromptReplay(&ConversationFile{Entries: append([]HistoryEntry{wireUser(t)}, entries...)})
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ = io.ReadAll(request.Body)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer upstream.Close()
	channel.ID, channel.APIKey, channel.BaseURL = "c", "k", upstream.URL
	err = modeladapter.NewRouter(wireResolver{channel: &channel}).Stream(t.Context(),
		modeladapter.StreamRequest{ModelID: "m", Messages: messages, RequestKnobs: map[string]any{}},
		func(modeladapter.ModelEvent) error { return nil })
	if body == nil {
		t.Fatalf("请求没有发出: %v", err)
	}
	return summarizeWireBody(t, body)
}

func summarizeWireBody(t *testing.T, body []byte) []string {
	t.Helper()
	var decoded struct {
		Input    []map[string]any `json:"input"`
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	summary := []string{}
	for _, item := range append(decoded.Input, decoded.Messages...) {
		switch {
		case item["type"] == "reasoning":
			summary = append(summary, fmt.Sprintf("reasoning:%v", item["encrypted_content"]))
		case item["type"] == "function_call":
			summary = append(summary, fmt.Sprintf("call:%v", item["call_id"]))
		case item["type"] == "function_call_output":
			summary = append(summary, fmt.Sprintf("output:%v", item["call_id"]))
		default:
			summary = append(summary, summarizeWireMessage(item))
		}
	}
	return summary
}

func summarizeWireMessage(item map[string]any) string {
	parts := []string{fmt.Sprint(item["role"])}
	if reasoning, ok := item["reasoning_content"]; ok {
		parts = append(parts, fmt.Sprintf("think(%v)", reasoning))
	}
	if calls, ok := item["tool_calls"].([]any); ok {
		for _, call := range calls {
			parts = append(parts, fmt.Sprintf("call:%v", call.(map[string]any)["id"]))
		}
	}
	if id, ok := item["tool_call_id"]; ok {
		parts = append(parts, fmt.Sprintf("output:%v", id))
	}
	if blocks, ok := item["content"].([]any); ok {
		for _, raw := range blocks {
			switch block := raw.(map[string]any); block["type"] {
			case "tool_use":
				parts = append(parts, fmt.Sprintf("call:%v", block["id"]))
			case "tool_result":
				parts = append(parts, fmt.Sprintf("output:%v", block["tool_use_id"]))
			default:
				parts = append(parts, fmt.Sprint(block["type"]))
			}
		}
	}
	return strings.Join(parts, " ")
}

// 一次响应里 reasoning → 调用 → reasoning → 调用:Responses 必须原样带回两份加密推理,各跟各的调用;
// Chat 与 Anthropic 放不下加密推理,但同一轮仍要合成一条 assistant。
func TestReplayKeepsDistinctEncryptedReasoningPerCall(t *testing.T) {
	first := wireCall{id: "tc_aaa_1", tool: "Shell", signature: "cipher-A", reasoningID: "rs_A"}
	second := wireCall{id: "tc_aaa_2", tool: "Shell", signature: "cipher-B", reasoningID: "rs_B"}
	for name, entries := range map[string][]HistoryEntry{
		"先落两次调用再落结果": {first.entry(t), second.entry(t), first.result(t), second.result(t)},
		"调用与结果交错落盘":  {first.entry(t), first.result(t), second.entry(t), second.result(t)},
	} {
		t.Run(name, func(t *testing.T) {
			assertWire(t, wireResponses, entries, "user input_text", "reasoning:cipher-A", "call:tc_aaa_1",
				"reasoning:cipher-B", "call:tc_aaa_2", "output:tc_aaa_1", "output:tc_aaa_2")
			assertWire(t, wireChat, entries, "user", "assistant call:tc_aaa_1 call:tc_aaa_2", "tool output:tc_aaa_1", "tool output:tc_aaa_2")
			assertWire(t, wireAnthropic, entries, "user text", "assistant call:tc_aaa_1 call:tc_aaa_2", "user output:tc_aaa_1 output:tc_aaa_2")
		})
	}
}

// 只有 Responses 加密推理要各跟各的调用;其他来源的推理文本按整次响应累加记录,拆开反而与签名对不上。
func TestReplayMergesSameTurnCallsOfOtherSources(t *testing.T) {
	first := wireCall{id: "tc_aaa_1", tool: "Shell", reasoning: "a", signature: "sig-A", source: modeladapter.ReasoningSignatureSourceAnthropic}
	second := wireCall{id: "tc_aaa_2", tool: "Shell", reasoning: "a b", signature: "sig-B", source: modeladapter.ReasoningSignatureSourceAnthropic}
	assertWire(t, wireAnthropic, []HistoryEntry{first.entry(t), second.entry(t), first.result(t), second.result(t)},
		"user text", "assistant call:tc_aaa_1 call:tc_aaa_2", "user output:tc_aaa_1 output:tc_aaa_2")
}

// 调用被剔除(没有结果,或是不回放的生图)时,它那份加密推理也要一起走:Responses 不接受后面没有调用
// 或正文的 reasoning 项,而历史已经落盘,漏掉一份就会让这个会话之后的每次请求都失败。
func TestReplayDropsReasoningOfRemovedCall(t *testing.T) {
	first := wireCall{id: "tc_aaa_1", tool: "Shell", signature: "cipher-A", reasoningID: "rs_A"}
	second := wireCall{id: "tc_aaa_2", tool: "Shell", signature: "cipher-B", reasoning: "visible summary", reasoningID: "rs_B"}
	third := wireCall{id: "tc_aaa_3", tool: "Shell", signature: "cipher-C", reasoningID: "rs_C"}
	image := wireCall{id: "tc_aaa_4", tool: "GenerateImage", signature: "cipher-D", reasoningID: "rs_D"}
	image2 := wireCall{id: "tc_aaa_5", tool: "GenerateImage", signature: "cipher-E", reasoningID: "rs_E"}
	firstOnly := []string{"reasoning:cipher-A", "call:tc_aaa_1", "output:tc_aaa_1"}
	thirdOnly := []string{"reasoning:cipher-C", "call:tc_aaa_3", "output:tc_aaa_3"}
	for name, test := range map[string]struct {
		entries []HistoryEntry
		want    []string
	}{
		"前两次没有结果":     {[]HistoryEntry{first.entry(t), second.entry(t), third.entry(t), third.result(t)}, thirdOnly},
		"后一次没有结果":     {[]HistoryEntry{first.entry(t), second.entry(t), first.result(t)}, firstOnly},
		"都没有结果就续聊":    {[]HistoryEntry{first.entry(t), second.entry(t), wireUser(t)}, []string{"user input_text"}},
		"唯一一次没有结果就续聊": {[]HistoryEntry{first.entry(t), wireUser(t)}, []string{"user input_text"}},
		"同轮生图先返回":     {[]HistoryEntry{first.entry(t), image.entry(t), image.result(t), first.result(t)}, firstOnly},
		"两次生图后接一次命令": {[]HistoryEntry{image.entry(t), image2.entry(t), third.entry(t),
			image.result(t), image2.result(t), third.result(t)}, thirdOnly},
		"生图夹在两次命令之间": {[]HistoryEntry{first.entry(t), first.result(t), image.entry(t), image.result(t), third.entry(t), third.result(t)},
			[]string{"reasoning:cipher-A", "call:tc_aaa_1", "reasoning:cipher-C", "call:tc_aaa_3", "output:tc_aaa_1", "output:tc_aaa_3"}},
	} {
		t.Run(name, func(t *testing.T) {
			assertWire(t, wireResponses, test.entries, append([]string{"user input_text"}, test.want...)...)
		})
	}
}

// 去留只看调用自己有没有被剔除:若要看后面接了什么,下一次请求追加新条目后,已经发出去的前缀就会变。
func TestReplayOfRemovedCallKeepsSentPrefix(t *testing.T) {
	shell := wireCall{id: "tc_aaa_1", tool: "Shell", signature: "cipher-A", reasoningID: "rs_A"}
	image := wireCall{id: "tc_bbb_1", tool: "GenerateImage", signature: "cipher-B", reasoningID: "rs_B"}
	next := wireCall{id: "tc_ccc_1", tool: "Shell", signature: "cipher-C", reasoningID: "rs_C"}
	entries := []HistoryEntry{shell.entry(t), shell.result(t), image.entry(t), image.result(t)}
	sent := wireSummary(t, wireResponses, entries)
	extended := wireSummary(t, wireResponses, append(entries, next.entry(t), next.result(t)))
	if len(extended) < len(sent) || !slices.Equal(extended[:len(sent)], sent) {
		t.Fatalf("已发出的前缀变了:\n  %s\n  %s", strings.Join(sent, " | "), strings.Join(extended, " | "))
	}
}

// 交给客户端的检查点只留编辑类调用,本机没有历史时会再导入回来:被剔除调用的加密推理同样不能单独留下。
func TestCheckpointReplayLeavesNoStrandedEncryptedReasoning(t *testing.T) {
	first := wireCall{id: "tc_aaa_1", tool: "Shell", signature: "cipher-A", reasoningID: "rs_A"}
	second := wireCall{id: "tc_aaa_2", tool: "Shell", signature: "cipher-B", reasoningID: "rs_B"}
	text := newAssistantTextEntryWithProviderMetadata(1, "r", "done", "", "cipher-C",
		modeladapter.ReasoningSignatureSourceOpenAIResponses, "rs_C", "completed", json.RawMessage(`[]`))
	projection, err := NewHistoryProjector().ProjectCheckpointProjection(&ConversationFile{ConversationID: "c", Mode: "agent",
		Entries: []HistoryEntry{wireUser(t), first.entry(t), second.entry(t), first.result(t), second.result(t), text}})
	if err != nil {
		t.Fatal(err)
	}
	messages, err := importedConversationStateModelMessages(projection.State)
	if err != nil {
		t.Fatal(err)
	}
	signatures := []string{}
	for _, message := range messages {
		if message.ReasoningSignature != "" {
			signatures = append(signatures, message.ReasoningSignature)
		}
	}
	if !slices.Equal(signatures, []string{"cipher-C"}) {
		t.Fatalf("导入后的加密推理 = %v, want 只剩跟着正文的那份", signatures)
	}
}

// 并行工具里夹着生图:回放会剔除 GenerateImage,只留下它的推理外壳夹在两条结果之间。
// Chat 没有合法位置放它,但历史已经落盘,这里报错会让该会话之后的每次请求都失败。
func TestReplayedImageCallBetweenResultsStaysSendable(t *testing.T) {
	first := wireCall{id: "tc_aaa_1", tool: "Shell", reasoning: "think"}
	second := wireCall{id: "tc_aaa_2", tool: "Shell", reasoning: "think"}
	image := wireCall{id: "tc_aaa_3", tool: "GenerateImage", reasoning: "think"}
	entries := []HistoryEntry{first.entry(t), second.entry(t), first.result(t), image.entry(t), image.result(t), second.result(t)}
	assertWire(t, wireChat, entries, "user", "assistant think(think) call:tc_aaa_1 call:tc_aaa_2", "tool output:tc_aaa_1", "tool output:tc_aaa_2")
}

func assertWire(t *testing.T, channel legacyruntime.ResolvedChannel, entries []HistoryEntry, want ...string) {
	t.Helper()
	if got := wireSummary(t, channel, entries); !slices.Equal(got, want) {
		t.Errorf("%s%s wire =\n  %s\nwant\n  %s", channel.Provider, channel.OpenAIEndpoint, strings.Join(got, " | "), strings.Join(want, " | "))
	}
}
