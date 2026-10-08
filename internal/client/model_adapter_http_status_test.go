package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"syscall"
	"testing"
)

// 失败结果从错误文本的 status= 取出上游 HTTP 状态码,取不到或不是合法状态码时为 0。
func TestTestResultCarriesHTTPStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"responses 404", errors.New(`openai adapter status=404 body={"error":{"message":"not found"}}`), 404},
		{"405 无正文", errors.New("openai adapter status=405"), 405},
		{"401", errors.New(`anthropic adapter status=401 body={"type":"error"}`), 401},
		{"包装后的错误", fmt.Errorf("stream: %w", errors.New("openai adapter status=404 body=x")), 404},
		{"连不上上游", dialURLError(syscall.ECONNREFUSED), 0},
		{"超时", context.DeadlineExceeded, 0},
		{"普通错误", errors.New("boom"), 0},
		{"非数字", errors.New("openai adapter status=abc"), 0},
		{"越界", errors.New("openai adapter status=1000"), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildErroredModelAdapterTestResult("a", "h", tc.err).HTTPStatus; got != tc.want {
				t.Fatalf("HTTPStatus = %d, want %d", got, tc.want)
			}
		})
	}
}

// 钉子测试:没有状态码的结果序列化后与改动前的字段集合完全一致(新字段 omitempty)。
func TestTestResultJSONOmitsZeroHTTPStatus(t *testing.T) {
	legacyKeys := []string{"adapterID", "error", "firstTextTokenMS", "outputTokens", "rawResponse", "requestHash",
		"status", "summaryText", "testedAt", "tokensEstimated", "tokensPerSecond", "totalDurationMS"}
	for _, result := range []ModelAdapterTestResult{
		{AdapterID: "a", Status: string(ModelAdapterTestStatusSuccess), TokensPerSecond: 12},
		buildErroredModelAdapterTestResult("a", "h", errors.New("boom")),
	} {
		if keys := jsonKeys(t, result); !reflect.DeepEqual(keys, legacyKeys) {
			t.Fatalf("keys = %v, want %v", keys, legacyKeys)
		}
	}
	withStatus := buildErroredModelAdapterTestResult("a", "h", errors.New("openai adapter status=404"))
	encoded, _ := json.Marshal(withStatus)
	var decoded map[string]any
	_ = json.Unmarshal(encoded, &decoded)
	if decoded["httpStatus"] != float64(404) {
		t.Fatalf("httpStatus = %v in %s", decoded["httpStatus"], encoded)
	}
}

// 端到端:上游对 /v1/responses 回 404,测速结果带回 404,摘要保持原样。
func TestModelAdapterTestReportsUpstream404(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"type":"not_found","message":"no route"}}`))
	}))
	t.Cleanup(server.Close)
	result, err := (&ProxyService{}).runModelAdapterTest(loopbackTestAdapter("openai", server.URL), "hash")
	if err == nil {
		t.Fatal("expected error")
	}
	if result.HTTPStatus != http.StatusNotFound {
		t.Fatalf("HTTPStatus = %d (raw %q)", result.HTTPStatus, result.RawResponse)
	}
	if want := "测试失败 · HTTP 404 · not_found · no route"; result.SummaryText != want {
		t.Fatalf("summary = %q, want %q", result.SummaryText, want)
	}
}

func jsonKeys(t *testing.T, value any) []string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	keys := make([]string, 0, len(decoded))
	for key := range decoded {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
