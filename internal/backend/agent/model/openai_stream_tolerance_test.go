package modeladapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cursor/internal/reqdiag"
)

// streamOpenAIFrames 让适配器读一段假的 SSE,返回事件与错误。
func streamOpenAIFrames(t *testing.T, endpoint string, frames ...string) ([]ModelEvent, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, strings.Join(frames, "\n\n")+"\n\n")
	}))
	defer server.Close()
	var events []ModelEvent
	err := (&OpenAIAdapter{client: server.Client()}).Stream(context.Background(), StreamRequest{
		BaseURL: server.URL, APIKey: "k", ProviderModelID: "gpt-6.1-sol", OpenAIEndpoint: endpoint,
		Messages: []Message{{Role: "user", Content: "x"}},
	}, func(event ModelEvent) error {
		events = append(events, event)
		return nil
	})
	return events, err
}

// 兼容网关的错误帧形态不一:code 可能是数字,data 里可能没有 type(conventions §5:vLLM、LiteLLM、OpenRouter)。
// 都要报出上游原话并按结构化字段归类,不能变成 JSON 解码错误,更不能当成功收尾。
func TestOpenAIStreamErrorFrameShapes(t *testing.T) {
	const responses, chat = "/v1/responses", "/v1/chat/completions"
	for _, test := range []struct {
		name, endpoint, frame, text string
		class                       reqdiag.Class
	}{
		{"扁平数字 code", responses, `data: {"type":"error","code":429,"message":"slow down"}`,
			"openai responses stream error code=429: slow down", reqdiag.ClassUpstreamError},
		{"嵌套数字 code,按 type 归类", responses, `data: {"type":"error","error":{"code":429,"type":"rate_limit_error","message":"slow down"}}`,
			"openai responses stream error type=rate_limit_error code=429: slow down", reqdiag.ClassRateLimited},
		{"response.failed 数字 code", responses, `data: {"type":"response.failed","response":{"error":{"code":503,"message":"busy"}}}`,
			"openai responses stream error code=503: busy", reqdiag.ClassUpstreamError},
		{"data 里没有 type", responses, "event: error\ndata: " + `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"slow down"}}`,
			"openai responses stream error type=rate_limit_error code=rate_limit_exceeded: slow down", reqdiag.ClassRateLimited},
		{"error 是字符串", responses, `data: {"error":"overloaded"}`,
			"openai responses stream error provider_error: overloaded", reqdiag.ClassUpstreamError},
		{"带 type,error 是字符串", responses, `data: {"type":"error","error":"overloaded"}`,
			"openai responses stream error provider_error: overloaded", reqdiag.ClassUpstreamError},
		{"error 是数组", responses, `data: {"error":["overloaded"]}`,
			`openai responses stream error provider_error: ["overloaded"]`, reqdiag.ClassUpstreamError},
		{"Chat 数字 code", chat, `data: {"error":{"code":429,"message":"slow down"}}`,
			"openai chat stream error code=429: slow down", reqdiag.ClassStreamInterrupted},
		{"Chat error 是字符串", chat, `data: {"error":"overloaded"}`,
			"openai chat stream error: overloaded", reqdiag.ClassStreamInterrupted},
	} {
		t.Run(test.name, func(t *testing.T) {
			events, err := streamOpenAIFrames(t, test.endpoint, test.frame)
			if err == nil || err.Error() != test.text {
				t.Fatalf("error = %v, want %q", err, test.text)
			}
			if class, _ := reqdiag.ClassifyError(err, true); class != test.class {
				t.Fatalf("class = %s, want %s", class, test.class)
			}
			assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 0)
		})
	}
}

// 正常帧顶层带着类型不符的 code/message、或显式 error:null 时照常输出。
func TestOpenAIResponsesStreamIgnoresUnrelatedFields(t *testing.T) {
	events, err := streamOpenAIFrames(t, "/v1/responses",
		`data: {"type":"response.output_text.delta","delta":"hi","code":0,"message":{"role":"assistant"},"error":null}`,
		`data: {"type":"response.completed","response":{"status":"completed","error":null}}`)
	if err != nil {
		t.Fatal(err)
	}
	assertOpenAIEventKindCount(t, events, ModelEventKindTextDelta, 1)
	assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 1)
}

func TestOpenAIChatStreamSeparatesParallelToolCalls(t *testing.T) {
	const finish = `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`
	delta := func(calls string) string { return `data: {"choices":[{"delta":{"tool_calls":[` + calls + `]}}]}` }
	for _, test := range []struct {
		name   string
		frames []string
		want   []string
	}{
		{"缺 index,同一帧两次调用", []string{delta(`{"id":"a","function":{"name":"A","arguments":"{\"x\":1}"}},{"id":"b","function":{"name":"B","arguments":"{\"y\":2}"}}`)},
			[]string{`A {"x":1}`, `B {"y":2}`}},
		{"缺 index,参数分片", []string{delta(`{"id":"a","function":{"name":"A","arguments":"{\"x\""}}`), delta(`{"function":{"arguments":":1}"}}`),
			delta(`{"id":"b","function":{"name":"B","arguments":"{\"y\""}}`), delta(`{"id":"b","function":{"arguments":":2}"}}`)},
			[]string{`A {"x":1}`, `B {"y":2}`}},
		{"缺 index,两次调用的分片交错", []string{delta(`{"id":"a","function":{"name":"A","arguments":"{\"x\""}},{"id":"b","function":{"name":"B","arguments":"{\"y\""}}`),
			delta(`{"id":"a","function":{"arguments":":1}"}}`), delta(`{"id":"b","function":{"arguments":":2}"}}`)},
			[]string{`A {"x":1}`, `B {"y":2}`}},
		{"缺 index,续片换了 id 但没有函数名", []string{delta(`{"id":"a1","function":{"name":"A","arguments":"{\"x\""}}`), delta(`{"id":"a2","function":{"arguments":":1}"}}`)},
			[]string{`A {"x":1}`}},
		{"有 index 时只认 index(部分服务端每片都换 id)", []string{delta(`{"index":0,"id":"a1","function":{"name":"A","arguments":"{\"x\""}}`),
			delta(`{"index":0,"id":"a2","function":{"arguments":":1}"}}`), delta(`{"index":1,"id":"b","function":{"name":"B","arguments":"{}"}}`)},
			[]string{`A {"x":1}`, `B {}`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			events, err := streamOpenAIFrames(t, "/v1/chat/completions", append(test.frames, finish)...)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, event := range events {
				if event.Kind == ModelEventKindToolLikeCompleted {
					got = append(got, event.ToolInvocation.ToolName+" "+string(event.ToolInvocation.ArgsJSON))
				}
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("tool calls = %q, want %q", got, test.want)
			}
		})
	}
}
