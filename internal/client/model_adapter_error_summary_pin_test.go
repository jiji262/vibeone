package client

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
)

// 钉子测试:改造前已能识别的错误形状,摘要必须与改造前逐字一致。
// 有意的例外不在此表:error 对象缺 type、有字符串 code 时,code 当类型多出一段
// (见 TestErrorSummaryReadsFlatMessageShapes 的 error-object-code-without-type)。
func TestErrorSummaryKeepsRecognizedShapesUnchanged(t *testing.T) {
	longMessage := strings.Repeat("长", 130)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, "测试失败"},
		{"plain", errors.New("boom"), "测试失败"},
		{"empty-text", errors.New(modelAdapterTestEmptyTextError), "无正文返回"},
		{"deadline", context.DeadlineExceeded, "测试超时"},
		{"canceled-text", errors.New(`Post "https://api.example.test/v1": context canceled`), "测试已停止"},
		{"unsupported-provider", errors.New(`unsupported provider "gemini"`), "测试失败"},
		{
			"anthropic-shape",
			errors.New(`anthropic adapter status=400 body={"type":"error","error":{"type":"api_error","message":"thinking disabled is not supported"}}`),
			"测试失败 · HTTP 400 · api_error · thinking disabled is not supported",
		},
		{
			"openai-shape-with-code",
			errors.New("openai adapter status=404 body={\"error\":{\"message\":\"The model `gpt-x` does not exist\",\"type\":\"invalid_request_error\",\"param\":null,\"code\":\"model_not_found\"}}"),
			"测试失败 · HTTP 404 · invalid_request_error · The model `gpt-x` does not exist",
		},
		{
			// 改造前 error 对象里只读 type/message,数字 code 被忽略;新加的 code 字段遇到数字不能让整体解码失败。
			"error-object-numeric-code",
			errors.New(`openai adapter status=401 body={"error":{"code":401,"message":"No auth credentials found"}}`),
			"测试失败 · HTTP 401 · No auth credentials found",
		},
		{
			// error 对象里的 message 优先于顶层正文。
			"error-message-beats-top-level",
			errors.New(`openai adapter status=400 body={"error":{"type":"invalid_request_error","message":"m"},"message":"top"}`),
			"测试失败 · HTTP 400 · invalid_request_error · m",
		},
		{
			// 改造前按结构体解码,键名大小写不敏感;新解码不能丢掉这一点。
			"pascal-case-keys",
			errors.New(`openai adapter status=401 body={"Error":{"Type":"AuthFailure","Message":"signature mismatch"}}`),
			"测试失败 · HTTP 401 · AuthFailure · signature mismatch",
		},
		{"status-only", errors.New("openai adapter status=502"), "测试失败 · HTTP 502"},
		{"html-body", errors.New("openai adapter status=500 body=<html>bad gateway</html>"), "测试失败 · HTTP 500"},
		{
			"json-with-trailing-text",
			errors.New(`openai adapter status=400 body={"error":{"type":"x","message":"y"}} trailing`),
			"测试失败 · HTTP 400",
		},
		{
			"provider-body-error",
			errors.New("model adapter provider error type=overloaded_error code=529: busy"),
			"测试失败 · overloaded_error",
		},
		{
			"truncated-message",
			errors.New(`anthropic adapter status=400 body={"error":{"type":"api_error","message":"` + longMessage + `"}}`),
			"测试失败 · HTTP 400 · api_error · " + strings.Repeat("长", 120) + "…",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildModelAdapterTestErrorSummary(tc.err); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

// 钉子测试:超时与取消的判定排在传输分类之前。拨号阶段被 ctx 打断的错误
// 同样是 *net.OpError,不能被当成「连不上上游」。
func TestErrorSummaryKeepsDeadlineAndCancelBeforeTransport(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"dial-deadline", dialURLError(context.DeadlineExceeded), "测试超时"},
		{"dial-canceled", dialURLError(context.Canceled), "测试已停止"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildModelAdapterTestErrorSummary(tc.err); got != tc.want {
				t.Fatalf("summary = %q, want %q", got, tc.want)
			}
		})
	}
}

// 钉子测试:失败结果的摘要同时写进 SummaryText 与 Error,原文进 RawResponse。
func TestErroredResultKeepsSummaryAndRawFields(t *testing.T) {
	err := errors.New(`anthropic adapter status=401 body={"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	result := buildErroredModelAdapterTestResult(" adapter-1 ", " hash-1 ", err)
	want := "测试失败 · HTTP 401 · authentication_error · invalid x-api-key"
	if result.SummaryText != want || result.Error != want {
		t.Fatalf("summary/error = %q / %q, want %q", result.SummaryText, result.Error, want)
	}
	if result.RawResponse != err.Error() {
		t.Fatalf("raw response = %q, want %q", result.RawResponse, err.Error())
	}
	if result.AdapterID != "adapter-1" || result.RequestHash != "hash-1" || result.Status != string(ModelAdapterTestStatusError) {
		t.Fatalf("unexpected identity fields: %+v", result)
	}
}

// dialURLError 构造 net/http 在拨号阶段返回的错误链:*url.Error → *net.OpError → cause。
func dialURLError(cause error) error {
	return &url.Error{
		Op:  "Post",
		URL: "https://api.example.test/v1/chat/completions",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: cause},
	}
}
