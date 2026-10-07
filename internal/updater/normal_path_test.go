package updater

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

// startQuietWindow 是「Start 之后不得联网」的观察窗口：足够让误加的 goroutine 发出请求。
const startQuietWindow = 300 * time.Millisecond

// 产品原则：更新只许用户手动触发。Start 只能发 idle、读上一轮回执，绝不能拉清单。
func TestStartNeverFetchesManifest(t *testing.T) {
	hits := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hits <- r.URL.Path:
		default:
		}
		fmt.Fprint(w, `{"version":"999.0.0"}`)
	}))
	defer server.Close()
	manager, recorder := newRecordingManager(t, server)

	manager.Start()
	select {
	case path := <-hits:
		t.Fatalf("Start 之后请求了 %s；更新检查只许手动触发", path)
	case <-time.After(startQuietWindow):
	}
	want := []string{`update:state {"state":"idle"}`}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Start 发出的事件 = %q, want %q", got, want)
	}
}

// 钉住正常路径（已是最新）发给前端的事件序列与载荷字节。
func TestManualCheckUpToDateEventsUnchanged(t *testing.T) {
	manager, recorder := newRecordingManager(t, releaseServer(t, "0.0.0", "payload"))

	manager.checkNow(true)

	want := []string{
		`update:state {"state":"checking"}`,
		`update:state {"state":"idle","message":"当前已是最新版本（v0.0.0）。","prompt":true,"promptKind":"idle"}`,
	}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("事件 =\n%q\nwant\n%q", got, want)
	}
}

// 钉住正常路径（发现新版）：检查后直接下载，下载完弹「可安装」，载荷逐字节不变。
func TestManualCheckNewVersionEventsUnchanged(t *testing.T) {
	const asset = "payload"
	manager, recorder := newRecordingManager(t, releaseServer(t, "999.0.0", asset))

	manager.checkNow(true)

	release := `"version":"999.0.0","releaseDate":"2026-10-01","releaseNotes":"修复若干问题"`
	want := []string{
		`update:state {"state":"checking"}`,
		`update:state {"state":"downloading",` + release + `}`,
		`update:state {"state":"ready",` + release + `}`,
		`update:ready {"state":"ready",` + release + `,"prompt":true,"promptKind":"ready"}`,
	}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("事件 =\n%q\nwant\n%q", got, want)
	}
	progress := recorder.named(EventProgress)
	first := `{"state":"downloading","version":"999.0.0","downloaded":0,"total":7,"percentage":0}`
	last := `{"state":"downloading","version":"999.0.0","downloaded":7,"total":7,"percentage":100}`
	if len(progress) < 2 || progress[0] != first || progress[len(progress)-1] != last {
		t.Fatalf("进度事件 = %q, want 首条 %s、末条 %s", progress, first, last)
	}
	assertReadyArchive(t, manager, asset)
}

func assertReadyArchive(t *testing.T, manager *Manager, want string) {
	t.Helper()
	manager.mu.Lock()
	state, path := manager.state, manager.downloadedPath
	manager.mu.Unlock()
	if state != StateReady {
		t.Fatalf("state = %s, want ready", state)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("下载的安装包 = %q, %v", data, err)
	}
}
