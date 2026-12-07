package modeladapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"cursor/internal/reqdiag"
)

// Error() 文本被 status= 抽取、local codex annotate 与 Cursor 端展示共同依赖,必须逐字节不变。
func TestHTTPStatusErrorTextIsByteIdentical(t *testing.T) {
	cases := []struct {
		name string
		body io.Reader
		want string
	}{
		{"有 body", strings.NewReader(" {\"error\":\"bad\"} \n"), `openai adapter status=429 body={"error":"bad"}`},
		{"空 body", strings.NewReader("  \n"), "openai adapter status=429"},
		{"读 body 失败", iotest.ErrReader(errors.New("boom")), "openai adapter status=429 body_read_error=boom"},
	}
	for _, tc := range cases {
		err := buildHTTPStatusError(" openai adapter ", &http.Response{StatusCode: 429, Body: io.NopCloser(tc.body)})
		if err.Error() != tc.want {
			t.Fatalf("%s: 文本漂移 %q, want %q", tc.name, err.Error(), tc.want)
		}
		class, status := reqdiag.ClassifyError(fmt.Errorf("注释: %w", err), false)
		if class != reqdiag.ClassRateLimited || status != http.StatusTooManyRequests {
			t.Fatalf("%s: 应按类型归类为 rate_limited/429: %s/%d", tc.name, class, status)
		}
	}
	if err := buildHTTPStatusError("anthropic adapter", nil); err.Error() != "anthropic adapter response is nil" {
		t.Fatalf("nil 响应文本漂移: %q", err.Error())
	}
}

func TestIdleTimeoutErrorTextUnchanged(t *testing.T) {
	texts := map[time.Duration]string{
		30 * time.Second:        "provider stream idle timeout after 30s without effective content",
		1500 * time.Millisecond: "provider stream idle timeout after 1.5s without effective content",
	}
	for timeout, want := range texts {
		if got := providerStreamIdleTimeoutError(timeout).Error(); got != want {
			t.Fatalf("空闲超时文本漂移: %q, want %q", got, want)
		}
	}
	ctx, watchdog := NewProviderStreamIdleWatchdog(context.Background(), 20*time.Millisecond)
	defer watchdog.Stop()
	<-ctx.Done()
	if context.Cause(ctx) != watchdog.Err() {
		t.Fatal("看门狗 cancel 的 cause 必须与 Err() 是同一个错误")
	}
	if class, _ := reqdiag.ClassifyError(fmt.Errorf("read: %w", watchdog.Err()), true); class != reqdiag.ClassIdleTimeout {
		t.Fatalf("空闲超时应按类型归类: %s", class)
	}
}

func TestLLMSummaryPayloadOnlyAppendsFailureKeys(t *testing.T) {
	oldKeys := []string{
		"cache_read_tokens", "cache_write_tokens", "duration_ms", "error", "finish_reason", "finished_at",
		"first_event_at", "input_tokens", "model", "output_tokens", "prompt_tokens_total", "provider",
		"request_tokens_total", "started_at", "ttft_ms",
	}
	started := time.Unix(1_700_000_000, 0)
	statusErr := buildHTTPStatusError("openai adapter", &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("busy"))})
	failed := buildLLMSummaryPayload(StreamRequest{}, "openai", "gpt", started, time.Time{}, started.Add(time.Second), "", 1, 2, 0, 0, statusErr)
	keys := make([]string, 0, len(failed))
	for key := range failed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := append(append([]string(nil), oldKeys...), "failure_class", "http_status")
	sort.Strings(want)
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("摘要键只能追加 failure_class/http_status: %v", keys)
	}
	if failed["error"] != "openai adapter status=503 body=busy" || failed["duration_ms"] != int64(1000) {
		t.Fatalf("既有键取值漂移: %#v", failed)
	}
	if failed["failure_class"] != string(reqdiag.ClassOverloaded) || failed["http_status"] != http.StatusServiceUnavailable {
		t.Fatalf("失败分类错误: %v %v", failed["failure_class"], failed["http_status"])
	}
	ok := buildLLMSummaryPayload(StreamRequest{}, "openai", "gpt", started, started, started, "stop", 0, 0, 0, 0, nil)
	if ok["failure_class"] != string(reqdiag.ClassOK) || ok["http_status"] != http.StatusOK {
		t.Fatalf("成功调用应记 ok/200: %v %v", ok["failure_class"], ok["http_status"])
	}
}

