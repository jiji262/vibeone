package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var storeTestNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

func newTestModelTestStore(t *testing.T) (*modelTestStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "model-tests.json")
	store := newModelTestStore(path)
	store.now = func() time.Time { return storeTestNow }
	return store, path
}

func reopenModelTestStore(path string) []ModelAdapterTestResult {
	store := newModelTestStore(path)
	store.now = func() time.Time { return storeTestNow }
	results := store.load()
	sort.Slice(results, func(i, j int) bool { return results[i].AdapterID < results[j].AdapterID })
	return results
}

func storeSample(id string, status ModelAdapterTestStatus, age time.Duration) ModelAdapterTestResult {
	return ModelAdapterTestResult{
		AdapterID: id, RequestHash: "hash-" + id, Status: string(status),
		TokensPerSecond: 42.5, FirstTextTokenMS: 320, TotalDurationMS: 2100, OutputTokens: 89,
		TokensEstimated: true, SummaryText: "43 t/s | 首字 320 ms", RawResponse: "1 2 3 raw",
		TestedAt: storeTestNow.Add(-age).Format(time.RFC3339Nano),
	}
}

func readStoreFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	return string(data)
}

func writeStoreFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 只落终态;原始响应(可能含上游错误体)绝不落盘,其余字段原样往返。
func TestModelTestStoreRoundTripDropsRunningAndRawResponse(t *testing.T) {
	store, path := newTestModelTestStore(t)
	success := storeSample("a", ModelAdapterTestStatusSuccess, time.Minute)
	failure := storeSample("b", ModelAdapterTestStatusError, time.Hour)
	failure.Error, failure.SummaryText, failure.HTTPStatus = "测试失败 · HTTP 401", "测试失败 · HTTP 401", 401
	store.record(success, "")
	store.record(failure, "")
	store.record(storeSample("c", ModelAdapterTestStatusRunning, 0), "")
	// 同一渠道重测进行中:运行态不能顶掉上一次的终态。
	store.record(storeSample("a", ModelAdapterTestStatusRunning, 0), "")

	content := readStoreFile(t, path)
	if strings.Contains(content, "rawResponse") || strings.Contains(content, "raw") {
		t.Fatalf("raw response leaked into store file: %s", content)
	}
	success.RawResponse, failure.RawResponse = "", ""
	want := []ModelAdapterTestResult{success, failure}
	if got := reopenModelTestStore(path); !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded = %#v\nwant %#v", got, want)
	}
}

// 文件损坏、版本未知都当作没有历史,下次写入整体覆盖。
func TestModelTestStoreIgnoresCorruptAndUnknownVersion(t *testing.T) {
	valid := `{"adapterID":"x","requestHash":"h","status":"success","testedAt":"` + storeTestNow.Format(time.RFC3339Nano) + `"}`
	for name, content := range map[string]string{
		"corrupt":         "{not json",
		"unknown-version": `{"version":2,"results":[` + valid + `]}`,
		"missing-version": `{"results":[` + valid + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			store, path := newTestModelTestStore(t)
			writeStoreFile(t, path, content)
			if got := store.load(); len(got) != 0 {
				t.Fatalf("load = %#v, want none", got)
			}
			store.record(storeSample("a", ModelAdapterTestStatusSuccess, 0), "")
			if got := reopenModelTestStore(path); len(got) != 1 || got[0].AdapterID != "a" {
				t.Fatalf("after overwrite = %#v", got)
			}
		})
	}
}

