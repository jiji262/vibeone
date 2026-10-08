package client

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// echoKeyUpstream 起一个总回 401、错误正文里回显 Key 的上游(部分厂商确实会这样)。
func echoKeyUpstream(t *testing.T, key string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"auth_error","message":"invalid key ` + key + `"}}`))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// testableAdapter 是能通过 TestModelAdapter 入口归一化的最小配置。
func testableAdapter(baseURL string, key string) serverconfig.ModelAdapterConfig {
	adapter := loopbackTestAdapter("openai", baseURL)
	adapter.APIKey = key
	adapter.TooltipData = "test-model"
	return adapter
}

// 钉子测试:本进程内的测速结果原样留在内存里(含原始响应、未脱敏的摘要),查询返回同一份。
func TestModelTestResultsStayVerbatimInMemory(t *testing.T) {
	service := &ProxyService{}
	adapter := testableAdapter(echoKeyUpstream(t, "test-key"), "test-key")
	result, err := service.TestModelAdapter(adapter)
	if err == nil {
		t.Fatal("expected error from 401 upstream")
	}
	if !strings.Contains(result.Error, "test-key") || !strings.Contains(result.RawResponse, "test-key") {
		t.Fatalf("in-memory result must stay verbatim: error=%q raw=%q", result.Error, result.RawResponse)
	}
	got := service.GetModelAdapterTestResults()
	if len(got) != 1 || !reflect.DeepEqual(got[0], result) {
		t.Fatalf("results = %#v, want [%#v]", got, result)
	}
}

// 钉子测试:零值 ProxyService(测试里的常见写法)测速不在数据目录里留下任何文件。
func TestZeroValueServiceWritesNothingToDataDir(t *testing.T) {
	before := listDataDir(t)
	service := &ProxyService{}
	_, _ = service.TestModelAdapter(testableAdapter(echoKeyUpstream(t, "k"), "k"))
	_ = service.GetModelAdapterTestResults()
	if after := listDataDir(t); !reflect.DeepEqual(after, before) {
		t.Fatalf("data dir changed: before=%v after=%v", before, after)
	}
}

func listDataDir(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(appdata.DataRootPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read data dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, filepath.Base(entry.Name()))
	}
	return names
}
