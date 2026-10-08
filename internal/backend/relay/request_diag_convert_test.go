package relay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cursor/internal/reqdiag"
)

// inStreamErrorUpstreamBody:上游先回一段正文,再在流内夹带 error 帧(OpenAI 兼容聚合商常见的额度/限流报错形态)。
const inStreamErrorUpstreamBody = `data: {"id":"chatcmpl-e","model":"gpt-5.3","created":1,"choices":[{"delta":{"content":"Hi"}}]}` + "\n\n" +
	`data: {"error":{"message":"quota exceeded for this key","type":"insufficient_quota"}}` + "\n\n"

// inStreamErrorClientBody 是改动前(HEAD 82a3296)客户端收到的完整字节,诊断修正不得改变它。
const inStreamErrorClientBody = "event: response.created\n" +
	`data: {"response":{"created_at":1,"id":"resp_chatcmpl-e","model":"gpt-5.3","object":"response","output":[],"status":"in_progress"},"type":"response.created"}` + "\n\n" +
	"event: response.output_item.added\n" +
	`data: {"item":{"content":[],"id":"msg_0","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"type":"response.output_item.added"}` + "\n\n" +
	"event: response.content_part.added\n" +
	`data: {"content_index":0,"item_id":"msg_0","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"type":"response.content_part.added"}` + "\n\n" +
	"event: response.output_text.delta\n" +
	`data: {"content_index":0,"delta":"Hi","item_id":"msg_0","output_index":0,"type":"response.output_text.delta"}` + "\n\n" +
	"event: response.failed\n" +
	`data: {"response":{"created_at":1,"error":{"message":"quota exceeded for this key","type":"server_error"},"id":"resp_chatcmpl-e","model":"gpt-5.3","object":"response","output":[{"content":[{"annotations":[],"text":"Hi","type":"output_text"}],"id":"msg_0","role":"assistant","status":"completed","type":"message"}],"status":"failed"},"type":"response.failed"}` + "\n\n"

func convertedStreamRequest() *http.Request {
	return postRelay("/codex/v1/responses", strings.NewReader(`{"model":"vibeone-main","input":"hi","stream":true}`))
}

// 上游流内 error 帧是上游失败:必须进最近失败,来源记上游,不能被当成客户端写回失败。
func TestRelaySummaryConvertedInStreamErrorIsUpstream(t *testing.T) {
	upstream := fixedUpstream(t, fixedUpstreamResponse{http.StatusOK,
		map[string]string{"Content-Type": "text/event-stream"}, inStreamErrorUpstreamBody})
	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	capture := withCapture(host)
	recorder := serveRelay(host, convertedStreamRequest())
	if recorder.Code != http.StatusOK || recorder.Body.String() != inStreamErrorClientBody {
		t.Fatalf("客户端收到的字节必须与改动前一致: %d %q", recorder.Code, recorder.Body.String())
	}
	got := capture.only(t)
	if got.Class != reqdiag.ClassUpstreamError || got.Origin != reqdiag.OriginUpstream || !got.Failed() ||
		got.Status != http.StatusOK || !strings.Contains(got.Error, "quota exceeded for this key") ||
		strings.Contains(got.Error, "写回客户端失败") {
		t.Fatalf("上游流内错误应记 upstream_error/upstream 并带上游原话: %#v", got)
	}
}

// failingBodyWriter 写响应头照常、写正文一律失败,模拟客户端已断开。
type failingBodyWriter struct{ *httptest.ResponseRecorder }

func (failingBodyWriter) Write([]byte) (int, error) { return 0, errors.New("client connection gone") }

// 钉子:真正写回客户端失败时仍记 client_cancelled/client,不算失败。
func TestRelaySummaryConvertedWriteFailureStaysClientCancelled(t *testing.T) {
	upstream := newChatStreamUpstream(t)
	defer upstream.Close()
	host := bindCodexFixture(t, upstream.URL, "/v1/chat/completions")
	capture := withCapture(host)
	host.mux.ServeHTTP(failingBodyWriter{httptest.NewRecorder()}, convertedStreamRequest())
	got := capture.only(t)
	if got.Class != reqdiag.ClassClientCancelled || got.Origin != reqdiag.OriginClient || got.Failed() ||
		!strings.Contains(got.Error, "写回客户端失败") || !strings.Contains(got.Error, "client connection gone") {
		t.Fatalf("写回客户端失败应记 client_cancelled/client: %#v", got)
	}
}
