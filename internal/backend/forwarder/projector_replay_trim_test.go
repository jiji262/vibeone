package forwarder

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	modeladapter "cursor/internal/backend/agent/model"
)

func TestFileStoreRequestContextTimestampProvenance(t *testing.T) {
	payload, err := protojson.Marshal(&agentv1.RequestContext{Env: &agentv1.RequestContextEnv{Shell: "zsh"}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(1999, time.January, 2, 0, 15, 0, 0, time.FixedZone("east", 14*60*60))
	for _, tc := range []struct {
		name           string
		state          string
		entryAt        time.Time
		recordAt       time.Time
		date           string
		unknownCreated bool
	}{
		{"missing undated", `{}`, time.Time{}, time.Time{}, "", true},
		{"explicit zero undated", `{"created_at":"0001-01-01T00:00:00Z"}`, time.Time{}, time.Time{}, "", true},
		{"explicit unknown with dated append", `{"created_at":"0001-01-01T00:00:00Z"}`, time.Time{}, at, "", true},
		{"genuine conversation fallback", `{"created_at":"1999-01-02T00:15:00+14:00"}`, time.Time{}, time.Time{}, "Saturday Jan 2, 1999", false},
		{"missing metadata genuine record fallback", `{}`, time.Time{}, at, "Saturday Jan 2, 1999", false},
		{"entry offset wins", `{"created_at":"1998-12-31T00:00:00Z"}`, at, time.Time{}, "Saturday Jan 2, 1999", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewConversationFileStore(root)
			if _, err := writeJSONFileAtomic(store.contextPath("legacy"), conversationContextFile{Items: []HistoryEntry{
				{Seq: 1, TurnSeq: 1, Kind: "request_context", Payload: payload, CreatedAt: tc.entryAt},
				{Seq: 2, TurnSeq: 1, Kind: "assistant_text", Payload: json.RawMessage(`{"text":"old reply"}`), CreatedAt: tc.recordAt},
			}}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(store.statePath("legacy"), []byte(tc.state), 0o600); err != nil {
				t.Fatal(err)
			}
			var prefix []modeladapter.Message
			check := func(store *ConversationFileStore, appended bool) {
				t.Helper()
				conversation, err := store.LoadConversation("legacy")
				if err != nil {
					t.Fatal(err)
				}
				if conversation.CreatedAt.IsZero() != tc.unknownCreated {
					t.Fatalf("creation provenance changed: %v", conversation.CreatedAt)
				}
				replay, err := NewHistoryProjector().ProjectPromptReplay(conversation)
				if err != nil {
					t.Fatal(err)
				}
				if len(replay) == 0 {
					t.Fatal("missing context replay")
				}
				if tc.date == "" {
					if strings.Contains(replay[0].Content, "Today's date:") {
						t.Fatalf("invented historical date: %s", replay[0].Content)
					}
				} else if !strings.Contains(replay[0].Content, "Today's date: "+tc.date) {
					t.Fatalf("lost stored date/offset: %s", replay[0].Content)
				}
				if prefix == nil {
					prefix = replay
				} else if len(replay) < len(prefix) || !reflect.DeepEqual(prefix, replay[:len(prefix)]) {
					t.Fatalf("load/append rewrote historical prefix: %#v", replay)
				}
				if appended && conversation.UpdatedAt.IsZero() {
					t.Fatal("append must retain a genuine update timestamp")
				}
			}
			check(store, false)
			check(store, false) // Cached context must not change provenance.
			check(NewConversationFileStore(root), false)
			if _, err := store.UpdateConversationMeta("legacy", nil); err != nil {
				t.Fatal(err)
			}
			check(NewConversationFileStore(root), false) // Zero survives state JSON roundtrip.
			for i := 0; i < 2; i++ {
				conversation, assigned, err := store.AppendEntries("legacy", []HistoryEntry{{Kind: "assistant_text", Payload: json.RawMessage(`{"text":"new reply"}`)}})
				if err != nil {
					t.Fatal(err)
				}
				if len(assigned) != 1 || assigned[0].CreatedAt.IsZero() || conversation.UpdatedAt.IsZero() {
					t.Fatal("new events must still receive ingestion timestamps")
				}
				check(store, true)
				if _, err := store.SaveConversationWithEntries("legacy", conversation, nil); err != nil {
					t.Fatal(err)
				}
				store = NewConversationFileStore(root)
				check(store, true)
			}
		})
	}
	store := NewConversationFileStore(t.TempDir())
	created, err := store.CreateConversation("new", agentv1.AgentMode_AGENT_MODE_AGENT, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := NewConversationFileStore(store.HistoryDir()).LoadConversation("new")
	if err != nil {
		t.Fatal(err)
	}
	if created.CreatedAt.IsZero() || loaded.UpdatedAt.IsZero() || !loaded.CreatedAt.Equal(created.CreatedAt) {
		t.Fatal("new conversations must retain genuine creation/update times")
	}
}

func TestFileStoreSaveRetainsCreationProvenanceInFreshStore(t *testing.T) {
	payload, err := protojson.Marshal(&agentv1.RequestContext{Env: &agentv1.RequestContextEnv{Shell: "zsh"}})
	if err != nil {
		t.Fatal(err)
	}
	known := time.Date(1999, time.January, 2, 0, 15, 0, 0, time.FixedZone("east", 14*60*60))
	for _, at := range []time.Time{{}, known} {
		t.Run(at.String(), func(t *testing.T) {
			store := NewConversationFileStore(t.TempDir())
			source := &ConversationFile{CreatedAt: at}
			saved, err := store.SaveConversationWithEntries("copied", source, nil)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := NewConversationFileStore(store.HistoryDir()).LoadConversation("copied")
			if err != nil {
				t.Fatal(err)
			}
			if !saved.CreatedAt.Equal(at) || !loaded.CreatedAt.Equal(at) {
				t.Fatalf("fresh destination invented creation time: saved=%v loaded=%v source=%v", saved.CreatedAt, loaded.CreatedAt, at)
			}
			// Restore an undated historical context verbatim, rather than
			// stamping it through the new-event ingestion path.
			if _, err := writeJSONFileAtomic(store.contextPath("copied"), conversationContextFile{Items: []HistoryEntry{{
				Kind: "request_context", Payload: payload,
			}}}); err != nil {
				t.Fatal(err)
			}
			loaded, err = NewConversationFileStore(store.HistoryDir()).LoadConversation("copied")
			if err != nil {
				t.Fatal(err)
			}
			replay, err := NewHistoryProjector().ProjectPromptReplay(loaded)
			if err != nil || len(replay) != 1 {
				t.Fatalf("replay = %#v, error = %v", replay, err)
			}
			if at.IsZero() {
				if strings.Contains(replay[0].Content, "Today's date:") {
					t.Fatalf("unknown source gained persistence date: %s", replay[0].Content)
				}
			} else if !strings.Contains(replay[0].Content, "Today's date: Saturday Jan 2, 1999") {
				t.Fatalf("known source lost stored offset: %s", replay[0].Content)
			}
		})
	}
	store := NewConversationFileStore(t.TempDir())
	created, err := store.SaveConversationWithEntries("new", nil, nil)
	if err != nil || created.CreatedAt.IsZero() {
		t.Fatalf("a new conversation without source must receive creation time: %#v, %v", created, err)
	}
}

func TestProjectPromptReplayRequestContextDateSurvivesJSONRestart(t *testing.T) {
	ctx := &agentv1.RequestContext{Env: &agentv1.RequestContextEnv{Shell: "zsh"}}
	payload, err := protojson.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(1999, time.January, 2, 0, 15, 0, 0, time.FixedZone("east", 14*60*60))
	for _, tc := range []struct {
		name                    string
		entryAt, conversationAt time.Time
		date                    string
	}{
		{"entry offset wins", at, at.Add(-48 * time.Hour), "Saturday Jan 2, 1999"},
		{"legacy conversation fallback", time.Time{}, at, "Saturday Jan 2, 1999"},
		{"legacy UTC remains UTC", at.UTC(), time.Time{}, "Friday Jan 1, 1999"},
		{"unknown omits date", time.Time{}, time.Time{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conversation := &ConversationFile{CreatedAt: tc.conversationAt, Entries: []HistoryEntry{{Kind: "request_context", Payload: payload, CreatedAt: tc.entryAt}}}
			before, err := NewHistoryProjector().ProjectPromptReplay(conversation)
			if err != nil {
				t.Fatal(err)
			}
			if len(before) != 1 {
				t.Fatalf("replay = %#v", before)
			}
			if tc.date == "" {
				if strings.Contains(before[0].Content, "Today's date:") {
					t.Fatalf("unknown history used a clock date: %s", before[0].Content)
				}
			} else if !strings.Contains(before[0].Content, "Today's date: "+tc.date) {
				t.Fatalf("wrong historical day: %s", before[0].Content)
			}
			data, err := json.Marshal(conversation)
			if err != nil {
				t.Fatal(err)
			}
			var restarted ConversationFile
			if err := json.Unmarshal(data, &restarted); err != nil {
				t.Fatal(err)
			}
			after, err := NewHistoryProjector().ProjectPromptReplay(&restarted)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("JSON restart changed prefix: before=%#v after=%#v", before, after)
			}
		})
	}
}

func TestBuildRunEntriesAppendsDateWithoutChangingHistoricalPrefix(t *testing.T) {
	ctx := &agentv1.RequestContext{Env: &agentv1.RequestContextEnv{Shell: "zsh"}}
	first, err := buildRunEntries(InboundIntent{RequestContext: ctx, UserMessage: &agentv1.UserMessage{Text: "first"}}, agentv1.AgentMode_AGENT_MODE_AGENT, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || first[0].Kind != "request_context" || first[0].CreatedAt.IsZero() || first[0].CreatedAt.Location() != time.Local {
		t.Fatalf("first context lacks local ingestion time: %#v", first)
	}
	// Simulate the frozen first turn on an earlier day without a mutable test clock.
	first[0].CreatedAt = time.Date(1999, time.January, 2, 0, 15, 0, 0, time.FixedZone("east", 14*60*60))
	conversation := &ConversationFile{Entries: first}
	prefix, err := NewHistoryProjector().ProjectPromptReplay(conversation)
	if err != nil {
		t.Fatal(err)
	}
	for _, realtime := range []bool{false, true} {
		t.Run(strconv.FormatBool(realtime), func(t *testing.T) {
			incoming := proto.Clone(ctx).(*agentv1.RequestContext)
			if realtime {
				incoming.Rules = []*agentv1.CursorRule{{Content: "follow this rule"}}
				incoming.FileContents = map[string]string{"/workspace/file": "current file"}
			}
			original := proto.Clone(incoming)
			before := time.Now()
			next, err := buildRunEntries(InboundIntent{RequestContext: incoming, UserMessage: &agentv1.UserMessage{Text: "next"}}, agentv1.AgentMode_AGENT_MODE_AGENT, 2)
			after := time.Now()
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(incoming, original) {
				t.Fatal("ingestion mutated the incoming full proto")
			}
			var date promptContextEntryPayload
			if len(next) == 0 || next[0].Kind != "prompt_context" {
				t.Fatalf("date must occupy the context position: %#v", next)
			}
			if err := json.Unmarshal(next[0].Payload, &date); err != nil {
				t.Fatal(err)
			}
			at := next[0].CreatedAt
			if at.Before(before) || at.After(after) || at.Location() != time.Local || date.Source != "request_date" || date.Content != "<user_info>\nToday's date: "+at.Format("Monday Jan 2, 2006")+"\n</user_info>" {
				t.Fatalf("fresh local date not persisted: entry=%#v payload=%#v", next[0], date)
			}
			userIndex := 1
			if realtime {
				userIndex = 2
				if next[1].Kind != "request_context" || !next[1].CreatedAt.Equal(at) {
					t.Fatal("realtime context must follow date using the same captured time")
				}
				stored := &agentv1.RequestContext{}
				if err := protojson.Unmarshal(next[1].Payload, stored); err != nil {
					t.Fatal(err)
				}
				if stored.Env != nil || len(stored.Rules) != 1 || stored.FileContents["/workspace/file"] != "current file" {
					t.Fatalf("realtime payload compatibility changed: %#v", stored)
				}
			}
			if next[userIndex].Kind != "user_message" {
				t.Fatal("user message no longer follows context")
			}
			combined := &ConversationFile{Entries: append(append([]HistoryEntry(nil), first...), next...)}
			data, err := json.Marshal(combined)
			if err != nil {
				t.Fatal(err)
			}
			var restarted ConversationFile
			if err := json.Unmarshal(data, &restarted); err != nil {
				t.Fatal(err)
			}
			replay, err := NewHistoryProjector().ProjectPromptReplay(&restarted)
			if err != nil {
				t.Fatal(err)
			}
			if len(replay) <= len(prefix) || !reflect.DeepEqual(replay[:len(prefix)], prefix) || replay[len(prefix)].Content != date.Content {
				t.Fatalf("later ingestion rewrote prefix or lost fresh date: %#v", replay)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		intent InboundIntent
		dated  bool
	}{
		// Build (execute plan) and resume open a turn without a user message.
		{"turn without user message", InboundIntent{RequestContext: ctx}, true},
		{"prewarm", InboundIntent{RequestContext: ctx, Prewarm: true}, false},
		{"context without environment", InboundIntent{RequestContext: &agentv1.RequestContext{}, UserMessage: &agentv1.UserMessage{Text: "next"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := buildRunEntries(tc.intent, agentv1.AgentMode_AGENT_MODE_AGENT, 2)
			if err != nil {
				t.Fatal(err)
			}
			dated := false
			for _, entry := range entries {
				dated = dated || entry.Kind == "prompt_context" && strings.Contains(string(entry.Payload), promptContextSourceRequestDate)
			}
			if dated != tc.dated {
				t.Fatalf("date appended = %t, want %t", dated, tc.dated)
			}
		})
	}
}

func replayToolCall(id string, name string) modeladapter.ToolCallDescriptor {
	return modeladapter.ToolCallDescriptor{
		ID:   id,
		Type: "function",
		Function: modeladapter.ToolCallFunctionShape{
			Name:      name,
			Arguments: "{}",
		},
	}
}

// 模型在同一条响应里先输出 function_call 再输出说明文本时，
// 历史回放顺序为 assistant[tool_call] -> assistant[text] -> tool[result]。
// trimReplayDanglingAssistantToolCalls 需要越过中间的文本消息收集工具结果。
func TestTrimReplayDanglingAssistantToolCallsKeepsInterleavedTextResponses(t *testing.T) {
	messages := []modeladapter.Message{
		{Role: "user", Content: "query"},
		{Role: "assistant", ToolCalls: []modeladapter.ToolCallDescriptor{replayToolCall("call_1", "Grep")}},
		{Role: "assistant", Content: "我先快速定位上下文"},
		{Role: "tool", Name: "Grep", ToolCallID: "call_1", Content: "grep result"},
		{Role: "user", Content: "next"},
	}

	trimmed := trimReplayDanglingAssistantToolCalls(messages)
	if len(trimmed) != 5 {
		t.Fatalf("expected 5 messages, got %d: %+v", len(trimmed), trimmed)
	}
	if len(trimmed[1].ToolCalls) != 1 || trimmed[1].ToolCalls[0].ID != "call_1" {
		t.Fatalf("expected assistant tool call call_1 to survive, got %+v", trimmed[1].ToolCalls)
	}
	if trimmed[3].Role != "tool" || trimmed[3].ToolCallID != "call_1" {
		t.Fatalf("expected tool result call_1 to survive, got %+v", trimmed[3])
	}
}

// 没有任何结果回放的调用仍应被剥离；被剥离调用对应的 tool 结果（若存在）也不得保留。
func TestTrimReplayDanglingAssistantToolCallsDropsUnrespondedCallsAndOrphanResults(t *testing.T) {
	messages := []modeladapter.Message{
		{Role: "user", Content: "query"},
		{Role: "assistant", ToolCalls: []modeladapter.ToolCallDescriptor{
			replayToolCall("call_1", "Grep"),
			replayToolCall("call_2", "Read"),
		}},
		{Role: "tool", Name: "Grep", ToolCallID: "call_1", Content: "grep result"},
		{Role: "tool", Name: "Read", ToolCallID: "call_3", Content: "orphan result"},
		{Role: "user", Content: "next"},
	}

	trimmed := trimReplayDanglingAssistantToolCalls(messages)
	if len(trimmed) != 4 {
		t.Fatalf("expected 4 messages, got %d: %+v", len(trimmed), trimmed)
	}
	if len(trimmed[1].ToolCalls) != 1 || trimmed[1].ToolCalls[0].ID != "call_1" {
		t.Fatalf("expected only call_1 to survive, got %+v", trimmed[1].ToolCalls)
	}
	if trimmed[2].ToolCallID != "call_1" {
		t.Fatalf("expected only call_1 result to survive, got %+v", trimmed[2])
	}
}

// 调用全部悬空时,可见的推理文本保留为无调用的 assistant 消息;Responses 加密推理离开它产生的调用
// 会被上游拒绝(整个会话之后都发不出去),跟着调用一起丢掉。
func TestTrimReplayDanglingAssistantToolCallsKeepsOnlyStandaloneReasoning(t *testing.T) {
	for name, test := range map[string]struct {
		shell modeladapter.Message
		want  int
	}{
		"可见推理": {modeladapter.Message{ReasoningContent: "think"}, 3},
		"Anthropic 签名推理": {modeladapter.Message{ReasoningContent: "think", ReasoningSignature: "sig",
			ReasoningSignatureSource: modeladapter.ReasoningSignatureSourceAnthropic}, 3},
		"Responses 加密推理": {modeladapter.Message{ReasoningSignature: "sig",
			ReasoningSignatureSource: modeladapter.ReasoningSignatureSourceOpenAIResponses}, 2},
		"Responses 加密推理带摘要": {modeladapter.Message{ReasoningContent: "summary", ReasoningSignature: "sig",
			ReasoningSignatureSource: modeladapter.ReasoningSignatureSourceOpenAIResponses}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			test.shell.Role = "assistant"
			test.shell.ToolCalls = []modeladapter.ToolCallDescriptor{replayToolCall("call_1", "Grep")}
			trimmed := trimReplayDanglingAssistantToolCalls([]modeladapter.Message{
				{Role: "user", Content: "query"}, test.shell, {Role: "user", Content: "next"},
			})
			if len(trimmed) != test.want {
				t.Fatalf("messages = %d, want %d: %+v", len(trimmed), test.want, trimmed)
			}
			for _, message := range trimmed {
				if len(message.ToolCalls) != 0 {
					t.Fatalf("expected tool calls to be trimmed, got %+v", message.ToolCalls)
				}
			}
		})
	}
}
