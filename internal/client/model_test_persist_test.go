package client

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func persistedFile(t *testing.T, results ...ModelAdapterTestResult) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model-tests.json")
	payload, err := json.Marshal(map[string]any{"version": 1, "results": results})
	if err != nil {
		t.Fatal(err)
	}
	writeStoreFile(t, path, string(payload))
	return path
}

func recentSample(id string) ModelAdapterTestResult {
	result := storeSample(id, ModelAdapterTestStatusSuccess, 0)
	result.TestedAt = time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	result.RawResponse = ""
	return result
}

// 首次查询时读一次盘;之后文件再变也不重读,内存为准。
func TestGetResultsLoadsPersistedOnce(t *testing.T) {
	first := recentSample("a")
	path := persistedFile(t, first)
	service := &ProxyService{modelTestStorePath: path}
	if got := service.GetModelAdapterTestResults(); !reflect.DeepEqual(got, []ModelAdapterTestResult{first}) {
		t.Fatalf("first load = %#v", got)
	}
	replaced, _ := json.Marshal(map[string]any{"version": 1, "results": []ModelAdapterTestResult{recentSample("b")}})
	writeStoreFile(t, path, string(replaced))
	if got := service.GetModelAdapterTestResults(); !reflect.DeepEqual(got, []ModelAdapterTestResult{first}) {
		t.Fatalf("second call reloaded from disk: %#v", got)
	}
}

// 落盘的旧结果只填空位,不覆盖本进程已有的同一渠道结果。
func TestRestoredResultsNeverOverrideInMemory(t *testing.T) {
	older, other := recentSample("a"), recentSample("b")
	path := persistedFile(t, older, other)
	newer := recentSample("a")
	newer.TokensPerSecond, newer.RawResponse = 99, "live raw"
	service := &ProxyService{
		modelTestStorePath: path,
		modelTestResults:   map[string]ModelAdapterTestResult{"a": newer},
	}
	got := map[string]ModelAdapterTestResult{}
	for _, result := range service.GetModelAdapterTestResults() {
		got[result.AdapterID] = result
	}
	want := map[string]ModelAdapterTestResult{"a": newer, "b": other}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("results = %#v\nwant %#v", got, want)
	}
}

// 端到端:测速失败的终态落盘时已脱敏且不带原始响应,重启(新实例)后能查回。
func TestTestModelAdapterPersistsRedactedTerminalResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "model-tests.json")
	service := &ProxyService{modelTestStorePath: path}
	live, err := service.TestModelAdapter(testableAdapter(echoKeyUpstream(t, "sk-live-secret"), "sk-live-secret"))
	if err == nil {
		t.Fatal("expected error from 401 upstream")
	}
	if !strings.Contains(live.Error, "sk-live-secret") {
		t.Fatalf("in-memory error must stay verbatim, got %q", live.Error)
	}
	content := readStoreFile(t, path)
	if strings.Contains(content, "sk-live-secret") || strings.Contains(content, "rawResponse") {
		t.Fatalf("store file leaked key or raw response: %s", content)
	}

	restored := (&ProxyService{modelTestStorePath: path}).GetModelAdapterTestResults()
	want := live
	want.RawResponse = ""
	want.Error = strings.ReplaceAll(live.Error, "sk-live-secret", "[REDACTED]")
	want.SummaryText = strings.ReplaceAll(live.SummaryText, "sk-live-secret", "[REDACTED]")
	if len(restored) != 1 || !reflect.DeepEqual(restored[0], want) {
		t.Fatalf("restored = %#v\nwant %#v", restored, want)
	}
	if restored[0].HTTPStatus != 401 {
		t.Fatalf("HTTPStatus = %d, want 401", restored[0].HTTPStatus)
	}
}
