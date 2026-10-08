package updater

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// recordedEvent 是一条发往前端的事件：事件名 + 载荷的 JSON 原文（即前端收到的字节）。
type recordedEvent struct {
	name    string
	payload string
}

func (e recordedEvent) String() string {
	return e.name + " " + e.payload
}

// eventRecorder 截获 Manager 发出的事件；检查可能在 goroutine 里跑，所以加锁。
type eventRecorder struct {
	mu     sync.Mutex
	events []recordedEvent
}

func (r *eventRecorder) record(name string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		data = []byte(err.Error())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recordedEvent{name: name, payload: string(data)})
}

// withoutProgress 去掉进度事件：中间进度受 120ms 节流影响，次数不稳定。
func (r *eventRecorder) withoutProgress() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, event := range r.events {
		if event.name != EventProgress {
			out = append(out, event.String())
		}
	}
	return out
}

func (r *eventRecorder) named(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, event := range r.events {
		if event.name == name {
			out = append(out, event.payload)
		}
	}
	return out
}

// newRecordingManager 造一个不碰真实网络的 Manager：清单地址指向 server，事件进 recorder。
func newRecordingManager(t *testing.T, server *httptest.Server) (*Manager, *eventRecorder) {
	t.Helper()
	previous := manifestURL
	manifestURL = server.URL + "/update.json"
	t.Cleanup(func() { manifestURL = previous })
	// 下载的临时包落进测试目录，测试结束自动清理。
	t.Setenv("TMPDIR", t.TempDir())

	manager := NewManager(nil)
	manager.client = server.Client()
	manager.downloadClient = server.Client()
	recorder := &eventRecorder{}
	manager.events = recorder.record
	t.Cleanup(manager.Shutdown)
	return manager, recorder
}

// releaseServer 模拟发布源：/update.json 是清单，/asset.tar.gz 是安装包。
func releaseServer(t *testing.T, version, asset string) *httptest.Server {
	t.Helper()
	platformKey, err := currentPlatformKey()
	if err != nil {
		t.Skip(err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/asset.tar.gz") {
			fmt.Fprint(w, asset)
			return
		}
		fmt.Fprintf(w, `{"version":%q,"release_date":"2026-10-01","release_notes":"修复若干问题",`+
			`"platforms":{%q:{"url":%q,"size":%d,"checksum":"sha256:%s"}}}`,
			version, platformKey, server.URL+"/asset.tar.gz", len(asset), sha256Hex(asset))
	}))
	t.Cleanup(server.Close)
	return server
}
