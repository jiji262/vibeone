package relay

import (
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"cursor/internal/reqdiag"
)

const claudeJSONBody = `{"model":"vibeone-sonnet","messages":[]}`

func jsonUpstream(contentType, body string) fixedUpstreamResponse {
	return fixedUpstreamResponse{http.StatusOK, map[string]string{"Content-Type": contentType}, body}
}

// completeJSONBody 的字符串里有括号、转义引号与反斜杠,只按括号计数会判错。
const completeJSONBody = `{"id":"msg_1","content":[{"type":"text","text":"a \"}]\" \\"}],"usage":{"output_tokens":3}}`

// 回归钉子(对齐 main):完整的非事件流正文按 chunked 发完后上游不干净断开,
// 客户端照旧读到正常结束,摘要记 ok。
func TestDirectJSONCompleteChunkedThenUncleanCloseEndsCleanly(t *testing.T) {
	cases := []struct {
		name, path, request, contentType, body string
		bind                                   func(t *testing.T, url string) *Host
	}{
		{"claude 非流式 messages", "/claude/v1/messages", claudeJSONBody, "application/json", completeJSONBody, bindClaudeFixture},
		{"claude count_tokens", "/claude/v1/messages/count_tokens", claudeJSONBody, "application/json", `{"input_tokens":12}`, bindClaudeFixture},
		{"codex 非流式 responses", "/codex/v1/responses", `{"model":"vibeone-main","input":"hi"}`,
			"application/json; charset=utf-8", `{"id":"resp_1","output":[]}` + "\n", bindCodexResponses},
		{"本机 Codex 账号 非流式", "/codex/responses", `{"model":"vibeone-main","input":"hi"}`,
			"application/json", `[{"id":"resp_1"}]`, bindLocalCodexLoggedIn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.bind(t, interruptingUpstream(t, jsonUpstream(tc.contentType, tc.body)).URL)
			capture := withCapture(host)
			got := relayOverHTTP(t, host, tc.path, tc.request)
			if got.status != http.StatusOK || got.body != tc.body || got.readErr != nil {
				t.Fatalf("完整的 JSON 正文必须正常结束: status=%d body=%q err=%v", got.status, got.body, got.readErr)
			}
			if summary := capture.only(t); summary.Class != reqdiag.ClassOK || summary.Error != "" {
				t.Fatalf("完整的 JSON 正文记 ok: %#v", summary)
			}
		})
	}
}

// 真正被截断的 JSON 正文仍中断连接,摘要记流中断与处置方式。
func TestDirectJSONTruncatedStillAborts(t *testing.T) {
	cases := map[string]string{
		"停在数组里":       `{"id":"msg_1","content":[`,
		"停在字符串里的右括号后": `{"id":"msg_1","text":"}]`,
		"停在转义引号后":     `{"id":"msg_1","text":"\"}`,
	}
	for name, prefix := range cases {
		t.Run(name, func(t *testing.T) {
			host := bindClaudeFixture(t, interruptingUpstream(t, jsonUpstream("application/json", prefix)).URL)
			capture := withCapture(host)
			assertAborted(t, relayOverHTTP(t, host, "/claude/v1/messages", claudeJSONBody), prefix)
			if got := capture.only(t); got.Class != reqdiag.ClassStreamInterrupted || !strings.Contains(got.Error, abortedDisposition) {
				t.Fatalf("截断的 JSON 正文记流中断与处置方式: %#v", got)
			}
		})
	}
}

func gunzipString(t *testing.T, body string) (string, error) {
	t.Helper()
	reader, err := gzip.NewReader(strings.NewReader(body))
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(reader)
	return string(data), err
}