func TestOpenAIResponsesStreamErrorClassification(t *testing.T) {
	cases := []struct {
		name  string
		frame string
		class reqdiag.Class
		text  string
	}{
		{
			name:  "nested overload",
			frame: `{"type":"error","request_id":"upstream-1","error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded."}}`,
			class: reqdiag.ClassOverloaded,
			text:  "openai responses stream error type=service_unavailable_error code=server_is_overloaded request_id=upstream-1: Our servers are currently overloaded.",
		},
		{
			name:  "failed response overload",
			frame: `{"type":"response.failed","response":{"error":{"type":"server_error","code":"server_is_overloaded","message":"busy"}}}`,
			class: reqdiag.ClassOverloaded,
			text:  "openai responses stream error type=server_error code=server_is_overloaded: busy",
		},
		{
			name:  "quota",
			frame: `{"type":"error","error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`,
			class: reqdiag.ClassRateLimited,
			text:  "openai responses stream error type=usage_limit_reached: The usage limit has been reached",
		},
		{
			name:  "flat error",
			frame: `{"type":"error","code":"server_is_overloaded","message":"busy"}`,
			class: reqdiag.ClassOverloaded,
			text:  "openai responses stream error code=server_is_overloaded: busy",
		},
		{
			name:  "metadata without message",
			frame: `{"type":"error","error":{"type":"service_unavailable_error"}}`,
			class: reqdiag.ClassOverloaded,
			text:  "openai responses stream failed",
		},
		{
			name:  "unknown code does not classify message",
			frame: `{"type":"error","error":{"type":"server_error","code":"new_code","message":"server_is_overloaded"}}`,
			class: reqdiag.ClassUpstreamError,
			text:  "openai responses stream error type=server_error code=new_code: server_is_overloaded",
		},
		{
			name:  "error without details",
			frame: `{"type":"response.failed"}`,
			class: reqdiag.ClassUpstreamError,
			text:  "openai responses stream failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				writer.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(writer, "data: %s\n\n", tc.frame)
			}))
			defer server.Close()

			observer := &failureSummaryObserver{}
			adapter := &OpenAIAdapter{client: server.Client()}
			events := []ModelEvent{}
			err := adapter.Stream(context.Background(), StreamRequest{
				RequestID:       "request-stream-error",
				ModelCallID:     "call-stream-error",
				BaseURL:         server.URL,
				APIKey:          "test-key",
				ProviderModelID: "gpt-6.1-sol",
				OpenAIEndpoint:  "/v1/responses",
				Messages:        []Message{{Role: "user", Content: "hello"}},
				Observer:        observer,
			}, func(event ModelEvent) error {
				events = append(events, event)
				return nil
			})
			if err == nil || err.Error() != tc.text {
				t.Fatalf("error = %v, want %q", err, tc.text)
			}
			class, status := reqdiag.ClassifyError(fmt.Errorf("wrapped: %w", err), true)
			if class != tc.class || status != 0 {
				t.Fatalf("classification = %s/%d, want %s/0", class, status, tc.class)
			}
			if observer.summary["failure_class"] != string(tc.class) || observer.summary["http_status"] != 0 || observer.summary["error"] != tc.text {
				t.Fatalf("failure summary = %#v", observer.summary)
			}
			if reqdiag.DefaultOrigin(class) != reqdiag.OriginUpstream || calls.Load() != 1 {
				t.Fatalf("origin = %s, calls = %d; want upstream and no retries", reqdiag.DefaultOrigin(class), calls.Load())
			}
			assertOpenAIEventKindCount(t, events, ModelEventKindTurnFinished, 0)
		})
	}
}

type failureSummaryObserver struct {
	summary map[string]any
}

func (*failureSummaryObserver) RecordLLMRequest(string, string, string, map[string]any) (string, error) {
	return "", nil
}

func (*failureSummaryObserver) AppendLLMResponseChunk(string, string, string, string) (string, error) {
	return "", nil
}

func (observer *failureSummaryObserver) RecordLLMSummary(_, _, _ string, payload map[string]any) (string, error) {
	observer.summary = payload
	return "", nil
}
