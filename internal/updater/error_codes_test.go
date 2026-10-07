package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 清单阶段的每种失败都要带上闭集里的 errorCode，原始串（界面详情、app.log）逐字不变。
func TestManifestFailuresCarryErrorCode(t *testing.T) {
	platformKey, err := currentPlatformKey()
	if err != nil {
		t.Skip(err)
	}
	cases := []struct {
		name, body, wantCode, wantRaw string
		status                        int
	}{
		{name: "404 是找不到发布", status: http.StatusNotFound, wantCode: codeManifestNotFound,
			wantRaw: "update manifest request failed: 404 Not Found"},
		{name: "5xx 是取不到清单", status: http.StatusBadGateway, wantCode: codeManifestUnreachable,
			wantRaw: "update manifest request failed: 502 Bad Gateway"},
		{name: "坏 JSON", body: `{"version":`, wantCode: codeManifestInvalid},
		{name: "空 body", body: ``, wantCode: codeManifestInvalid, wantRaw: "EOF"},
		{name: "没有本平台安装包", body: `{"version":"999.0.0","platforms":{}}`,
			wantCode: codeNoPlatformAsset, wantRaw: errNoSupportedAsset.Error()},
		{name: "缺校验和", body: fmt.Sprintf(`{"version":"999.0.0","platforms":{%q:{"url":"https://example.invalid/a.tar.gz"}}}`, platformKey),
			wantCode: codeChecksumMissing, wantRaw: errAssetChecksumMissing.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			manager, _ := newRecordingManager(t, server)
			_, err := manager.fetchUpdateInfo(context.Background())
			assertErrorCode(t, err, tc.wantCode, tc.wantRaw)
		})
	}
}

func TestUnreachableManifestCarriesErrorCode(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	manager, _ := newRecordingManager(t, server)
	server.Close()
	_, err := manager.fetchUpdateInfo(context.Background())
	assertErrorCode(t, err, codeManifestUnreachable, "")
}

// 检查失败的事件：原有字段逐字节不变，只在末尾多一个 errorCode。
func TestCheckFailureEventAppendsErrorCode(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	manager, recorder := newRecordingManager(t, server)

	manager.checkNow(true)

	want := []string{
		`update:state {"state":"checking"}`,
		`update:error {"state":"error","error":"update manifest request failed: 404 Not Found",` +
			`"prompt":true,"promptKind":"error","errorCode":"manifest_not_found"}`,
	}
	if got := recorder.withoutProgress(); !reflect.DeepEqual(got, want) {
		t.Fatalf("事件 =\n%q\nwant\n%q", got, want)
	}
}

func TestDownloadFailuresCarryErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/stall":
			w.Write([]byte("p"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			fmt.Fprint(w, "payload")
		}
	}))
	defer server.Close()
	// 这两条不能停滞：用默认停顿窗口，高负载下也不会被误判成停滞。
	manager, _ := newRecordingManager(t, server)

	mismatch := newDownloadInfo(t, server.URL+"/a.tar.gz", "other")
	_, err := manager.downloadUpdate(context.Background(), mismatch)
	assertErrorCode(t, err, codeChecksumMismatch, "checksum mismatch: expected "+sha256Hex("other")+" got "+sha256Hex("payload"))

	_, err = manager.downloadUpdate(context.Background(), newDownloadInfo(t, server.URL+"/broken", "payload"))
	assertErrorCode(t, err, codeDownloadFailed, "download request failed: 500 Internal Server Error")

	// 「必须停滞」单独用短窗口的 Manager，两个断言方向不共用一个旋钮。
	stalling := &Manager{client: server.Client(), stallTimeout: stallTestTimeout}
	_, err = stalling.downloadUpdate(context.Background(), newDownloadInfo(t, server.URL+"/stall", "payload"))
	assertErrorCode(t, err, codeDownloadStalled, "")
	if !strings.Contains(err.Error(), "download stalled") {
		t.Fatalf("停滞的原始串 = %q", err)
	}
}

func TestUnreachableDownloadCarriesErrorCode(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	manager, _ := newRecordingManager(t, server)
	server.Close()
	_, err := manager.downloadUpdate(context.Background(), newDownloadInfo(t, server.URL+"/a.tar.gz", "payload"))
	assertErrorCode(t, err, codeDownloadFailed, "")
}

// 临时目录不可写（磁盘满、权限）与网络失败要分开报。
func TestArchiveWriteFailureCarriesErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "payload")
	}))
	defer server.Close()
	manager, _ := newRecordingManager(t, server)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	_, err := manager.downloadUpdate(context.Background(), newDownloadInfo(t, server.URL+"/a.tar.gz", "payload"))
	assertErrorCode(t, err, codeDiskWriteFailed, "")

	closed, err := os.CreateTemp(t.TempDir(), "closed-*")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	_, err = archiveWriter{file: closed}.Write([]byte("payload"))
	assertErrorCode(t, err, codeDiskWriteFailed, "")
}

func assertErrorCode(t *testing.T, err error, wantCode, wantRaw string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error with code %s, got nil", wantCode)
	}
	if got := errorCode(err); got != wantCode {
		t.Fatalf("errorCode(%q) = %q, want %q", err, got, wantCode)
	}
	if wantRaw != "" && err.Error() != wantRaw {
		t.Fatalf("原始串 = %q, want %q（分类不得改写原始串）", err.Error(), wantRaw)
	}
}

func TestUnknownFailureHasNoErrorCode(t *testing.T) {
	if got := errorCode(errors.New("boom")); got != "" {
		t.Fatalf("errorCode(unknown) = %q, want empty", got)
	}
	if got := errorCode(nil); got != "" {
		t.Fatalf("errorCode(nil) = %q, want empty", got)
	}
}