// 压缩过的事件流看不到终止事件,与 main 一样原样收尾:完整的流正常到达;
// 真正被截断的流,客户端解压时自己发现缺了 gzip 尾部,用不着中断连接。
func TestDirectCompressedStreamUncleanCloseEndsLikeMain(t *testing.T) {
	const stream = "event: message_start\ndata: {}\n\nevent: message_stop\ndata: {}\n\n"
	compressed := gzipBytes(t, []byte(stream))
	cases := map[string]struct {
		body     string
		complete bool
	}{
		"完整": {string(compressed), true},
		"截断": {string(compressed[:len(compressed)-8]), false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			host := bindClaudeFixture(t, interruptingUpstream(t, fixedUpstreamResponse{http.StatusOK, map[string]string{
				"Content-Type": "text/event-stream", "Content-Encoding": "gzip"}, tc.body}).URL)
			capture := withCapture(host)
			got := relayOverHTTP(t, host, "/claude/v1/messages", claudeStreamBody)
			if got.status != http.StatusOK || got.body != tc.body || got.readErr != nil {
				t.Fatalf("压缩事件流应与 main 一样原样收尾: status=%d err=%v", got.status, got.readErr)
			}
			decoded, err := gunzipString(t, got.body)
			if tc.complete && (err != nil || decoded != stream) {
				t.Fatalf("完整的压缩流应能解出原文: %q err=%v", decoded, err)
			}
			if !tc.complete && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("截断的压缩流应由客户端解压时发现: err=%v", err)
			}
			if summary := capture.only(t); summary.Class != reqdiag.ClassStreamInterrupted ||
				strings.Contains(summary.Error, abortedDisposition) || !strings.Contains(summary.Error, unknownBodyDisposition) {
				t.Fatalf("摘要如实记上游读失败、注明未中断: %#v", summary)
			}
		})
	}
}

// JSON 判定逐字节推进,跨块切分(包括切在转义符后)不影响结论。
func TestJSONBodyTrackerVerdict(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   bodyVerdict
	}{
		{"对象", []string{`{"a":1}`}, bodyComplete},
		{"数组后跟空白", []string{" [1,{\"b\":[]}] \r\n"}, bodyComplete},
		{"字符串里的括号与转义", []string{`{"a":"}\"]\\"}`}, bodyComplete},
		{"切在转义符后", []string{`{"a":"\`, `"}"}`}, bodyComplete},
		{"切在转义符后仍在字符串里", []string{`{"a":"\`, `"}`}, bodyIncomplete},
		{"还没写任何字节", nil, bodyIncomplete},
		{"只有空白", []string{" \n"}, bodyIncomplete},
		{"停在对象里", []string{`{"a":[1,2]`}, bodyIncomplete},
		{"停在字符串里", []string{`{"a":"}`}, bodyIncomplete},
		{"顶层标量", []string{`123`}, bodyUnknown},
		{"顶层字符串", []string{`"ok"`}, bodyUnknown},
		{"闭合后还有内容", []string{`{"a":1}`, `{"b":2}`}, bodyUnknown},
	}
	for _, tc := range cases {
		tracker := &jsonBodyTracker{}
		for _, chunk := range tc.chunks {
			tracker.scan([]byte(chunk))
		}
		if got := tracker.verdict(); got != tc.want {
			t.Errorf("%s: verdict=%d, want %d", tc.name, got, tc.want)
		}
	}
}

// 只有未压缩的 JSON 才按结构判定;压缩实体与别的类型识别不了。
func TestPlainJSONRecognisesOnlyUncompressedJSON(t *testing.T) {
	cases := []struct {
		contentType, encoding string
		want                  bool
	}{
		{"application/json", "", true},
		{"Application/JSON; charset=utf-8", "identity", true},
		{"application/problem+json", "", true},
		{"application/json", "gzip", false},
		{"text/event-stream", "", false},
		{"text/plain", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		header := http.Header{"Content-Type": {tc.contentType}, "Content-Encoding": {tc.encoding}}
		if got := plainJSON(header); got != tc.want {
			t.Errorf("Content-Type=%q Content-Encoding=%q: plainJSON=%v, want %v", tc.contentType, tc.encoding, got, tc.want)
		}
	}
}
