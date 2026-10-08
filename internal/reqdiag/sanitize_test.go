package reqdiag

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func hasControl(text string) bool { return strings.IndexFunc(text, unicode.IsControl) >= 0 }

// Route、RequestID、Model 等来自客户端或上游:记录时必须限长并清掉控制字符。
func TestRecordCapsAndCleansExternalFields(t *testing.T) {
	recorder := NewRecorder()
	huge := strings.Repeat("r", 8<<20)
	recorder.Record(Summary{
		Client: ClientClaudeCode, Class: ClassInternal, Status: 500,
		Route:     "/claude/v1/messages/x\n2026-10-07 ERR forged-line\r\x1b[31m",
		RequestID: huge, Model: "model\x00\x7f\u0085name", Tier: "tier\ttab",
		ProviderID: "p\nid", ChannelID: "c\nid", UpstreamHost: "host\n:1",
		UnknownPath: "GET /v1/x\n2026-10-07 ERR forged" + huge,
	})
	got := recorder.Recent(ClientClaudeCode)[0]
	for name, value := range map[string]string{
		"route": got.Route, "requestId": got.RequestID, "model": got.Model, "tier": got.Tier,
		"providerId": got.ProviderID, "channelId": got.ChannelID, "upstreamHost": got.UpstreamHost,
		"unknownPath": got.UnknownPath,
	} {
		if hasControl(value) {
			t.Fatalf("%s 仍含控制字符: %q", name, value)
		}
		if utf8.RuneCountInString(value) > maxFieldRunes+1 {
			t.Fatalf("%s 未限长: %d 字", name, utf8.RuneCountInString(value))
		}
	}
	if !strings.Contains(got.Route, "forged-line") || !strings.HasPrefix(got.Model, "model") {
		t.Fatalf("清理控制字符不应丢掉其余内容: %q %q", got.Route, got.Model)
	}
	if !strings.HasSuffix(got.RequestID, ellipsis) || !strings.HasPrefix(got.RequestID, "rrrr") {
		t.Fatalf("超长 request_id 应截断并以省略号结尾: %d 字", utf8.RuneCountInString(got.RequestID))
	}
}

// 钉子:正常字段原样保留,一个字节都不改。
func TestRecordKeepsOrdinaryFieldsVerbatim(t *testing.T) {
	recorder := NewRecorder()
	want := Summary{
		At: time.Unix(1_700_000_000, 0).UTC(), Client: ClientCursor, Route: "/v1/chat/completions",
		RequestID: "req_0123-abcd", Tier: "main", ProviderID: "b1cf2fcdcc199e08", ChannelID: "ch-7",
		UpstreamHost: "api.example.com:443", Model: "模型-gpt-5.3", Status: 429, Class: ClassRateLimited,
		Origin: OriginUpstream, TTFBMs: 12, TotalMs: 34, BytesOut: 56, Stream: true, Error: "slow down",
		UnknownPath: "GET /v1/responses/{id}",
	}
	recorder.Record(want)
	if got := recorder.Recent(ClientCursor)[0]; got != want {
		t.Fatalf("正常摘要不应被改写:\n got=%#v\nwant=%#v", got, want)
	}
	exact := strings.Repeat("字", maxFieldRunes)
	recorder.Record(Summary{Client: ClientCodex, Class: ClassInternal, Route: exact})
	if got := recorder.Recent(ClientCodex)[0].Route; got != exact {
		t.Fatalf("恰好 %d 字的字段不应截断", maxFieldRunes)
	}
}

// app.log 失败行:外来字段即使带换行也只能占一行(%q 转义),防伪造日志行。
func TestFailureLineEscapesExternalFields(t *testing.T) {
	line := formatFailureLine(Summary{
		Client: ClientClaudeCode, Class: ClassInternal, Origin: OriginVibeOne, Status: 500,
		Route: "/x\n2026-10-07 ERR forged-line", Model: "m\x1b[31m", ProviderID: "p\rq",
		ChannelID: "c\nd", Error: "boom\x1b[0m",
	}, 0)
	if strings.ContainsAny(line, "\r\n\x1b") {
		t.Fatalf("失败行含原样控制字符: %q", line)
	}
	for _, want := range []string{`route="/x\n2026-10-07 ERR forged-line"`, `model="m\x1b[31m"`, `error="boom\x1b[0m"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("失败行缺少转义后的 %s: %q", want, line)
		}
	}
}

// requests.log 同样只存限长后的字段。
func TestSinkWritesCappedFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.log")
	recorder := NewRecorder()
	if err := recorder.StartSink(SinkOptions{Path: path}); err != nil {
		t.Fatalf("start sink: %v", err)
	}
	recorder.Record(Summary{Client: ClientCodex, Class: ClassOK, Status: 200, RequestID: strings.Repeat("q", 1<<20)})
	deadline := time.Now().Add(5 * time.Second)
	for len(readLines(t, path)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("requests.log 未落地")
		}
		time.Sleep(10 * time.Millisecond)
	}
	recorder.StopSink()
	var stored Summary
	if err := json.Unmarshal([]byte(readLines(t, path)[0]), &stored); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if utf8.RuneCountInString(stored.RequestID) > maxFieldRunes+1 {
		t.Fatalf("requests.log 里的 request_id 未限长: %d 字", utf8.RuneCountInString(stored.RequestID))
	}
}