// 读入时丢掉超过 30 天、非终态、缺 ID 或时间读不懂的条目。
func TestModelTestStoreLoadDropsExpiredAndInvalid(t *testing.T) {
	store, path := newTestModelTestStore(t)
	fresh := storeSample("keep", ModelAdapterTestStatusSuccess, 29*24*time.Hour)
	fresh.RawResponse = ""
	entries := []ModelAdapterTestResult{
		fresh,
		storeSample("expired", ModelAdapterTestStatusSuccess, 31*24*time.Hour),
		storeSample("running", ModelAdapterTestStatusRunning, time.Minute),
		storeSample("idle", ModelAdapterTestStatusIdle, time.Minute),
		storeSample("", ModelAdapterTestStatusSuccess, time.Minute),
		{AdapterID: "bad-time", Status: "success", TestedAt: "yesterday"},
	}
	payload, _ := json.Marshal(map[string]any{"version": 1, "results": entries})
	writeStoreFile(t, path, string(payload))
	if got := store.load(); !reflect.DeepEqual(got, []ModelAdapterTestResult{fresh}) {
		t.Fatalf("load = %#v", got)
	}
}

// 最多保留 300 条,按测试时间保留最新的。
func TestModelTestStoreCapsEntries(t *testing.T) {
	store, path := newTestModelTestStore(t)
	total := modelTestStoreMaxEntries + 5
	for index := 0; index < total; index++ {
		age := time.Duration(total-index) * time.Minute
		store.record(storeSample(fmt.Sprintf("id-%04d", index), ModelAdapterTestStatusSuccess, age), "")
	}
	got := reopenModelTestStore(path)
	if len(got) != modelTestStoreMaxEntries {
		t.Fatalf("kept %d entries, want %d", len(got), modelTestStoreMaxEntries)
	}
	if got[0].AdapterID != "id-0005" {
		t.Fatalf("oldest kept = %s, want id-0005", got[0].AdapterID)
	}
}

// 失败文本落盘前替换掉该渠道的 Key(含去掉 Bearer 前缀的形式);空 Key 不做替换。
func TestModelTestStoreRedactsAPIKey(t *testing.T) {
	cases := []struct {
		name, apiKey, text, want string
	}{
		{"plain", "sk-secret-123", "invalid key sk-secret-123", "invalid key [REDACTED]"},
		{"bearer", "Bearer sk-secret-123", "invalid key sk-secret-123", "invalid key [REDACTED]"},
		{"empty-key", "", "invalid key sk-secret-123", "invalid key sk-secret-123"},
		{"blank-key", "   ", "invalid key", "invalid key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, path := newTestModelTestStore(t)
			failure := storeSample("a", ModelAdapterTestStatusError, 0)
			failure.Error, failure.SummaryText = tc.text, tc.text
			store.record(failure, tc.apiKey)
			got := reopenModelTestStore(path)
			if len(got) != 1 || got[0].Error != tc.want || got[0].SummaryText != tc.want {
				t.Fatalf("stored = %#v, want error/summary %q", got, tc.want)
			}
		})
	}
}

// 并发测速时写盘合并:写盘进行中到达的记录不等写盘,由正在写的那一方补写一次。
func TestModelTestStoreCoalescesConcurrentWrites(t *testing.T) {
	store, path := newTestModelTestStore(t)
	started, release := make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	store.write = func(target string, payload []byte) error {
		if writes.Add(1) == 1 {
			close(started)
			<-release
		}
		return writeModelTestStoreFile(target, payload)
	}
	firstDone := make(chan struct{})
	go func() {
		store.record(storeSample("a", ModelAdapterTestStatusSuccess, 0), "")
		close(firstDone)
	}()
	waitOrFail(t, started, "first record never started writing")
	othersDone := make(chan struct{})
	go func() {
		for _, id := range []string{"b", "c", "d"} {
			store.record(storeSample(id, ModelAdapterTestStatusSuccess, 0), "")
		}
		close(othersDone)
	}()
	waitOrFail(t, othersDone, "record blocked while another write was in flight")
	close(release)
	waitOrFail(t, firstDone, "in-flight writer never finished")
	if got := writes.Load(); got != 2 {
		t.Fatalf("writes = %d, want 2 (one in flight + one merged)", got)
	}
	if got := reopenModelTestStore(path); len(got) != 4 {
		t.Fatalf("persisted %d entries, want 4", len(got))
	}
}

// waitOrFail 是失败路径的兜底上限:正常情况下通道立刻就绪,回归时测试报错而不是挂死。
func waitOrFail(t *testing.T, done <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal(message)
	}
}
