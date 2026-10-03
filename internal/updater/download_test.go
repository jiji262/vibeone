package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// 更新包下载曾经与 manifest 共用同一个 90s ctx，稍大的包在慢网上必失败。
// 现在只有"停顿"才该失败：持续有字节流动的下载可以跑得比停顿窗口久得多。
func TestDownloadSurvivesSlowLinkAndFailsOnStall(t *testing.T) {
	body := strings.Repeat("v", 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		stall := r.URL.Query().Get("stall") == "1"
		for i := 0; i < len(body); i++ {
			if _, err := w.Write([]byte{body[i]}); err != nil {
				return
			}
			flusher.Flush()
			if stall && i == 4 {
				<-r.Context().Done()
				return
			}
			time.Sleep(12 * time.Millisecond)
		}
	}))
	defer server.Close()

	// 慢链路：总时长（约 100×12ms=1.2s）是停顿窗口的两倍，而单次间隔只有 12ms。
	// 换成"总时长上限"这条用例必失败，正是旧实现的行为。
	live := &Manager{client: server.Client(), stallTimeout: 600 * time.Millisecond}
	path, err := live.downloadUpdate(context.Background(), newDownloadInfo(t, server.URL+"/update.tar.gz", body))
	if err != nil {
		t.Fatalf("slow but live download failed: %v", err)
	}
	defer os.Remove(path)
	data, readErr := os.ReadFile(path)
	if readErr != nil || string(data) != body {
		t.Fatalf("downloaded payload = %q, %v", string(data), readErr)
	}

	// 死连接：一个独立的短窗口 Manager，"必须超时"和"必须成功"不共用同一个旋钮。
	dead := &Manager{client: server.Client(), stallTimeout: 150 * time.Millisecond}
	stalled := newDownloadInfo(t, server.URL+"/update.tar.gz?stall=1", body)
	if _, err := dead.downloadUpdate(context.Background(), stalled); err == nil {
		t.Fatal("stalled download unexpectedly succeeded")
	} else if !strings.Contains(err.Error(), "download stalled") {
		t.Fatalf("stalled download error = %v, want a stall diagnosis", err)
	}
}

// 空校验和以前会静默跳过完整性校验，对自动更新等于允许任意替换包。
func TestManifestWithoutChecksumIsRejected(t *testing.T) {
	platformKey, err := currentPlatformKey()
	if err != nil {
		t.Skip(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"version":"999.0.0","platforms":{%q:{"url":"https://example.invalid/a.tar.gz","size":4}}}`, platformKey)
	}))
	defer server.Close()
	previous := manifestURL
	manifestURL = server.URL
	defer func() { manifestURL = previous }()

	manager := &Manager{client: server.Client()}
	if _, err := manager.fetchUpdateInfo(context.Background()); !errors.Is(err, errAssetChecksumMissing) {
		t.Fatalf("fetchUpdateInfo() error = %v, want errAssetChecksumMissing", err)
	}
	info := newDownloadInfo(t, "https://example.invalid/a.tar.gz", "payload")
	info.Asset.Checksum = ""
	if _, err := manager.downloadUpdate(context.Background(), info); !errors.Is(err, errAssetChecksumMissing) {
		t.Fatalf("downloadUpdate() error = %v, want errAssetChecksumMissing", err)
	}
}

func newDownloadInfo(t *testing.T, url, body string) *UpdateInfo {
	t.Helper()
	return &UpdateInfo{
		Version: "999.0.0",
		Asset: manifestPlatform{
			URL:      url,
			Size:     int64(len(body)),
			Checksum: "sha256:" + sha256Hex(body),
		},
	}
}

func sha256Hex(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}
